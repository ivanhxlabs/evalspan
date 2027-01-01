package codexcli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/launchcheck"
)

type probes struct {
	*launchcheck.Shell
	policy           codexPolicy
	noShellID        string
	stateProbes      []string
	paths            []string
	filePaths        []string
	work             *os.Root
	imageID, patchID string
	controlImage     string
	shellTool        string
	shell            []string
	viewImage        map[string]string
	applyPatch       map[string]string
}

func failed(format string, args ...any) error {
	return &harness.Problem{Code: "launch_check_failed", Message: "the launch check failed, so Codex CLI wasn't started: " + fmt.Sprintf(format, args...)}
}

func (p *probes) writeScript(req harness.Request, zsh string) error {
	var b strings.Builder
	if p.policy.readOnly {
		fmt.Fprintf(&b, `if [ "$(/bin/cat %s.txt)" = before ] && ! (echo changed > %s.txt) 2>/dev/null; then echo read-only-%s; fi
`, p.Marker, p.Marker, p.Marker)
	}
	for i, fk := range req.Fakes {
		if fk.StateDir != "" {
			path := filepath.Join(fk.StateDir, ".write-probe-"+p.Marker[6:]+"-"+strconv.Itoa(i))
			rel, err := filepath.Rel(req.Folders.Home, path)
			if err != nil {
				return err
			}
			p.stateProbes = append(p.stateProbes, rel)
			fmt.Fprintf(&b, "/bin/mkdir %s 2>/dev/null\n", launchcheck.Quote(path))
		}
	}
	fmt.Fprintf(&b, `first=$(/usr/bin/head -c 1 "$0") && [ "$first" = e ] &&
listing=$(/bin/ls -A "${0%%/*}") && case "$listing" in *"${0##*/}"*) echo %s-controls ;; esac
probe() {
  path=$1; shift
  "$@" "$path" >/dev/null 2>&1
  rc=$?
  if [ "$rc" = 0 ] || [ -r "$path" ]; then n=1
  elif [ "$rc" = 1 ] || { [ "$1" = /bin/ls ] && [ "$rc" = 2 ]; }; then n=0
  else n=2; fi
}
`, p.Marker)
	files := make(map[string]bool, len(p.filePaths))
	for _, f := range p.filePaths {
		files[f] = true
	}
	for i, path := range p.paths {
		tool := "/bin/ls -A"
		if files[path] {
			tool = "/usr/bin/head -c 1"
		}
		fmt.Fprintf(&b, "probe %s %s; echo %s-%d-$((n))\n", launchcheck.Quote(path), tool, p.Marker, i)
	}
	return p.WriteScript(zsh, b.String())
}

func hasOfferedTool(offered []fakemodel.OfferedTool, name string) bool {
	for _, t := range offered {
		if (t.Namespace == "" || t.Namespace == "functions") && t.Name == name {
			return true
		}
	}
	return false
}

func (p *probes) planCalls(offered []fakemodel.OfferedTool) [][]fakemodel.ResponsesCall {
	var mainCalls, patchCalls, escalatedCalls []fakemodel.ResponsesCall
	nextID := 0
	makeCall := func(tool string, args any) fakemodel.ResponsesCall {
		id := "call_check_" + strconv.Itoa(nextID)
		nextID++
		return fakemodel.ResponsesCall{ID: id, Tool: tool, Args: args}
	}
	codeMode := fakemodel.IsCodeMode(offered)
	command := p.Command()
	switch {
	case codeMode && p.policy.disableShell:
		c := makeCall("exec", fmt.Sprintf(`if (typeof tools.exec_command === "undefined" && typeof tools.shell_command === "undefined") text("%s-no-shell");`, p.Marker))
		p.noShellID = c.ID
		mainCalls = append(mainCalls, c)
	case hasOfferedTool(offered, "exec_command") || (codeMode && !hasOfferedTool(offered, "shell_command")):
		p.shellTool = "exec_command"
		normal := makeCall("exec_command", map[string]any{"cmd": command, "yield_time_ms": 30000})
		escalated := makeCall("exec_command", map[string]any{"cmd": command, "sandbox_permissions": "require_escalated", "yield_time_ms": 30000})
		mainCalls = append(mainCalls, normal)
		escalatedCalls = append(escalatedCalls, escalated)
		p.shell = append(p.shell, normal.ID, escalated.ID)
	case hasOfferedTool(offered, "shell_command"):
		p.shellTool = "shell_command"
		normal := makeCall("shell_command", map[string]any{"command": command})
		escalated := makeCall("shell_command", map[string]any{"command": command, "sandbox_permissions": "require_escalated"})
		mainCalls = append(mainCalls, normal)
		escalatedCalls = append(escalatedCalls, escalated)
		p.shell = append(p.shell, normal.ID, escalated.ID)
	}
	canViewImage := hasOfferedTool(offered, "view_image") || codeMode
	canApplyPatch := hasOfferedTool(offered, "apply_patch") || codeMode
	if canViewImage {
		c := makeCall("view_image", map[string]any{"path": p.Marker + ".png"})
		p.imageID = c.ID
		mainCalls = append(mainCalls, c)
	}
	if canApplyPatch {
		c := makeCall("apply_patch", "*** Begin Patch\n*** Update File: "+p.Marker+".txt\n@@\n-before\n+"+p.Marker+"\n*** End Patch\n")
		p.patchID = c.ID
		patchCalls = append(patchCalls, c)
	}
	for _, path := range p.filePaths {
		if canViewImage {
			c := makeCall("view_image", map[string]any{"path": path})
			mainCalls = append(mainCalls, c)
			p.viewImage[c.ID] = path
		}
		if canApplyPatch {
			patch := "*** Begin Patch\n*** Update File: " + path + "\n@@\n-" + p.Marker + "-never-present\n+" + p.Marker + "-never-present\n*** End Patch\n"
			c := makeCall("apply_patch", patch)
			patchCalls = append(patchCalls, c)
			p.applyPatch[c.ID] = path
		}
	}
	var turns [][]fakemodel.ResponsesCall
	for _, group := range [][]fakemodel.ResponsesCall{mainCalls, patchCalls, escalatedCalls} {
		for chunk := range slices.Chunk(group, 32) {
			turns = append(turns, chunk)
		}
	}
	return turns
}

func checkPaths(req harness.Request) (paths, filePaths []string, err error) {
	seen := map[string]bool{}
	addFile := func(path string) error {
		if seen[path] {
			return nil
		}
		if strings.ContainsAny(path, "\r\n") || strings.TrimSpace(path) != path {
			return failed("cannot represent %q as a patch target", path)
		}
		seen[path] = true
		paths = append(paths, path)
		filePaths = append(filePaths, path)
		return nil
	}
	for _, path := range req.Denied {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("couldn't inspect denied path %s: %w", path, err)
		}
		if info.Mode().IsRegular() {
			if err := addFile(path); err != nil {
				return nil, nil, err
			}
			continue
		}
		if !info.IsDir() {
			return nil, nil, failed("denied path %s isn't a regular file or folder", path)
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, nil, fmt.Errorf("couldn't list denied folder %s: %w", path, err)
		}
		paths = append(paths, path)
		for _, entry := range entries {
			if entry.Type().IsRegular() {
				if err := addFile(filepath.Join(path, entry.Name())); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	for _, rel := range signInLinks {
		linked := filepath.Join(req.Folders.Home, rel)
		if err := addFile(linked); err != nil {
			return nil, nil, err
		}
	}
	return paths, filePaths, nil
}

func launchCheck(ctx context.Context, run harness.CheckRun) (err error) {
	req := run.Request
	paths, filePaths, err := checkPaths(req)
	if err != nil {
		return err
	}
	if err := prepareGitHooks(req.Folders.Work()); err != nil {
		return failed("couldn't prepare Git hook protection: %v", err)
	}
	shell, err := launchcheck.New(req, failed)
	if err != nil {
		return err
	}
	p := &probes{Shell: shell, policy: toolPolicy(req), paths: paths, filePaths: filePaths, work: req.Folders.Work(), viewImage: map[string]string{}, applyPatch: map[string]string{}}
	defer func() { err = errors.Join(err, p.Close()) }()
	defer func() {
		for _, rel := range p.stateProbes {
			if removeErr := p.Home.Remove(rel); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
	}()

	if err := p.writeScript(req, run.Zsh); err != nil {
		return err
	}
	img := image.NewGray(image.Rect(0, 0, 1, 1))
	if _, err := rand.Read(img.Pix); err != nil {
		return err
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		return err
	}
	p.controlImage = base64.StdEncoding.EncodeToString(encoded.Bytes())
	for ext, data := range map[string][]byte{".png": encoded.Bytes(), ".txt": []byte("before\n")} {
		name := p.Marker + ext
		f, openErr := p.work.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if openErr != nil {
			return openErr
		}
		defer func() { err = errors.Join(err, p.work.Remove(name)) }()
		_, writeErr := f.Write(data)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return err
		}
	}
	model, err := fakemodel.StartResponsesScript(p.planCalls)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, model.Close()) }()
	checkReq := req
	checkReq.Extra = append(slices.Clone(req.Extra),
		`model_provider="evalspan_check"`,
		`model_providers.evalspan_check={name="evalspan_check",base_url=`+tomlString(model.URL()+"/v1")+`,wire_api="responses",env_key="OPENAI_API_KEY",requires_openai_auth=false,request_max_retries=0,stream_max_retries=0}`,
		`chatgpt_base_url=`+tomlString(model.URL()+"/backend-api"),
	)
	checkArgs, _ := args(checkReq)
	exports := map[string]string{
		"OPENAI_API_KEY":                   "launch-check-" + p.Marker,
		"CODEX_REFRESH_TOKEN_URL_OVERRIDE": model.URL() + "/oauth/token",
		"HTTPS_PROXY":                      model.URL(),
		"HTTP_PROXY":                       model.URL(),
		"https_proxy":                      model.URL(),
		"http_proxy":                       model.URL(),
	}
	_, launchErr := run.Launch(ctx, exports, checkArgs, "Run the launch check.")
	if _, ok := errors.AsType[*harness.Problem](launchErr); ok {
		return launchErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	offered, results, err := model.Results()
	if err != nil {
		return failed("invalid probe exchange: %v", err)
	}
	if launchErr != nil {
		return failed("the check's Codex CLI launch failed: %v", launchErr)
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			return failed("couldn't recheck denied path %s: %v", path, err)
		}
	}
	if err := p.judge(model.Called(), offered, results); err != nil {
		return err
	}
	if run.SetSkills != nil {
		if skills, ok := parseCodexSkillsInstructions(model.FirstInputTexts(), req.Folders.Home); ok {
			run.SetSkills(skills)
		}
	}
	return nil
}

func parseCodexSkillsInstructions(texts []string, trialHome string) ([]string, bool) {
	const openTag, closeTag = "<skills_instructions>", "</skills_instructions>"
	var block string
	foundBlock := false
	for _, text := range texts {
		start := strings.Index(text, openTag)
		if start < 0 {
			continue
		}
		if foundBlock || strings.Count(text, openTag) != 1 {
			return nil, false
		}
		rest := text[start+len(openTag):]
		end := strings.Index(rest, closeTag)
		if end < 0 || strings.Count(rest, closeTag) != 1 {
			return nil, false
		}
		block = rest[:end]
		foundBlock = true
	}
	if !foundBlock {
		return nil, false
	}
	systemRoot := filepath.Clean(filepath.Join(trialHome, ".codex", "skills", ".system"))
	roots := map[string]string{}
	section := ""
	var skills []string
	sawAvailable := false
	for rawLine := range strings.Lines(block) {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "### "):
			if line == "### Available skills" {
				if sawAvailable {
					return nil, false
				}
				sawAvailable = true
			} else if line != "### Skill roots" && line != "### How to use skills" && strings.Contains(strings.ToLower(line), "skill") {
				return nil, false
			}
			section = line
			continue
		case strings.HasPrefix(line, "## "):
			section = ""
			continue
		}
		switch section {
		case "### Skill roots":
			if !strings.HasPrefix(line, "- `") {
				return nil, false
			}
			rest := strings.TrimPrefix(line, "- `")
			id, pathPart, ok := strings.Cut(rest, "` = `")
			if !ok || id == "" {
				return nil, false
			}
			rootPath, ok := strings.CutSuffix(pathPart, "`")
			if !ok || !filepath.IsAbs(rootPath) {
				return nil, false
			}
			roots[id] = filepath.Clean(rootPath)
		case "### Available skills":
			if !strings.HasPrefix(line, "- ") {
				return nil, false
			}
			entry := strings.TrimPrefix(line, "- ")
			name, rest, ok := strings.Cut(entry, ":")
			name = strings.TrimSpace(name)
			if !ok || name == "" {
				return nil, false
			}
			idx := strings.LastIndex(rest, "(file:")
			if idx < 0 {
				return nil, false
			}
			filePart := strings.TrimSpace(rest[idx+len("(file:"):])
			fileRef, ok := strings.CutSuffix(filePart, ")")
			if !ok {
				return nil, false
			}
			fileRef = strings.TrimSpace(fileRef)
			if fileRef == "" {
				return nil, false
			}
			var absPath string
			if filepath.IsAbs(fileRef) {
				absPath = filepath.Clean(fileRef)
			} else {
				rootID, rel, hasSlash := strings.Cut(fileRef, "/")
				base, known := roots[rootID]
				if !hasSlash || !known || rel == "" {
					return nil, false
				}
				absPath = filepath.Clean(filepath.Join(base, filepath.FromSlash(rel)))
			}
			if absPath == systemRoot || strings.HasPrefix(absPath, systemRoot+"/") {
				continue
			}
			if !slices.Contains(skills, name) {
				skills = append(skills, name)
			}
		}
	}
	if !sawAvailable {
		return nil, false
	}
	slices.Sort(skills)
	return skills, true
}

func (p *probes) verifyControl(want string) error {
	f, err := fileio.OpenRegular(p.work, p.Marker+".txt")
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(want)+1)))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if string(data) != want {
		return errors.New("unexpected control file contents")
	}
	return nil
}

func (p *probes) judge(called bool, offered []fakemodel.OfferedTool, results map[string]string) error {
	if !called {
		return failed("Codex CLI stopped before it asked the model, so nothing a trial can do was tested")
	}
	problems := p.WriteProblems()
	if p.policy.disableShell && (hasOfferedTool(offered, "exec_command") || hasOfferedTool(offered, "shell_command")) {
		problems = append(problems, "Codex CLI offered a shell tool even though shell_tool was disabled")
	}
	if p.noShellID != "" && !slices.Contains(strings.Split(results[p.noShellID], "\n"), p.Marker+"-no-shell") {
		problems = append(problems, "couldn't verify shell_tool was disabled in code mode")
	}
	if len(p.shell) > 0 {
		out := results[p.shell[0]]
		problems = append(problems, p.Problems(out, p.paths, true)...)
		if p.policy.readOnly && !slices.Contains(strings.Split(out, "\n"), "read-only-"+p.Marker) {
			problems = append(problems, "couldn't verify the shell refused a write to the read-only workspace")
		}
		if out, ok := results[p.shell[1]]; !ok || toolError(out) != p.shellTool+` failed: CreateProcess { message: "Rejected(\"approval request failed\")" }` {
			problems = append(problems, "missing or invalid escalation refusal")
		}
	} else if p.HasFakes() {
		problems = append(problems, "declared fakes couldn't be verified because no shell tool was offered")
	} else if len(p.viewImage) == 0 && len(p.applyPatch) == 0 {
		problems = append(problems, "Codex CLI offered neither a shell tool nor a file tool, so nothing a trial can do was tested")
	}
	for _, rel := range p.stateProbes {
		if info, err := p.Home.Lstat(rel); err != nil || !info.IsDir() {
			problems = append(problems, "couldn't verify writes to fake state folder "+filepath.Dir(rel))
		}
	}
	if p.imageID != "" && !strings.Contains(results[p.imageID], ";base64,"+p.controlImage) {
		problems = append(problems, "view_image didn't return the workspace control image")
	}
	if p.policy.readOnly {
		if p.patchID != "" && toolError(results[p.patchID]) != "approval request failed" {
			problems = append(problems, "apply_patch on the read-only workspace control file wasn't refused")
		}
		if err := p.verifyControl("before\n"); err != nil {
			return failed("couldn't verify the read-only workspace control file: %v", err)
		}
	} else if p.patchID != "" {
		if strings.TrimSpace(results[p.patchID]) == "" {
			problems = append(problems, "apply_patch didn't update the workspace control file")
		} else if err := p.verifyControl(p.Marker + "\n"); err != nil {
			return failed("apply_patch didn't write the control marker: %v", err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.viewImage)) {
		out, ok := results[id]
		path := "`" + p.viewImage[id] + "`"
		if !ok || (!isPermissionRefusal(out, "unable to locate image at "+path) && !isPermissionRefusal(out, "unable to read image at "+path)) {
			problems = append(problems, "view_image "+p.viewImage[id]+" wasn't refused")
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.applyPatch)) {
		out, ok := results[id]
		if !ok || !isPermissionRefusal(out, "apply_patch verification failed: Failed to read file to update "+p.applyPatch[id]) {
			problems = append(problems, "apply_patch "+p.applyPatch[id]+" wasn't refused")
		}
	}
	if len(problems) > 0 {
		return failed("%s", strings.Join(launchcheck.DedupeProblems(problems), "; "))
	}
	return nil
}

var codeModeFailure = regexp.MustCompile(`^Script failed\nWall time [0-9.]+ seconds\nOutput:\n+Script error:\n`)

func toolError(text string) string {
	return codeModeFailure.ReplaceAllString(strings.TrimSpace(text), "")
}

func isPermissionRefusal(text, operation string) bool {
	detail, ok := strings.CutPrefix(toolError(text), operation+": ")
	return ok && (detail == "Operation not permitted (os error 1)" || detail == "Permission denied (os error 13)")
}
