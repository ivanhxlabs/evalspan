package codexcli

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
)

const Name = "codex-cli"

const AdapterVersion = "0.1.2"

const telemetryResultBytes = 1 << 20

var Disabled = []string{"hooks", "apps", "plugins", "remote_plugin", "memories", "enable_request_compression"}

var signInLinks = []string{".codex/auth.json"}

var Spec = harness.Spec{
	Name: Name, AdapterVersion: AdapterVersion, Label: "Codex CLI", Binary: "codex",
	Efforts:             []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"},
	ShortModelNames:     []string{},
	Links:               signInLinks,
	OwnDirs:             []string{".codex"},
	HomeVars:            map[string]string{"CODEX_HOME": ".codex"},
	Inherit:             []string{"CODEX_CA_CERTIFICATE"},
	TrialTemp:           true,
	BypassLoopbackProxy: true,
	StatusOnStderr:      true,
	SignInCommand:       "codex login",
	UnreadableStatus:    "harness_status_failed",
	VersionPattern:      regexp.MustCompile(`^codex-cli (\d+\.\d+\.\d+)`),
	Shell:               &harness.Shell{Grant: "shell commands in the Codex CLI sandbox; separate file writes via apply_patch when offered by the model", Warning: "Codex CLI has no tool allowlist. Unless the shell is disabled, its model can run commands in its sandbox. Codex CLI's sandbox covers shell commands only; it and the read protection stop accidents, not attacks."},
	DescribeTools:       describeTools,
	Warning:             "Codex CLI tells the model which paths it can't read; whether that changes its behavior wasn't measured. Signed-in Codex CLI telemetry holds the account ID and email, and the saved evidence keeps both. The reported model is the one Codex CLI requested, not confirmation of which model answered.",
	DeniesReads:         true,
	DeniedNote:          "Codex CLI's sandbox covers shell commands only; its file tools are held to the same denied paths by its permission profile.",
	ValidateModel:       validateModel,
	LinkTarget:          linkTarget,
	StatusArgs:          func(string) []string { return []string{"login", "status", "-c", `cli_auth_credentials_store="file"`} },
	ParseStatus:         parseStatus,
	Args:                args,
	NewStream:           newTranslator,
	Prelaunch:           prelaunch,
	ReadExtras:          readExtras,
	LaunchCheck:         launchCheck,
}

func validateModel(model string) error {
	if strings.HasPrefix(model, "-") {
		return fmt.Errorf("model %q can't start with -, because Codex CLI would read it as an option", model)
	}
	return nil
}

func linkTarget(_ string, getenv func(string) string) (string, error) {
	if dir := getenv("CODEX_HOME"); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", &harness.Problem{Code: "home_unset", Message: "CODEX_HOME isn't an absolute path, so the maintainer's Codex CLI sign-in can't be found"}
		}
		return strings.TrimRight(dir, "/") + "/auth.json", nil
	}
	return strings.TrimRight(getenv("HOME"), "/") + "/.codex/auth.json", nil
}

func parseStatus(_ string, out []byte) (harness.SignIn, error) {
	s := harness.SignIn{LoggedIn: true, Billing: "billing type not reported"}
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Logged in using "):
			s.Method = strings.TrimPrefix(line, "Logged in using ")
		case strings.HasPrefix(line, "API key configured"):
			s.Method = "API key"
		case line == "Not logged in":
			s.LoggedIn = false
			return s, nil
		default:
			continue
		}
		return s, nil
	}
	return harness.SignIn{}, fmt.Errorf("codex login status reported no sign-in")
}

func describeTools(req harness.Request) string {
	policy := toolPolicy(req)
	if !req.ToolsRestricted && len(req.DisallowedTools) == 0 {
		return "shell commands in the Codex CLI sandbox; separate file writes via apply_patch when offered by the model"
	}
	notes := []string{"Codex CLI has no tool allowlist"}
	var base string
	switch {
	case policy.disableShell && policy.readOnly:
		base = "read-only Codex CLI workspace with shell disabled"
		notes = append(notes, "apply_patch and view_image cannot be removed by allowlist")
	case policy.disableShell:
		base = "file writes via apply_patch when offered by the model; shell disabled"
	case policy.readOnly:
		base = "shell commands in a read-only Codex CLI workspace"
	default:
		base = "shell commands in the Codex CLI sandbox; separate file writes via apply_patch when offered by the model"
	}
	if policy.readOnly {
		notes = append(notes, "the trial TMPDIR and declared fake state folders remain writable")
	}
	if policy.hasScopedRule {
		notes = append(notes, "command-pattern rules are not enforced")
	}
	if len(policy.unmappedTools) > 0 {
		notes = append(notes, "unmapped tools omitted: "+strings.Join(policy.unmappedTools, ", "))
	}
	return base + " (" + strings.Join(notes, "; ") + ")"
}

func args(req harness.Request) ([]string, string) {
	policy := toolPolicy(req)
	args := []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules"}
	for _, feature := range Disabled {
		args = append(args, "--disable", feature)
	}
	if policy.disableShell {
		args = append(args, "--disable", "shell_tool")
	}
	args = append(args, "-m", req.Model)
	config := []string{
		`cli_auth_credentials_store="file"`,
		`default_permissions="trial"`,
		profileConfig(req),
		`approval_policy="on-request"`,
		`allow_login_shell=false`,
		`web_search="disabled"`,
		`check_for_update_on_startup=false`,
		`analytics.enabled=false`,
		`otel.metrics_exporter="none"`,
		`otel.trace_exporter="none"`,
		fmt.Sprintf(`otel.tool_result={max_bytes=%d}`, telemetryResultBytes),
	}
	var devParts []string
	if req.AppendSystemPrompt != "" {
		devParts = append(devParts, req.AppendSystemPrompt)
	}
	if note := harness.FormatAddDirsNote(req.AddDirs); note != "" {
		devParts = append(devParts, note)
	}
	if len(devParts) > 0 {
		config = append(config, fmt.Sprintf("developer_instructions=%s", tomlString(strings.Join(devParts, "\n\n"))))
	}
	config = append(config, req.Extra...)
	if req.Effort != "" {
		config = append(config, fmt.Sprintf("model_reasoning_effort=%s", tomlString(req.Effort)))
	}
	for _, c := range config {
		args = append(args, "-c", c)
	}
	return append(args, "-"), req.Prompt
}

func prelaunch(req harness.Request, stream harness.Stream) ([]string, func() error, error) {
	tr, ok := stream.(*translator)
	if !ok {
		return nil, nil, errors.New("unexpected Codex CLI stream")
	}
	r, err := startReceiver(req.Save)
	if err != nil {
		return nil, nil, err
	}
	stop := func() error {
		err := r.stop()
		tr.telemetry, tr.invocations, tr.telemetryErr = r.starts, r.invocations, r.err
		return err
	}
	return []string{`otel.exporter={otlp-http={endpoint="` + r.endpoint() + `",protocol="json"}}`}, stop, nil
}

func ValidTelemetryName(name string) bool {
	return strings.HasPrefix(name, "telemetry-") && strings.HasSuffix(name, ".json") && len(name) > len("telemetry-.json")
}
