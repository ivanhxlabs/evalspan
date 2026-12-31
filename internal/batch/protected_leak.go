package batch

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/pi"
)

type evidenceCorpus struct {
	toolOutputs  []string
	messages     []string
	changedFiles []string
	exclusions   string
	inputSHA256s map[string]bool
	incomplete   bool
}

func buildEvidenceCorpus(
	attempt *home.Folder,
	summary events.Summary,
	t Trial,
	toolOutputs []string,
	exclusions string,
	inputSHA256s map[string]bool,
	evidenceMalformed bool,
) (evidenceCorpus, error) {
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
	return evidenceCorpus{
		toolOutputs:  toolOutputs,
		messages:     msgs,
		changedFiles: changed,
		exclusions:   exclusions,
		inputSHA256s: inputSHA256s,
		incomplete:   evidenceMalformed || changedCapped || t.Created == nil || t.Deleted == nil || t.NotSaved == nil || len(*t.NotSaved) > 0,
	}, nil
}

func readAttemptTelemetry(attempt *home.Folder) ([][]byte, bool, error) {
	if attempt == nil {
		return nil, false, nil
	}
	names, err := attempt.ReadDirNames()
	if err != nil {
		return nil, true, err
	}
	slices.Sort(names)
	var blobs [][]byte
	oversized := false
	for _, name := range names {
		if !codexcli.ValidTelemetryName(name) {
			continue
		}
		data, err := readEvidenceFile(attempt, name)
		if errors.Is(err, errEvidenceTooLarge) {
			oversized = true
			continue
		}
		if err != nil {
			return nil, true, err
		}
		blobs = append(blobs, data)
	}
	return blobs, oversized, nil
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

func collectObservedTools(adapterName string, summary events.Summary, attempt *home.Folder) ([]harness.ObservedTool, []string, bool, error) {
	tools := observedToolsFromEvents(summary)
	var toolOutputs []string
	var harnessOut []byte
	malformed := false
	if adapterName != pi.Name && adapterName != codexcli.Name && adapterName != claudecode.Name {
		return tools, nil, false, nil
	}
	if attempt == nil {
		return tools, nil, true, nil
	}
	if adapterName != pi.Name {
		var err error
		harnessOut, err = readEvidenceFile(attempt, "harness-output")
		if errors.Is(err, errEvidenceTooLarge) || errors.Is(err, os.ErrNotExist) {
			malformed = true
			harnessOut = nil
		} else if err != nil {
			return nil, nil, true, err
		}
		malformed = malformed || len(harnessOut) == 0
	}
	switch adapterName {
	case claudecode.Name:
		if len(harnessOut) > 0 {
			var byID map[string]claudecode.ToolResultEvidence
			var claudeBad bool
			toolOutputs, byID, claudeBad = claudecode.ExtractToolResultTexts(harnessOut)
			malformed = malformed || claudeBad
			for i := range tools {
				if tools[i].ID != "" && tools[i].Output == "" {
					result := byID[tools[i].ID]
					tools[i].Output = result.Text
					tools[i].NotExecuted = result.NotExecuted
				}
			}
		}
	case pi.Name:
		f, size, err := openEvidenceFile(attempt, "harness-output")
		if errors.Is(err, os.ErrNotExist) {
			return tools, nil, true, nil
		}
		if err != nil {
			return nil, nil, true, err
		}
		piTools, piBad, err := pi.ExtractToolCalls(f)
		if err := errors.Join(err, f.Close()); err != nil {
			return nil, nil, true, err
		}
		malformed = piBad || size == 0
		tools = append(tools, piTools...)
	case codexcli.Name:
		telemetry, telOversized, err := readAttemptTelemetry(attempt)
		if err != nil {
			return nil, nil, true, err
		}
		malformed = malformed || telOversized
		cxTools, cxBad := codexcli.ExtractToolCalls(harnessOut, telemetry)
		malformed = malformed || cxBad
		for _, ct := range cxTools {
			if ct.Output != "" {
				toolOutputs = append(toolOutputs, ct.Output)
			}
		}
		tools = append(tools, cxTools...)
	}
	return tools, toolOutputs, malformed, nil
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
		if p == "" || slices.Contains(files, p) {
			return
		}
		if isSignIn(p) {
			unverified = true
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
	if corpus.incomplete || len(files) == 0 {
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
	if callOutput != "" && strings.TrimSpace(callOutput) == trimmedAll {
		return true, false
	}
	if len(trimmedAll) < 4 || isBoilerplateNeedle(trimmedAll) {
		return false, true
	}
	if containsAny(outputs, trimmedAll) || containsAny(changedFiles, trimmedAll) {
		return true, false
	}
	if len(trimmedAll) >= 6 && !strings.Contains(corpus.exclusions, trimmedAll) && containsAny(messages, trimmedAll) {
		return true, false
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
