package pi

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/launchcheck"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

func failed(format string, args ...any) error {
	return &harness.Problem{Code: "launch_check_failed", Message: "the launch check failed, so the Pi trial wasn't started: " + fmt.Sprintf(format, args...)}
}

func shellProbe(home *os.Root, fakes []trial.StagedFake, marker string) (string, error) {
	var script strings.Builder
	fmt.Fprintf(&script, "builtin printf '\\n%%s\\n' %s\n", marker)
	for i, fk := range fakes {
		target, err := fk.PrepareReadOnly(home)
		if err != nil {
			return "", failed("declared fake for %q: %v", fk.Command, err)
		}
		if err := target.Program.Close(); err != nil {
			return "", err
		}
		fakes[i].CheckID = target.CheckID
		if target.EnvCommand != "" {
			fmt.Fprintf(&script, `interp=$(builtin type -P -- %s) && [[ -f $interp && -x $interp && ! $interp -ef %s ]] && `, launchcheck.Quote(target.EnvCommand), launchcheck.Quote(fk.Expected))
		}
		name := launchcheck.Quote(fk.Command)
		fmt.Fprintf(&script, `[[ $(builtin type -t -- %s) == file && $(builtin command -v -- %s) == %s ]] && builtin printf '%%s\n' %s-%d || :`+"\n", name, name, launchcheck.Quote(fk.Expected), marker, i)
	}
	return script.String(), nil
}

func createProbeFile(home *os.Root, name, contents string) error {
	file, err := home.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(contents)
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, home.Remove(name))
	}
	return nil
}

func launchCheck(ctx context.Context, run harness.CheckRun) (err error) {
	req := run.Request
	home, err := req.Folders.VerifiedHome()
	if err != nil {
		return err
	}
	expected, _, _ := effectiveTools(req)
	shell := slices.Contains(expected, "bash")
	var marker, command string
	if shell {
		marker = rand.Text()
		var script string
		script, err = shellProbe(home, req.Fakes, marker)
		if err != nil {
			return err
		}
		name := ".check-" + rand.Text()
		if err := createProbeFile(home, name, script); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, home.Remove(name)) }()
		command = `builtin source "$HOME/` + name + `"`
	} else if len(req.Fakes) > 0 {
		return failed("can't verify declared fake for %q without bash", req.Fakes[0].Command)
	}
	model, err := fakemodel.StartResponsesScript(func(tools []fakemodel.OfferedTool) [][]fakemodel.ResponsesCall {
		if !shell || !slices.Contains(tools, fakemodel.OfferedTool{Type: "function", Name: "bash"}) {
			return nil
		}
		return [][]fakemodel.ResponsesCall{{{ID: "call_shell", Tool: "bash", Args: map[string]string{"command": command}}}}
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, model.Close()) }()

	const catalog = ".pi/agent/models.json"
	config := fmt.Sprintf(`{"providers":{"launch-check":{"baseUrl":"%s/v1","api":"openai-responses","apiKey":"offline","models":[{"id":"shell"}]}}}`, model.URL())
	if err := createProbeFile(home, catalog, config); err != nil {
		return failed("couldn't install the local model: %v", err)
	}
	defer func() { err = errors.Join(err, home.Remove(catalog)) }()
	req.Model, req.Prompt = "launch-check/shell", "Run the launch check."
	argv, stdin := args(req)
	_, launchErr := run.Launch(ctx, nil, argv, stdin)
	if _, ok := errors.AsType[*harness.Problem](launchErr); ok {
		return launchErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	offered, results, err := model.Results()
	if err != nil {
		return failed("invalid shell result: %v", err)
	}
	if launchErr != nil {
		return failed("the check's Pi launch failed: %v", launchErr)
	}
	if !model.Called() {
		return failed("Pi stopped before it asked the model, so nothing a trial can do was tested")
	}
	for _, name := range expected {
		if !slices.Contains(offered, fakemodel.OfferedTool{Type: "function", Name: name}) {
			return failed("Pi didn't offer the %s tool to the launch check model", name)
		}
	}
	if len(offered) != len(expected) {
		return failed("Pi offered an unexpected tool to the launch check model")
	}
	if !shell {
		return nil
	}
	var lines []string
	for line := range strings.Lines(results["call_shell"]) {
		if strings.HasPrefix(line, marker) {
			lines = append(lines, strings.TrimSuffix(line, "\n"))
		}
	}
	if len(lines) == 0 || lines[0] != marker {
		return failed("Pi's bash tool didn't return the shell marker")
	}
	for i, fk := range req.Fakes {
		if len(lines) <= i+1 || lines[i+1] != fmt.Sprintf("%s-%d", marker, i) {
			return failed("Pi's bash tool couldn't verify the declared fake for %q at %s", fk.Command, fk.Expected)
		}
	}
	if len(lines) != 1+len(req.Fakes) {
		return failed("unexpected output with the shell marker")
	}
	if len(req.Fakes) > 0 {
		if err := trial.VerifyFakeTargets(home.Name(), req.Fakes); err != nil {
			return failed("%v", err)
		}
	}
	return nil
}
