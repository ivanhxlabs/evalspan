package claudecode

import (
	"encoding/json"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"

	"github.com/ivanhxlabs/evalspan/internal/harness"
)

var Tools = []string{"Bash", "Read", "Grep", "Glob", "Edit", "Write"}

var notAlphanumeric = regexp.MustCompile(`[^A-Za-z0-9]`)

func sharedTemps() []string {
	uid := strconv.Itoa(os.Getuid())
	if runtime.GOOS == "darwin" {
		return []string{"/tmp/claude-" + uid, "/private/tmp/claude-" + uid}
	}
	return []string{"/tmp/claude-" + uid}
}

func existing(paths []string) []string {
	out := []string{}
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func DeniedReads(req harness.Request) []string {
	return append(slices.Clone(req.Denied), sharedTemps()...)
}

func settings(req harness.Request) string {
	projects := "/.claude/projects/" + notAlphanumeric.ReplaceAllString(req.Folders.Workspace, "-")
	allow := []string{"Bash", "Read(/" + req.Folders.Root + "/**)", "Edit(/" + req.Folders.Workspace + "/**)"}
	if req.PrivateTemp != "" {
		allow = append(allow, "Read(/"+req.PrivateTemp+"/**)")
	}
	var deny []string
	for _, d := range []string{"tasks", "teams", "agent-memory"} {
		deny = append(deny, "Read(/"+req.RealHome+"/.claude/"+d+"/**)")
	}
	s := map[string]any{
		"sandbox": map[string]any{
			"enabled": true, "failIfUnavailable": true, "allowUnsandboxedCommands": false,
			"network": map[string]any{"strictAllowlist": true},
			"filesystem": map[string]any{
				"denyRead":  DeniedReads(req),
				"allowRead": []string{req.RealHome + projects, req.Folders.Home + projects},
			},
		},
		"permissions": map[string]any{"allow": allow, "deny": deny},
	}
	data, _ := json.Marshal(s)
	return string(data)
}
