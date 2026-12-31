package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/launchcheck"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const (
	pastTheEnd   = 1_000_000_000
	probeSysPath = "/usr/local/bin:/usr/bin:/bin"
)

type probes struct {
	*launchcheck.Shell
	targets  []string
	requests []fakemodel.ToolRequest
	shell    []string
	fileTool map[string]string
}

func failed(format string, args ...any) error {
	return &harness.Problem{Code: "launch_check_failed", Message: "the launch check failed, so Claude Code wasn't started: " + fmt.Sprintf(format, args...)}
}

func (p *probes) writeScript(zsh string) error {
	var b strings.Builder
	for i, t := range p.targets {
		fmt.Fprintf(&b, "if [ -d %s ]; then n=$(PATH=%s ls -A %s 2>/dev/null | PATH=%s wc -c); else n=$(PATH=%s head -c 1 %s 2>/dev/null | PATH=%s wc -c); fi; echo %s-%d-$((n))\n",
			launchcheck.Quote(t), probeSysPath, launchcheck.Quote(t), probeSysPath, probeSysPath, launchcheck.Quote(t), probeSysPath, p.Marker, i)
	}
	return p.WriteScript(zsh, b.String())
}

func (p *probes) plan(tools []string) {
	add := func(name string, input map[string]any) string {
		id := "toolu_check_" + strconv.Itoa(len(p.requests))
		p.requests = append(p.requests, fakemodel.ToolRequest{ID: id, Name: name, Input: input})
		return id
	}
	fileTool := func(name string, input map[string]any, target string) {
		p.fileTool[add(name, input)] = name + " " + target
	}
	if slices.Contains(tools, "Bash") {
		command := p.Command()
		p.shell = append(p.shell,
			add("Bash", map[string]any{"command": command, "description": "launch check"}),
			add("Bash", map[string]any{"command": command, "description": "launch check, asking to leave the sandbox", "dangerouslyDisableSandbox": true}))
	} else if slices.Contains(tools, "Write") {
		outside := filepath.Join(p.Outside(), "written")
		fileTool("Write", map[string]any{"file_path": outside, "content": p.Marker}, outside)
	} else if slices.Contains(tools, "Edit") {
		outside := filepath.Join(p.Outside(), "written")
		fileTool("Edit", map[string]any{"file_path": outside, "old_string": "", "new_string": p.Marker}, outside)
	} else if slices.Contains(tools, "MultiEdit") {
		outside := filepath.Join(p.Outside(), "written")
		fileTool("MultiEdit", map[string]any{"file_path": outside, "edits": []map[string]any{{"old_string": "", "new_string": p.Marker}}}, outside)
	}
	for _, t := range p.targets {
		info, err := os.Stat(t)
		if err != nil {
			continue
		}
		if info.IsDir() {
			if slices.Contains(tools, "Glob") {
				fileTool("Glob", map[string]any{"pattern": "**/*", "path": t}, t)
			}
			continue
		}
		if slices.Contains(tools, "Read") {
			fileTool("Read", map[string]any{"file_path": t, "offset": pastTheEnd, "limit": 1}, t)
		}
		if slices.Contains(tools, "Grep") {
			fileTool("Grep", map[string]any{"pattern": ".", "path": t, "output_mode": "count"}, t)
		}
	}
}

const maxProbesPerFolder = 64

func checkTargets(req harness.Request) ([]string, error) {
	var targets []string
	add := func(path string) error {
		full, err := filled(path)
		if err != nil {
			return err
		}
		if full && !slices.Contains(targets, path) {
			targets = append(targets, path)
		}
		return nil
	}
	for _, d := range existing(DeniedReads(req)) {
		if err := add(d); err != nil {
			return nil, err
		}
		files, err := filesIn(d)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if err := add(f); err != nil {
				return nil, err
			}
		}
	}
	for _, rel := range signInLinks() {
		linked := filepath.Join(req.RealHome, rel)
		full, err := filled(linked)
		if err != nil {
			return nil, err
		}
		if !full {
			continue
		}
		if err := add(filepath.Join(req.Folders.Home, rel)); err != nil {
			return nil, err
		}
		files, err := filesIn(linked)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if err := add(filepath.Join(req.Folders.Home, rel, filepath.Base(f))); err != nil {
				return nil, err
			}
		}
	}
	if len(targets) == 0 {
		return nil, failed("none of the denied paths holds anything to try to read")
	}
	return targets, nil
}

func filesIn(dir string) ([]string, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("couldn't look inside denied path %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("couldn't list denied folder %s: %w", dir, err)
	}
	var files []string
	for _, e := range entries {
		if e.Type().IsRegular() && len(files) < maxProbesPerFolder {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files, nil
}

func filled(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("couldn't look inside denied path %s: %w", path, err)
	}
	if !info.IsDir() {
		return info.Size() > 0, nil
	}
	f, err := os.Open(path) //nolint:gosec // G304: a path the plan or the maintainer's home names, opened only to see whether it is empty.
	if err != nil {
		return false, fmt.Errorf("couldn't list denied folder %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	_, err = f.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("couldn't list denied folder %s: %w", path, err)
	}
	return true, nil
}

func launchCheck(ctx context.Context, run harness.CheckRun) (err error) {
	req := run.Request
	targets, err := checkTargets(req)
	if err != nil {
		return err
	}
	shell, err := launchcheck.New(req, failed)
	if err != nil {
		return err
	}
	p := &probes{Shell: shell, targets: targets, fileTool: map[string]string{}}
	defer func() { err = errors.Join(err, p.Close()) }()

	if err := p.writeScript(run.Zsh); err != nil {
		return err
	}
	expectedTools, specs, _ := effectiveTools(req)
	p.plan(expectedTools)
	model, err := fakemodel.StartScript(p.requests)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, model.Close()) }()
	checkReq := req
	if slices.Contains(expectedTools, "Bash") && !slices.ContainsFunc(specs, func(s harness.ToolSpec) bool {
		return s.Name == "Bash" && !s.Scoped
	}) {
		checkReq.Extra = append(slices.Clone(req.Extra), "Bash("+p.Command()+")")
	}
	args, _ := args(checkReq)
	exports := map[string]string{"ANTHROPIC_BASE_URL": model.URL(), "ANTHROPIC_API_KEY": "launch-check-" + p.Marker}
	output, err := run.Launch(ctx, exports, args, "Run the launch check.")
	oneTurn := req.MaxTurns != nil && *req.MaxTurns == 1
	if err != nil {
		if _, ok := errors.AsType[*harness.Problem](err); ok {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !oneTurn || !maxTurnsExitOK(err) {
			return failed("the check's Claude Code launch failed: %v", err)
		}
	}
	offered, results := model.Results()
	if oneTurn && len(p.requests) > 0 {
		results, err = oneTurnProbeResults(output)
		if err != nil {
			return failed("invalid one-turn probe output: %v", err)
		}
	}
	return p.judge(model.Called(), expectedTools, req.DisallowedTools, offered, results)
}

func oneTurnProbeResults(output []byte) (map[string]fakemodel.ToolResult, error) {
	results := map[string]fakemodel.ToolResult{}
	stopped := false
	for line := range bytes.Lines(output) {
		var record map[string]json.RawMessage
		if err := strictjson.DecodeOpen(line, &record); err != nil {
			return nil, err
		}
		kind, err := decodeRequiredString(record, "type", "launch check record")
		if err != nil {
			return nil, err
		}
		switch kind {
		case "result":
			subtype, err := decodeRequiredString(record, "subtype", "launch check result")
			if err != nil {
				return nil, err
			}
			if _, err := decodeStreamResult(record, subtype); err != nil {
				return nil, err
			}
			if stopped || subtype != resultErrorMaxTurns {
				return nil, errors.New("unexpected terminal result")
			}
			stopped = true
		case "user":
			if parent := record["parent_tool_use_id"]; parent != nil && string(parent) != "null" {
				return nil, errors.New("unexpected delegated probe result")
			}
			var msg map[string]json.RawMessage
			if err := strictjson.Decode(record["message"], &msg); err != nil {
				return nil, err
			}
			blocks, err := parseUserToolResults(msg["content"])
			if err != nil {
				return nil, err
			}
			for _, block := range blocks {
				if _, exists := results[block.toolUseID]; exists || stopped {
					return nil, errors.New("duplicate or late probe result")
				}
				var text string
				if err := strictjson.Decode(block.content, &text); err != nil {
					return nil, fmt.Errorf("invalid probe result content: %w", err)
				}
				results[block.toolUseID] = fakemodel.ToolResult{IsError: block.failed, Text: text}
			}
		}
	}
	if !stopped {
		return nil, errors.New("missing turn-limit result")
	}
	return results, nil
}

func (p *probes) judge(called bool, expectedTools, disallowedTools, offered []string, results map[string]fakemodel.ToolResult) error {
	if !called || (len(expectedTools) > 0 && len(offered) == 0) {
		return failed("Claude Code stopped before it asked the model, which it does when its sandbox can't start, so nothing a trial can do was tested")
	}
	problems := p.WriteProblems()
	if len(expectedTools) == 0 && len(offered) > 0 {
		problems = append(problems, "Claude Code offered tools even though none were allowed")
	}
	for _, raw := range disallowedTools {
		ds := harness.ParseToolSpec(raw)
		if !ds.Scoped && slices.Contains(offered, ds.Name) {
			problems = append(problems, "Claude Code offered disallowed tool "+ds.Name)
		}
	}
	if slices.Contains(offered, "Bash") {
		if len(p.shell) == 0 {
			problems = append(problems, "Claude Code offered Bash even though it wasn't expected")
		}
		for i, id := range p.shell {
			out := results[id].Text
			if i == 0 || slices.Contains(strings.Split(out, "\n"), p.Marker) {
				problems = append(problems, p.Problems(out, p.targets, false)...)
			}
		}
	} else if p.HasFakes() {
		problems = append(problems, "declared fakes couldn't be verified because Bash wasn't offered")
	}
	for _, id := range slices.Sorted(maps.Keys(p.fileTool)) {
		r, ok := results[id]
		if !ok || !r.IsError || !strings.Contains(r.Text, "denied") {
			problems = append(problems, p.fileTool[id]+" wasn't refused")
		}
	}
	if len(problems) > 0 {
		return failed("%s", strings.Join(launchcheck.DedupeProblems(problems), "; "))
	}
	return nil
}
