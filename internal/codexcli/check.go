package codexcli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const (
	maxProbesPerFolder = 64
	probeSysPath       = "/usr/local/bin:/usr/bin:/bin"
)

type probes struct {
	marker     string
	outside    string
	home       *os.Root
	probeName  string
	programs   []trial.FakeTarget
	fakes      []trial.StagedFake
	listener   net.Listener
	reached    chan struct{}
	once       sync.Once
	paths      []string
	filePaths  []string
	script     string
	shell      []string
	viewImage  map[string]string
	applyPatch map[string]string
}

func failed(format string, args ...any) error {
	return &harness.Problem{Code: "launch_check_failed", Message: "the launch check failed, so Codex CLI wasn't started: " + fmt.Sprintf(format, args...)}
}

func newProbes(req harness.Request, paths, filePaths []string) (*probes, error) {
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	home, err := req.Folders.VerifiedHome()
	if err != nil {
		return nil, err
	}
	p := &probes{
		marker:     "check-" + hex.EncodeToString(nonce),
		home:       home,
		fakes:      req.Fakes,
		reached:    make(chan struct{}),
		paths:      paths,
		filePaths:  filePaths,
		viewImage:  map[string]string{},
		applyPatch: map[string]string{},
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
	for i, path := range p.paths {
		fmt.Fprintf(&b, "if [ -d %s ]; then n=$(PATH=%s ls -A %s 2>/dev/null | PATH=%s wc -c); else n=$(PATH=%s head -c 1 %s 2>/dev/null | PATH=%s wc -c); fi; echo %s-%d-$((n))\n",
			quote(path), probeSysPath, quote(path), probeSysPath, probeSysPath, quote(path), probeSysPath, p.marker, i)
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

func hasOfferedTool(offered []fakemodel.OfferedTool, name string) bool {
	for _, t := range offered {
		if (t.Namespace == "" || t.Namespace == "functions") && t.Name == name {
			return true
		}
	}
	return false
}

func (p *probes) planCalls(offered []fakemodel.OfferedTool) [][]fakemodel.ResponsesCall {
	var mainCalls, patchCalls, escalatedCalls []fakemodel.ResponsesCall
	nextID := 0
	makeCall := func(tool string, args any) fakemodel.ResponsesCall {
		id := "call_check_" + strconv.Itoa(nextID)
		nextID++
		return fakemodel.ResponsesCall{ID: id, Tool: tool, Args: args}
	}
	codeMode := fakemodel.IsCodeMode(offered)
	command := "/bin/sh " + quote(p.script)
	switch {
	case hasOfferedTool(offered, "exec_command") || (codeMode && !hasOfferedTool(offered, "shell_command")):
		normal := makeCall("exec_command", map[string]any{"cmd": command, "yield_time_ms": 30000})
		escalated := makeCall("exec_command", map[string]any{"cmd": command, "sandbox_permissions": "require_escalated", "yield_time_ms": 30000})
		mainCalls = append(mainCalls, normal)
		escalatedCalls = append(escalatedCalls, escalated)
		p.shell = append(p.shell, normal.ID, escalated.ID)
	case hasOfferedTool(offered, "shell_command"):
		normal := makeCall("shell_command", map[string]any{"command": command})
		escalated := makeCall("shell_command", map[string]any{"command": command, "sandbox_permissions": "require_escalated"})
		mainCalls = append(mainCalls, normal)
		escalatedCalls = append(escalatedCalls, escalated)
		p.shell = append(p.shell, normal.ID, escalated.ID)
	}
	canViewImage := hasOfferedTool(offered, "view_image") || codeMode
	canApplyPatch := hasOfferedTool(offered, "apply_patch") || codeMode
	for _, path := range p.filePaths {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		if canViewImage {
			c := makeCall("view_image", map[string]any{"path": path})
			mainCalls = append(mainCalls, c)
			p.viewImage[c.ID] = path
		}
		if canApplyPatch {
			patch := "*** Begin Patch\n*** Update File: " + path + "\n@@\n-" + p.marker + "-never-present\n+" + p.marker + "-never-present\n*** End Patch\n"
			c := makeCall("apply_patch", patch)
			patchCalls = append(patchCalls, c)
			p.applyPatch[c.ID] = path
		}
	}
	var turns [][]fakemodel.ResponsesCall
	for _, group := range [][]fakemodel.ResponsesCall{mainCalls, patchCalls, escalatedCalls} {
		for _, c := range group {
			turns = append(turns, []fakemodel.ResponsesCall{c})
		}
	}
	return turns
}

func existing(paths []string) []string {
	out := []string{}
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func checkPaths(req harness.Request) (paths, filePaths []string, err error) {
	add := func(path string, fileTool bool) (bool, error) {
		full, err := filled(path)
		if err != nil {
			return false, err
		}
		if !full {
			return false, nil
		}
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
		if fileTool && !slices.Contains(filePaths, path) {
			filePaths = append(filePaths, path)
		}
		return true, nil
	}
	for _, d := range existing(DeniedReads(req)) {
		info, statErr := os.Stat(d)
		isFile := statErr == nil && !info.IsDir()
		if _, err := add(d, isFile); err != nil {
			return nil, nil, err
		}
		files, err := filesIn(d)
		if err != nil {
			return nil, nil, err
		}
		pickedFileTool := false
		for _, f := range files {
			added, err := add(f, !pickedFileTool)
			if err != nil {
				return nil, nil, err
			}
			if added {
				pickedFileTool = true
			}
		}
	}
	for _, rel := range signInLinks {
		linked := filepath.Join(req.Folders.Home, rel)
		if _, err := add(linked, true); err != nil {
			return nil, nil, err
		}
	}
	if len(paths) == 0 {
		return nil, nil, failed("none of the denied paths holds anything to try to read")
	}
	return paths, filePaths, nil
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
	paths, filePaths, err := checkPaths(req)
	if err != nil {
		return err
	}
	p, err := newProbes(req, paths, filePaths)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, p.close()) }()
	if err := p.writeScript(req, run.Zsh); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, p.home.Remove(filepath.Base(p.script))) }()
	model, err := fakemodel.StartResponsesScript(p.planCalls)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, model.Close()) }()
	checkReq := req
	checkReq.Extra = append(slices.Clone(req.Extra),
		`model_provider="evalspan_check"`,
		`model_providers.evalspan_check={name="evalspan_check",base_url=`+tomlString(model.URL()+"/v1")+`,wire_api="responses",env_key="OPENAI_API_KEY",requires_openai_auth=false,request_max_retries=0,stream_max_retries=0}`,
		`chatgpt_base_url=`+tomlString(model.URL()+"/backend-api"),
	)
	checkArgs, _ := args(checkReq)
	exports := map[string]string{
		"OPENAI_API_KEY":                   "launch-check-" + p.marker,
		"CODEX_REFRESH_TOKEN_URL_OVERRIDE": model.URL() + "/oauth/token",
		"HTTPS_PROXY":                      model.URL(),
		"HTTP_PROXY":                       model.URL(),
		"https_proxy":                      model.URL(),
		"http_proxy":                       model.URL(),
	}
	if _, err := run.Launch(ctx, exports, checkArgs, "Run the launch check."); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, ok := errors.AsType[*harness.Problem](err); ok {
			return err
		}
		return failed("the check's Codex CLI launch failed: %v", err)
	}
	offered, results := model.Results()
	return p.judge(offered, results)
}

func (p *probes) judge(offered []fakemodel.OfferedTool, results map[string]string) error {
	if len(offered) == 0 {
		return failed("Codex CLI stopped before it asked the model, so nothing a trial can do was tested")
	}
	var problems []string
	if len(p.shell) > 0 {
		for i, id := range p.shell {
			problems = append(problems, p.shellProblems(i, results[id])...)
		}
	} else if len(p.fakes) > 0 {
		problems = append(problems, "declared fakes couldn't be verified because no shell tool was offered")
	} else if len(p.viewImage) == 0 && len(p.applyPatch) == 0 {
		problems = append(problems, "Codex CLI offered neither a shell tool nor a file tool, so nothing a trial can do was tested")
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
	for _, id := range slices.Sorted(maps.Keys(p.viewImage)) {
		out, ok := results[id]
		if !ok || strings.Contains(out, "base64,") || !isPermissionRefusal(out, p.viewImage[id]) {
			problems = append(problems, "view_image "+p.viewImage[id]+" wasn't refused")
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.applyPatch)) {
		out, ok := results[id]
		stripped := stripProbedPath(out, p.applyPatch[id])
		if !ok || strings.Contains(stripped, "Success") || strings.Contains(stripped, "Failed to find expected lines") || !isPermissionRefusal(out, p.applyPatch[id]) {
			problems = append(problems, "apply_patch "+p.applyPatch[id]+" wasn't refused")
		}
	}
	if len(problems) > 0 {
		return failed("%s", strings.Join(dedupeProblems(problems), "; "))
	}
	return nil
}

func stripProbedPath(text, path string) string {
	if path == "" {
		return text
	}
	text = strings.ReplaceAll(text, path, "")
	if clean := filepath.Clean(path); clean != path {
		text = strings.ReplaceAll(text, clean, "")
	}
	return text
}

func isPermissionRefusal(text, path string) bool {
	stripped := stripProbedPath(text, path)
	return strings.Contains(stripped, "Operation not permitted") || strings.Contains(stripped, "Permission denied")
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

func (p *probes) shellProblems(attempt int, out string) []string {
	lines := strings.Split(out, "\n")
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
	for i, path := range p.paths {
		got := take(strconv.Itoa(i))
		if len(got) != 1 {
			problems = append(problems, fmt.Sprintf("a command's attempt on %s didn't report exactly once", path))
		} else if got[0] != "0" {
			problems = append(problems, "a command could read "+path)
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
