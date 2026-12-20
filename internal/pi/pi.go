package pi

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const Name = "pi"
const AdapterVersion = "0.1.0"

var Spec = harness.Spec{
	Name: Name, AdapterVersion: AdapterVersion, Label: "Pi", Binary: "pi",
	Efforts: efforts, ShortModelNames: []string{},
	Links:         []string{".pi/agent/auth.json"},
	Environment:   []string{"PI_OFFLINE=1", "PI_SKIP_VERSION_CHECK=1", "NODE_USE_ENV_PROXY=1"},
	Warning:       "Pi has no sandbox and can't deny reads. Undeclared commands can use your sign-in, and a script that reads a protected file without naming it can go unnoticed.",
	ValidateModel: validateModel, StatusArgs: statusArgs, ParseStatus: parseStatus,
	Args: args, NewStream: newTranslator,
}

var efforts = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

var fullModel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*/[a-zA-Z0-9][a-zA-Z0-9_./:-]*$`)

func validateModel(model string) error {
	colon := strings.LastIndex(model, ":")
	if !fullModel.MatchString(model) || colon >= 0 && slices.Contains(efforts, model[colon+1:]) {
		return errors.New("use a full provider/model name for Pi, for example openai/gpt-6.2-sol")
	}
	return nil
}

func args(req harness.Request) []string {
	provider, model, _ := strings.Cut(req.Model, "/")
	args := []string{"-p", "--mode", "json", "--provider", provider, "--model", model, "--offline", "--no-session", "--no-approve", "--no-skills", "--no-extensions", "--no-context-files", "--no-mcp", "--no-prompt-templates", "--no-themes", "--no-tools"}
	if req.Effort != "" {
		args = append(args, "--thinking", req.Effort)
	}
	return args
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
