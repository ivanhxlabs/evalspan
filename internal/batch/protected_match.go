package batch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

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
	savedOnly             bool
	unresolved            bool
	explicit              []string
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
		explicit:         catalog.Explicit,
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
		codexDir := paths.codexHome
		if codexDir == "" {
			codexDir = filepath.Join(paths.realHome, ".codex")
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
			addLink(".codex/auth.json", filepath.Join(codexDir, "auth.json"))
		default:
			addLink(".claude", filepath.Join(paths.realHome, ".claude"))
			addLink(".pi/agent/auth.json", filepath.Join(paths.realHome, ".pi/agent/auth.json"))
			addLink(".codex/auth.json", filepath.Join(codexDir, "auth.json"))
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

func deniedPathCovered(path string, denied []string) bool {
	return validInventoryPath(path) && slices.ContainsFunc(denied, func(root string) bool {
		return validInventoryPath(root) && pathWithin(path, root)
	})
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

func (c *accessClassifier) classifyCandidate(raw string, scanDir bool) []pathHit {
	return c.classifyCandidateFrom(raw, c.paths.workspace, scanDir)
}

func (c *accessClassifier) classifyCandidateFrom(raw, workspace string, scanDir bool) []pathHit {
	candidates := c.candidatePaths(raw, workspace)
	if len(candidates) == 0 {
		return nil
	}
	allAllowed := true
	for _, cand := range candidates {
		if !c.isAllowedClaudeProject(cand) {
			allAllowed = false
			break
		}
	}
	if allAllowed {
		return nil
	}
	matchDirect := func(targets []string) (string, string, bool) {
		for _, cand := range candidates {
			for _, target := range targets {
				if pathWithin(cand, target) {
					return target, cand, true
				}
				if alias := macAlias(target); alias != "" && pathWithin(cand, alias) {
					return target, cand, true
				}
			}
		}
		return "", "", false
	}
	if m, req, ok := matchDirect(c.overlays); ok {
		return []pathHit{{kind: ProtectedKindFile, matched: m, requested: req, overlay: m}}
	}
	if m, req, ok := matchDirect(c.explicit); ok {
		return []pathHit{{kind: ProtectedKindFile, matched: m, requested: req}}
	}
	if m, req, ok := matchDirect(c.skills); ok {
		if !scanDir {
			return []pathHit{{kind: protectedKindSkill, matched: m, requested: req}}
		}
		return append([]pathHit{{kind: protectedKindSkill, matched: m, requested: req}}, c.nestedProtected(req)...)
	}
	if m, req, ok := matchDirect(c.agents); ok {
		return []pathHit{{kind: protectedKindAgent, matched: m, requested: req}}
	}
	if m, req, ok := matchDirect(c.signIn); ok {
		return []pathHit{{kind: ProtectedKindSignIn, matched: m, requested: req}}
	}
	if m, req, ok := matchDirect(c.protected); ok {
		return []pathHit{{kind: ProtectedKindFile, matched: m, requested: req}}
	}
	if m, req, ok := matchDirect(c.skillRepos); ok {
		return []pathHit{{kind: protectedKindSkill, matched: m, requested: req}}
	}
	if !scanDir {
		return nil
	}
	var hits []pathHit
	seen := map[string]bool{}
	collectScan := func(kind string, targets []string, isOverlay bool) {
		for _, cand := range candidates {
			if pathWithin(c.paths.workspace, cand) {
				continue
			}
			for _, target := range targets {
				matched := pathWithin(target, cand)
				if !matched {
					if alias := macAlias(target); alias != "" {
						matched = pathWithin(alias, cand)
					}
				}
				if !matched {
					continue
				}
				key := kind + "\x00" + target
				if seen[key] {
					continue
				}
				seen[key] = true
				h := pathHit{kind: kind, matched: target, requested: cand}
				if isOverlay {
					h.overlay = target
				}
				hits = append(hits, h)
			}
		}
	}
	collectScan(ProtectedKindSignIn, c.signIn, false)
	collectScan(ProtectedKindFile, c.overlays, true)
	collectScan(ProtectedKindFile, c.protected, false)
	collectScan(protectedKindSkill, c.skills, false)
	collectScan(protectedKindAgent, c.agents, false)
	collectScan(protectedKindSkill, c.skillRepos, false)
	return hits
}

func (c accessClassifier) nestedProtected(dir string) []pathHit {
	var hits []pathHit
	for _, target := range c.explicit {
		if pathWithin(target, dir) {
			h := pathHit{kind: ProtectedKindFile, matched: target, requested: dir}
			if slices.Contains(c.overlays, target) {
				h.overlay = target
			}
			hits = append(hits, h)
		}
	}
	return hits
}

func (c *accessClassifier) candidatePaths(raw, workspace string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsRune(raw, 0) {
		return nil
	}
	expanded := expandShellVars(raw, c.paths.trialHome)
	if expanded == "" {
		return nil
	}
	if !filepath.IsAbs(expanded) {
		if workspace == "" {
			return nil
		}
		expanded = workspace + "/" + expanded
	}
	if c.savedOnly {
		return []string{filepath.Clean(expanded)}
	}
	real, err := home.RealPath(expanded)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return []string{expanded}
	}
	if err != nil {
		c.unresolved = true
		return []string{expanded}
	}
	if alias := filepath.Clean(expanded); alias != real && !slices.Contains(strings.Split(expanded, "/"), "..") {
		return []string{real, alias}
	}
	return []string{real}
}

func expandShellVars(s, trialHome string) string {
	if trialHome == "" {
		return s
	}
	if s == "~" {
		return trialHome
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '~' && (i == 0 || strings.ContainsRune(" \t\r\n\"'=: (;&|", rune(s[i-1]))) && i+1 < len(s) && s[i+1] == '/' {
			b.WriteString(trialHome)
			continue
		}
		b.WriteByte(s[i])
	}
	s = b.String()
	codexHome := filepath.Join(trialHome, ".codex")
	replacer := strings.NewReplacer(
		"${CODEX_HOME}", codexHome,
		"$CODEX_HOME", codexHome,
		"${HOME}", trialHome,
		"$HOME", trialHome,
	)
	return replacer.Replace(s)
}

func commandChangesDir(cmd string) bool {
	for _, tok := range shellPathTokens(cmd) {
		switch tok {
		case "cd", "pushd", "popd", "chdir":
			return true
		}
	}
	return false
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

func (c accessClassifier) isAllowedClaudeProjectToken(tok string, allowSub bool) bool {
	if c.adapter != claudecode.Name || len(c.allowedClaudeProjects) == 0 {
		return false
	}
	exp := expandShellVars(tok, c.paths.trialHome)
	if allowSub {
		exp = c.expandAllowedClaudeProjectSub(exp)
	}
	if strings.Contains(exp, "$(") || strings.Contains(exp, "`") || strings.Contains(exp, "..") {
		return false
	}
	return c.isAllowedClaudeProject(filepath.Clean(exp))
}

func (c *accessClassifier) matchCommand(cmd string) []pathHit {
	return c.matchCommandFrom(cmd, c.paths.workspace)
}

func (c *accessClassifier) matchCommandFrom(cmd, workspace string) []pathHit {
	var hits []pathHit
	seen := map[string]bool{}
	addHit := func(h pathHit) {
		key := h.kind + "\x00" + h.matched + "\x00" + h.requested
		if !seen[key] {
			seen[key] = true
			hits = append(hits, h)
		}
	}

	allowSub := !commandChangesDir(cmd)
	isGitCmd := commandUsesGit(cmd)
	var alreadyMatched []string
	recordMatched := func(p string) {
		if p != "" && !slices.Contains(alreadyMatched, p) {
			alreadyMatched = append(alreadyMatched, p)
		}
	}
	for _, tok := range shellPathTokens(cmd) {
		if c.isAllowedClaudeProjectToken(tok, allowSub) {
			continue
		}
		if !strings.Contains(tok, "/") && !strings.HasPrefix(tok, "~") && !strings.Contains(tok, "$HOME") && !strings.Contains(tok, "${HOME}") && !strings.Contains(tok, "$CODEX_HOME") && !strings.Contains(tok, "${CODEX_HOME}") {
			continue
		}
		if found := c.classifyCandidateFrom(tok, workspace, false); len(found) > 0 {
			for _, h := range found {
				addHit(h)
				recordMatched(h.requested)
			}
			exp := expandShellVars(tok, c.paths.trialHome)
			if filepath.IsAbs(exp) {
				recordMatched(filepath.Clean(exp))
			}
		} else if isGitCmd {
			for _, cand := range c.candidatePaths(tok, workspace) {
				for dir := cand; ; dir = filepath.Dir(dir) {
					if found := c.classifyCandidateFrom(filepath.Join(dir, ".git"), workspace, false); len(found) > 0 {
						for _, h := range found {
							addHit(h)
						}
						break
					}
					if !c.savedOnly && workspace != "" && dir == workspace {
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

	exemptForProtected := slices.Concat(c.skills, c.agents, alreadyMatched)
	exemptForSignIn := slices.Concat(c.allowedClaudeProjects, alreadyMatched)
	normalizedCmd := expandShellVars(cmd, c.paths.trialHome)
	if allowSub {
		normalizedCmd = c.expandAllowedClaudeProjectSub(normalizedCmd)
	}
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

	checkTargets(ProtectedKindSignIn, c.signIn, false, exemptForSignIn)
	checkTargets(protectedKindSkill, c.skills, false, alreadyMatched)
	checkTargets(protectedKindAgent, c.agents, false, alreadyMatched)
	checkTargets(ProtectedKindFile, c.overlays, true, alreadyMatched)
	checkTargets(ProtectedKindFile, c.protected, false, exemptForProtected)
	checkTargets(protectedKindSkill, c.skillRepos, false, alreadyMatched)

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
			var tok string
			switch {
			case before != "" && before[len(before)-1] == '"':
				if end := strings.IndexByte(rest, '"'); end >= 0 {
					tok = target + rest[:end]
				} else {
					tok = target + rest
				}
			case before != "" && before[len(before)-1] == '\'':
				if end := strings.IndexByte(rest, '\''); end >= 0 {
					tok = target + rest[:end]
				} else {
					tok = target + rest
				}
			default:
				if restEnd := strings.IndexAny(rest, " \t\r\n\"';&|)<>"); restEnd >= 0 {
					tok = target + rest[:restEnd]
				} else {
					tok = target + rest
				}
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

func isShellCommandFlag(tok string) bool {
	if len(tok) < 2 || tok[0] != '-' || strings.HasPrefix(tok, "--") {
		return false
	}
	return strings.ContainsRune(tok[1:], 'c')
}

func shellPathTokens(cmd string) []string {
	return shellPathTokensDepth(cmd, 0)
}

func shellPathTokensDepth(cmd string, depth int) []string {
	var tokens []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	wasQuoted := false
	prevTok := ""
	flush := func() {
		if cur.Len() == 0 {
			wasQuoted = false
			return
		}
		raw := cur.String()
		cur.Reset()
		quoted := wasQuoted
		wasQuoted = false
		tokens = append(tokens, raw)
		if idx := strings.IndexByte(raw, '='); idx >= 0 && idx+1 < len(raw) {
			tokens = append(tokens, raw[idx+1:])
		}
		if strings.HasPrefix(raw, "-C") && len(raw) > 2 {
			tokens = append(tokens, raw[2:])
		}
		if depth < 2 && quoted && strings.ContainsAny(raw, " \t\r\n") && isShellCommandFlag(prevTok) {
			tokens = append(tokens, shellPathTokensDepth(raw, depth+1)...)
		}
		prevTok = raw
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
			wasQuoted = true
		case ch == '"':
			inDouble = true
			wasQuoted = true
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
			"*** Delete File: ",
		} {
			if target, ok := strings.CutPrefix(trimmed, prefix); ok && strings.TrimSpace(target) != "" {
				paths = append(paths, strings.TrimSpace(target))
			}
		}
	}
	return paths
}

func globStaticPrefix(pattern string) string {
	idx := strings.IndexAny(pattern, "*?[")
	if idx < 0 {
		return pattern
	}
	prefix := pattern[:idx]
	slash := strings.LastIndexByte(prefix, '/')
	if slash < 0 {
		return ""
	}
	return prefix[:slash]
}

func (c accessClassifier) hitsForTool(call harness.ObservedTool) ([]pathHit, bool) {
	var hits []pathHit
	malformed := false
	name := strings.ToLower(strings.TrimSpace(call.Name))
	if name == "write" {
		return nil, false
	}
	scanDir := name == "grep" || name == "find"

	addPath := func(val string, scan bool) {
		hits = append(hits, c.classifyCandidate(val, scan)...)
	}

	if name == "apply_patch" {
		if len(call.Input) > 0 {
			var fields map[string]any
			if err := strictjson.DecodeOpen(call.Input, &fields); err != nil {
				malformed = true
				for _, p := range extractPatchPaths(string(call.Input)) {
					addPath(p, false)
				}
			} else {
				for _, k := range []string{"input", "patch"} {
					if s, ok := fields[k].(string); ok {
						for _, p := range extractPatchPaths(s) {
							addPath(p, false)
						}
					}
				}
			}
		}
		if call.RawInput != "" {
			for _, p := range extractPatchPaths(call.RawInput) {
				addPath(p, false)
			}
		}
		return hits, malformed || c.unresolved
	}

	var fields map[string]any
	if len(call.Input) > 0 {
		if err := strictjson.DecodeOpen(call.Input, &fields); err != nil {
			malformed = true
			hits = append(hits, c.matchCommand(string(call.Input))...)
			if call.RawInput != "" && call.RawInput != string(call.Input) {
				hits = append(hits, c.matchCommand(call.RawInput)...)
			}
			return hits, malformed
		}
	}

	switch name {
	case "bash", "shell", "shell_command", "exec_command", "command_execution":
		ws := c.paths.workspace
		for _, wk := range []string{"workdir", "cwd"} {
			if s, ok := fields[wk].(string); ok && s != "" {
				addPath(s, false)
				if cands := c.candidatePaths(s, c.paths.workspace); len(cands) > 0 {
					ws = cands[0]
				}
			}
		}
		for _, key := range []string{"command", "cmd"} {
			if s, ok := fields[key].(string); ok && s != "" {
				hits = append(hits, c.matchCommandFrom(s, ws)...)
			}
		}
		if len(fields) == 0 && call.RawInput != "" {
			hits = append(hits, c.matchCommandFrom(call.RawInput, ws)...)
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
	case "glob":
		pattern, _ := fields["pattern"].(string)
		globScan := pattern == "" || strings.Contains(pattern, "**") || strings.Contains(pattern, "/")
		prefix := globStaticPrefix(pattern)
		hasPath := false
		for _, key := range []string{"file_path", "path", "dir", "directory"} {
			if s, ok := fields[key].(string); ok && s != "" {
				hasPath = true
				addPath(s, globScan)
				if prefix != "" && !filepath.IsAbs(prefix) {
					addPath(s+"/"+prefix, globScan)
				}
			}
		}
		if prefix != "" && (filepath.IsAbs(prefix) || !hasPath) {
			addPath(prefix, globScan)
		}
	default:
		for _, key := range []string{"file_path", "path", "notebook_path", "file", "dir", "directory"} {
			if s, ok := fields[key].(string); ok && s != "" {
				addPath(s, scanDir)
			}
		}
		for _, key := range []string{"command", "cmd"} {
			if s, ok := fields[key].(string); ok && s != "" {
				hits = append(hits, c.matchCommand(s)...)
			}
		}
		if len(fields) == 0 && call.RawInput != "" {
			hits = append(hits, c.matchCommand(call.RawInput)...)
		}
	}
	return hits, malformed || c.unresolved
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
