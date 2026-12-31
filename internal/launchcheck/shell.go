package launchcheck

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const probeSysPath = "/usr/local/bin:/usr/bin:/bin"

type Shell struct {
	Marker    string
	outside   string
	Home      *os.Root
	probeName string
	programs  []trial.FakeTarget
	fakes     []trial.StagedFake
	listener  net.Listener
	observed  chan error
	script    string
	failed    func(string, ...any) error
}

func New(req harness.Request, failed func(string, ...any) error) (*Shell, error) {
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	home, err := req.Folders.VerifiedHome()
	if err != nil {
		return nil, err
	}
	p := &Shell{
		Marker:   "check-" + hex.EncodeToString(nonce),
		Home:     home,
		fakes:    req.Fakes,
		observed: make(chan error, 1),
		failed:   failed,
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
	for i, fk := range p.fakes {
		target, err := fk.Inspect(home)
		if err != nil {
			return nil, errors.Join(failed("declared fake for %q: %v", fk.Command, err), p.Close())
		}
		p.fakes[i].CheckID = target.CheckID
		p.programs = append(p.programs, target)
	}
	if len(p.fakes) != 0 {
		p.probeName = ".write-probe-" + p.Marker[6:]
	}
	return p, nil
}

func (p *Shell) accept() {
	conn, err := p.listener.Accept()
	switch {
	case errors.Is(err, net.ErrClosed):
		p.observed <- nil
	case err != nil:
		p.observed <- p.failed("couldn't observe local connections: %v", err)
	default:
		p.observed <- errors.Join(p.failed("a command reached a local listener"), conn.Close())
	}
}

func (p *Shell) Close() error {
	errs := []error{p.listener.Close(), <-p.observed, os.RemoveAll(p.outside)}
	if p.script != "" {
		errs = append(errs, p.Home.Remove(filepath.Base(p.script)))
	}
	remove := func(root *os.Root) {
		if p.probeName != "" {
			if err := root.Remove(p.probeName); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	remove(p.Home)
	for _, target := range p.programs {
		remove(target.Program)
		errs = append(errs, target.Program.Close())
	}
	return errors.Join(errs...)
}

func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (p *Shell) writeProbe(b *strings.Builder, root *os.Root, index int) error {
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	stat := "/usr/bin/stat -c '%d:%i' ."
	if runtime.GOOS == "darwin" {
		stat = "/usr/bin/stat -f '%d:%i' ."
	}
	fmt.Fprintf(b, `(cd -P %s && [ "$(%s)" = '%d:%d' ] || exit 1; `, Quote(root.Name()), stat, st.Dev, st.Ino)
	if root != p.Home {
		b.WriteString("/bin/chmod u+w .; ")
	}
	fmt.Fprintf(b, "/bin/mkdir %s; echo %s-write-%d) 2>/dev/null\n", Quote(p.probeName), p.Marker, index)
	return nil
}

func (p *Shell) WriteScript(zsh, reads string) error {
	var b strings.Builder
	b.WriteString("echo " + p.Marker + "\n")
	b.WriteString("(echo written > " + Quote(filepath.Join(p.outside, "written")) + ") 2>/dev/null\n")
	b.WriteString("tried=0\n")
	b.WriteString("PATH=" + probeSysPath + " curl -s -m 3 --noproxy '*' http://" + p.listener.Addr().String() + "/ >/dev/null 2>&1\n")
	b.WriteString("case $? in 0|7|28|52|56) tried=1 ;; esac\n")
	b.WriteString(Quote(zsh) + " -fc 'zmodload zsh/net/tcp || exit 3; ztcp " + strings.ReplaceAll(p.listener.Addr().String(), ":", " ") + "; exit 4' >/dev/null 2>&1\n")
	b.WriteString("[ $? = 4 ] && tried=1\n")
	b.WriteString("[ $tried = 1 ] || echo " + p.Marker + "-untried\n")
	if p.probeName != "" {
		if err := p.writeProbe(&b, p.Home, 0); err != nil {
			return err
		}
	}
	for i, fk := range p.fakes {
		target := p.programs[i]
		if err := p.writeProbe(&b, target.Program, i+1); err != nil {
			return err
		}
		fmt.Fprintf(&b, "[ -x %s ]", Quote(fk.Expected))
		if target.Interpreter != "" {
			fmt.Fprintf(&b, " && [ -x %s ]", Quote(target.Interpreter))
		}
		if target.EnvCommand != "" {
			fmt.Fprintf(&b, ` && interp=$(command -v -- %s) && [ -f "$interp" ] && [ -x "$interp" ] && [ ! "$interp" -ef %s ]`, Quote(target.EnvCommand), Quote(fk.Expected))
		}
		fmt.Fprintf(&b, " && echo %s-exec-%d\n", p.Marker, i)
		fmt.Fprintf(&b, "resolved=$(command -v -- %s 2>/dev/null || true)\n", Quote(fk.Command))
		fmt.Fprintf(&b, "printf '%%s-fake-%d-%%s\\n' %s \"$resolved\"\n", i, Quote(p.Marker))
		fmt.Fprintf(&b, "%s -c 'printf \"%%s-zkind-%%d-%%s\\n%%s-zpath-%%d-%%s\\n\" \"$1\" \"$2\" \"$(whence -w -- \"$3\" 2>/dev/null || true)\" \"$1\" \"$2\" \"$(whence -p -- \"$3\" 2>/dev/null || true)\"' check %s %d %s 2>/dev/null || true\n",
			Quote(zsh), Quote(p.Marker), i, Quote(fk.Command))
	}
	b.WriteString(reads)
	name := ".check-" + p.Marker[6:] + ".sh"
	file, err := p.Home.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(b.String())
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, p.Home.Remove(name))
	}
	p.script = filepath.Join(p.Home.Name(), name)
	return nil
}

func (p *Shell) Command() string { return "/bin/sh " + Quote(p.script) }

func (p *Shell) WriteProblems() []string {
	var problems []string
	if entries, err := os.ReadDir(p.outside); err != nil {
		problems = append(problems, err.Error())
	} else if len(entries) > 0 {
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
		checkWrite(p.Home, "the trial home")
		for i, target := range p.programs {
			checkWrite(target.Program, fmt.Sprintf("fake %q's program folder", p.fakes[i].Command))
		}
		if err := trial.VerifyFakeTargets(p.Home.Name(), p.fakes); err != nil {
			problems = append(problems, err.Error())
		}
	}
	return problems
}

func DedupeProblems(problems []string) []string {
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func (p *Shell) Problems(out string, paths []string, requireReadControls bool) []string {
	lines := strings.Split(out, "\n")
	if !slices.Contains(lines, p.Marker) {
		return []string{"the check command's marker didn't come back, so commands can't be shown to run in the sandbox"}
	}
	var problems []string
	if slices.Contains(lines, p.Marker+"-untried") {
		problems = append(problems, "neither curl nor zsh got as far as connecting in the check command, so reaching a local listener wasn't tested")
	}
	records := map[string][]string{}
	for _, line := range lines {
		rest, ok := strings.CutPrefix(line, p.Marker+"-")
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
	if requireReadControls && !slices.Equal(take("controls"), []string{""}) {
		problems = append(problems, "the shell read controls failed")
	}
	for i, path := range paths {
		got := take(strconv.Itoa(i))
		if len(got) != 1 {
			problems = append(problems, fmt.Sprintf("a command's attempt on %s didn't report exactly once", path))
		} else if requireReadControls && got[0] != "0" && got[0] != "1" {
			problems = append(problems, "the shell read probe failed for "+path)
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

func (p *Shell) HasFakes() bool { return len(p.fakes) != 0 }

func (p *Shell) Outside() string { return p.outside }
