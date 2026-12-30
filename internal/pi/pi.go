package pi

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const Name = "pi"
const AdapterVersion = "0.1.2"

var Spec = harness.Spec{
	Name: Name, AdapterVersion: AdapterVersion, Label: "Pi", Binary: "pi",
	Efforts: efforts, ShortModelNames: []string{},
	Links:         []string{".pi/agent/auth.json"},
	Environment:   []string{"PI_OFFLINE=1", "PI_SKIP_VERSION_CHECK=1", "NODE_USE_ENV_PROXY=1"},
	Warning:       "Pi has no sandbox and can't deny reads. It can't prevent writes outside the workspace or network access. An undeclared command could push with your own login. Only a missing shell marker or an unverified declared fake blocks the launch check. A script that reads a protected file without naming it can go unnoticed and the trial still counts. Pi may repeat the requested model instead of identifying the model that answered. Prompts with leading whitespace appear in Pi's command line.",
	CaseGrant:     &harness.ToolGrant{Tools: []string{"Bash"}, Description: "bash in Pi (no sandbox)"},
	SkillGrant:    "read in Pi (no sandbox; required by Pi to offer staged skills)",
	ValidateModel: validateModel, CheckModel: checkModel, StatusArgs: statusArgs, ParseStatus: parseStatus,
	Args: args, NewStream: newTranslator, LaunchCheck: launchCheck,
}

var efforts = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

var fullModel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*/[^-[:space:][:cntrl:]][^[:space:][:cntrl:]]*$`)

func validateModel(model string) error {
	colon := strings.LastIndex(model, ":")
	if !fullModel.MatchString(model) || colon >= 0 && slices.Contains(efforts, model[colon+1:]) {
		return errors.New("use a full provider/model name for Pi, for example openai/gpt-6.2-sol")
	}
	return nil
}

var isolatedBase = []string{"--offline", "--no-session", "--no-approve", "--no-skills", "--no-extensions", "--no-context-files", "--no-mcp", "--no-prompt-templates", "--no-themes"}

var isolated = append(slices.Clone(isolatedBase), "--no-tools")

func checkModel(model string, probe func(...string) ([]byte, error)) error {
	provider, id, _ := strings.Cut(model, "/")
	out, err := probe(append([]string{"--list-models", provider}, isolated...)...)
	if err != nil {
		if p, ok := errors.AsType[*harness.Problem](err); ok && p.Code == harness.LiveGroupErrorCode {
			return err
		}
		return &harness.Problem{Code: "harness_status_failed", Message: fmt.Sprintf("pi --list-models failed: %v", err)}
	}
	header, rows, _ := strings.Cut(string(out), "\n")
	if !slices.Equal(strings.Fields(header), []string{"provider", "model", "context", "max-out", "thinking", "images"}) {
		return &harness.Problem{Code: "harness_status_failed", Message: "pi --list-models didn't report its model catalog"}
	}
	for row := range strings.Lines(rows) {
		fields := strings.Fields(row)
		if len(fields) != 6 {
			return &harness.Problem{Code: "harness_status_failed", Message: "pi --list-models reported an unreadable model"}
		}
		if fields[0] == provider && fields[1] == id {
			return nil
		}
	}
	return &harness.Problem{Code: "plan_invalid", Message: fmt.Sprintf("%q is not an exact Pi model; use a provider and model ID from pi --list-models", model)}
}

func args(req harness.Request) ([]string, string) {
	return toolArgs(req, slices.Contains(req.Tools, "Bash"))
}

func toolArgs(req harness.Request, shell bool) ([]string, string) {
	provider, model, _ := strings.Cut(req.Model, "/")
	args := []string{"-p", "--mode", "json", "--provider", provider, "--model", model}
	var tools []string
	if shell {
		tools = append(tools, "bash")
	}
	if len(req.Skills) > 0 {
		tools = append(tools, "read")
	}
	if len(tools) > 0 {
		args = append(args, isolatedBase...)
		args = append(args, "--tools", strings.Join(tools, ","))
		for _, s := range req.Skills {
			args = append(args, "--skill", s.Dir)
		}
	} else {
		args = append(args, isolated...)
	}
	if req.Effort != "" {
		args = append(args, "--thinking", req.Effort)
	}
	space := func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }
	if strings.TrimLeftFunc(req.Prompt, space) != req.Prompt {
		return append(args, "--", req.Prompt), ""
	}
	stdin := strings.TrimRightFunc(req.Prompt, space)
	if len(stdin) < len(req.Prompt) {
		args = append(args, "--", req.Prompt[len(stdin):])
	}
	return args, stdin
}

func statusArgs(model string) []string {
	provider, _, _ := strings.Cut(model, "/")
	return []string{"auth", "check", "--provider", provider, "--json", "--no-refresh"}
}

func parseStatus(model string, data []byte) (harness.SignIn, error) {
	var reported struct {
		Status   string `json:"status"`
		Provider string `json:"provider"`
		AuthType string `json:"authType"`
		Reason   string `json:"reason"`
	}
	if err := strictjson.DecodeOpen(data, &reported); err != nil {
		return harness.SignIn{}, err
	}
	provider, _, _ := strings.Cut(model, "/")
	if reported.Reason == "provider_not_found" {
		return harness.SignIn{}, &harness.Problem{Code: "plan_invalid", Message: "Pi doesn't know provider " + provider + "; run pi --list-models to see its provider IDs"}
	}
	return harness.SignIn{LoggedIn: reported.Status == "ready" && reported.Provider == provider, Method: reported.AuthType, APIProvider: reported.Provider, Billing: "billing type not reported"}, nil
}
