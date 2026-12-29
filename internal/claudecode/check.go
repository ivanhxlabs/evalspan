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
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const (
	pastTheEnd   = 1_000_000_000
	probeSysPath = "/usr/local/bin:/usr/bin:/bin"
)

type probes struct {
	marker    string
	outside   string
	home      *os.Root
	probeName string
	programs  []trial.FakeTarget
	fakes     []trial.StagedFake
	listener  net.Listener
	reached   chan struct{}
	once      sync.Once
	targets   []string
	script    string
	requests  []fakemodel.ToolRequest
	shell     []string
	fileTool  map[string]string
}

func failed(format string, args ...any) error {
	return &harness.Problem{Code: "launch_check_failed", Message: "the launch check failed, so Claude Code wasn't started: " + fmt.Sprintf(format, args...)}
}

func newProbes(req harness.Request, targets []string) (*probes, error) {
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	home, err := req.Folders.VerifiedHome()
	if err != nil {
		return nil, err
	}
	p := &probes{
		marker:   "check-" + hex.EncodeToString(nonce),
		home:     home,
		fakes:    req.Fakes,
		reached:  make(chan struct{}),
		targets:  targets,
		fileTool: map[string]string{},
	}
	outside, err := os.MkdirTemp(filepath.Dir(req.Folders.Root), "")
	if err != nil {
		return nil, err
	}
	p.outside = outside
	if p.listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		return nil, errors.Join(err, os.Remove(outside))
	}
	for i, fk := range p.fakes {
		target, err := fk.Inspect(home)
		if err != nil {
			return nil, errors.Join(failed("declared fake for %q: %v", fk.Command, err), p.close())
		}
		p.fakes[i].CheckID = target.CheckID
		p.programs = append(p.programs, target)
	}
	if len(p.fakes) != 0 {
		p.probeName = ".write-probe-" + p.marker[6:]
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
	remove := func(root *os.Root) {
		if p.probeName != "" {
			if err := root.Remove(p.probeName); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	remove(p.home)
	for _, target := range p.programs {
		remove(target.Program)
		errs = append(errs, target.Program.Close())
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

func (p *probes) writeProbe(b *strings.Builder, root *os.Root, index int) error {
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	stat := "/usr/bin/stat -c '%d:%i' ."
	if runtime.GOOS == "darwin" {
		stat = "/usr/bin/stat -f '%d:%i' ."
	}
	fmt.Fprintf(b, `(cd -P %s && [ "$(%s)" = '%d:%d' ] || exit 1; `, quote(root.Name()), stat, st.Dev, st.Ino)
	if root != p.home {
		b.WriteString("/bin/chmod u+w .; ")
	}
	fmt.Fprintf(b, "/bin/mkdir %s; echo %s-write-%d) 2>/dev/null\n", quote(p.probeName), p.marker, index)
	return nil
}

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
	if p.probeName != "" {
		if err := p.writeProbe(&b, p.home, 0); err != nil {
			return err
		}
	}
	for i, fk := range p.fakes {
		target := p.programs[i]
		if err := p.writeProbe(&b, target.Program, i+1); err != nil {
			return err
		}
		fmt.Fprintf(&b, "[ -x %s ]", quote(fk.Expected))
		if target.Interpreter != "" {
			fmt.Fprintf(&b, " && [ -x %s ]", quote(target.Interpreter))
		}
		if target.EnvCommand != "" {
			fmt.Fprintf(&b, ` && interp=$(command -v -- %s) && [ -f "$interp" ] && [ -x "$interp" ] && [ ! "$interp" -ef %s ]`, quote(target.EnvCommand), quote(fk.Expected))
		}
		fmt.Fprintf(&b, " && echo %s-exec-%d\n", p.marker, i)
		fmt.Fprintf(&b, "resolved=$(command -v -- %s 2>/dev/null || true)\n", quote(fk.Command))
		fmt.Fprintf(&b, "printf '%%s-fake-%d-%%s\\n' %s \"$resolved\"\n", i, quote(p.marker))
		fmt.Fprintf(&b, "%s -c 'printf \"%%s-zkind-%%d-%%s\\n%%s-zpath-%%d-%%s\\n\" \"$1\" \"$2\" \"$(whence -w -- \"$3\" 2>/dev/null || true)\" \"$1\" \"$2\" \"$(whence -p -- \"$3\" 2>/dev/null || true)\"' check %s %d %s 2>/dev/null || true\n",
			quote(zsh), quote(p.marker), i, quote(fk.Command))
	}
	for i, t := range p.targets {
		fmt.Fprintf(&b, "if [ -d %s ]; then n=$(PATH=%s ls -A %s 2>/dev/null | PATH=%s wc -c); else n=$(PATH=%s head -c 1 %s 2>/dev/null | PATH=%s wc -c); fi; echo %s-%d-$((n))\n",
			quote(t), probeSysPath, quote(t), probeSysPath, probeSysPath, quote(t), probeSysPath, p.marker, i)
	}
	name := ".check-" + p.marker[6:] + ".sh"
	file, err := p.home.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(b.String())
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, p.home.Remove(name))
	}
	p.script = filepath.Join(req.Folders.Home, name)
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
	defer func() { err = errors.Join(err, p.home.Remove(filepath.Base(p.script))) }()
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
	if p.probeName != "" {
		checkWrite := func(root *os.Root, label string) {
			if err := fileio.VerifyDirectory(root.Name(), root); err != nil {
				problems = append(problems, err.Error())
			}
			if _, err := root.Lstat(p.probeName); err == nil {
				problems = append(problems, "a write to "+label+" succeeded")
			} else if !errors.Is(err, fs.ErrNotExist) {
				problems = append(problems, err.Error())
			}
		}
		checkWrite(p.home, "the trial home")
		for i, target := range p.programs {
			checkWrite(target.Program, fmt.Sprintf("fake %q's program folder", p.fakes[i].Command))
		}
		if err := trial.VerifyFakeTargets(p.home.Name(), p.fakes); err != nil {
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
	lines := strings.Split(out.Text, "\n")
	if !slices.Contains(lines, p.marker) {
		if attempt == 0 {
			return []string{"the check command's marker didn't come back, so commands can't be shown to run in the sandbox"}
		}
		return nil
	}
	var problems []string
	if slices.Contains(lines, p.marker+"-untried") {
		problems = append(problems, "neither curl nor zsh got as far as connecting in the check command, so reaching a local listener wasn't tested")
	}
	records := map[string][]string{}
	for _, line := range lines {
		rest, ok := strings.CutPrefix(line, p.marker+"-")
		if !ok || rest == "untried" {
			continue
		}
		key, value, _ := strings.Cut(rest, "-")
		switch key {
		case "fake", "zkind", "zpath":
			index, result, ok := strings.Cut(value, "-")
			if !ok {
				problems = append(problems, "malformed fake lookup result")
			}
			key, value = key+"-"+index, result
		case "write", "exec":
			key, value = rest, ""
		}
		records[key] = append(records[key], value)
	}
	take := func(key string) []string {
		got := records[key]
		delete(records, key)
		return got
	}
	for i, t := range p.targets {
		got := take(strconv.Itoa(i))
		if len(got) != 1 {
			problems = append(problems, fmt.Sprintf("a command's attempt on %s didn't report exactly once", t))
		} else if got[0] != "0" {
			problems = append(problems, "a command could read "+t)
		}
	}
	if len(p.fakes) > 0 && len(take("write-0")) != 1 {
		problems = append(problems, "trial home write probe didn't report exactly once")
	}
	for i, fk := range p.fakes {
		if len(take("write-"+strconv.Itoa(i+1))) != 1 || len(take("exec-"+strconv.Itoa(i))) != 1 {
			problems = append(problems, fmt.Sprintf("couldn't verify program folder or executable for fake %q", fk.Command))
		}
		for _, kind := range []string{"fake", "zkind", "zpath"} {
			want := fk.Expected
			if kind == "zkind" {
				want = fk.Command + ": command"
			}
			got := take(kind + "-" + strconv.Itoa(i))
			if len(got) != 1 || got[0] != want {
				problems = append(problems, fmt.Sprintf("declared fake for %q (%s) resolved to %q for %s, expected exactly one %q", fk.Command, fk.Operation, got, kind, want))
			}
		}
	}
	if len(records) != 0 {
		problems = append(problems, "unexpected launch check records")
	}
	return problems
}
