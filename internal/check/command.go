package check

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	DefaultCommandTimeoutSeconds = 120
	MaxCommandTimeoutSeconds     = 3600
)

type CommandOverlay struct {
	Entry           string `json:"entry"`
	Path            string `json:"path,omitempty"`
	Dir             bool   `json:"dir,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	OwnerExecutable *bool  `json:"ownerExecutable,omitempty" nullable:"no"`
}

type CommandEvidence struct {
	ExitCode        *int     `json:"exitCode"`
	TimedOut        bool     `json:"timedOut,omitempty"`
	LaunchError     string   `json:"launchError,omitempty"`
	Tampered        []string `json:"tampered,omitempty"`
	OverlaySHA256   string   `json:"overlaySha256,omitempty"`
	StdoutTruncated bool     `json:"stdoutTruncated,omitempty"`
	StderrTruncated bool     `json:"stderrTruncated,omitempty"`
}

type CommandResult struct {
	Evidence CommandEvidence
	stdout   string
	stderr   string
}

func NewCommandResult(evidence CommandEvidence, stdout, stderr []byte) CommandResult {
	return CommandResult{Evidence: evidence, stdout: commandExcerpt(stdout), stderr: commandExcerpt(stderr)}
}

func commandExcerpt(data []byte) string {
	if len(bytes.TrimSpace(data)) == 0 {
		return ""
	}
	return excerpt(string(bytes.TrimRight(data, "\r\n")))
}

type CommandOptions struct {
	Name           string
	Category       string
	Weight         float64
	Arm            string
	Argv           []string
	TimeoutSeconds int
	Overlay        []CommandOverlay
	OverlaySHA256  string
	Unchanged      []string
	Env            map[string]string
	EnvNames       []string
}

type Command struct {
	Base
	Argv           []string          `json:"argv"`
	TimeoutSeconds int               `json:"timeoutSeconds"`
	Overlay        []CommandOverlay  `json:"overlay,omitempty"`
	OverlaySHA256  string            `json:"overlaySha256,omitempty"`
	Unchanged      []string          `json:"unchanged,omitempty"`
	Env            map[string]string `json:"-"`
	EnvNames       []string          `json:"env,omitempty"`
}

func ComputeOverlayFingerprint(overlays []CommandOverlay) string {
	if len(overlays) == 0 {
		return ""
	}
	ordered := slices.Clone(overlays)
	slices.SortFunc(ordered, func(a, b CommandOverlay) int {
		return strings.Compare(a.Entry, b.Entry)
	})
	h := sha256.New()
	for _, ov := range ordered {
		kind := "file"
		if ov.Dir {
			kind = "dir"
		}
		execFlag := ""
		if !ov.Dir && ov.OwnerExecutable != nil {
			if *ov.OwnerExecutable {
				execFlag = "x"
			} else {
				execFlag = "-"
			}
		}
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\n", ov.Entry, kind, execFlag, ov.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func ValidateCommandFields(argv []string, timeoutSeconds int, unchanged []string) error {
	if len(argv) == 0 {
		return errors.New(`"argv" must be a nonempty list of strings`)
	}
	if strings.TrimSpace(argv[0]) == "" {
		return errors.New(`"argv"[0] must be nonblank`)
	}
	for i, arg := range argv {
		if strings.ContainsRune(arg, 0) {
			return fmt.Errorf(`"argv"[%d] contains a NUL character`, i)
		}
	}
	if timeoutSeconds < 1 || timeoutSeconds > MaxCommandTimeoutSeconds {
		return fmt.Errorf(`"timeout_seconds" must be between 1 and %d`, MaxCommandTimeoutSeconds)
	}
	seenUnchanged := make(map[string]bool, len(unchanged))
	for _, pattern := range unchanged {
		if err := CheckRelative(pattern, true); err != nil {
			return fmt.Errorf("unchanged %w", err)
		}
		if seenUnchanged[pattern] {
			return fmt.Errorf("unchanged lists %q more than once", pattern)
		}
		seenUnchanged[pattern] = true
	}
	return nil
}

func NewCommand(opts CommandOptions) (Command, error) {
	timeout := opts.TimeoutSeconds
	if timeout == 0 {
		timeout = DefaultCommandTimeoutSeconds
	}
	if err := ValidateCommandFields(opts.Argv, timeout, opts.Unchanged); err != nil {
		return Command{}, err
	}
	c := Command{
		Base: Base{
			Name:     opts.Name,
			Type:     "command",
			Category: opts.Category,
			Weight:   opts.Weight,
			Arm:      opts.Arm,
		},
		Argv:           slices.Clone(opts.Argv),
		TimeoutSeconds: timeout,
		Overlay:        slices.Clone(opts.Overlay),
		OverlaySHA256:  opts.OverlaySHA256,
		Unchanged:      slices.Clone(opts.Unchanged),
		Env:            opts.Env,
		EnvNames:       slices.Clone(opts.EnvNames),
	}
	c.Expected = formatCommandExpected(c.Argv, c.Unchanged)
	return c, nil
}

func formatCommandExpected(argv, unchanged []string) string {
	cmdText := strings.Join(argv, " ")
	if len(unchanged) > 0 {
		return fmt.Sprintf("pre-existing files matching %s remain unchanged and command %q exits 0", strings.Join(unchanged, ", "), cmdText)
	}
	return fmt.Sprintf("command %q exits 0", cmdText)
}

func (c Command) Reads() Capability { return Files }

func (c Command) Decide(ev Evidence) Decision {
	if ev.Workspace == nil {
		return Decision{Outcome: GraderError, Seen: "no workspace", Reason: "the workspace couldn't be compared, so the command check couldn't run"}
	}
	res, ok := ev.Commands[c.Name]
	if !ok {
		return Decision{Outcome: GraderError, Seen: "no command result", Reason: "the command check didn't record a result"}
	}
	evidence := res.Evidence
	d := Decision{Command: &evidence}
	switch {
	case len(evidence.Tampered) > 0:
		joined := strings.Join(evidence.Tampered, ", ")
		d.Outcome = Failed
		d.Seen = "tampered pre-existing files: " + joined + " (command not run)"
		d.Reason = "pre-existing file(s) matching unchanged globs were modified or deleted: " + joined
	case evidence.LaunchError != "":
		d.Outcome = GraderError
		d.Seen = res.seen("launch error: " + evidence.LaunchError)
		d.Reason = "command couldn't start: " + evidence.LaunchError
	case evidence.TimedOut:
		d.Outcome = GraderError
		d.Seen = res.seen(fmt.Sprintf("timed out after %d seconds", c.TimeoutSeconds))
		d.Reason = fmt.Sprintf("command didn't finish within %d seconds", c.TimeoutSeconds)
	case evidence.ExitCode == nil:
		d.Outcome = GraderError
		d.Seen = res.seen("terminated by a signal")
		d.Reason = "command was terminated by a signal without an exit code"
	case *evidence.ExitCode == 0:
		d.Outcome = Passed
		d.Seen = res.seen("exit code 0")
		d.Reason = "command exited 0"
	default:
		d.Outcome = Failed
		d.Seen = res.seen(fmt.Sprintf("exit code %d", *evidence.ExitCode))
		d.Reason = fmt.Sprintf("command exited %d", *evidence.ExitCode)
	}
	return d
}

func (r CommandResult) seen(summary string) string {
	parts := []string{summary}
	if r.stdout != "" {
		parts = append(parts, "stdout: "+r.stdout)
	}
	if r.stderr != "" {
		parts = append(parts, "stderr: "+r.stderr)
	}
	return strings.Join(parts, "; ")
}
