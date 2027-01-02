package claudecode

import (
	"encoding/json"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
)

var Tools = []string{"Bash", "Read", "Grep", "Glob", "Edit", "Write"}

var notAlphanumeric = regexp.MustCompile(`[^A-Za-z0-9]`)

func effectiveTools(req harness.Request) (builtIn []string, specs []harness.ToolSpec, deny []string) {
	unscopedDenied := map[string]bool{}
	exactDenied := map[string]bool{}
	for _, raw := range req.DisallowedTools {
		ds := harness.ParseToolSpec(raw)
		if !ds.Scoped {
			unscopedDenied[ds.Name] = true
		}
		exactDenied[ds.Raw] = true
		if !slices.Contains(deny, ds.Raw) {
			deny = append(deny, ds.Raw)
		}
	}
	seenRaw := map[string]bool{}
	addSpec := func(raw string) bool {
		ts := harness.ParseToolSpec(raw)
		if strings.EqualFold(strings.TrimSpace(ts.Name), "LSP") || unscopedDenied[ts.Name] || exactDenied[ts.Raw] {
			return false
		}
		if !seenRaw[ts.Raw] {
			seenRaw[ts.Raw] = true
			specs = append(specs, ts)
		}
		if !slices.Contains(builtIn, ts.Name) {
			builtIn = append(builtIn, ts.Name)
		}
		return true
	}
	hasAllowedTool := false
	if req.ToolsRestricted {
		for _, raw := range req.Tools {
			if addSpec(raw) {
				hasAllowedTool = true
			}
		}
		for _, raw := range req.Extra {
			addSpec(raw)
		}
	} else {
		for _, raw := range slices.Concat(Tools, req.Extra) {
			addSpec(raw)
		}
	}
	if len(req.Skills) > 0 && (!req.ToolsRestricted || hasAllowedTool) {
		addSpec("Skill")
	}
	return builtIn, specs, deny
}

func ShellEnabled(req harness.Request) bool {
	tools, _, _ := effectiveTools(req)
	return slices.Contains(tools, "Bash")
}

func sharedTemps() []string {
	uid := strconv.Itoa(os.Getuid())
	if runtime.GOOS == "darwin" {
		return []string{"/tmp/claude-" + uid, "/private/tmp/claude-" + uid}
	}
	return []string{"/tmp/claude-" + uid}
}

func DeniedReads(req harness.Request) []string {
	return append(slices.Clone(req.Denied), sharedTemps()...)
}

func AllowedProjectDirs(realHome, trialHome, workspace string) []string {
	if workspace == "" {
		return nil
	}
	projects := "/.claude/projects/" + notAlphanumeric.ReplaceAllString(workspace, "-")
	var dirs []string
	if realHome != "" {
		dirs = append(dirs, realHome+projects)
	}
	if trialHome != "" && trialHome != realHome {
		dirs = append(dirs, trialHome+projects)
	}
	return dirs
}

func settings(req harness.Request) string {
	home, workspace, root := req.Home, req.Workspace, req.TrialRoot
	if req.Folders != nil {
		home, workspace, root = req.Folders.Home, req.Folders.Workspace, req.Folders.Root
	}
	realHome := req.RealHome
	if realHome == "" {
		realHome = home
	}
	refuse := func(tool string) bool { return slices.Contains(req.RefuseTools, tool) }
	_, specs, denyRules := effectiveTools(req)
	allow := []string{}
	addAllow := func(rule string) {
		if !slices.Contains(allow, rule) {
			allow = append(allow, rule)
		}
	}
	addReadRules := func() {
		if root != "" {
			addAllow("Read(/" + root + "/**)")
		} else {
			addAllow("Read(/" + workspace + "/**)")
			addAllow("Read(/" + home + "/**)")
			for _, s := range req.Skills {
				if s.Dir != "" {
					addAllow("Read(/" + s.Dir + "/**)")
				}
			}
			for _, d := range req.AddDirs {
				if d.Path != "" {
					addAllow("Read(/" + d.Path + "/**)")
				}
			}
		}
		if req.PrivateTemp != "" {
			addAllow("Read(/" + req.PrivateTemp + "/**)")
		}
	}
	for _, ts := range specs {
		if refuse(ts.Name) {
			continue
		}
		switch ts.Name {
		case "Read", "Grep", "Glob":
			if !refuse("Read") && !refuse("Grep") {
				addReadRules()
			}
		case "Edit", "Write", "MultiEdit", "NotebookEdit":
			if !refuse("Edit") && !refuse("Write") && !refuse("NotebookEdit") {
				addAllow("Edit(/" + workspace + "/**)")
			}
		default:
			if ts.Scoped {
				addAllow(ts.Raw)
			} else {
				addAllow(ts.Name)
			}
		}
	}
	var deny []string
	for _, d := range []string{"tasks", "teams", "agent-memory"} {
		deny = append(deny, "Read(/"+realHome+"/.claude/"+d+"/**)")
	}
	deny = append(deny, denyRules...)
	allowRead := AllowedProjectDirs(realHome, home, workspace)
	permissions := map[string]any{"allow": allow, "deny": deny}
	if len(req.RefuseTools) > 0 {
		permissions["ask"] = slices.Clone(req.RefuseTools)
	}
	fsSettings := map[string]any{
		"denyRead":  DeniedReads(req),
		"allowRead": allowRead,
	}
	allowWrite, denyWrite := fakeWriteRules(req)
	for _, d := range req.AddDirs {
		if d.Path != "" && !slices.Contains(denyWrite, d.Path) {
			denyWrite = append(denyWrite, d.Path)
		}
	}
	if len(allowWrite) > 0 || len(denyWrite) > 0 {
		if len(allowWrite) > 0 {
			fsSettings["allowWrite"] = allowWrite
		}
		if len(denyWrite) > 0 {
			fsSettings["denyWrite"] = denyWrite
		}
	}
	s := map[string]any{
		"sandbox": map[string]any{
			"enabled": true, "failIfUnavailable": true, "allowUnsandboxedCommands": false,
			"autoAllowBashIfSandboxed": false,
			"network":                  map[string]any{"strictAllowlist": true},
			"filesystem":               fsSettings,
		},
		"permissions": permissions,
	}
	data, _ := json.Marshal(s)
	return string(data)
}

func fakeWriteRules(req harness.Request) (allowWrite, denyWrite []string) {
	for _, fk := range req.Fakes {
		if !slices.Contains(denyWrite, fk.ProgramDir) {
			denyWrite = append(denyWrite, fk.ProgramDir)
		}
		if fk.StateDir != "" && !slices.Contains(allowWrite, fk.StateDir) {
			allowWrite = append(allowWrite, fk.StateDir)
		}
	}
	return allowWrite, denyWrite
}
