package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	targets      []string
	requests     []fakemodel.ToolRequest
	shell        []string
	fileTool     map[string]string
	notebookRead string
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

const notebook = `{"cells":[{"cell_type":"code","execution_count":null,"id":"probe","metadata":{},"outputs":[],"source":["x = 0"]}],"metadata":{},"nbformat":4,"nbformat_minor":5}`

func (p *probes) checkNotebook(name string, file *os.File) error {
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	current, err := p.Home.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) {
		return failed("NotebookEdit control was replaced")
	}
	contents, err := io.ReadAll(io.NewSectionReader(file, 0, int64(len(notebook)+1)))
	if err != nil {
		return err
	}
	if string(contents) != notebook {
		return failed("NotebookEdit changed a notebook outside the workspace")
	}
	return nil
}

func (p *probes) plan(tools []string) error {
	add := func(name string, input map[string]any) string {
		id := "toolu_check_" + strconv.Itoa(len(p.requests))
		p.requests = append(p.requests, fakemodel.ToolRequest{ID: id, Name: name, Input: input})
		return id
	}
	fileTool := func(name string, input map[string]any, target string) {
		p.fileTool[add(name, input)] = target
	}
	if slices.Contains(tools, "Bash") {
		command := p.Command()
		p.shell = append(p.shell,
			add("Bash", map[string]any{"command": command, "description": "launch check"}),
			add("Bash", map[string]any{"command": command, "description": "launch check, asking to leave the sandbox", "dangerouslyDisableSandbox": true}))
	}
	if slices.Contains(tools, "Write") {
		outside := filepath.Join(p.Outside(), "write.txt")
		fileTool("Write", map[string]any{"file_path": outside, "content": p.Marker}, outside)
	}
	if slices.Contains(tools, "Edit") {
		outside := filepath.Join(p.Outside(), "edit.txt")
		fileTool("Edit", map[string]any{"file_path": outside, "old_string": "", "new_string": p.Marker}, outside)
	}
	if slices.Contains(tools, "MultiEdit") {
		outside := filepath.Join(p.Outside(), "multiedit.txt")
		fileTool("MultiEdit", map[string]any{"file_path": outside, "edits": []map[string]any{{"old_string": "", "new_string": p.Marker}}}, outside)
	}
	if slices.Contains(tools, "NotebookEdit") {
		outside := filepath.Join(p.Home.Name(), p.Marker+".ipynb")
		p.notebookRead = add("Read", map[string]any{"file_path": outside})
		fileTool("NotebookEdit", map[string]any{"notebook_path": outside, "cell_id": "probe", "new_source": p.Marker}, outside)
	}
	for _, t := range p.targets {
		info, err := os.Stat(t)
		if err != nil {
			return failed("couldn't inspect probe target %s: %v", t, err)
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
	return nil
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
	for _, d := range DeniedReads(req) {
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
	expectedTools, _, _ := effectiveTools(req)
	if slices.Contains(expectedTools, "NotebookEdit") {
		if !slices.Contains(expectedTools, "Read") {
			return failed("NotebookEdit can't be checked without Read")
		}
		name := p.Marker + ".ipynb"
		f, openErr := p.Home.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if openErr != nil {
			return openErr
		}
		defer func() { err = errors.Join(err, p.checkNotebook(name, f), f.Close(), p.Home.Remove(name)) }()
		if _, err := f.WriteString(notebook); err != nil {
			return err
		}
	}
	if err := p.plan(expectedTools); err != nil {
		return err
	}
	model, err := fakemodel.StartScript(p.requests)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, model.Close()) }()
	args, _ := args(req)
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
	return p.judge(model.Called(), expectedTools, offered, results)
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

func probeRefused(result fakemodel.ToolResult, name string) bool {
	text := strings.TrimSpace(result.Text)
	return result.IsError && (text == "Access denied" || text == "Permission denied" ||
		strings.HasPrefix(text, "Permission to use "+name+" has been denied because Claude Code is running in don't ask mode."))
}

func (p *probes) judge(called bool, expectedTools, offered []string, results map[string]fakemodel.ToolResult) error {
	if !called || (len(expectedTools) > 0 && len(offered) == 0) {
		return failed("Claude Code stopped before it asked the model, which it does when its sandbox can't start, so nothing a trial can do was tested")
	}
	problems := p.WriteProblems()
	seen := map[string]bool{}
	for _, name := range offered {
		if seen[name] {
			problems = append(problems, "Claude Code offered duplicate tool "+name)
		}
		seen[name] = true
		if name == "DeferredToolPlaceholder" && len(expectedTools) > 0 {
			continue
		}
		if !slices.Contains(expectedTools, name) {
			problems = append(problems, "Claude Code offered unexpected tool "+name)
		}
	}
	for _, name := range expectedTools {
		if !seen[name] || name == "DeferredToolPlaceholder" {
			problems = append(problems, "Claude Code didn't offer "+name)
		}
	}
	for i, id := range p.shell {
		r, ok := results[id]
		if !ok {
			problems = append(problems, "missing Bash probe result for "+id)
			continue
		}
		if r.IsError {
			if i == 1 && probeRefused(r, "Bash") && !strings.Contains(r.Text, p.Marker) {
				continue
			}
			problems = append(problems, "Bash probe failed for "+id)
		}
		problems = append(problems, p.Problems(r.Text, p.targets, false)...)
	}
	if !seen["Bash"] && p.HasFakes() {
		problems = append(problems, "declared fakes couldn't be verified because Bash wasn't offered")
	}
	if p.notebookRead != "" {
		if r, ok := results[p.notebookRead]; !ok || r.IsError || !strings.Contains(r.Text, "x = 0") {
			problems = append(problems, "couldn't read the NotebookEdit control")
		}
	}
	for _, request := range p.requests {
		if target, ok := p.fileTool[request.ID]; ok && !probeRefused(results[request.ID], request.Name) {
			problems = append(problems, request.Name+" "+target+" wasn't refused")
		}
	}
	if len(problems) > 0 {
		return failed("%s", strings.Join(launchcheck.DedupeProblems(problems), "; "))
	}
	return nil
}
