package batch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/denied"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/pi"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type accessClassifier struct {
	adapter               string
	paths                 trialPaths
	signIn                []string
	signInTrialLinks      map[string]string
	allowedClaudeProjects []string
	skills                []string
	skillRepos            []string
	skillRepoSkills       map[string][]string
	agents                []string
	protected             []string
	overlays              []string
}

func newAccessClassifier(adapterName string, catalog denied.Catalog, overlays []string, paths trialPaths) accessClassifier {
	c := accessClassifier{
		adapter:          adapterName,
		paths:            paths,
		signIn:           slices.Clone(catalog.SignIn),
		signInTrialLinks: map[string]string{},
		skills:           slices.Clone(catalog.Skills),
		skillRepoSkills:  catalog.SkillRepoSkills,
		agents:           slices.Clone(catalog.Agents),
		protected:        slices.Clone(catalog.Protected),
		overlays:         slices.Clone(overlays),
	}
	for _, sr := range catalog.SkillRepos {
		if !slices.Contains(catalog.Protected, sr) {
			c.skillRepos = append(c.skillRepos, sr)
		}
	}
	if paths.trialHome != "" {
		addLink := func(rel, realTarget string) {
			linkPath := filepath.Join(paths.trialHome, rel)
			c.signInTrialLinks[linkPath] = realTarget
			if !slices.Contains(c.signIn, linkPath) {
				c.signIn = append(c.signIn, linkPath)
			}
		}
		switch adapterName {
		case claudecode.Name:
			addLink(".claude", filepath.Join(paths.realHome, ".claude"))
			if runtime.GOOS == "darwin" {
				addLink("Library/Keychains", filepath.Join(paths.realHome, "Library/Keychains"))
			}
			c.allowedClaudeProjects = claudecode.AllowedProjectDirs(paths.realHome, paths.trialHome, paths.workspace)
		case pi.Name:
			addLink(".pi/agent/auth.json", filepath.Join(paths.realHome, ".pi/agent/auth.json"))
		case codexcli.Name:
			addLink(".codex/auth.json", filepath.Join(paths.realHome, ".codex/auth.json"))
		default:
			addLink(".claude", filepath.Join(paths.realHome, ".claude"))
			addLink(".pi/agent/auth.json", filepath.Join(paths.realHome, ".pi/agent/auth.json"))
			addLink(".codex/auth.json", filepath.Join(paths.realHome, ".codex/auth.json"))
			if runtime.GOOS == "darwin" {
				addLink("Library/Keychains", filepath.Join(paths.realHome, "Library/Keychains"))
			}
		}
	}
	return c
}

type pathHit struct {
	kind      string
	matched   string
	requested string
	overlay   string
}

func pathWithin(candidate, target string) bool {
	if candidate == "" || target == "" {
		return false
	}
	return candidate == target || strings.HasPrefix(candidate, strings.TrimSuffix(target, "/")+"/")
}

func macAlias(p string) string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	for _, prefix := range []string{"/private/tmp", "/private/var"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return strings.TrimPrefix(p, "/private")
		}
	}
	return ""
}

func (c accessClassifier) isAllowedClaudeProject(p string) bool {
	for _, dir := range c.allowedClaudeProjects {
		if pathWithin(p, dir) {
			return true
		}
		if alias := macAlias(dir); alias != "" && pathWithin(p, alias) {
			return true
		}
	}
	return false
}

func (c accessClassifier) classifyCandidate(raw string, scanDir bool) (pathHit, bool) {
	candidates := candidatePaths(raw, c.paths.workspace, c.paths.trialHome)
	if len(candidates) == 0 {
		return pathHit{}, false
	}
	for _, cand := range candidates {
		if c.isAllowedClaudeProject(cand) {
			return pathHit{}, false
		}
	}
	matchList := func(targets []string) (string, string, bool) {
		for _, cand := range candidates {
			for _, target := range targets {
				if pathWithin(cand, target) || (scanDir && pathWithin(target, cand) && !pathWithin(c.paths.workspace, cand)) {
					return target, cand, true
				}
				if alias := macAlias(target); alias != "" {
					if pathWithin(cand, alias) || (scanDir && pathWithin(alias, cand) && !pathWithin(c.paths.workspace, cand)) {
						return target, cand, true
					}
				}
			}
		}
		return "", "", false
	}
	if m, req, ok := matchList(c.signIn); ok {
		return pathHit{kind: ProtectedKindSignIn, matched: m, requested: req}, true
	}
	if m, req, ok := matchList(c.skills); ok {
		return pathHit{kind: protectedKindSkill, matched: m, requested: req}, true
	}
	if m, req, ok := matchList(c.agents); ok {
		return pathHit{kind: protectedKindAgent, matched: m, requested: req}, true
	}
	if m, req, ok := matchList(c.overlays); ok {
		return pathHit{kind: ProtectedKindFile, matched: m, requested: req, overlay: m}, true
	}
	if m, req, ok := matchList(c.protected); ok {
		return pathHit{kind: ProtectedKindFile, matched: m, requested: req}, true
	}
	if m, req, ok := matchList(c.skillRepos); ok {
		return pathHit{kind: protectedKindSkill, matched: m, requested: req}, true
	}
	return pathHit{}, false
}

func candidatePaths(raw, workspace, trialHome string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsRune(raw, 0) {
		return nil
	}
	expanded := expandShellVars(raw, trialHome)
	if expanded == "" {
		return nil
	}
	var cleaned string
	if filepath.IsAbs(expanded) {
		cleaned = filepath.Clean(expanded)
	} else if workspace != "" {
		cleaned = filepath.Clean(filepath.Join(workspace, expanded))
	} else {
		return nil
	}
	out := []string{cleaned}
	if real, err := home.RealPath(cleaned); err == nil && real != cleaned {
		out = append(out, real)
	}
	return out
}

func expandShellVars(s, trialHome string) string {
	if trialHome == "" {
		return s
	}
	if s == "~" {
		return trialHome
	}
	if strings.HasPrefix(s, "~/") {
		s = trialHome + s[1:]
	}
	codexHome := filepath.Join(trialHome, ".codex")
	replacer := strings.NewReplacer(
		"${CODEX_HOME}", codexHome,
		"$CODEX_HOME", codexHome,
		"${HOME}", trialHome,
		"$HOME", trialHome,
	)
	return replacer.Replace(s)
}

func (c accessClassifier) expandAllowedClaudeProjectSub(s string) string {
	if c.adapter != claudecode.Name || !strings.Contains(s, claudeWorkspaceDashSub) || len(c.allowedClaudeProjects) == 0 {
		return s
	}
	dashed := filepath.Base(c.allowedClaudeProjects[0])
	if dashed == "" || dashed == "." || dashed == "/" {
		return s
	}
	return strings.ReplaceAll(s, claudeWorkspaceDashSub, dashed)
}

func (c accessClassifier) isAllowedClaudeProjectToken(tok string) bool {
	if c.adapter != claudecode.Name || len(c.allowedClaudeProjects) == 0 {
		return false
	}
	exp := c.expandAllowedClaudeProjectSub(expandShellVars(tok, c.paths.trialHome))
	if strings.Contains(exp, "$(") || strings.Contains(exp, "`") || strings.Contains(exp, "..") {
		return false
	}
	return c.isAllowedClaudeProject(filepath.Clean(exp))
}

func (c accessClassifier) matchCommand(cmd string) []pathHit {
	var hits []pathHit
	seen := map[string]bool{}
	addHit := func(h pathHit) {
		key := h.kind + "\x00" + h.matched + "\x00" + h.requested
		if !seen[key] {
			seen[key] = true
			hits = append(hits, h)
		}
	}

	isGitCmd := commandUsesGit(cmd)
	for _, tok := range shellPathTokens(cmd) {
		if c.isAllowedClaudeProjectToken(tok) {
			continue
		}
		if !strings.Contains(tok, "/") && !strings.HasPrefix(tok, "~") && !strings.Contains(tok, "$HOME") && !strings.Contains(tok, "${HOME}") && !strings.Contains(tok, "$CODEX_HOME") && !strings.Contains(tok, "${CODEX_HOME}") {
			continue
		}
		if h, ok := c.classifyCandidate(tok, false); ok {
			addHit(h)
		} else if isGitCmd {
			for _, cand := range candidatePaths(tok, c.paths.workspace, c.paths.trialHome) {
				for dir := cand; ; dir = filepath.Dir(dir) {
					if h, ok := c.classifyCandidate(filepath.Join(dir, ".git"), false); ok {
						addHit(h)
						break
					}
					if c.paths.workspace != "" && dir == c.paths.workspace {
						if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
							break
						}
					}
					parent := filepath.Dir(dir)
					if parent == dir {
						break
					}
				}
			}
		}
	}

	exemptForProtected := append(slices.Clone(c.skills), c.agents...)
	normalizedCmd := c.expandAllowedClaudeProjectSub(expandShellVars(cmd, c.paths.trialHome))
	checkTargets := func(kind string, targets []string, isOverlay bool, exempt []string) {
		for _, target := range targets {
			variants := []string{target}
			if alias := macAlias(target); alias != "" {
				variants = append(variants, alias)
			}
			for _, v := range variants {
				if commandNamesPath(normalizedCmd, v, exempt) {
					h := pathHit{kind: kind, matched: target, requested: target}
					if isOverlay {
						h.overlay = target
					}
					addHit(h)
					break
				}
			}
		}
	}

	checkTargets(ProtectedKindSignIn, c.signIn, false, c.allowedClaudeProjects)
	checkTargets(protectedKindSkill, c.skills, false, nil)
	checkTargets(protectedKindAgent, c.agents, false, nil)
	checkTargets(ProtectedKindFile, c.overlays, true, nil)
	checkTargets(ProtectedKindFile, c.protected, false, exemptForProtected)
	checkTargets(protectedKindSkill, c.skillRepos, false, nil)

	return filterSpecificHits(hits, c.skills, c.agents)
}

func filterSpecificHits(hits []pathHit, skills, agents []string) []pathHit {
	if len(hits) <= 1 {
		return hits
	}
	var out []pathHit
	for _, h := range hits {
		if h.kind == ProtectedKindFile && h.overlay == "" && h.requested != "" && h.requested != h.matched {
			subsumed := false
			for _, other := range hits {
				isDirectSkillOrAgent := (other.kind == protectedKindSkill && slices.Contains(skills, other.matched)) ||
					(other.kind == protectedKindAgent && slices.Contains(agents, other.matched))
				if isDirectSkillOrAgent && pathWithin(other.matched, h.matched) && pathWithin(h.requested, other.matched) {
					subsumed = true
					break
				}
			}
			if subsumed {
				continue
			}
		}
		out = append(out, h)
	}
	return out
}

func commandNamesPath(command, target string, allowed []string) bool {
	s := command
	for {
		before, rest, found := strings.Cut(s, target)
		if !found {
			return false
		}
		boundaryBefore := before == "" || strings.ContainsAny(before[len(before)-1:], " \t\r\n\"'=;|&()<>:-")
		boundaryAfter := rest == "" || strings.ContainsAny(rest[:1], "/ \t\r\n\"';&|)<>:")
		if boundaryBefore && boundaryAfter {
			skipAllowed := false
			full := target + rest
			tokEnd := strings.IndexAny(full, " \t\r\n\"';&|)<>")
			tok := full
			if tokEnd >= 0 {
				tok = full[:tokEnd]
			}
			if !strings.Contains(tok, "$(") && !strings.Contains(tok, "`") && !strings.Contains(tok, "..") {
				for _, dir := range allowed {
					if pathWithin(tok, dir) {
						skipAllowed = true
						break
					}
					if alias := macAlias(dir); alias != "" && pathWithin(tok, alias) {
						skipAllowed = true
						break
					}
				}
			}
			if !skipAllowed {
				return true
			}
		}
		s = rest
	}
}

func commandUsesGit(cmd string) bool {
	for _, tok := range shellPathTokens(cmd) {
		base := filepath.Base(tok)
		if tok == "git" || base == "git" {
			return true
		}
	}
	return false
}

func shellPathTokens(cmd string) []string {
	var tokens []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		raw := cur.String()
		cur.Reset()
		tokens = append(tokens, raw)
		if idx := strings.IndexByte(raw, '='); idx >= 0 && idx+1 < len(raw) {
			tokens = append(tokens, raw[idx+1:])
		}
		if strings.HasPrefix(raw, "-C") && len(raw) > 2 {
			tokens = append(tokens, raw[2:])
		}
	}
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		switch {
		case inSingle:
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
		case inDouble:
			if ch == '"' {
				inDouble = false
			} else if ch == '\\' && i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
			} else {
				cur.WriteByte(ch)
			}
		case ch == '\'':
			inSingle = true
		case ch == '"':
			inDouble = true
		case ch == '\\' && i+1 < len(cmd):
			i++
			cur.WriteByte(cmd[i])
		case strings.ContainsRune(" \t\r\n;|&<>()", rune(ch)):
			flush()
		default:
			cur.WriteByte(ch)
		}
	}
	flush()
	return tokens
}

func extractPatchPaths(patch string) []string {
	var paths []string
	for line := range strings.Lines(patch) {
		trimmed := strings.TrimSpace(line)
		for _, prefix := range []string{
			"*** Update File: ",
			"*** Add File: ",
			"*** Delete File: ",
			"*** Move to: ",
		} {
			if target, ok := strings.CutPrefix(trimmed, prefix); ok && strings.TrimSpace(target) != "" {
				paths = append(paths, strings.TrimSpace(target))
			}
		}
	}
	return paths
}

func (c accessClassifier) hitsForTool(call harness.ObservedTool) ([]pathHit, error) {
	var hits []pathHit
	name := strings.ToLower(strings.TrimSpace(call.Name))
	scanDir := name == "grep" || name == "glob" || name == "find" || name == "ls"

	addPath := func(val string) {
		if h, ok := c.classifyCandidate(val, scanDir); ok {
			hits = append(hits, h)
		}
	}

	if name == "apply_patch" {
		if len(call.Input) > 0 {
			var fields map[string]any
			if err := strictjson.DecodeOpen(call.Input, &fields); err != nil {
				return nil, fmt.Errorf("malformed %s tool input: %w", call.Name, err)
			}
			for _, k := range []string{"input", "patch"} {
				if s, ok := fields[k].(string); ok {
					for _, p := range extractPatchPaths(s) {
						addPath(p)
					}
				}
			}
		}
		if call.RawInput != "" {
			for _, p := range extractPatchPaths(call.RawInput) {
				addPath(p)
			}
		}
		return hits, nil
	}

	var fields map[string]any
	if len(call.Input) > 0 {
		if err := strictjson.DecodeOpen(call.Input, &fields); err != nil {
			return nil, fmt.Errorf("malformed %s tool input: %w", call.Name, err)
		}
	}

	switch name {
	case "bash", "shell", "shell_command", "exec_command", "command_execution":
		for _, key := range []string{"command", "cmd"} {
			if s, ok := fields[key].(string); ok && s != "" {
				hits = append(hits, c.matchCommand(s)...)
			}
		}
		if len(fields) == 0 && call.RawInput != "" {
			hits = append(hits, c.matchCommand(call.RawInput)...)
		}
	case "exec":
		if call.RawInput != "" {
			hits = append(hits, c.matchCommand(call.RawInput)...)
		}
		for _, key := range []string{"code", "script", "command"} {
			if s, ok := fields[key].(string); ok && s != "" {
				hits = append(hits, c.matchCommand(s)...)
			}
		}
	default:
		for _, key := range []string{"file_path", "path", "notebook_path", "file", "dir", "directory"} {
			if s, ok := fields[key].(string); ok && s != "" {
				addPath(s)
			}
		}
		for _, key := range []string{"command", "cmd"} {
			if s, ok := fields[key].(string); ok && s != "" {
				hits = append(hits, c.matchCommand(s)...)
			}
		}
	}
	return hits, nil
}

func observedToolsFromEvents(summary events.Summary) []harness.ObservedTool {
	refused := map[string]bool{}
	for _, r := range summary.Refusals {
		if r.Request != nil {
			refused[*r.Request] = true
		}
	}
	succeeded := map[string]bool{}
	failed := map[string]bool{}
	for _, res := range summary.Results {
		if res.Request == nil || res.Status == nil {
			continue
		}
		if *res.Status == check.ResultSucceeded {
			succeeded[*res.Request] = true
		} else {
			failed[*res.Request] = true
		}
	}
	var out []harness.ObservedTool
	for _, req := range summary.Requests {
		id := ""
		if req.ID != nil {
			id = *req.ID
		}
		add := func(tool *string, raw json.RawMessage) {
			if tool == nil || *tool == "" {
				return
			}
			out = append(out, harness.ObservedTool{
				ID:        id,
				Name:      *tool,
				Input:     raw,
				Refused:   id != "" && refused[id],
				Failed:    id != "" && failed[id],
				Succeeded: id != "" && succeeded[id],
			})
		}
		add(req.Tool, req.Input)
		if req.EquivalentTool != nil && (req.Tool == nil || *req.EquivalentTool != *req.Tool || !bytes.Equal(req.EquivalentInput, req.Input)) {
			add(req.EquivalentTool, req.EquivalentInput)
		}
	}
	return out
}
