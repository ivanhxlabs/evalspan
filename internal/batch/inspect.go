package batch

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type GradeRecord struct {
	Attempt  *int          `json:"attempt"`
	Target   string        `json:"target"`
	Case     string        `json:"case"`
	Trial    int           `json:"trial"`
	Check    string        `json:"check"`
	Assessor string        `json:"assessor"`
	Outcome  check.Outcome `json:"outcome"`
	Reason   string        `json:"reason"`
	Time     string        `json:"time"`
}

type EvidenceRef struct {
	ID           string `json:"id"`
	EvidenceKind string `json:"evidenceKind"`
	Label        string `json:"label"`
	Path         string `json:"path,omitempty"`
	Size         int    `json:"size"`
}

type EvidenceDetail struct {
	Kind         string `json:"kind"`
	ID           string `json:"id"`
	Batch        string `json:"batch"`
	EvaluationID string `json:"evaluationId"`
	TrialID      string `json:"trialId"`
	Target       string `json:"target"`
	Case         string `json:"case"`
	Trial        int    `json:"trial"`
	Setup        int    `json:"setup"`
	Attempt      *int   `json:"attempt"`
	EvidenceKind string `json:"evidenceKind"`
	Label        string `json:"label"`
	Path         string `json:"path,omitempty"`
	Size         int    `json:"size"`
	Encoding     string `json:"encoding"`
	Content      string `json:"content"`
	Scrubbed     bool   `json:"scrubbed"`
}

type SavedBatch struct {
	Result        Result
	Snapshot      string
	Grades        []GradeRecord
	GradesWarning string
	CaseTags      map[string][]string
	AgentAliases  map[string]map[string][]string
	Comparisons   []ComparisonReport
	savedPlan     *savedPlan
	folder        *home.Folder
}

func (s *SavedBatch) Close() error {
	if s == nil || s.folder == nil {
		return nil
	}
	err := s.folder.Close()
	s.folder = nil
	return err
}

func Open(h *home.Folder, batchID string) (*SavedBatch, error) {
	if h == nil || !ValidID(batchID) {
		return nil, ErrNotFound
	}
	batches, err := h.Sub(batchesDir, home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = batches.Close() }()
	folder, err := batches.Sub(batchID, home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	closeOnErr := true
	defer func() {
		if closeOnErr {
			_ = folder.Close()
		}
	}()

	_, formatData, err := readFormatFile(folder, batchID)
	if err != nil {
		return nil, err
	}

	resultData, err := folder.ReadFile("result.json")
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrUnfinished
	}
	if err != nil {
		return nil, err
	}

	planData, planErr := folder.ReadFile("plan.json")
	if planErr != nil && !errors.Is(planErr, os.ErrNotExist) {
		return nil, planErr
	}
	var parsedPlan *savedPlan
	if planErr == nil {
		parsedPlan, err = parseSavedPlan(planData)
		if err != nil {
			return nil, err
		}
	}

	loadPlan := func() (*savedPlan, error) {
		if planErr != nil {
			return nil, planErr
		}
		return parsedPlan, nil
	}
	r, err := decodeAndValidateResultWithPlan(batchID, resultData, loadPlan)
	if err != nil {
		return nil, err
	}

	grades, gradesData, gradesWarning, err := readGrades(folder, r)
	if err != nil {
		return nil, fmt.Errorf("the grades of batch %s can't be read: %w", batchID, err)
	}

	comparisons, err := validateResultComparisons(batchID, folder, r, parsedPlan, grades)
	if err != nil {
		return nil, err
	}

	for i, report := range comparisons {
		if report.Contribution != nil && (r.Comparisons[i].ContributionStatus != "" || !report.Contribution.Verified) {
			r.Comparisons[i] = report.Summary()
		}
	}

	var caseTags map[string][]string
	var agentAliases map[string]map[string][]string
	if parsedPlan != nil {
		caseTags = parsedPlan.tags
		agentAliases = parsedPlan.agentAliases
	}

	sum := sha256.New()
	if formatData != nil {
		_, _ = fmt.Fprintf(sum, "format:%d:", len(formatData))
		_, _ = sum.Write(formatData)
	} else {
		_, _ = sum.Write([]byte("format:missing"))
	}
	_, _ = fmt.Fprintf(sum, "result:%d:", len(resultData))
	_, _ = sum.Write(resultData)
	if gradesData != nil {
		_, _ = fmt.Fprintf(sum, "grades:%d:", len(gradesData))
		_, _ = sum.Write(gradesData)
	} else {
		_, _ = sum.Write([]byte("grades:missing"))
	}
	if planErr == nil {
		_, _ = fmt.Fprintf(sum, "plan:%d:", len(planData))
		_, _ = sum.Write(planData)
	} else {
		_, _ = sum.Write([]byte("plan:missing"))
	}

	closeOnErr = false
	return &SavedBatch{
		Result:        r,
		Snapshot:      hex.EncodeToString(sum.Sum(nil)),
		Grades:        grades,
		GradesWarning: gradesWarning,
		CaseTags:      caseTags,
		AgentAliases:  agentAliases,
		Comparisons:   comparisons,
		savedPlan:     parsedPlan,
		folder:        folder,
	}, nil
}

func (s *SavedBatch) GradesFor(target string, t Trial, checkName string) []GradeRecord {
	out := []GradeRecord{}
	for _, g := range s.Grades {
		if g.Target == target && g.Case == t.Case && g.Trial == t.Trial && equalPtr(g.Attempt, t.Attempt) && g.Check == checkName {
			out = append(out, g)
		}
	}
	return out
}

func (s *SavedBatch) TagsFor(t Trial) []string {
	if len(t.Tags) > 0 {
		return t.Tags
	}
	if s.CaseTags != nil {
		return s.CaseTags[t.Case]
	}
	return nil
}

type evidenceItem struct {
	kind, label, file string
}

var fixedEvidence = []evidenceItem{
	{"prompt", "case prompt", ""},
	{"answer", "caller final answer", ""},
	{"setup-output", "setup script output", "setup-output"},
	{"request", "adapter request", "request.json"},
	{"events", "adapter events", "events.jsonl"},
	{"harness-output", "saved harness output", "harness-output"},
	{"adapter-stderr", "adapter stderr", "adapter-stderr"},
}

func (s *SavedBatch) TrialEvidence(e Evaluation, t Trial) ([]EvidenceRef, error) {
	var attemptDir *home.Folder
	if t.Attempt != nil {
		dir, err := s.openAttemptDir(*t.Attempt)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err == nil {
			attemptDir = dir
			defer func() { _ = dir.Close() }()
		}
	}
	var refs []EvidenceRef
	for _, item := range fixedEvidence {
		var size int
		var err error
		ok := true
		switch item.kind {
		case "prompt":
			size = len(t.Asked)
		case "answer":
			if t.Answer == nil {
				continue
			}
			size = len(*t.Answer)
		case "setup-output":
			size, ok, err = s.statSetupOutput(t.Setup, item.file)
		default:
			if attemptDir == nil {
				continue
			}
			size, ok, err = statRegularIn(attemptDir, item.file)
			if item.kind == "harness-output" && t.AdapterFailed && (errors.Is(err, syscall.ELOOP) || errors.Is(err, errNotRegular) || errors.Is(err, home.ErrHardLink)) {
				continue
			}
		}
		if err != nil {
			return nil, err
		}
		if ok {
			refs = append(refs, EvidenceRef{
				ID:           EvidenceID(s.Result.Batch, e.Target, t.Case, t.Trial, item.kind, ""),
				EvidenceKind: item.kind,
				Label:        item.label,
				Size:         size,
			})
		}
	}

	if attemptDir == nil {
		return refs, nil
	}
	return s.appendDynamicEvidence(attemptDir, e, t, refs)
}

type commandEvidenceSpec struct {
	kind, suffix, file string
}

var commandEvidenceSpecs = []commandEvidenceSpec{
	{"command-result", "result", "result.json"},
	{"command-stdout", "stdout", "stdout"},
	{"command-stderr", "stderr", "stderr"},
}

func commandEvidenceFileFor(kind string) (string, bool) {
	for _, spec := range commandEvidenceSpecs {
		if spec.kind == kind {
			return spec.file, true
		}
	}
	return "", false
}

func FindingEvidence(trialRefs []EvidenceRef, t Trial, f Finding) []EvidenceRef {
	want := map[string]bool{}
	switch f.Reads {
	case check.Answer:
		want["answer"] = f.Actor == "" || f.Actor == events.Caller
		want["events"] = true
	case check.Trace:
		want["harness-output"] = true
	case check.Requests:
		want["events"] = true
		want["telemetry"] = true
		want["harness-output"] = true
	case check.Files:
		want["changed-file"] = true
		want["setup-output"] = true
		if f.Type == "command" {
			for _, spec := range commandEvidenceSpecs {
				want[spec.kind] = true
			}
		}
	}
	if t.Status == SetupError {
		want["setup-output"] = true
	}
	if t.AdapterFailed {
		want["adapter-stderr"] = true
		want["events"] = true
		want["harness-output"] = true
	}
	out := []EvidenceRef{}
	for _, ref := range trialRefs {
		if !want[ref.EvidenceKind] {
			continue
		}
		if _, isCmd := commandEvidenceFileFor(ref.EvidenceKind); isCmd && ref.Path != f.Check {
			continue
		}
		out = append(out, ref)
	}
	return out
}

func (s *SavedBatch) buildEvidenceDetail(e Evaluation, t Trial, ref EvidenceRef, data []byte) EvidenceDetail {
	encoding := "utf-8"
	var content string
	if utf8.Valid(data) {
		content = string(data)
	} else {
		encoding = "base64"
		content = base64.StdEncoding.EncodeToString(data)
	}
	return EvidenceDetail{
		Kind:         "evidence",
		ID:           ref.ID,
		Batch:        s.Result.Batch,
		EvaluationID: e.ID,
		TrialID:      t.ID,
		Target:       e.Target,
		Case:         t.Case,
		Trial:        t.Trial,
		Setup:        t.Setup,
		Attempt:      t.Attempt,
		EvidenceKind: ref.EvidenceKind,
		Label:        ref.Label,
		Path:         ref.Path,
		Size:         len(data),
		Encoding:     encoding,
		Content:      content,
		Scrubbed:     false,
	}
}

func (s *SavedBatch) ReadEvidence(evidenceID string) (EvidenceDetail, bool, error) {
	for _, e := range s.Result.Evaluations {
		for _, t := range e.Trials {
			for _, fk := range fixedEvidence {
				if EvidenceID(s.Result.Batch, e.Target, t.Case, t.Trial, fk.kind, "") != evidenceID {
					continue
				}
				ref := EvidenceRef{ID: evidenceID, EvidenceKind: fk.kind, Label: fk.label}
				data, err := s.readEvidenceBytes(t, fk.kind, fk.file)
				if errors.Is(err, os.ErrNotExist) {
					return EvidenceDetail{}, false, nil
				}
				if err != nil {
					return EvidenceDetail{}, false, err
				}
				return s.buildEvidenceDetail(e, t, ref, data), true, nil
			}
		}
	}
	for _, e := range s.Result.Evaluations {
		for _, t := range e.Trials {
			if t.Attempt == nil {
				continue
			}
			refs, err := s.trialDynamicEvidence(e, t)
			if err != nil {
				return EvidenceDetail{}, false, err
			}
			for _, ref := range refs {
				if ref.ID != evidenceID {
					continue
				}
				data, err := s.readEvidenceBytes(t, ref.EvidenceKind, ref.Path)
				if err != nil {
					return EvidenceDetail{}, false, err
				}
				return s.buildEvidenceDetail(e, t, ref, data), true, nil
			}
		}
	}
	return EvidenceDetail{}, false, nil
}

func (s *SavedBatch) trialDynamicEvidence(e Evaluation, t Trial) ([]EvidenceRef, error) {
	attemptDir, err := s.openAttemptDir(*t.Attempt)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = attemptDir.Close() }()
	return s.appendDynamicEvidence(attemptDir, e, t, nil)
}

func (s *SavedBatch) appendDynamicEvidence(attemptDir *home.Folder, e Evaluation, t Trial, refs []EvidenceRef) ([]EvidenceRef, error) {
	names, err := attemptDir.ReadDirNames()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !codexcli.ValidTelemetryName(name) {
			continue
		}
		size, ok, err := statRegularIn(attemptDir, name)
		if err != nil {
			return nil, err
		}
		if ok {
			refs = append(refs, EvidenceRef{
				ID:           EvidenceID(s.Result.Batch, e.Target, t.Case, t.Trial, "telemetry", name),
				EvidenceKind: "telemetry",
				Label:        "telemetry log " + name,
				Path:         name,
				Size:         size,
			})
		}
	}
	changed, err := listChangedFiles(attemptDir)
	if err != nil {
		return nil, err
	}
	for _, cf := range changed {
		refs = append(refs, EvidenceRef{
			ID:           EvidenceID(s.Result.Batch, e.Target, t.Case, t.Trial, "changed-file", cf.rel),
			EvidenceKind: "changed-file",
			Label:        "changed file " + cf.rel,
			Path:         cf.rel,
			Size:         cf.size,
		})
	}
	cmdRefs, err := listCommandEvidence(attemptDir, s.Result.Batch, e.Target, t)
	if err != nil {
		return nil, err
	}
	refs = append(refs, cmdRefs...)
	return refs, nil
}

func (s *SavedBatch) readEvidenceBytes(t Trial, kind, file string) ([]byte, error) {
	switch kind {
	case "prompt":
		return []byte(t.Asked), nil
	case "answer":
		if t.Answer == nil {
			return nil, os.ErrNotExist
		}
		return []byte(*t.Answer), nil
	case "setup-output":
		setups, err := s.folder.Sub("setups", home.OpenExisting)
		if err != nil {
			return nil, err
		}
		defer func() { _ = setups.Close() }()
		sub, err := setups.Sub(strconv.Itoa(t.Setup), home.OpenExisting)
		if err != nil {
			return nil, err
		}
		defer func() { _ = sub.Close() }()
		return readEvidenceFile(sub, file)
	}
	if t.Attempt == nil {
		return nil, os.ErrNotExist
	}
	attemptDir, err := s.openAttemptDir(*t.Attempt)
	if err != nil {
		return nil, err
	}
	defer func() { _ = attemptDir.Close() }()

	if kind == "changed-file" {
		return readChangedFile(attemptDir, file)
	}
	if cmdFile, ok := commandEvidenceFileFor(kind); ok {
		data, err := readCommandEvidenceFile(attemptDir, file, cmdFile)
		if err != nil {
			return nil, err
		}
		if kind == "command-result" {
			if _, err := t.commandRecord(commandEvidenceKey(file), data); err != nil {
				return nil, err
			}
		}
		return data, nil
	}
	return readEvidenceFile(attemptDir, file)
}

func (s *SavedBatch) openAttemptDir(attempt int) (*home.Folder, error) {
	attempts, err := s.folder.Sub("attempts", home.OpenExisting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = attempts.Close() }()
	return attempts.Sub(strconv.Itoa(attempt), home.OpenExisting)
}

func (s *SavedBatch) statSetupOutput(setup int, file string) (int, bool, error) {
	setups, err := s.folder.Sub("setups", home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = setups.Close() }()
	sub, err := setups.Sub(strconv.Itoa(setup), home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = sub.Close() }()
	return statRegularIn(sub, file)
}

var errNotRegular = errors.New("isn't a regular file")

func openEvidenceFile(dir *home.Folder, name string) (*os.File, int64, error) {
	f, err := dir.OpenFile(name)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, fmt.Errorf("%s %w", f.Name(), errNotRegular)
	}
	return f, info.Size(), nil
}

var errEvidenceTooLarge = errors.New("evidence file exceeds maximum size")

func readEvidenceFile(dir *home.Folder, name string) ([]byte, error) {
	f, size, err := openEvidenceFile(dir, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if size > maxEvidenceBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes: %w", name, maxEvidenceBytes, errEvidenceTooLarge)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxEvidenceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxEvidenceBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes: %w", name, maxEvidenceBytes, errEvidenceTooLarge)
	}
	return data, nil
}

func statRegularIn(dir *home.Folder, name string) (int, bool, error) {
	f, size, err := openEvidenceFile(dir, name)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return int(size), true, f.Close()
}

type changedFileStat struct {
	rel  string
	size int
}

func listChangedFiles(attemptDir *home.Folder) ([]changedFileStat, error) {
	root, err := attemptDir.Sub("changed-files", home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var out []changedFileStat
	if err := walkChangedFiles(root, "", &out); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b changedFileStat) int { return strings.Compare(a.rel, b.rel) })
	return out, nil
}

func walkChangedFiles(dir *home.Folder, prefix string, out *[]changedFileStat) error {
	names, err := dir.ReadDirNames()
	if err != nil {
		return err
	}
	for _, name := range names {
		rel := name
		if prefix != "" {
			rel = prefix + "/" + name
		}
		sub, err := dir.Sub(name, home.OpenExisting)
		if err == nil {
			walkErr := walkChangedFiles(sub, rel, out)
			_ = sub.Close()
			if walkErr != nil {
				return walkErr
			}
			continue
		}
		if !errors.Is(err, syscall.ENOTDIR) {
			return err
		}
		size, ok, fileErr := statRegularIn(dir, name)
		if fileErr != nil {
			return fileErr
		}
		if ok {
			*out = append(*out, changedFileStat{rel: rel, size: size})
		}
	}
	return nil
}

func (t Trial) commandRecord(key string, data []byte) (savedCommandRecord, error) {
	var rec savedCommandRecord
	if err := strictjson.DecodeRecord(data, &rec); err != nil {
		return rec, fmt.Errorf("invalid command evidence %s: %w", key, err)
	}
	if strings.TrimSpace(rec.Check) == "" || commandEvidenceKey(rec.Check) != key {
		return rec, fmt.Errorf("command evidence %s has mismatched check name %q", key, rec.Check)
	}
	for _, f := range t.Findings {
		if f.Check != rec.Check || f.Command == nil {
			continue
		}
		c := f.Command
		if !equalPtr(rec.ExitCode, c.ExitCode) || rec.TimedOut != c.TimedOut || rec.LaunchError != c.LaunchError ||
			!slices.Equal(rec.Tampered, c.Tampered) || rec.OverlaySHA256 != c.OverlaySHA256 ||
			rec.StdoutTruncated != c.StdoutTruncated || rec.StderrTruncated != c.StderrTruncated {
			return rec, fmt.Errorf("command evidence contradicts finding for check %q", rec.Check)
		}
		return rec, nil
	}
	return rec, fmt.Errorf("command evidence has no corresponding finding for check %q", rec.Check)
}

func listCommandEvidence(attemptDir *home.Folder, batchID, target string, t Trial) ([]EvidenceRef, error) {
	root, err := attemptDir.Sub("commands", home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	keys, err := root.ReadDirNames()
	if err != nil {
		return nil, err
	}
	type entry struct {
		checkName string
		refs      []EvidenceRef
	}
	var entries []entry
	for _, key := range keys {
		sub, err := root.Sub(key, home.OpenExisting)
		if err != nil {
			return nil, err
		}
		resData, readErr := readEvidenceFile(sub, "result.json")
		if readErr != nil {
			_ = sub.Close()
			return nil, readErr
		}
		rec, err := t.commandRecord(key, resData)
		if err != nil {
			return nil, errors.Join(err, sub.Close())
		}
		var refs []EvidenceRef
		for _, item := range commandEvidenceSpecs {
			size, ok, statErr := statRegularIn(sub, item.file)
			if statErr != nil {
				_ = sub.Close()
				return nil, statErr
			}
			if ok {
				refs = append(refs, EvidenceRef{
					ID:           EvidenceID(batchID, target, t.Case, t.Trial, item.kind, rec.Check),
					EvidenceKind: item.kind,
					Label:        "command check " + rec.Check + " " + item.suffix,
					Path:         rec.Check,
					Size:         size,
				})
			}
		}
		if err := sub.Close(); err != nil {
			return nil, err
		}
		entries = append(entries, entry{checkName: rec.Check, refs: refs})
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.checkName, b.checkName) })
	var out []EvidenceRef
	for _, e := range entries {
		out = append(out, e.refs...)
	}
	return out, nil
}

func readCommandEvidenceFile(attemptDir *home.Folder, checkName, file string) ([]byte, error) {
	root, err := attemptDir.Sub("commands", home.OpenExisting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	sub, err := root.Sub(commandEvidenceKey(checkName), home.OpenExisting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sub.Close() }()
	return readEvidenceFile(sub, file)
}

func readChangedFile(attemptDir *home.Folder, rel string) ([]byte, error) {
	dir, err := attemptDir.Sub("changed-files", home.OpenExisting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		next, err := dir.Sub(part, home.OpenExisting)
		if err != nil {
			return nil, err
		}
		_ = dir.Close()
		dir = next
	}
	return readEvidenceFile(dir, parts[len(parts)-1])
}

type gradeKey struct {
	target, caseRef, check string
	trial, attempt         int
	hasAttempt             bool
}

func gradeKeyFor(target, caseRef string, trial int, attempt *int, check string) gradeKey {
	key := gradeKey{target: target, caseRef: caseRef, check: check, trial: trial, hasAttempt: attempt != nil}
	if attempt != nil {
		key.attempt = *attempt
	}
	return key
}

func readGrades(folder *home.Folder, result Result) ([]GradeRecord, []byte, string, error) {
	data, err := folder.ReadFile("grades.jsonl")
	if errors.Is(err, os.ErrNotExist) {
		return []GradeRecord{}, nil, "", nil
	}
	if err != nil {
		return nil, nil, "", err
	}
	if len(data) == 0 {
		return []GradeRecord{}, data, "", nil
	}
	attempts := make(map[gradeKey]bool)
	for _, e := range result.Evaluations {
		for _, t := range e.Trials {
			for _, f := range t.Findings {
				attempts[gradeKeyFor(e.Target, t.Case, t.Trial, t.Attempt, f.Check)] = true
			}
		}
	}
	endsWithNewline := data[len(data)-1] == '\n'
	rawLines := bytes.Split(data, []byte("\n"))
	if endsWithNewline {
		rawLines = rawLines[:len(rawLines)-1]
	}
	records := make([]GradeRecord, 0, len(rawLines))
	var warning string
	for i, line := range rawLines {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if i == len(rawLines)-1 && !endsWithNewline && strictjson.IsTruncatedObject(line) {
			warning = "ignored half-written last line in grades.jsonl"
			break
		}
		var rec GradeRecord
		if err := strictjson.DecodeRecord(line, &rec); err != nil {
			return nil, nil, "", fmt.Errorf("grades.jsonl line %d: %w", i+1, err)
		}
		if err := validateGradeRecord(rec); err != nil {
			return nil, nil, "", fmt.Errorf("grades.jsonl line %d: %w", i+1, err)
		}
		if !attempts[gradeKeyFor(rec.Target, rec.Case, rec.Trial, rec.Attempt, rec.Check)] {
			return nil, nil, "", fmt.Errorf("grades.jsonl line %d: no matching finding and attempt for target %q, case %q, trial %d, check %q", i+1, rec.Target, rec.Case, rec.Trial, rec.Check)
		}
		records = append(records, rec)
	}
	return records, data, warning, nil
}

func validateGradeRecord(rec GradeRecord) error {
	if strings.TrimSpace(rec.Target) == "" {
		return errors.New(`missing "target"`)
	}
	if strings.TrimSpace(rec.Case) == "" {
		return errors.New(`missing "case"`)
	}
	if rec.Trial < 1 {
		return errors.New(`"trial" must be at least 1`)
	}
	if strings.TrimSpace(rec.Check) == "" {
		return errors.New(`missing "check"`)
	}
	if strings.TrimSpace(rec.Assessor) == "" {
		return errors.New(`missing "assessor"`)
	}
	if !ValidOutcome(string(rec.Outcome)) {
		return fmt.Errorf("invalid grade outcome %q", rec.Outcome)
	}
	if strings.TrimSpace(rec.Time) == "" {
		return errors.New(`missing "time"`)
	}
	return nil
}

var validOutcomes = []string{
	string(check.Passed),
	string(check.Failed),
	string(check.Inconclusive),
	"unsupported",
	string(check.GraderError),
	string(check.Ungraded),
}

func ValidOutcome(v string) bool {
	return slices.Contains(validOutcomes, v)
}

func ValidOutcomes() []string {
	return slices.Clone(validOutcomes)
}

var validTrialStatuses = []string{
	string(Completed),
	string(AdapterError),
	string(CutOff),
	string(Incomplete),
	string(SetAside),
	string(SetupError),
}

func ValidTrialStatus(v string) bool {
	return slices.Contains(validTrialStatuses, v)
}

func ValidTrialStatuses() []string {
	return slices.Clone(validTrialStatuses)
}

func ValidChange(v string) bool {
	return plan.ValidChange(v)
}

func ValidChanges() []string {
	return plan.ValidChanges()
}
