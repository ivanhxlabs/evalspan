package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const (
	StorageErrorCode   = "evidence_unwritable"
	LiveGroupErrorCode = "process_group_live"
	maxDescribeBytes   = 1 << 20
	maxSubprocessErr   = 64 << 10
	maxTranslateOutput = 64 << 20
	translateTimeout   = 30 * time.Second
)

var evalEnvName = regexp.MustCompile(`^EVAL_[A-Z0-9_]*$`)

var knownDescribeProblemCodes = []string{
	"harness_not_found",
	"zsh_not_found",
	"harness_unusable",
}

type RunWireRequest struct {
	Contract           *int                 `json:"contract"`
	Batch              *string              `json:"batch"`
	Case               *string              `json:"case"`
	Trial              *int                 `json:"trial"`
	Attempt            *int                 `json:"attempt"`
	Prompt             *string              `json:"prompt"`
	AppendSystemPrompt *string              `json:"appendSystemPrompt,omitempty"`
	Model              *string              `json:"model"`
	Effort             *string              `json:"effort,omitempty"`
	Tools              *[]string            `json:"tools"`
	DisallowedTools    *[]string            `json:"disallowedTools,omitempty"`
	Workspace          *string              `json:"workspace"`
	Home               *string              `json:"home"`
	HarnessOutput      *string              `json:"harnessOutput"`
	Env                map[string]string    `json:"env,omitempty"`
	Denied             *[]string            `json:"denied,omitempty"`
	Skills             *[]trial.StagedSkill `json:"skills,omitempty"`
	AddDirs            *[]trial.StagedDir   `json:"addDirs,omitempty"`
	BuiltIn            *BuiltInPlumbing     `json:"builtIn,omitempty"`
}

type BuiltInPlumbing struct {
	RealHome        string             `json:"realHome,omitempty"`
	PrivateTemp     string             `json:"privateTemp,omitempty"`
	TrialRoot       string             `json:"trialRoot,omitempty"`
	ExtrasDir       string             `json:"extrasDir,omitempty"`
	ExtraTools      []string           `json:"extraTools,omitempty"`
	RefuseTools     []string           `json:"refuseTools,omitempty"`
	AgentsFile      string             `json:"agentsFile,omitempty"`
	ToolsRestricted bool               `json:"toolsRestricted,omitempty"`
	MaxTurns        *int               `json:"maxTurns,omitempty"`
	TimeoutSeconds  *int               `json:"timeoutSeconds,omitempty"`
	Fakes           []trial.StagedFake `json:"fakes,omitempty"`
	InheritOutput   bool               `json:"inheritOutput,omitempty"`
	ObserveLaunch   bool               `json:"observeLaunch,omitempty"`
}

type TranslateWireRequest struct {
	Contract       *int                 `json:"contract"`
	HarnessVersion *string              `json:"harnessVersion"`
	HarnessOutput  *string              `json:"harnessOutput"`
	Prompt         *string              `json:"prompt,omitempty"`
	Effort         *string              `json:"effort,omitempty"`
	DeniedReads    *[]string            `json:"deniedReads,omitempty"`
	Skills         *[]trial.StagedSkill `json:"skills,omitempty"`
	Extras         *[]string            `json:"extras,omitempty"`
}

func BuiltInCapabilities() []string {
	return []string{"answer", "trace"}
}

func EffectiveCapabilities(spec Spec) []string {
	if len(spec.Capabilities) > 0 {
		return slices.Clone(spec.Capabilities)
	}
	return BuiltInCapabilities()
}

func BuildDescription(spec Spec, version string) adapter.Description {
	versions := []int{adapter.ContractVersion}
	capabilities := EffectiveCapabilities(spec)
	efforts := slices.Clone(spec.Efforts)
	settings := []adapter.Setting{{Name: "effort", Values: &efforts}}
	shortNames := slices.Clone(spec.ShortModelNames)
	return adapter.Description{
		Adapter:          adapter.Version{Name: spec.Name, Version: spec.AdapterVersion},
		Harness:          adapter.Version{Name: spec.Label, Version: version},
		ContractVersions: &versions,
		Capabilities:     &capabilities,
		Settings:         &settings,
		ShortModelNames:  &shortNames,
	}
}

func SelfExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate evalspan executable: %w", err)
	}
	return exe, nil
}

func BuiltInEnv(spec Spec, getenv func(string) string, home, tmpdir string) []string {
	env := []string{}
	seen := map[string]bool{}
	for _, kv := range [][2]string{{"HOME", home}, {"TMPDIR", tmpdir}} {
		if kv[1] != "" && !seen[kv[0]] {
			seen[kv[0]] = true
			env = append(env, kv[0]+"="+kv[1])
		}
	}
	return appendAllowedEnv(env, spec, getenv, seen)
}

func ParseProblem(stderr []byte) (*Problem, bool) {
	var problem Problem
	if err := strictjson.Decode(stderr, &problem); err != nil || problem.Code == "" || problem.Message == "" {
		return nil, false
	}
	return &problem, true
}

func ParseDiagnostic(stderr []byte) (string, bool) {
	if p, ok := ParseProblem(stderr); ok {
		return p.Message, true
	}
	line := strings.TrimSpace(string(stderr))
	rest, ok := strings.CutPrefix(line, "evalspan: ")
	if !ok || rest == "" || strings.ContainsAny(rest, "\r\n") {
		return "", false
	}
	return rest, true
}

func DescribeSubprocess(parent context.Context, spec Spec, getenv func(string) string) (adapter.Description, error) {
	exe, err := SelfExecutable()
	if err != nil {
		return adapter.Description{}, err
	}
	ctx, cancel := context.WithTimeout(parent, statusTimeout+5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "adapter-exec", spec.Name, "describe") //nolint:gosec // G204: invokes this evalspan executable for a built-in adapter.
	cmd.Dir = "/"
	cmd.Env = BuiltInEnv(spec, getenv, getenv("HOME"), getenv("TMPDIR"))
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	stdout := &capture.Buffer{Limit: maxDescribeBytes, OnTruncate: cancel}
	stderr := &capture.Buffer{Limit: maxSubprocessErr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err = cmd.Run()
	if parent.Err() != nil {
		return adapter.Description{}, parent.Err()
	}
	switch {
	case stdout.Truncated:
		return adapter.Description{}, &adapter.DescribeError{Kind: adapter.DescribeInvalid, Message: fmt.Sprintf("adapter %q printed more than %d bytes for describe", spec.Name, maxDescribeBytes)}
	case ctx.Err() != nil:
		return adapter.Description{}, &adapter.DescribeError{Kind: adapter.DescribeFailed, Message: fmt.Sprintf("adapter %q didn't finish describe within %s", spec.Name, statusTimeout)}
	case err != nil:
		if p, ok := ParseProblem(stderr.Bytes()); ok && slices.Contains(knownDescribeProblemCodes, p.Code) {
			return adapter.Description{}, p
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return adapter.Description{}, &adapter.DescribeError{Kind: adapter.DescribeFailed, Message: fmt.Sprintf("adapter %q exited with status %d from describe", spec.Name, exitErr.ExitCode())}
		}
		return adapter.Description{}, &adapter.DescribeError{Kind: adapter.DescribeFailed, Message: fmt.Sprintf("adapter %q couldn't start: %v", spec.Name, err)}
	}
	return adapter.ParseDescription(spec.Name, stdout.Bytes())
}

func RunCommand(ctx context.Context, spec Spec, getenv func(string) string, home, tmpdir string, stdin []byte) (*exec.Cmd, error) {
	exe, err := SelfExecutable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "adapter-exec", spec.Name, "run") //nolint:gosec // G204: invokes this evalspan executable for a built-in adapter.
	cmd.Dir = "/"
	cmd.Env = BuiltInEnv(spec, getenv, home, tmpdir)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGTERM) }
	cmd.WaitDelay = 17 * time.Second
	return cmd, nil
}

func TranslateSubprocess(parent context.Context, spec Spec, req TranslateWireRequest) ([]byte, error) {
	exe, err := SelfExecutable()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, translateTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "adapter-exec", spec.Name, "translate") //nolint:gosec // G204: invokes this evalspan executable for a built-in adapter.
	cmd.Dir = "/"
	cmd.Env = []string{"LANG=C"}
	cmd.Stdin = bytes.NewReader(append(body, '\n'))
	cmd.WaitDelay = 2 * time.Second
	stdout := &capture.Buffer{Limit: maxTranslateOutput, OnTruncate: cancel}
	stderr := &capture.Buffer{Limit: maxSubprocessErr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err = cmd.Run()
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	if stdout.Truncated {
		return nil, fmt.Errorf("translate output exceeded %d bytes", maxTranslateOutput)
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("translate didn't finish within %s", translateTimeout)
	}
	if err != nil {
		if p, ok := ParseProblem(stderr.Bytes()); ok {
			return nil, p
		}
		if line, ok := ParseDiagnostic(stderr.Bytes()); ok {
			return nil, errors.New(line)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("translate exited with status %d", exitErr.ExitCode())
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

func DecodeRunRequest(spec Spec, data []byte) (RunWireRequest, error) {
	var req RunWireRequest
	if err := strictjson.Decode(data, &req); err != nil {
		return RunWireRequest{}, fmt.Errorf("invalid run request: %w", err)
	}
	if req.Contract == nil {
		return RunWireRequest{}, errors.New("run request is missing contract")
	}
	if *req.Contract != adapter.ContractVersion {
		return RunWireRequest{}, fmt.Errorf("unsupported contract version %d; only %d is supported", *req.Contract, adapter.ContractVersion)
	}
	for _, f := range []struct {
		name string
		val  *string
	}{
		{"batch", req.Batch},
		{"case", req.Case},
		{"model", req.Model},
		{"workspace", req.Workspace},
		{"home", req.Home},
		{"harnessOutput", req.HarnessOutput},
	} {
		if f.val == nil || strings.TrimSpace(*f.val) == "" {
			return RunWireRequest{}, fmt.Errorf("run request is missing %s", f.name)
		}
	}
	if req.Prompt == nil {
		return RunWireRequest{}, errors.New("run request is missing prompt")
	}
	if req.Trial == nil || *req.Trial < 1 {
		return RunWireRequest{}, errors.New("run request needs trial >= 1")
	}
	if req.Attempt == nil || *req.Attempt < 1 {
		return RunWireRequest{}, errors.New("run request needs attempt >= 1")
	}
	if req.Tools == nil {
		return RunWireRequest{}, errors.New("run request is missing tools")
	}
	for _, tool := range *req.Tools {
		if strings.TrimSpace(tool) == "" || strings.ContainsRune(tool, 0) {
			return RunWireRequest{}, errors.New("run request contains a blank or invalid tool name")
		}
	}
	if req.DisallowedTools != nil {
		for _, tool := range *req.DisallowedTools {
			if strings.TrimSpace(tool) == "" || strings.ContainsRune(tool, 0) {
				return RunWireRequest{}, errors.New("run request contains a blank or invalid disallowed tool name")
			}
		}
	}
	if req.AppendSystemPrompt != nil && strings.ContainsRune(*req.AppendSystemPrompt, 0) {
		return RunWireRequest{}, errors.New("run request appendSystemPrompt contains a NUL byte")
	}
	if err := validateWireAddDirs(req.AddDirs); err != nil {
		return RunWireRequest{}, err
	}
	for _, p := range []struct {
		name, val string
	}{
		{"workspace", *req.Workspace},
		{"home", *req.Home},
		{"harnessOutput", *req.HarnessOutput},
	} {
		if !filepath.IsAbs(p.val) {
			return RunWireRequest{}, fmt.Errorf("run request %s must be an absolute path", p.name)
		}
	}
	if spec.ValidateModel != nil {
		if err := spec.ValidateModel(*req.Model); err != nil {
			return RunWireRequest{}, err
		}
	}
	if req.Effort != nil && *req.Effort != "" && !slices.Contains(spec.Efforts, *req.Effort) {
		return RunWireRequest{}, fmt.Errorf("effort %q isn't supported by %s", *req.Effort, spec.Label)
	}
	for k, v := range req.Env {
		if !evalEnvName.MatchString(k) {
			return RunWireRequest{}, fmt.Errorf("env key %q must match EVAL_[A-Z0-9_]*", k)
		}
		if strings.ContainsRune(v, 0) {
			return RunWireRequest{}, fmt.Errorf("env %s contains a NUL byte", k)
		}
	}
	if req.Denied != nil {
		for _, d := range *req.Denied {
			if strings.TrimSpace(d) == "" {
				return RunWireRequest{}, errors.New("run request contains a blank denied path")
			}
		}
	}
	if err := validateWireSkills(req.Skills, "run"); err != nil {
		return RunWireRequest{}, err
	}
	if req.BuiltIn != nil {
		if req.BuiltIn.InheritOutput && req.BuiltIn.ObserveLaunch {
			return RunWireRequest{}, errors.New("builtIn.inheritOutput and builtIn.observeLaunch require separate descriptors")
		}
		for _, p := range []struct {
			name, val string
		}{
			{"builtIn.realHome", req.BuiltIn.RealHome},
			{"builtIn.privateTemp", req.BuiltIn.PrivateTemp},
			{"builtIn.trialRoot", req.BuiltIn.TrialRoot},
			{"builtIn.extrasDir", req.BuiltIn.ExtrasDir},
			{"builtIn.agentsFile", req.BuiltIn.AgentsFile},
		} {
			if p.val != "" && !filepath.IsAbs(p.val) {
				return RunWireRequest{}, fmt.Errorf("%s must be an absolute path", p.name)
			}
		}
		for _, tool := range req.BuiltIn.ExtraTools {
			if strings.TrimSpace(tool) == "" {
				return RunWireRequest{}, errors.New("builtIn.extraTools contains a blank tool name")
			}
		}
		for _, tool := range req.BuiltIn.RefuseTools {
			if strings.TrimSpace(tool) == "" {
				return RunWireRequest{}, errors.New("builtIn.refuseTools contains a blank tool name")
			}
		}
		if req.BuiltIn.MaxTurns != nil {
			if !spec.EnforcesTurnLimit {
				return RunWireRequest{}, fmt.Errorf("builtIn.maxTurns isn't supported by %s", spec.Label)
			}
			if *req.BuiltIn.MaxTurns < 1 || *req.BuiltIn.MaxTurns > 200 {
				return RunWireRequest{}, errors.New("builtIn.maxTurns must be between 1 and 200")
			}
		}
		if req.BuiltIn.TimeoutSeconds != nil {
			if *req.BuiltIn.TimeoutSeconds < 1 || *req.BuiltIn.TimeoutSeconds > plan.MaxTimeoutSeconds {
				return RunWireRequest{}, fmt.Errorf("builtIn.timeoutSeconds must be between 1 and %d", plan.MaxTimeoutSeconds)
			}
		}
		if len(req.BuiltIn.Fakes) > 0 && spec.LaunchCheck == nil {
			return RunWireRequest{}, fmt.Errorf("%s cannot verify builtIn.fakes", spec.Label)
		}
		if err := validateWireFakes(*req.Home, req.BuiltIn.Fakes); err != nil {
			return RunWireRequest{}, err
		}
	}
	return req, nil
}

func DecodeTranslateRequest(spec Spec, data []byte) (TranslateWireRequest, error) {
	var req TranslateWireRequest
	if err := strictjson.Decode(data, &req); err != nil {
		return TranslateWireRequest{}, fmt.Errorf("invalid translate request: %w", err)
	}
	if req.Contract == nil {
		return TranslateWireRequest{}, errors.New("translate request is missing contract")
	}
	if *req.Contract != adapter.ContractVersion {
		return TranslateWireRequest{}, fmt.Errorf("unsupported contract version %d; only %d is supported", *req.Contract, adapter.ContractVersion)
	}
	if req.HarnessVersion == nil || strings.TrimSpace(*req.HarnessVersion) == "" {
		return TranslateWireRequest{}, errors.New("translate request is missing harnessVersion")
	}
	if req.HarnessOutput == nil || strings.TrimSpace(*req.HarnessOutput) == "" {
		return TranslateWireRequest{}, errors.New("translate request is missing harnessOutput")
	}
	if req.Effort != nil && *req.Effort != "" && !slices.Contains(spec.Efforts, *req.Effort) {
		return TranslateWireRequest{}, fmt.Errorf("effort %q isn't supported by %s", *req.Effort, spec.Label)
	}
	if req.DeniedReads != nil {
		for _, d := range *req.DeniedReads {
			if strings.TrimSpace(d) == "" {
				return TranslateWireRequest{}, errors.New("translate request contains a blank deniedReads entry")
			}
		}
	}
	if req.Extras != nil {
		for _, p := range *req.Extras {
			if strings.TrimSpace(p) == "" {
				return TranslateWireRequest{}, errors.New("translate request contains a blank extras path")
			}
		}
	}
	if err := validateWireSkills(req.Skills, "translate"); err != nil {
		return TranslateWireRequest{}, err
	}
	return req, nil
}

func validateWireSkills(skills *[]trial.StagedSkill, kind string) error {
	if skills == nil {
		return nil
	}
	seenNames := map[string]string{}
	for _, s := range *skills {
		if !plan.ValidName(s.Name) {
			return fmt.Errorf("%s request contains invalid skill name %q", kind, s.Name)
		}
		if strings.ContainsRune(s.FrontmatterName, 0) {
			return fmt.Errorf("%s request skill %q frontmatterName contains a NUL byte", kind, s.Name)
		}
		low := strings.ToLower(s.Name)
		if prev, dup := seenNames[low]; dup {
			return fmt.Errorf("%s request has colliding skill names %q and %q", kind, prev, s.Name)
		}
		seenNames[low] = s.Name
		if strings.ContainsRune(s.Dir, 0) || !filepath.IsAbs(s.Dir) || filepath.Clean(s.Dir) != s.Dir {
			return fmt.Errorf("%s request skill %q path must be a clean absolute path", kind, s.Name)
		}
		if s.Use != "" && s.Use != "discovery" && s.Use != "explicit" {
			return fmt.Errorf("%s request skill %q has invalid use %q", kind, s.Name, s.Use)
		}
		if err := plan.ValidateSkillFiles(s.Files); err != nil {
			return fmt.Errorf("%s request skill %q files: %w", kind, s.Name, err)
		}
		if !plan.IsValidSHA256(s.SHA256) {
			return fmt.Errorf("%s request skill %q has invalid sha256", kind, s.Name)
		}
	}
	return nil
}

func validateWireAddDirs(dirs *[]trial.StagedDir) error {
	if dirs == nil {
		return nil
	}
	seenPaths := map[string]bool{}
	for _, d := range *dirs {
		if strings.TrimSpace(d.Entry) == "" || strings.ContainsRune(d.Entry, 0) {
			return errors.New("run request addDirs contains a blank or invalid entry")
		}
		if strings.ContainsRune(d.Path, 0) || !filepath.IsAbs(d.Path) || filepath.Clean(d.Path) != d.Path {
			return fmt.Errorf("run request addDirs %q path must be a clean absolute path", d.Entry)
		}
		if seenPaths[d.Path] {
			return fmt.Errorf("run request addDirs repeats path %q", d.Path)
		}
		seenPaths[d.Path] = true
	}
	return nil
}

func validateWireFakes(home string, fakes []trial.StagedFake) error {
	seen := map[string]string{}
	for _, f := range fakes {
		if strings.TrimSpace(f.Operation) == "" || strings.ContainsAny(f.Operation, "\x00\r\n") {
			return fmt.Errorf("builtIn.fakes contains invalid operation %q", f.Operation)
		}
		if !plan.ValidFakeCommand(f.Command) {
			return fmt.Errorf("builtIn.fakes contains invalid command %q", f.Command)
		}
		low := strings.ToLower(f.Command)
		if prev, dup := seen[low]; dup {
			return fmt.Errorf("builtIn.fakes has colliding commands %q and %q", prev, f.Command)
		}
		seen[low] = f.Command
		if f.Source != plan.FakeSourceEvalSpan && f.Source != plan.FakeSourceSetup {
			return fmt.Errorf("builtIn.fakes command %q has invalid source %q", f.Command, f.Source)
		}
		for _, p := range []struct {
			name, val string
			required  bool
		}{
			{"expected", f.Expected, true},
			{"programDir", f.ProgramDir, true},
			{"stateDir", f.StateDir, false},
		} {
			if p.val == "" {
				if p.required {
					return fmt.Errorf("builtIn.fakes command %q is missing %s", f.Command, p.name)
				}
				continue
			}
			if strings.ContainsRune(p.val, 0) || !filepath.IsAbs(p.val) || filepath.Clean(p.val) != p.val {
				return fmt.Errorf("builtIn.fakes command %q %s must be a clean absolute path", f.Command, p.name)
			}
		}
		if err := f.ValidatePaths(home); err != nil {
			return fmt.Errorf("builtIn.fakes command %q: %w", f.Command, err)
		}
		if f.CheckID != "" && !plan.IsValidSHA256(f.CheckID) {
			return fmt.Errorf("builtIn.fakes command %q has invalid checkID", f.Command)
		}
		if f.Source == plan.FakeSourceEvalSpan && !plan.IsValidSHA256(f.SHA256) {
			return fmt.Errorf("builtIn.fakes command %q has invalid sha256", f.Command)
		}
		if f.Source == plan.FakeSourceSetup && f.SHA256 != "" {
			return fmt.Errorf("builtIn.fakes command %q setup fake must not carry sha256", f.Command)
		}
	}
	return nil
}
