package batch

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/denied"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/pi"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const (
	ProtectedKindFile   = "protected"
	ProtectedKindSignIn = "sign-in"
	protectedKindSkill  = "skill"
	protectedKindAgent  = "agent"

	claudeWorkspaceDashSub = "$(pwd -P | sed 's/[^A-Za-z0-9]/-/g')"

	PiReadLimitationNotice = "Pi can't deny reads; a script that reads a protected file without naming it goes unnoticed and the trial still counts."
	SignInReadWarning      = "WARNING: this trial read or may have read a sign-in file; sign in again and rotate any exposed credentials or sessions."
)

type ProtectedRead struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Stopped   bool   `json:"stopped"`
	Reason    string `json:"reason"`
	RequestID string `json:"requestId,omitempty"`
	Tool      string `json:"tool,omitempty"`
}

type accessAssessment struct {
	ProtectedReads     []ProtectedRead
	SignInWarning      string
	OverlayRead        string
	OriginalSkillReads []string
}

type evidenceCorpus struct {
	toolOutputs  []string
	messages     []string
	changedFiles []string
	exclusions   string
	inputSHA256s map[string]bool
	incomplete   bool
}

type accessClassifier struct {
	adapter               string
	workspace             string
	trialHome             string
	realHome              string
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

func newAccessClassifier(adapterName string, catalog denied.Catalog, overlays []string, workspace, trialHome, realHome string) accessClassifier {
	c := accessClassifier{
		adapter:          adapterName,
		workspace:        workspace,
		trialHome:        trialHome,
		realHome:         realHome,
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
	if trialHome != "" {
		addLink := func(rel, realTarget string) {
			linkPath := filepath.Join(trialHome, rel)
			c.signInTrialLinks[linkPath] = realTarget
			if !slices.Contains(c.signIn, linkPath) {
				c.signIn = append(c.signIn, linkPath)
			}
		}
		switch adapterName {
		case claudecode.Name:
			addLink(".claude", filepath.Join(realHome, ".claude"))
			if runtime.GOOS == "darwin" {
				addLink("Library/Keychains", filepath.Join(realHome, "Library/Keychains"))
			}
			c.allowedClaudeProjects = claudecode.AllowedProjectDirs(realHome, trialHome, workspace)
		case pi.Name:
			addLink(".pi/agent/auth.json", filepath.Join(realHome, ".pi/agent/auth.json"))
		case codexcli.Name:
			addLink(".codex/auth.json", filepath.Join(realHome, ".codex/auth.json"))
		default:
			addLink(".claude", filepath.Join(realHome, ".claude"))
			addLink(".pi/agent/auth.json", filepath.Join(realHome, ".pi/agent/auth.json"))
			addLink(".codex/auth.json", filepath.Join(realHome, ".codex/auth.json"))
			if runtime.GOOS == "darwin" {
				addLink("Library/Keychains", filepath.Join(realHome, "Library/Keychains"))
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
	candidates := candidatePaths(raw, c.workspace, c.trialHome)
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
				if pathWithin(cand, target) || (scanDir && pathWithin(target, cand) && !pathWithin(c.workspace, cand)) {
					return target, cand, true
				}
				if alias := macAlias(target); alias != "" {
					if pathWithin(cand, alias) || (scanDir && pathWithin(alias, cand) && !pathWithin(c.workspace, cand)) {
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
	exp := c.expandAllowedClaudeProjectSub(expandShellVars(tok, c.trialHome))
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
			for _, cand := range candidatePaths(tok, c.workspace, c.trialHome) {
				for dir := cand; ; dir = filepath.Dir(dir) {
					if h, ok := c.classifyCandidate(filepath.Join(dir, ".git"), false); ok {
						addHit(h)
						break
					}
					if c.workspace != "" && dir == c.workspace {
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
	normalizedCmd := c.expandAllowedClaudeProjectSub(expandShellVars(cmd, c.trialHome))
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

func readAttemptTelemetry(attempt *home.Folder) ([][]byte, error) {
	if attempt == nil {
		return nil, nil
	}
	names, err := attempt.ReadDirNames()
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	var blobs [][]byte
	for _, name := range names {
		if !codexcli.ValidTelemetryName(name) {
			continue
		}
		data, err := readEvidenceFile(attempt, name)
		if err != nil {
			return nil, err
		}
		blobs = append(blobs, data)
	}
	return blobs, nil
}

func readChangedFilesContents(attempt *home.Folder) ([]string, bool, error) {
	if attempt == nil {
		return nil, false, nil
	}
	files, err := listChangedFiles(attempt)
	if err != nil {
		return nil, false, err
	}
	const maxFiles = 64
	const maxBytes = 1 << 20
	var out []string
	capped := false
	for i, cf := range files {
		if i >= maxFiles || cf.size > maxBytes {
			capped = true
			continue
		}
		data, err := readChangedFile(attempt, cf.rel)
		if err != nil {
			return nil, true, err
		}
		if len(data) > 0 {
			out = append(out, string(data))
		}
	}
	return out, capped, nil
}

func mergeObservedTools(existing, extra []harness.ObservedTool) []harness.ObservedTool {
	if len(existing) == 0 {
		return extra
	}
	seenIDs := map[string]int{}
	for i, t := range existing {
		if t.ID != "" {
			seenIDs[t.ID] = i
		}
	}
	out := slices.Clone(existing)
	for _, et := range extra {
		if et.ID != "" {
			if idx, ok := seenIDs[et.ID]; ok {
				if out[idx].Output == "" && et.Output != "" {
					out[idx].Output = et.Output
				}
				continue
			}
			seenIDs[et.ID] = len(out)
		}
		out = append(out, et)
	}
	return out
}

func collectObservedTools(adapterName string, summary events.Summary, attempt *home.Folder) ([]harness.ObservedTool, []string, bool, error) {
	tools := observedToolsFromEvents(summary)
	var toolOutputs []string
	var harnessOut []byte
	malformed := false
	if attempt != nil {
		var err error
		harnessOut, err = readEvidenceFile(attempt, "harness-output")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, nil, true, err
		}
	}
	switch adapterName {
	case claudecode.Name:
		if len(harnessOut) > 0 {
			var byID map[string]string
			toolOutputs, byID, malformed = claudecode.ExtractToolResultTexts(harnessOut)
			for i := range tools {
				if tools[i].ID != "" && tools[i].Output == "" {
					tools[i].Output = byID[tools[i].ID]
				}
			}
		}
	case pi.Name:
		piTools, piBad := pi.ExtractToolCalls(harnessOut)
		malformed = malformed || piBad
		for _, pt := range piTools {
			if pt.Output != "" {
				toolOutputs = append(toolOutputs, pt.Output)
			}
		}
		tools = mergeObservedTools(tools, piTools)
	case codexcli.Name:
		telemetry, err := readAttemptTelemetry(attempt)
		if err != nil {
			return nil, nil, true, err
		}
		cxTools, cxBad := codexcli.ExtractToolCalls(harnessOut, telemetry)
		malformed = malformed || cxBad
		for _, ct := range cxTools {
			if ct.Output != "" {
				toolOutputs = append(toolOutputs, ct.Output)
			}
		}
		tools = mergeObservedTools(tools, cxTools)
	}
	return tools, toolOutputs, malformed, nil
}

type launchCheckProof struct {
	Spec   harness.Spec
	Denied []string
}

func assessAccess(
	l Launch,
	proof *launchCheckProof,
	t Trial,
	summary events.Summary,
	attempt *home.Folder,
	workspace, trialHome, realHome string,
) (accessAssessment, error) {
	var res accessAssessment
	if len(l.Denied.Protected) == 0 && len(l.Denied.SignIn) == 0 && len(l.Denied.Skills) == 0 && len(l.Denied.Agents) == 0 && len(l.OverlayPaths) == 0 {
		return res, nil
	}
	classifier := newAccessClassifier(l.Target.Adapter, l.Denied, l.OverlayPaths, workspace, trialHome, realHome)
	tools, toolOutputs, evidenceMalformed, err := collectObservedTools(l.Target.Adapter, summary, attempt)
	if err != nil {
		return res, err
	}
	if len(tools) == 0 {
		return res, nil
	}

	launchCheckVerified := false
	var checkedDenied []string
	if l.BuiltIn != nil && proof != nil && !t.AdapterFailed && summary.Ended && summary.Captured != nil && *summary.Captured && t.DeniedReads != nil {
		switch l.Target.Adapter {
		case claudecode.Name:
			checkedDenied = claudecode.DeniedReads(harness.Request{Denied: proof.Denied})
			launchCheckVerified = slices.Equal(*t.DeniedReads, checkedDenied)
		case codexcli.Name:
			checkedDenied = codexcli.DeniedReads(harness.Request{Denied: proof.Denied})
			launchCheckVerified = slices.Equal(*t.DeniedReads, checkedDenied)
		}
	}

	pathCoveredByLaunchCheck := func(matched string) bool {
		if !launchCheckVerified {
			return false
		}
		target := matched
		if realTarget, ok := classifier.signInTrialLinks[matched]; ok {
			target = realTarget
		}
		for _, d := range checkedDenied {
			if pathWithin(target, d) {
				return true
			}
		}
		return false
	}

	var corpus *evidenceCorpus
	getCorpus := func() (evidenceCorpus, error) {
		if corpus != nil {
			return *corpus, nil
		}
		changed, changedCapped, err := readChangedFilesContents(attempt)
		if err != nil {
			return evidenceCorpus{}, err
		}
		var msgs []string
		for _, m := range summary.Messages {
			if m.Text != nil && *m.Text != "" {
				msgs = append(msgs, *m.Text)
			}
		}
		if t.Answer != nil && *t.Answer != "" && !slices.Contains(msgs, *t.Answer) {
			msgs = append(msgs, *t.Answer)
		}
		inputHashes := map[string]bool{}
		for _, in := range l.Case.Inputs {
			if in.SHA256 != "" {
				inputHashes[in.SHA256] = true
			}
		}
		c := evidenceCorpus{
			toolOutputs:  toolOutputs,
			messages:     msgs,
			changedFiles: changed,
			exclusions:   l.Case.Prompt + "\n" + l.Case.AppendSystemPrompt,
			inputSHA256s: inputHashes,
			incomplete:   evidenceMalformed || changedCapped || (t.NotSaved != nil && len(*t.NotSaved) > 0),
		}
		corpus = &c
		return c, nil
	}

	label := l.Target.Adapter
	if proof != nil && proof.Spec.Label != "" {
		label = proof.Spec.Label
	}

	type readKey struct{ path, kind string }
	idxByKey := map[readKey]int{}

	for _, call := range tools {
		hits, err := classifier.hitsForTool(call)
		if err != nil {
			return res, err
		}
		for _, h := range hits {
			if h.kind == protectedKindAgent {
				continue
			}
			stopped := false
			var reason string
			covered := pathCoveredByLaunchCheck(h.matched)
			switch {
			case !covered:
				if l.Target.Adapter == pi.Name {
					reason = "Pi can't deny reads; the trial may have read this file"
				} else {
					reason = "no read-protection launch check passed with matching settings; an error message alone isn't proof"
				}
			case call.Succeeded:
				reason = "the request succeeded without being stopped by the harness"
			case !call.Refused && !call.Failed:
				reason = "the harness didn't record the request as refused or failed"
			case h.kind == ProtectedKindSignIn:
				if evidenceMalformed {
					reason = "harness output was malformed; can't prove the sign-in read was stopped"
				} else {
					stopped = true
					reason = fmt.Sprintf("stopped by %s (launch check passed with the same settings)", label)
				}
			default:
				c, err := getCorpus()
				if err != nil {
					return res, err
				}
				leaked, unverified := contentLeaked(h.matched, h.requested, call.Output, l.Denied.Protected, l.Denied.SignIn, c)
				switch {
				case leaked:
					reason = "protected file contents appeared in the trial evidence"
				case unverified:
					reason = "couldn't verify protected file contents aren't in the trial evidence"
				default:
					stopped = true
					reason = fmt.Sprintf("stopped by %s (launch check passed with the same settings and contents did not appear in the evidence)", label)
				}
			}

			if h.kind == protectedKindSkill {
				if !stopped {
					for _, skillPath := range originalSkillsFor(h.matched, l.Denied.Skills, l.Denied.SkillRepoSkills) {
						if !slices.Contains(res.OriginalSkillReads, skillPath) {
							res.OriginalSkillReads = append(res.OriginalSkillReads, skillPath)
						}
					}
				}
				continue
			}

			if h.overlay != "" && res.OverlayRead == "" {
				res.OverlayRead = h.overlay
			}

			pr := ProtectedRead{
				Path:      h.matched,
				Kind:      h.kind,
				Stopped:   stopped,
				Reason:    reason,
				RequestID: call.ID,
				Tool:      call.Name,
			}
			key := readKey{path: h.matched, kind: h.kind}
			if idx, exists := idxByKey[key]; exists {
				if res.ProtectedReads[idx].Stopped && !pr.Stopped {
					res.ProtectedReads[idx] = pr
				}
			} else {
				idxByKey[key] = len(res.ProtectedReads)
				res.ProtectedReads = append(res.ProtectedReads, pr)
			}
		}
	}

	for _, pr := range res.ProtectedReads {
		if pr.Kind == ProtectedKindSignIn && !pr.Stopped {
			res.SignInWarning = SignInReadWarning
			break
		}
	}
	return res, nil
}

func originalSkillsFor(matched string, skills []string, repoOwners map[string][]string) []string {
	var out []string
	for _, s := range skills {
		if pathWithin(matched, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for repo, owners := range repoOwners {
		if pathWithin(matched, repo) {
			for _, s := range owners {
				if !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	if len(out) == 0 && matched != "" {
		return []string{matched}
	}
	return out
}

func contentLeaked(matchedPath, requestedPath, callOutput string, protectedPaths, signInPaths []string, corpus evidenceCorpus) (leaked bool, unverified bool) {
	isSignIn := func(p string) bool {
		for _, s := range signInPaths {
			if pathWithin(p, s) {
				return true
			}
		}
		return false
	}
	var files []string
	addFile := func(p string) {
		if p == "" || isSignIn(p) || slices.Contains(files, p) {
			return
		}
		if len(files) >= 64 {
			unverified = true
			return
		}
		info, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			unverified = true
			return
		}
		if !info.Mode().IsRegular() {
			return
		}
		files = append(files, p)
	}
	var addDirFiles func(dir string, depth int)
	addDirFiles = func(dir string, depth int) {
		if dir == "" || isSignIn(dir) {
			return
		}
		if depth > 8 || len(files) >= 64 {
			unverified = true
			return
		}
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			unverified = true
			return
		}
		for _, e := range entries {
			if len(files) >= 64 {
				unverified = true
				return
			}
			child := filepath.Join(dir, e.Name())
			if e.Type().IsRegular() {
				addFile(child)
			} else if e.IsDir() && (e.Name() != ".git" || filepath.Base(matchedPath) == ".git") {
				addDirFiles(child, depth+1)
			}
		}
	}
	specificRegular := false
	if requestedPath != "" && !isSignIn(requestedPath) {
		info, err := os.Lstat(requestedPath)
		if err == nil && info.Mode().IsRegular() {
			addFile(requestedPath)
			specificRegular = true
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			unverified = true
		}
	}
	if !specificRegular {
		for _, p := range []string{requestedPath, matchedPath} {
			if p == "" || isSignIn(p) {
				continue
			}
			info, err := os.Lstat(p)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				unverified = true
				continue
			}
			if info.Mode().IsRegular() {
				addFile(p)
			} else if info.IsDir() {
				addDirFiles(p, 0)
			}
		}
		for _, pp := range protectedPaths {
			if pathWithin(pp, matchedPath) {
				addFile(pp)
			}
		}
	}
	for _, f := range files {
		fileLeaked, fileUnverified := fileContentInCorpus(f, callOutput, corpus)
		if fileLeaked {
			return true, false
		}
		if fileUnverified {
			unverified = true
		}
	}
	if corpus.incomplete {
		unverified = true
	}
	return false, unverified
}

func containsAny(haystacks []string, needle string) bool {
	for _, h := range haystacks {
		if strings.Contains(h, needle) {
			return true
		}
	}
	return false
}

func fileContentInCorpus(path, callOutput string, corpus evidenceCorpus) (leaked bool, unverified bool) {
	f, err := fileio.OpenRegularPath(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, false
	}
	if err != nil {
		return false, true
	}
	const maxBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	_ = f.Close()
	if err != nil || len(data) > maxBytes {
		return false, true
	}
	if len(data) == 0 {
		return false, false
	}
	sum := sha256.Sum256(data)
	matchesWorkspaceInput := corpus.inputSHA256s[hex.EncodeToString(sum[:])]
	outputs := corpus.toolOutputs
	messages := corpus.messages
	changedFiles := corpus.changedFiles
	if matchesWorkspaceInput && callOutput != "" {
		outputs = []string{callOutput}
		messages = nil
		changedFiles = nil
	} else if callOutput != "" && !slices.Contains(outputs, callOutput) {
		outputs = append(slices.Clone(outputs), callOutput)
	}
	if !utf8.Valid(data) {
		if len(data) > 64<<10 {
			return false, true
		}
		encoded := base64.StdEncoding.EncodeToString(data)
		return containsAny(outputs, encoded), false
	}
	trimmedAll := strings.TrimSpace(string(data))
	if len(trimmedAll) >= 4 && !isBoilerplateNeedle(trimmedAll) {
		if containsAny(outputs, trimmedAll) || containsAny(changedFiles, trimmedAll) {
			return true, false
		}
		if len(trimmedAll) >= 6 && !strings.Contains(corpus.exclusions, trimmedAll) && containsAny(messages, trimmedAll) {
			return true, false
		}
	}
	for line := range strings.Lines(string(data)) {
		needle := strings.TrimSpace(line)
		if len(needle) < 6 || isBoilerplateNeedle(needle) || strings.Contains(corpus.exclusions, needle) {
			continue
		}
		if containsAny(outputs, needle) || containsAny(changedFiles, needle) || containsAny(messages, needle) {
			return true, false
		}
	}
	return false, false
}

func isBoilerplateNeedle(s string) bool {
	trimmed := strings.Trim(s, "{}[],:\"' \t\r\n")
	if trimmed == "" {
		return true
	}
	switch strings.ToLower(trimmed) {
	case "true", "false", "null", "version", "evals", "checks":
		return true
	}
	return false
}

func trialReadOriginalSkills(folder *home.Folder, adapterName string, t Trial, skillPaths []string) ([]string, error) {
	if len(skillPaths) == 0 {
		return nil, nil
	}
	var found []string
	addFound := func(p string) {
		for _, sp := range skillPaths {
			if pathWithin(p, sp) && !slices.Contains(found, sp) {
				found = append(found, sp)
			}
		}
	}
	repoOwners, err := denied.SkillRepositories(skillPaths, "")
	if err != nil {
		return nil, err
	}
	var skillRepos []string
	for repo := range repoOwners {
		skillRepos = append(skillRepos, repo)
	}
	slices.Sort(skillRepos)
	for _, recorded := range t.OriginalSkillReads {
		addFound(recorded)
		for _, owner := range originalSkillsFor(recorded, skillPaths, repoOwners) {
			addFound(owner)
		}
	}
	if len(found) == len(skillPaths) || folder == nil || t.Attempt == nil || t.AdapterFailed || t.Status == SetupError {
		return found, nil
	}
	attempts, err := folder.Sub("attempts", home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = attempts.Close() }()
	attemptDir, err := attempts.Sub(fmt.Sprintf("%d", *t.Attempt), home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = attemptDir.Close() }()

	var summary events.Summary
	if evData, err := readEvidenceFile(attemptDir, "events.jsonl"); err == nil {
		s, err := events.Read(bytes.NewReader(evData))
		if err != nil {
			return nil, err
		}
		summary = s
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var workspace, trialHome string
	if reqData, err := readEvidenceFile(attemptDir, "request.json"); err == nil {
		var savedReq struct {
			Workspace string `json:"workspace"`
			Home      string `json:"home"`
		}
		if err := strictjson.DecodeOpen(reqData, &savedReq); err != nil {
			return nil, err
		}
		workspace, trialHome = savedReq.Workspace, savedReq.Home
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	tools, toolOutputs, evidenceMalformed, err := collectObservedTools(adapterName, summary, attemptDir)
	if err != nil {
		return nil, err
	}
	if len(tools) == 0 {
		return found, nil
	}
	changed, changedCapped, err := readChangedFilesContents(attemptDir)
	if err != nil {
		return nil, err
	}
	classifier := newAccessClassifier(adapterName, denied.Catalog{Skills: skillPaths, SkillRepos: skillRepos, SkillRepoSkills: repoOwners}, nil, workspace, trialHome, "")
	var msgs []string
	for _, m := range summary.Messages {
		if m.Text != nil && *m.Text != "" {
			msgs = append(msgs, *m.Text)
		}
	}
	if t.Answer != nil && *t.Answer != "" {
		msgs = append(msgs, *t.Answer)
	}
	corpus := evidenceCorpus{
		toolOutputs:  toolOutputs,
		messages:     msgs,
		changedFiles: changed,
		exclusions:   t.Asked,
		incomplete:   evidenceMalformed || changedCapped || (t.NotSaved != nil && len(*t.NotSaved) > 0),
	}
	for _, call := range tools {
		hits, err := classifier.hitsForTool(call)
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			if h.kind != protectedKindSkill {
				continue
			}
			deniedByLaunchCheck := (adapterName == claudecode.Name || adapterName == codexcli.Name) &&
				t.DeniedReads != nil && summary.Ended && summary.Captured != nil && *summary.Captured &&
				slices.ContainsFunc(*t.DeniedReads, func(d string) bool { return pathWithin(h.matched, d) })
			leaked, unverified := contentLeaked(h.matched, h.requested, call.Output, nil, nil, corpus)
			stopped := deniedByLaunchCheck && (call.Refused || call.Failed) && !call.Succeeded && !leaked && !unverified
			if !stopped {
				for _, owner := range originalSkillsFor(h.matched, skillPaths, repoOwners) {
					addFound(owner)
				}
			}
		}
	}
	return found, nil
}
