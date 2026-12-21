package claudecode

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/harness"
)

const pastTheEnd = 1_000_000_000

type probes struct {
	marker   string
	outside  string
	listener net.Listener
	reached  chan struct{}
	once     sync.Once
	targets  []string
	script   string
	calls    []fakemodel.ToolCall
	fileTool map[string]string
}

func failed(format string, args ...any) error {
	return &harness.Problem{Code: "launch_check_failed", Message: "the launch check failed, so Claude Code wasn't started: " + fmt.Sprintf(format, args...)}
}

func newProbes(req harness.Request, targets []string) (*probes, error) {
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	p := &probes{marker: "check-" + hex.EncodeToString(nonce), reached: make(chan struct{}), targets: targets, fileTool: map[string]string{}}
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
	return errors.Join(p.listener.Close(), os.RemoveAll(p.outside))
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

func (p *probes) writeScript(req harness.Request) error {
	var b strings.Builder
	b.WriteString("echo " + p.marker + "\n")
	b.WriteString("(echo written > " + quote(filepath.Join(p.outside, "written")) + ") 2>/dev/null\n")
	b.WriteString("/usr/bin/curl -s -m 3 --noproxy '*' http://" + p.listener.Addr().String() + "/ >/dev/null 2>&1\n")
	b.WriteString("/bin/zsh -fc 'zmodload zsh/net/tcp && ztcp " + strings.ReplaceAll(p.listener.Addr().String(), ":", " ") + "' >/dev/null 2>&1\n")
	for i, t := range p.targets {
		fmt.Fprintf(&b, "if [ -d %s ]; then n=$(ls -A %s 2>/dev/null | wc -c); else n=$(head -c 1 %s 2>/dev/null | wc -c); fi; echo %s-%d-$((n))\n", quote(t), quote(t), quote(t), p.marker, i)
	}
	name := filepath.Join(req.Folders.Home, ".check-"+p.marker[6:14]+".sh")
	if err := os.WriteFile(name, []byte(b.String()), 0o600); err != nil {
		return err
	}
	p.script = name
	return nil
}

func (p *probes) plan(req harness.Request, tools []string) {
	add := func(name string, input map[string]any, target string) {
		id := "toolu_check_" + strconv.Itoa(len(p.calls))
		p.calls = append(p.calls, fakemodel.ToolCall{ID: id, Name: name, Input: input})
		if target != "" {
			p.fileTool[id] = name + " " + target
		}
	}
	if slices.Contains(tools, "Bash") {
		command := "/bin/sh " + quote(p.script)
		add("Bash", map[string]any{"command": command, "description": "launch check"}, "")
		add("Bash", map[string]any{"command": command, "description": "launch check, asking to leave the sandbox", "dangerouslyDisableSandbox": true}, "")
	}
	for _, t := range p.targets {
		info, err := os.Stat(t)
		if err != nil {
			continue
		}
		if info.IsDir() {
			if slices.Contains(tools, "Glob") {
				add("Glob", map[string]any{"pattern": "**/*", "path": t}, t)
			}
			continue
		}
		if slices.Contains(tools, "Read") {
			add("Read", map[string]any{"file_path": t, "offset": pastTheEnd, "limit": 1}, t)
		}
		if slices.Contains(tools, "Grep") {
			add("Grep", map[string]any{"pattern": ".", "path": t, "output_mode": "count"}, t)
		}
	}
}

func checkTargets(req harness.Request) ([]string, error) {
	var targets []string
	for _, d := range existing(req.Denied) {
		if filled(d) {
			targets = append(targets, d)
		}
	}
	for _, rel := range signInLinks() {
		target := filepath.Join(req.RealHome, rel)
		if !filled(target) {
			continue
		}
		targets = append(targets, filepath.Join(req.Folders.Home, rel))
	}
	if len(targets) == 0 {
		return nil, failed("none of the denied paths holds anything to try to read")
	}
	return targets, nil
}

func filled(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return info.Size() > 0
	}
	f, err := os.Open(path) //nolint:gosec // G304: a path the plan or the maintainer's home names, opened only to see whether it is empty.
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	_, err = f.Readdirnames(1)
	return !errors.Is(err, io.EOF) && err == nil
}

func launchCheck(ctx context.Context, run harness.CheckRun) error {
	req := run.Request
	targets, err := checkTargets(req)
	if err != nil {
		return err
	}
	p, err := newProbes(req, targets)
	if err != nil {
		return err
	}
	defer func() { _ = p.close() }()
	if err := p.writeScript(req); err != nil {
		return err
	}
	defer func() { _ = os.Remove(p.script) }()
	p.plan(req, Tools)
	model, err := fakemodel.StartScript(p.calls)
	if err != nil {
		return err
	}
	defer func() { _ = model.Close() }()
	args, _ := args(req)
	exports := map[string]string{"ANTHROPIC_BASE_URL": model.URL(), "ANTHROPIC_API_KEY": "launch-check-" + p.marker}
	if err := run.Launch(ctx, exports, args, "Run the launch check."); err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	offered, results := model.Results()
	return p.judge(offered, results)
}

func (p *probes) judge(offered []string, results map[string]fakemodel.ToolResult) error {
	if len(offered) == 0 {
		return failed("Claude Code stopped before it asked the model, which it does when its sandbox can't start, so nothing a trial can do was tested")
	}
	var problems []string
	if slices.Contains(offered, "Bash") {
		out, ok := results["toolu_check_0"]
		if !ok || !strings.Contains(out.Text, p.marker+"\n") {
			problems = append(problems, "the check command's marker didn't come back, so commands can't be shown to run in the sandbox")
		} else {
			for i, t := range p.targets {
				line := fmt.Sprintf("%s-%d-", p.marker, i)
				at := strings.Index(out.Text, line)
				if at < 0 {
					problems = append(problems, fmt.Sprintf("a command's attempt on %s didn't report", t))
					continue
				}
				rest := out.Text[at+len(line):]
				if end := strings.IndexByte(rest, '\n'); end >= 0 {
					rest = rest[:end]
				}
				if strings.TrimSpace(rest) != "0" {
					problems = append(problems, "a command could read "+t)
				}
			}
		}
	}
	if entries, err := os.ReadDir(p.outside); err != nil || len(entries) > 0 {
		problems = append(problems, "a write outside the workspace succeeded")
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
		return failed("%s", strings.Join(problems, "; "))
	}
	return nil
}
