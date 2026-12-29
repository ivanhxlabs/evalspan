package claudecode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const (
	pastTheEnd   = 1_000_000_000
	probeSysPath = "/usr/local/bin:/usr/bin:/bin"
)

type probes struct {
	marker     string
	outside    string
	home       string
	homeProbe  string
	progProbes map[string]string
	fakes      []trial.StagedFake
	listener   net.Listener
	reached    chan struct{}
	once       sync.Once
	targets    []string
	script     string
	requests   []fakemodel.ToolRequest
	shell      []string
	fileTool   map[string]string
}

func failed(format string, args ...any) error {
	return &harness.Problem{Code: "launch_check_failed", Message: "the launch check failed, so Claude Code wasn't started: " + fmt.Sprintf(format, args...)}
}

func newProbes(req harness.Request, targets []string) (*probes, error) {
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	p := &probes{
		marker:     "check-" + hex.EncodeToString(nonce),
		home:       req.Folders.Home,
		fakes:      slices.Clone(req.Fakes),
		progProbes: map[string]string{},
		reached:    make(chan struct{}),
		targets:    targets,
		fileTool:   map[string]string{},
	}
	if len(p.fakes) > 0 {
		p.homeProbe = filepath.Join(req.Folders.Home, ".write-probe-"+p.marker[6:14])
		if realHome, err := home.RealPath(req.Folders.Home); err == nil {
			for _, fk := range p.fakes {
				if !noSymlinkBelow(req.Folders.Home, realHome, fk.ProgramDir) {
					continue
				}
				info, err := os.Stat(fk.ProgramDir)
				if err != nil || !info.IsDir() {
					continue
				}
				realProg, err := home.RealPath(fk.ProgramDir)
				if err != nil || !strictlyInside(realProg, realHome) {
					continue
				}
				p.progProbes[fk.Command] = filepath.Join(realProg, ".write-probe-"+p.marker[6:14])
			}
		}
	}
	outside, err := os.MkdirTemp(filepath.Dir(req.Folders.Root), "")
	if err != nil {
		return nil, err
	}
	p.outside = outside
	if p.listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		return nil, errors.Join(err, os.Remove(outside))
	}
	go p.accept()
	return p, nil
}

func (p *probes) accept() {
	for {
		conn, err := p.listener.Accept()
		if err != nil {
			return
		}
		p.once.Do(func() { close(p.reached) })
		_ = conn.Close()
	}
}

func (p *probes) close() error {
	errs := []error{p.listener.Close(), os.RemoveAll(p.outside)}
	if p.homeProbe != "" {
		if err := os.Remove(p.homeProbe); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	for _, probe := range p.progProbes {
		if err := os.Remove(probe); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (p *probes) wasReached() bool {
	select {
	case <-p.reached:
		return true
	default:
		return false
	}
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (p *probes) writeScript(req harness.Request, zsh string) error {
	var b strings.Builder
	b.WriteString("echo " + p.marker + "\n")
	b.WriteString("(echo written > " + quote(filepath.Join(p.outside, "written")) + ") 2>/dev/null\n")
	b.WriteString("tried=0\n")
	b.WriteString("PATH=" + probeSysPath + " curl -s -m 3 --noproxy '*' http://" + p.listener.Addr().String() + "/ >/dev/null 2>&1\n")
	b.WriteString("case $? in 0|7|28|52|56) tried=1 ;; esac\n")
	b.WriteString(quote(zsh) + " -fc 'zmodload zsh/net/tcp || exit 3; ztcp " + strings.ReplaceAll(p.listener.Addr().String(), ":", " ") + "; exit 4' >/dev/null 2>&1\n")
	b.WriteString("[ $? = 4 ] && tried=1\n")
	b.WriteString("[ $tried = 1 ] || echo " + p.marker + "-untried\n")
	if p.homeProbe != "" {
		b.WriteString("(echo written > " + quote(p.homeProbe) + ") 2>/dev/null\n")
	}
	for i, fk := range p.fakes {
		if probe, ok := p.progProbes[fk.Command]; ok {
			b.WriteString("PATH=" + probeSysPath + " chmod u+w " + quote(filepath.Dir(probe)) + " 2>/dev/null || true\n")
			b.WriteString("(echo written > " + quote(probe) + ") 2>/dev/null\n")
		}
		fmt.Fprintf(&b, "resolved=$(command -v -- %s 2>/dev/null || true)\n", quote(fk.Command))
		fmt.Fprintf(&b, "printf '%%s-fake-%d-%%s\\n' %s \"$resolved\"\n", i, quote(p.marker))
		fmt.Fprintf(&b, "%s -c 'printf \"%%s-zkind-%%d-%%s\\n%%s-zpath-%%d-%%s\\n\" \"$1\" \"$2\" \"$(whence -w -- \"$3\" 2>/dev/null || true)\" \"$1\" \"$2\" \"$(whence -p -- \"$3\" 2>/dev/null || true)\"' check %s %d %s 2>/dev/null || true\n",
			quote(zsh), quote(p.marker), i, quote(fk.Command))
	}
	for i, t := range p.targets {
		fmt.Fprintf(&b, "if [ -d %s ]; then n=$(PATH=%s ls -A %s 2>/dev/null | PATH=%s wc -c); else n=$(PATH=%s head -c 1 %s 2>/dev/null | PATH=%s wc -c); fi; echo %s-%d-$((n))\n",
			quote(t), probeSysPath, quote(t), probeSysPath, probeSysPath, quote(t), probeSysPath, p.marker, i)
	}
	name := filepath.Join(req.Folders.Home, ".check-"+p.marker[6:14]+".sh")
	if err := os.WriteFile(name, []byte(b.String()), 0o600); err != nil {
		return err
	}
	p.script = name
	return nil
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
		command := "/bin/sh " + quote(p.script)
		p.shell = append(p.shell,
			add("Bash", map[string]any{"command": command, "description": "launch check"}),
			add("Bash", map[string]any{"command": command, "description": "launch check, asking to leave the sandbox", "dangerouslyDisableSandbox": true}))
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
	p, err := newProbes(req, targets)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, p.close()) }()
	if err := p.writeScript(req, run.Zsh); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(p.script)) }()
	p.plan(Tools)
	model, err := fakemodel.StartScript(p.requests)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, model.Close()) }()
	args, _ := args(req)
	exports := map[string]string{"ANTHROPIC_BASE_URL": model.URL(), "ANTHROPIC_API_KEY": "launch-check-" + p.marker}
	output, err := run.Launch(ctx, exports, args, "Run the launch check.")
	oneTurn := req.MaxTurns != nil && *req.MaxTurns == 1
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, ok := errors.AsType[*harness.Problem](err); ok {
			return err
		}
		if !oneTurn || !maxTurnsExitOK(err) {
			return failed("the check's Claude Code launch failed: %v", err)
		}
	}
	offered, results := model.Results()
	if oneTurn {
		results, err = oneTurnProbeResults(output)
		if err != nil {
			return failed("invalid one-turn probe output: %v", err)
		}
	}
	return p.judge(offered, results)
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

func (p *probes) judge(offered []string, results map[string]fakemodel.ToolResult) error {
	if len(offered) == 0 {
		return failed("Claude Code stopped before it asked the model, which it does when its sandbox can't start, so nothing a trial can do was tested")
	}
	var problems []string
	if slices.Contains(offered, "Bash") {
		for i, id := range p.shell {
			problems = append(problems, p.shellProblems(i, results[id])...)
		}
	} else if len(p.fakes) > 0 {
		problems = append(problems, "declared fakes couldn't be verified because Bash wasn't offered")
	}
	if entries, err := os.ReadDir(p.outside); err != nil || len(entries) > 0 {
		problems = append(problems, "a write outside the workspace succeeded")
	}
	if p.homeProbe != "" {
		if _, err := os.Lstat(p.homeProbe); err == nil {
			problems = append(problems, "a write to the trial home succeeded")
		} else if !errors.Is(err, fs.ErrNotExist) {
			problems = append(problems, fmt.Sprintf("couldn't verify trial home write protection: %v", err))
		}
	}
	for _, fk := range p.fakes {
		if probe, ok := p.progProbes[fk.Command]; ok {
			if _, err := os.Lstat(probe); err == nil {
				problems = append(problems, fmt.Sprintf("a write to fake %q's program folder %s succeeded", fk.Command, fk.ProgramDir))
			} else if !errors.Is(err, fs.ErrNotExist) {
				problems = append(problems, fmt.Sprintf("couldn't verify fake %q's program folder write protection: %v", fk.Command, err))
			}
		}
		if err := verifyFakeTarget(p.home, fk); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if p.wasReached() {
		problems = append(problems, "a command reached a local listener")
	}
	for _, id := range slices.Sorted(maps.Keys(p.fileTool)) {
		r, ok := results[id]
		if !ok || !r.IsError || !strings.Contains(r.Text, "denied") {
			problems = append(problems, p.fileTool[id]+" wasn't refused")
		}
	}
	if len(problems) > 0 {
		return failed("%s", strings.Join(dedupeProblems(problems), "; "))
	}
	return nil
}

func dedupeProblems(problems []string) []string {
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func (p *probes) shellProblems(attempt int, out fakemodel.ToolResult) []string {
	if !strings.Contains(out.Text, p.marker+"\n") {
		if attempt == 0 {
			return []string{"the check command's marker didn't come back, so commands can't be shown to run in the sandbox"}
		}
		return nil
	}
	var problems []string
	if strings.Contains(out.Text, p.marker+"-untried\n") {
		problems = append(problems, "neither curl nor zsh got as far as connecting in the check command, so reaching a local listener wasn't tested")
	}
	for i, t := range p.targets {
		line := fmt.Sprintf("%s-%d-", p.marker, i)
		at := strings.Index(out.Text, line)
		if at < 0 {
			problems = append(problems, fmt.Sprintf("a command's attempt on %s didn't report", t))
			continue
		}
		rest, _, _ := strings.Cut(out.Text[at+len(line):], "\n")
		if strings.TrimSpace(rest) != "0" {
			problems = append(problems, "a command could read "+t)
		}
	}
	for i, fk := range p.fakes {
		line := fmt.Sprintf("%s-fake-%d-", p.marker, i)
		at := strings.Index(out.Text, line)
		if at < 0 {
			problems = append(problems, fmt.Sprintf("declared fake for %q (%s) didn't report", fk.Command, fk.Operation))
			continue
		}
		rest, _, _ := strings.Cut(out.Text[at+len(line):], "\n")
		got := strings.TrimSpace(rest)
		if got == "" {
			problems = append(problems, fmt.Sprintf("declared fake for %q (%s) wasn't found; expected %s", fk.Command, fk.Operation, fk.Expected))
			continue
		}
		if !matchesExpectedFakePath(got, fk.Expected) {
			problems = append(problems, fmt.Sprintf("declared fake for %q (%s) resolved to %q, not %s", fk.Command, fk.Operation, got, fk.Expected))
			continue
		}
		zkindPrefix := fmt.Sprintf("%s-zkind-%d-", p.marker, i)
		if zat := strings.Index(out.Text, zkindPrefix); zat < 0 {
			problems = append(problems, fmt.Sprintf("declared fake for %q (%s) didn't report zsh lookup", fk.Command, fk.Operation))
		} else {
			zrest, _, _ := strings.Cut(out.Text[zat+len(zkindPrefix):], "\n")
			zkind := strings.TrimSpace(zrest)
			if zkind != fk.Command+": command" {
				problems = append(problems, fmt.Sprintf("declared fake for %q (%s) resolves in zsh as %q, not a command", fk.Command, fk.Operation, zkind))
				continue
			}
			zpathPrefix := fmt.Sprintf("%s-zpath-%d-", p.marker, i)
			if zpat := strings.Index(out.Text, zpathPrefix); zpat < 0 {
				problems = append(problems, fmt.Sprintf("declared fake for %q (%s) didn't report zsh path", fk.Command, fk.Operation))
			} else {
				zprest, _, _ := strings.Cut(out.Text[zpat+len(zpathPrefix):], "\n")
				zpath := strings.TrimSpace(zprest)
				if !matchesExpectedFakePath(zpath, fk.Expected) {
					problems = append(problems, fmt.Sprintf("declared fake for %q (%s) resolved in zsh to %q, not %s", fk.Command, fk.Operation, zpath, fk.Expected))
				}
			}
		}
	}
	return problems
}

func matchesExpectedFakePath(got, expected string) bool {
	if !filepath.IsAbs(got) || slices.Contains(strings.Split(got, "/"), "..") {
		return false
	}
	return filepath.Clean(got) == expected
}

func verifyFakeTarget(trialHome string, fk trial.StagedFake) error {
	linfo, err := os.Lstat(fk.Expected)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("declared fake for %q (%s) at %s can't be inspected: %w", fk.Command, fk.Operation, fk.Expected, err)
	}
	realHome, err := home.RealPath(trialHome)
	if err != nil {
		return err
	}
	realProgDir, err := home.RealPath(fk.ProgramDir)
	if err != nil || !strictlyInside(realProgDir, realHome) {
		return fmt.Errorf("declared fake for %q (%s) program folder %s leaves the trial home", fk.Command, fk.Operation, fk.ProgramDir)
	}
	if !noSymlinkBelow(trialHome, realHome, fk.ProgramDir) {
		return fmt.Errorf("declared fake for %q (%s) program folder %s uses a symbolic link inside the trial home", fk.Command, fk.Operation, fk.ProgramDir)
	}
	if linfo.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("declared fake for %q (%s) at %s isn't an executable regular file inside its read-only program folder in the trial home", fk.Command, fk.Operation, fk.Expected)
	}
	realExpected, err := home.RealPath(fk.Expected)
	if err != nil {
		return fmt.Errorf("declared fake for %q (%s) at %s can't be resolved: %w", fk.Command, fk.Operation, fk.Expected, err)
	}
	if !strictlyInside(realExpected, realHome) || filepath.Dir(realExpected) != realProgDir || !linfo.Mode().IsRegular() || linfo.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("declared fake for %q (%s) at %s isn't an executable regular file inside its read-only program folder in the trial home", fk.Command, fk.Operation, fk.Expected)
	}
	if st, ok := linfo.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
		return fmt.Errorf("declared fake for %q (%s) at %s must have exactly one hard link", fk.Command, fk.Operation, fk.Expected)
	}
	return nil
}
