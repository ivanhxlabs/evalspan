package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

type builtInAdapter struct {
	name, version, harness, signInCommand string
	efforts, shortNames, tools, notes     []string
	find                                  func(getenv func(string) string) (builtInHarness, error)
}

type builtInHarness interface {
	program() string
	version() string
	checkSignIn(ctx context.Context, folders *trial.Folders) (harness.SignIn, error)
	launcher(t plan.Target, confirmed harness.SignIn) batch.BuiltIn
}

var builtInOrder = []string{claudecode.Name, codexcli.Name}

var builtIns = map[string]builtInAdapter{
	claudecode.Name: {name: claudecode.Name, version: claudecode.AdapterVersion, harness: "Claude Code", signInCommand: "claude",
		efforts: claudecode.Efforts, shortNames: claudecode.ShortModelNames,
		find: func(getenv func(string) string) (builtInHarness, error) {
			h, err := claudecode.Find(getenv)
			if err != nil {
				return nil, err
			}
			return claudeHarness{h}, nil
		}},
	codexcli.Name: {name: codexcli.Name, version: codexcli.AdapterVersion, harness: codexcli.HarnessName, signInCommand: "codex login",
		efforts: codexcli.Efforts, shortNames: codexcli.ShortModelNames, tools: []string{codexcli.Shell}, notes: []string{codexcli.TelemetryNote},
		find: func(getenv func(string) string) (builtInHarness, error) {
			h, err := codexcli.Find(getenv)
			if err != nil {
				return nil, err
			}
			return codexHarness{h}, nil
		}},
}

type claudeHarness struct{ h *claudecode.Harness }

func (c claudeHarness) program() string { return c.h.Program }
func (c claudeHarness) version() string { return c.h.Version }
func (c claudeHarness) checkSignIn(ctx context.Context, folders *trial.Folders) (harness.SignIn, error) {
	return c.h.CheckSignIn(ctx, folders)
}

func (c claudeHarness) launcher(t plan.Target, confirmed harness.SignIn) batch.BuiltIn {
	return func(ctx context.Context, cs plan.Case, folders *trial.Folders, evidence batch.Evidence, events io.Writer, runWithSnapshot batch.RunWithSnapshot) (err error) {
		session, err := c.h.Prepare(ctx, claudecode.Request{Prompt: cs.Prompt, Model: t.Model, Effort: t.Effort, Env: cs.Env,
			Folders: folders, HarnessOutput: evidence.HarnessOutput})
		if err != nil {
			return setupFailure(err)
		}
		defer func() { err = errors.Join(err, session.Close()) }()
		if session.SignIn != confirmed {
			return &batch.SetupFailure{Message: "Claude Code's sign-in method, billing type or provider changed after confirmation. Preview again before launching"}
		}
		return runWithSnapshot(func() error { return session.Run(ctx, events) })
	}
}

type codexHarness struct{ h *codexcli.Harness }

func (c codexHarness) program() string { return c.h.Program }
func (c codexHarness) version() string { return c.h.Version }
func (c codexHarness) checkSignIn(ctx context.Context, folders *trial.Folders) (harness.SignIn, error) {
	return c.h.CheckSignIn(ctx, folders)
}

func (c codexHarness) launcher(t plan.Target, confirmed harness.SignIn) batch.BuiltIn {
	return func(ctx context.Context, cs plan.Case, folders *trial.Folders, evidence batch.Evidence, events io.Writer, runWithSnapshot batch.RunWithSnapshot) (err error) {
		session, err := c.h.Prepare(ctx, codexcli.Request{Prompt: cs.Prompt, Model: t.Model, Effort: t.Effort, Env: cs.Env,
			Folders: folders, HarnessOutput: evidence.HarnessOutput, Telemetry: evidence.Extra})
		if err != nil {
			return setupFailure(err)
		}
		defer func() { err = errors.Join(err, session.Close()) }()
		if session.SignIn != confirmed {
			return &batch.SetupFailure{Message: "Codex CLI's sign-in method changed after confirmation. Preview again before launching"}
		}
		return runWithSnapshot(func() error { return session.Run(ctx, events) })
	}
}

func setupFailure(err error) error {
	if _, ok := errors.AsType[*harness.Problem](err); ok {
		return &batch.SetupFailure{Message: err.Error()}
	}
	return &batch.SetupFailure{Message: fmt.Sprintf("the trial home couldn't be prepared: %v", err)}
}
