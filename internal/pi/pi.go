package pi

import (
	"errors"
	"fmt"
	"os"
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
	DescribeTools: describeTools,
	ValidateModel: validateModel, CheckModel: checkModel, StatusArgs: statusArgs, ParseStatus: parseStatus,
	Args: args, NewStream: newTranslator, Prelaunch: prelaunch, LaunchCheck: launchCheck,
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

func mapToolToPi(name string) string {
	switch name {
	case "Bash", "bash":
		return "bash"
	case "Read", "read", "Skill":
		return "read"
	case "Grep", "grep":
		return "grep"
	case "Glob", "find":
		return "find"
	case "LS", "ls":
		return "ls"
	case "Edit", "MultiEdit", "edit":
		return "edit"
	case "Write", "write":
		return "write"
	default:
		return ""
	}
}

func effectiveTools(req harness.Request, forceShell bool) (tools, excluded []string, offerSkills bool) {
	disallowedNames := map[string]bool{}
	deniedPi := map[string]bool{}
	for _, raw := range req.DisallowedTools {
		ds := harness.ParseToolSpec(raw)
		disallowedNames[ds.Name] = true
		if piName := mapToolToPi(ds.Name); piName != "" {
			if ds.Name != "Skill" {
				deniedPi[piName] = true
				if !slices.Contains(excluded, piName) {
					excluded = append(excluded, piName)
				}
			}
		}
	}
	add := func(name string) {
		if name != "" && !deniedPi[name] && !slices.Contains(tools, name) {
			tools = append(tools, name)
		}
	}
	if forceShell {
		tools = append(tools, "bash")
	}
	if req.ToolsRestricted {
		addedFromAllowed := false
		for _, raw := range req.Tools {
			ts := harness.ParseToolSpec(raw)
			if disallowedNames[ts.Name] {
				continue
			}
			if piName := mapToolToPi(ts.Name); piName != "" && !deniedPi[piName] {
				add(piName)
				addedFromAllowed = true
			}
		}
		if addedFromAllowed && len(req.Skills) > 0 && !disallowedNames["Skill"] {
			add("read")
		}
	} else if len(req.Skills) > 0 && !disallowedNames["Skill"] {
		add("read")
	}
	offerSkills = len(req.Skills) > 0 && slices.Contains(tools, "read") && !disallowedNames["Skill"]
	return tools, excluded, offerSkills
}

func prelaunch(req harness.Request, _ harness.Stream) ([]string, func() error, error) {
	var parts []string
	if req.AppendSystemPrompt != "" {
		parts = append(parts, req.AppendSystemPrompt)
	}
	if note := harness.FormatAddDirsNote(req.AddDirs); note != "" {
		parts = append(parts, note)
	}
	if len(parts) == 0 {
		return nil, func() error { return nil }, nil
	}
	dir := req.TmpDir
	if dir == "" {
		dir = os.TempDir()
	}
	f, err := os.CreateTemp(dir, "sp-*.txt")
	if err != nil {
		return nil, nil, fmt.Errorf("create Pi appended system prompt file: %w", err)
	}
	path := f.Name()
	_, writeErr := f.WriteString(strings.Join(parts, "\n\n"))
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(path)
		return nil, nil, fmt.Errorf("write Pi appended system prompt file: %w", err)
	}
	stop := func() error {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return []string{"--append-system-prompt", path}, stop, nil
}

func describeTools(req harness.Request) string {
	tools, _, offerSkills := effectiveTools(req, false)
	var notes []string
	hasScopedAllow := false
	hasScopedDeny := false
	explicitRead := false
	var unmapped []string
	for _, raw := range req.Tools {
		ts := harness.ParseToolSpec(raw)
		piName := mapToolToPi(ts.Name)
		if piName == "" {
			if !slices.Contains(unmapped, ts.Name) {
				unmapped = append(unmapped, ts.Name)
			}
			continue
		}
		if piName == "read" {
			explicitRead = true
		}
		if ts.Scoped && slices.Contains(tools, piName) {
			hasScopedAllow = true
		}
	}
	for _, raw := range req.DisallowedTools {
		ds := harness.ParseToolSpec(raw)
		if ds.Scoped && ((mapToolToPi(ds.Name) != "" && ds.Name != "Skill") || (ds.Name == "Skill" && len(req.Skills) > 0)) {
			hasScopedDeny = true
		}
	}
	if len(tools) == 0 {
		if hasScopedDeny {
			notes = append(notes, "scoped disallowed tools exclude the whole tool on Pi")
		}
		if len(unmapped) > 0 {
			notes = append(notes, "unmapped tools omitted: "+strings.Join(unmapped, ", "))
		}
		if len(notes) == 0 {
			return ""
		}
		return "none (" + strings.Join(notes, "; ") + ")"
	}
	notes = append(notes, "no sandbox")
	if offerSkills && !explicitRead {
		notes = append(notes, "read added for staged skills")
	}
	if hasScopedAllow {
		notes = append(notes, "Pi has no command-pattern allowlist")
	}
	if hasScopedDeny {
		notes = append(notes, "scoped disallowed tools exclude the whole tool on Pi")
	}
	if len(unmapped) > 0 {
		notes = append(notes, "unmapped tools omitted: "+strings.Join(unmapped, ", "))
	}
	return harness.JoinWords(tools) + " in Pi (" + strings.Join(notes, "; ") + ")"
}

func args(req harness.Request) ([]string, string) {
	return toolArgs(req, false)
}

func toolArgs(req harness.Request, forceShell bool) ([]string, string) {
	provider, model, _ := strings.Cut(req.Model, "/")
	args := []string{"-p", "--mode", "json", "--provider", provider, "--model", model}
	tools, excluded, offerSkills := effectiveTools(req, forceShell)
	if len(tools) > 0 {
		args = append(args, isolatedBase...)
		args = append(args, "--tools", strings.Join(tools, ","))
		if len(excluded) > 0 {
			args = append(args, "--exclude-tools", strings.Join(excluded, ","))
		}
		if offerSkills {
			for _, s := range req.Skills {
				args = append(args, "--skill", s.Dir)
			}
		}
	} else {
		args = append(args, isolated...)
	}
	if req.Effort != "" {
		args = append(args, "--thinking", req.Effort)
	}
	args = append(args, req.Extra...)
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
