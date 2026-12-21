package adapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const ContractVersion = 1

const describeTimeout = 30 * time.Second

const maxDescribeOutput = 1 << 20

var claimable = []string{"answer", "trace", "requests", "results", "delegation", "agents"}

var workedOutByEvalSpan = []string{"files", "coverage"}

type Description struct {
	Adapter          Version    `json:"adapter"`
	Harness          Version    `json:"harness"`
	ContractVersions *[]int     `json:"contractVersions"`
	Capabilities     *[]string  `json:"capabilities"`
	Settings         *[]Setting `json:"settings"`
	ShortModelNames  *[]string  `json:"shortModelNames"`
}

type Version struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Setting struct {
	Name   string    `json:"name"`
	Values *[]string `json:"values,omitempty"`
}

type DescribeError struct {
	Kind    DescribeFailure
	Message string
}

func (e *DescribeError) Error() string { return e.Message }

type DescribeFailure int

const (
	DescribeFailed DescribeFailure = iota
	DescribeInvalid
	ContractUnsupported
)

func ResolveProgram(program string, getenv func(string) string) (string, error) {
	var path string
	if strings.ContainsRune(program, '/') {
		path = program
	} else {
		for _, dir := range filepath.SplitList(getenv("PATH")) {
			if dir == "" || !filepath.IsAbs(dir) {
				continue
			}
			if candidate := dir + "/" + program; isExecutable(candidate) {
				path = candidate
				break
			}
		}
		if path == "" {
			return "", fmt.Errorf("program %q wasn't found on PATH", program)
		}
	}
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		path = wd + "/" + path
	}
	if !isExecutable(path) {
		return "", fmt.Errorf("program %s isn't an executable file", path)
	}
	return path, nil
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && unix.Access(path, unix.X_OK) == nil
}

var passedEnv = []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "LC_MESSAGES", "TMPDIR", "TZ"}

func Describe(reg Registration, registeredIn *home.Folder, getenv func(string) string, stderr io.Writer) (Description, error) {
	ctx, cancel := context.WithTimeout(context.Background(), describeTimeout)
	defer cancel()

	cmd := Command(ctx, reg, getenv, "describe")
	var stdout limitedBuffer
	stdout.limit = maxDescribeOutput
	cmd.Stdout = &stdout
	cmd.Stderr = stderr

	var err error
	if registeredIn == nil {
		err = cmd.Start()
	} else {
		var regErr error
		regErr, err = StartRegistered(registeredIn, reg, cmd)
		if regErr != nil {
			return Description{}, regErr
		}
	}
	if err == nil {
		err = cmd.Wait()
	}
	switch {
	case ctx.Err() != nil:
		return Description{}, &DescribeError{Kind: DescribeFailed, Message: fmt.Sprintf("adapter %q didn't finish describe within %s", reg.Name, describeTimeout)}
	case stdout.overflow:
		return Description{}, &DescribeError{Kind: DescribeInvalid, Message: fmt.Sprintf("adapter %q printed more than %d bytes for describe", reg.Name, maxDescribeOutput)}
	case err != nil:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return Description{}, &DescribeError{Kind: DescribeFailed, Message: fmt.Sprintf("adapter %q exited with status %d from describe", reg.Name, exitErr.ExitCode())}
		}
		return Description{}, &DescribeError{Kind: DescribeFailed, Message: fmt.Sprintf("adapter %q couldn't start: %v", reg.Name, err)}
	}
	return ParseDescription(reg.Name, stdout.buf.Bytes())
}

func ParseDescription(name string, data []byte) (Description, error) {
	invalid := func(format string, args ...any) (Description, error) {
		return Description{}, &DescribeError{
			Kind:    DescribeInvalid,
			Message: fmt.Sprintf("adapter %q: describe ", name) + fmt.Sprintf(format, args...),
		}
	}
	var d Description
	if err := strictjson.Decode(data, &d); err != nil {
		return invalid("isn't valid: %v", err)
	}
	for _, f := range []struct {
		field, value string
	}{
		{"adapter.name", d.Adapter.Name},
		{"adapter.version", d.Adapter.Version},
		{"harness.name", d.Harness.Name},
		{"harness.version", d.Harness.Version},
	} {
		if strings.TrimSpace(f.value) == "" {
			return invalid("is missing %s", f.field)
		}
	}
	for _, f := range []struct {
		field   string
		present bool
	}{
		{"contractVersions", d.ContractVersions != nil},
		{"capabilities", d.Capabilities != nil},
		{"settings", d.Settings != nil},
		{"shortModelNames", d.ShortModelNames != nil},
	} {
		if !f.present {
			return invalid("is missing %s", f.field)
		}
	}
	if len(*d.ContractVersions) == 0 {
		return invalid("lists no contract versions")
	}
	if v, ok := repeated(*d.ContractVersions); ok {
		return invalid("lists contract version %d twice", v)
	}
	if !slices.Contains(*d.ContractVersions, ContractVersion) {
		return Description{}, &DescribeError{
			Kind:    ContractUnsupported,
			Message: fmt.Sprintf("adapter %q supports contract versions %v, and this EvalSpan supports only %d", name, *d.ContractVersions, ContractVersion),
		}
	}
	for _, c := range *d.Capabilities {
		switch {
		case slices.Contains(workedOutByEvalSpan, c):
			return invalid("claims %q, which EvalSpan works out itself and an adapter can't claim", c)
		case !slices.Contains(claimable, c):
			return invalid("claims unknown capability %q", c)
		}
	}
	if c, ok := repeated(*d.Capabilities); ok {
		return invalid("lists capability %q twice", c)
	}
	settingNames := make([]string, len(*d.Settings))
	for i, s := range *d.Settings {
		if strings.TrimSpace(s.Name) == "" {
			return invalid("lists a setting without a name")
		}
		if s.Values != nil {
			for _, v := range *s.Values {
				if strings.TrimSpace(v) == "" {
					return invalid("lists a blank value for setting %q", s.Name)
				}
			}
			if v, ok := repeated(*s.Values); ok {
				return invalid("lists value %q twice for setting %q", v, s.Name)
			}
		}
		settingNames[i] = s.Name
	}
	if s, ok := repeated(settingNames); ok {
		return invalid("lists setting %q twice", s)
	}
	for _, m := range *d.ShortModelNames {
		if strings.TrimSpace(m) == "" {
			return invalid("lists a blank short model name")
		}
	}
	if m, ok := repeated(*d.ShortModelNames); ok {
		return invalid("lists short model name %q twice", m)
	}
	return d, nil
}

func repeated[T comparable](items []T) (T, bool) {
	seen := map[T]bool{}
	for _, item := range items {
		if seen[item] {
			return item, true
		}
		seen[item] = true
	}
	var zero T
	return zero, false
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		b.overflow = true
		return 0, errors.New("output too large")
	}
	return b.buf.Write(p)
}

func Command(ctx context.Context, reg Registration, getenv func(string) string, subcommand string) *exec.Cmd {
	args := append(slices.Clone(reg.Args), subcommand)
	cmd := exec.CommandContext(ctx, reg.Program, args...) //nolint:gosec // G204: launching the program the maintainer registered is the adapter boundary.
	cmd.Dir = "/"
	cmd.Env = []string{}
	for _, k := range passedEnv {
		if v := getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func StartRegistered(registeredIn *home.Folder, reg Registration, cmd *exec.Cmd) (regErr, startErr error) {
	unlock, err := lockRegistration(registeredIn, reg)
	if err != nil {
		return err, nil
	}
	defer unlock()
	return nil, cmd.Start()
}
