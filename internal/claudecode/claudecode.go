package claudecode

import (
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const Name = "claude-code"
const AdapterVersion = "0.1.4"

var Spec = harness.Spec{
	Name: Name, AdapterVersion: AdapterVersion, Label: "Claude Code", Binary: "claude",
	Capabilities:      []string{"answer", "trace", "requests", "results", "delegation"},
	UnavailableTools:  []string{"MultiEdit"},
	Efforts:           []string{"low", "medium", "high", "xhigh", "max"},
	EnforcesTurnLimit: true,
	ShortModelNames:   []string{"default", "best", "fable", "opus", "sonnet", "haiku", "sonnet[1m]", "opus[1m]", "opusplan", "opusplan[1m]"},
	Links:             signInLinks(), Inherit: []string{"CLAUDE_CODE_OAUTH_TOKEN"}, PrivateTempVar: "CLAUDE_CODE_TMPDIR",
	Environment: []string{"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1"},
	StatusArgs:  func(string) []string { return []string{"auth", "status", "--json"} }, ParseStatus: parseStatus,
	Args: args, NewStream: newTranslator, ReadExtras: readExit, LaunchCheck: launchCheck, AlsoDenied: sharedTemps,
	Shell:         &harness.Shell{Grant: "Bash, Read, Grep, Glob, Edit and Write in Claude Code's sandbox", Warning: "Claude Code's sandbox covers shell commands only; its file tools are limited by permission rules instead. Both stop accidents, not attacks."},
	SkillGrant:    "Bash, Read, Grep, Glob, Edit, Write and Skill in Claude Code's sandbox",
	DescribeTools: describeTools,
	Warning:       "Claude Code tells the model which paths it can't read; whether that changes its behavior wasn't measured.",
	DeniesReads:   true,
	DeniedNote:    "Claude Code's sandbox covers shell commands only; its file tools are held to the trial's own folders by permission rules.",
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

func skillPluginDir(skillDir, trialRoot string) string {
	dir := filepath.Clean(skillDir)
	parent := filepath.Dir(dir)
	if filepath.Base(parent) == "skills" {
		grandparent := filepath.Dir(parent)
		if trialRoot != "" && parent == filepath.Join(filepath.Clean(trialRoot), "s", "skills") {
			return grandparent
		}
		if trialRoot == "" && grandparent != parent && grandparent != "/" {
			return grandparent
		}
	}
	return parent
}

func skillPluginDirs(req harness.Request) []string {
	root := req.TrialRoot
	if req.Folders != nil {
		root = req.Folders.Root
	}
	var dirs []string
	for _, s := range req.Skills {
		if s.Dir == "" {
			continue
		}
		pluginDir := skillPluginDir(s.Dir, root)
		if !slices.Contains(dirs, pluginDir) {
			dirs = append(dirs, pluginDir)
		}
	}
	return dirs
}

func describeTools(req harness.Request) string {
	_, specs, _ := effectiveTools(req)
	if len(specs) == 0 {
		return ""
	}
	names := make([]string, 0, len(specs))
	hasScopedFile := false
	for _, ts := range specs {
		names = append(names, ts.Raw)
		if ts.Scoped {
			switch ts.Name {
			case "Read", "Grep", "Glob", "Edit", "Write", "MultiEdit", "NotebookEdit":
				hasScopedFile = true
			}
		}
	}
	out := harness.JoinWords(names) + " in Claude Code's sandbox"
	if hasScopedFile {
		out += " (scoped file-tool rules apply to the whole trial folders/workspace)"
	}
	return out
}

func args(req harness.Request) ([]string, string) {
	tools, _, deny := effectiveTools(req)
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--model", req.Model, "--tools", strings.Join(tools, ","),
		"--setting-sources", "", "--strict-mcp-config", "--no-session-persistence", "--permission-mode", "dontAsk", "--settings", settings(req)}
	if len(deny) > 0 {
		args = append(args, "--disallowedTools", strings.Join(deny, ","))
	}
	if req.AppendSystemPrompt != "" {
		args = append(args, "--append-system-prompt="+req.AppendSystemPrompt)
	}
	for _, dir := range skillPluginDirs(req) {
		args = append(args, "--plugin-dir", dir)
	}
	for _, dir := range req.AddDirs {
		if dir.Path != "" {
			args = append(args, "--add-dir", dir.Path)
		}
	}
	if req.AgentsFile != "" {
		args = append(args, "--agents", req.AgentsFile)
	}
	if req.Effort != "" {
		args = append(args, "--effort", req.Effort)
	}
	if req.MaxTurns != nil && *req.MaxTurns > 0 {
		args = append(args, "--max-turns", strconv.Itoa(*req.MaxTurns))
	}
	return args, req.Prompt
}
