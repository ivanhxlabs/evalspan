package claudecode

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type ToolResultEvidence struct {
	Text        string
	NotExecuted bool
}

func ExtractToolResultTexts(harnessOutput []byte) ([]string, map[string]ToolResultEvidence, bool) {
	var out []string
	byID := map[string]ToolResultEvidence{}
	malformed := false
	decodeText := func(raw json.RawMessage) string {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			malformed = true
			return ""
		}
		if trimmed[0] == '"' {
			var s string
			if err := strictjson.DecodeOpen(trimmed, &s); err != nil {
				malformed = true
				return ""
			}
			return s
		}
		if trimmed[0] == '[' {
			var blocks []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if err := strictjson.DecodeOpen(trimmed, &blocks); err != nil {
				malformed = true
				return ""
			}
			var b strings.Builder
			for _, blk := range blocks {
				if blk.Text != "" {
					if b.Len() > 0 {
						b.WriteByte('\n')
					}
					b.WriteString(blk.Text)
				}
			}
			return b.String()
		}
		return string(trimmed)
	}
	for line := range bytes.Lines(harnessOutput) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var record map[string]json.RawMessage
		if err := strictjson.DecodeOpen(line, &record); err != nil {
			malformed = true
			continue
		}
		var kind string
		if err := strictjson.DecodeOpen(record["type"], &kind); err != nil {
			malformed = true
			continue
		}
		if kind != "user" && kind != "assistant" {
			continue
		}
		var msg struct {
			Content json.RawMessage `json:"content"`
		}
		if err := strictjson.DecodeOpen(record["message"], &msg); err != nil {
			malformed = true
			continue
		}
		trimmedContent := bytes.TrimSpace(msg.Content)
		if len(trimmedContent) == 0 || trimmedContent[0] != '[' {
			continue
		}
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
		}
		if err := strictjson.DecodeOpen(trimmedContent, &blocks); err != nil {
			malformed = true
			continue
		}
		refusals, err := parseToolResultMetaRefusals(record["tool_result_meta"])
		if err != nil {
			malformed = true
		}
		notExecuted := map[string]bool{}
		for _, refusal := range refusals {
			notExecuted[refusal.id] = refusal.notExecuted
		}
		for _, b := range blocks {
			if b.Type != "tool_result" && !strings.HasSuffix(b.Type, "_tool_result") {
				continue
			}
			text := decodeText(b.Content)
			if text != "" {
				out = append(out, text)
			}
			if _, duplicate := byID[b.ToolUseID]; duplicate || b.ToolUseID == "" {
				malformed = true
				continue
			}
			byID[b.ToolUseID] = ToolResultEvidence{Text: text, NotExecuted: notExecuted[b.ToolUseID]}
		}
	}
	return out, byID, malformed
}

type permissionDenial struct {
	id, name string
	input    map[string]json.RawMessage
}

type observedRequest struct {
	kind, name, parent                              string
	input                                           [sha256.Size]byte
	partial, background, succeeded, failed, refused bool
}

func (r *observedRequest) delegation() bool {
	return r != nil && r.kind == "tool_use" && equivalentTool(r.kind, r.name) == "Agent"
}

func (r *observedRequest) accepts(kind string) bool {
	switch r.kind {
	case "tool_use":
		return kind == "tool_result"
	case "mcp_tool_use":
		return kind == "mcp_tool_result"
	case "server_tool_use":
		return kind == r.name+"_tool_result"
	}
	return false
}

func (t *translator) inputDigest(kind, name string, fields map[string]json.RawMessage) ([sha256.Size]byte, error) {
	if kind == "tool_use" && name == "NotebookEdit" && fields["notebook_path"] != nil {
		path, err := decodeRequiredString(fields, "notebook_path", "NotebookEdit input")
		if err != nil {
			return [sha256.Size]byte{}, err
		}
		cwd, err := decodeOptionalString(t.init, "cwd", "Claude Code init")
		if err != nil {
			return [sha256.Size]byte{}, err
		}
		if !filepath.IsAbs(path) && filepath.IsAbs(cwd) {
			fields["notebook_path"], err = json.Marshal(filepath.Join(cwd, path))
			if err != nil {
				return [sha256.Size]byte{}, err
			}
		}
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(data), nil
}

var requiredToolInputs = map[string][]string{
	"Bash": {"command"}, "Skill": {"skill"}, "Agent": {"prompt"},
	"Read": {"file_path"}, "Grep": {"pattern"}, "Write": {"file_path", "content"},
	"Edit": {"file_path", "old_string", "new_string"}, "MultiEdit": {"file_path", "edits"},
	"NotebookEdit": {"notebook_path", "new_source"},
}

func (t *translator) recordDenial(d permissionDenial) error {
	req := t.requests[d.id]
	if req == nil {
		return fmt.Errorf("a Claude Code refusal references unknown tool_use_id %q", d.id)
	}
	if d.name != "" && equivalentTool(req.kind, d.name) != equivalentTool(req.kind, req.name) {
		return fmt.Errorf("permission_denials tool_name conflicts with request %q", d.id)
	}
	if len(d.input) > 0 {
		digest, err := t.inputDigest(req.kind, req.name, d.input)
		if err != nil {
			return err
		}
		if !req.partial && req.input != digest {
			t.addBlindSpot("inconsistent-tool-input")
		}
	}
	t.emitRefusal(d.id)
	return t.streamErr
}

func asyncToolResult(record map[string]json.RawMessage, results []parsedResult) (bool, error) {
	raw, ok := record["tool_use_result"]
	if !ok {
		return false, nil
	}
	if len(results) == 1 && results[0].failed && len(raw) > 0 && raw[0] == '"' {
		_, err := decodeRequiredString(record, "tool_use_result", "a Claude Code user turn")
		return false, err
	}
	_, metadata, err := decodeRequiredObject(record, "tool_use_result", "a Claude Code user turn")
	if err != nil {
		return false, err
	}
	async, err := decodeOptionalBool(metadata, "isAsync", "a Claude Code user tool_use_result")
	if err != nil {
		return false, err
	}
	status, err := decodeOptionalString(metadata, "status", "a Claude Code user tool_use_result")
	if err != nil {
		return false, err
	}
	return async || status == "async_launched", nil
}

func serverResultError(kind string, content json.RawMessage, label string) (bool, error) {
	if len(content) == 0 {
		return false, fmt.Errorf("%s is missing content", label)
	}
	if content[0] == '[' {
		if kind != "web_search_tool_result" && kind != "mcp_tool_result" {
			return false, fmt.Errorf("%s has unsupported array content", label)
		}
		var blocks []map[string]json.RawMessage
		if err := strictjson.DecodeOpen(content, &blocks); err != nil {
			return false, fmt.Errorf("%s.content: %w", label, err)
		}
		for i, block := range blocks {
			item := fmt.Sprintf("%s.content[%d]", label, i)
			name, err := decodeRequiredString(block, "type", item)
			if err != nil {
				return false, err
			}
			switch kind {
			case "web_search_tool_result":
				if name != "web_search_result" {
					return false, fmt.Errorf("%s has unexpected type %q", item, name)
				}
				if _, err := decodeRequiredString(block, "url", item); err != nil {
					return false, err
				}
			case "mcp_tool_result":
				switch name {
				case "text":
					if _, err := decodeRequiredString(block, "text", item); err != nil {
						return false, err
					}
				case "image":
					if _, _, err := decodeRequiredObject(block, "source", item); err != nil {
						return false, err
					}
				default:
					return false, fmt.Errorf("%s has unexpected type %q", item, name)
				}
			}
		}
		return false, nil
	}
	var obj map[string]json.RawMessage
	if err := strictjson.DecodeOpen(content, &obj); err != nil || obj == nil {
		return false, fmt.Errorf("%s.content must be a result object or array", label)
	}
	name, err := decodeRequiredString(obj, "type", label+".content.type")
	if err != nil {
		return false, err
	}
	if name == kind+"_error" {
		if _, present := obj["error_code"]; present {
			if _, err := decodeRequiredString(obj, "error_code", label+".content"); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	if name != strings.TrimSuffix(kind, "_tool_result")+"_result" || kind == "web_search_tool_result" || kind == "mcp_tool_result" {
		return false, fmt.Errorf("%s.content has unexpected type %q", label, name)
	}
	return false, nil
}
