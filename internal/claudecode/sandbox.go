package claudecode

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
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
	home, workspace, root := req.Home, req.Workspace, req.TrialRoot
	if req.Folders != nil {
		home, workspace, root = req.Folders.Home, req.Folders.Workspace, req.Folders.Root
	}
	realHome := req.RealHome
	if realHome == "" {
		realHome = home
	}
	projects := "/.claude/projects/" + notAlphanumeric.ReplaceAllString(workspace, "-")
	refuse := func(tool string) bool { return slices.Contains(req.RefuseTools, tool) }
	allow := []string{}
	if !refuse("Bash") {
		allow = append(allow, "Bash")
	}
	if len(req.Skills) > 0 && !refuse("Skill") {
		allow = append(allow, "Skill")
	}
	if !refuse("Read") && !refuse("Grep") {
		if root != "" {
			allow = append(allow, "Read(/"+root+"/**)")
		} else {
			allow = append(allow, "Read(/"+workspace+"/**)", "Read(/"+home+"/**)")
			for _, s := range req.Skills {
				if s.Dir != "" {
					allow = append(allow, "Read(/"+s.Dir+"/**)")
				}
			}
		}
		if req.PrivateTemp != "" {
			allow = append(allow, "Read(/"+req.PrivateTemp+"/**)")
		}
	}
	if !refuse("Edit") && !refuse("Write") && !refuse("NotebookEdit") {
		allow = append(allow, "Edit(/"+workspace+"/**)")
	}
	var deny []string
	for _, d := range []string{"tasks", "teams", "agent-memory"} {
		deny = append(deny, "Read(/"+realHome+"/.claude/"+d+"/**)")
	}
	allowRead := []string{realHome + projects}
	if home != realHome {
		allowRead = append(allowRead, home+projects)
	}
	permissions := map[string]any{"allow": allow, "deny": deny}
	if len(req.RefuseTools) > 0 {
		permissions["ask"] = slices.Clone(req.RefuseTools)
	}
	fsSettings := map[string]any{
		"denyRead":  DeniedReads(req),
		"allowRead": allowRead,
	}
	if allowWrite, denyWrite := fakeWriteRules(req); len(allowWrite) > 0 || len(denyWrite) > 0 {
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
			"network":    map[string]any{"strictAllowlist": true},
			"filesystem": fsSettings,
		},
		"permissions": permissions,
	}
	data, _ := json.Marshal(s)
	return string(data)
}

func fakeWriteRules(req harness.Request) (allowWrite, denyWrite []string) {
	if len(req.Fakes) == 0 {
		return nil, nil
	}
	trialHome := req.Home
	if req.Folders != nil {
		trialHome = req.Folders.Home
	}
	realHome, err := home.RealPath(trialHome)
	if err != nil {
		return nil, nil
	}
	progDirs := map[string]bool{}
	for _, fk := range req.Fakes {
		if fk.ProgramDir == "" || !noSymlinkBelow(trialHome, realHome, fk.ProgramDir) {
			continue
		}
		info, err := os.Stat(fk.ProgramDir)
		if err != nil || !info.IsDir() {
			continue
		}
		realProg, err := home.RealPath(fk.ProgramDir)
		if err != nil || !strictlyInside(realProg, realHome) {
			continue
		}
		progDirs[realProg] = true
		if !slices.Contains(denyWrite, realProg) {
			denyWrite = append(denyWrite, realProg)
		}
	}
	for _, fk := range req.Fakes {
		if fk.ProgramDir == "" || fk.StateDir == "" || !noSymlinkBelow(trialHome, realHome, fk.ProgramDir) || !noSymlinkBelow(trialHome, realHome, fk.StateDir) {
			continue
		}
		realProg, err := home.RealPath(fk.ProgramDir)
		if err != nil || !progDirs[realProg] {
			continue
		}
		info, err := os.Stat(fk.StateDir)
		if err != nil || !info.IsDir() {
			continue
		}
		realState, err := home.RealPath(fk.StateDir)
		if err != nil || !strictlyInside(realState, realHome) || progDirs[realState] {
			continue
		}
		if !slices.Contains(allowWrite, realState) {
			allowWrite = append(allowWrite, realState)
		}
	}
	return allowWrite, denyWrite
}

func noSymlinkBelow(trialHome, realHome, target string) bool {
	rel, err := filepath.Rel(trialHome, target)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		rel, err = filepath.Rel(realHome, target)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			return false
		}
	}
	cur := realHome
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil || info.Mode()&fs.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

func strictlyInside(path, parent string) bool {
	path = filepath.Clean(path)
	parent = filepath.Clean(parent)
	return path != parent && strings.HasPrefix(path, parent+"/")
}
