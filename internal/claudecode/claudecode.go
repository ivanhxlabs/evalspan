package claudecode

import (
	"errors"
	"runtime"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const Name = "claude-code"
const AdapterVersion = "0.1.0"

var Spec = harness.Spec{
	Name: Name, AdapterVersion: AdapterVersion, Label: "Claude Code", Binary: "claude",
	Efforts:         []string{"low", "medium", "high", "xhigh", "max"},
	ShortModelNames: []string{"default", "best", "fable", "opus", "sonnet", "haiku", "sonnet[1m]", "opus[1m]", "opusplan", "opusplan[1m]"},
	Links:           signInLinks(), Inherit: []string{"CLAUDE_CODE_OAUTH_TOKEN"}, PrivateTempVar: "CLAUDE_CODE_TMPDIR",
	Environment: []string{"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1"},
	StatusArgs:  func(string) []string { return []string{"auth", "status", "--json"} }, ParseStatus: parseStatus,
	Args: args, NewStream: newTranslator, LaunchCheck: launchCheck, AlsoDenied: sharedTemps,
	Shell:   &harness.Shell{Grant: "Bash, Read, Grep, Glob, Edit and Write in Claude Code's sandbox", Warning: "Claude Code's sandbox covers shell commands only; its file tools are limited by permission rules instead. Both stop accidents, not attacks."},
	Warning: "Claude Code tells the model which paths it can't read; whether that changes its behavior wasn't measured.",
}

func signInLinks() []string {
	if runtime.GOOS == "darwin" {
		return []string{".claude", "Library/Keychains"}
	}
	return []string{".claude"}
}

func parseStatus(_ string, data []byte) (harness.SignIn, error) {
	var reported struct {
		LoggedIn         *bool  `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		APIProvider      string `json:"apiProvider"`
		SubscriptionType string `json:"subscriptionType"`
	}
	if err := strictjson.DecodeOpen(data, &reported); err != nil || reported.LoggedIn == nil {
		return harness.SignIn{}, errors.New("missing sign-in status")
	}
	s := harness.SignIn{LoggedIn: *reported.LoggedIn, Billing: "billing type not reported", APIProvider: reported.APIProvider}
	if reported.AuthMethod != "none" {
		s.Method = reported.AuthMethod
	}
	if reported.SubscriptionType != "" {
		s.Billing = "subscription " + reported.SubscriptionType
	}
	return s, nil
}

func args(req harness.Request) ([]string, string) {
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--model", req.Model, "--tools", strings.Join(slices.Concat(Tools, req.Extra), ","),
		"--setting-sources", "", "--strict-mcp-config", "--no-session-persistence", "--permission-mode", "dontAsk", "--settings", settings(req)}
	if req.Effort != "" {
		args = append(args, "--effort", req.Effort)
	}
	return args, req.Prompt
}
