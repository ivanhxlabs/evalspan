package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type historyData struct {
	Batches []historyEntry `json:"batches"`
}

type historyEntry struct {
	ID       string         `json:"id"`
	Status   string         `json:"status"`
	Outcome  string         `json:"outcome"`
	ExitCode *int           `json:"exitCode"`
	Format   *int           `json:"format"`
	Targets  []string       `json:"targets"`
	Counts   map[string]int `json:"counts"`
	Problem  string         `json:"problem"`
}

type pageInfo struct {
	Limit      int    `json:"limit"`
	Returned   int    `json:"returned"`
	Total      int    `json:"total"`
	NextCursor string `json:"nextCursor"`
}

func decodePage(t *testing.T, env envelope) pageInfo {
	t.Helper()
	if len(env.Page) == 0 {
		t.Fatalf("expected page info in envelope, got none")
	}
	var p pageInfo
	if err := json.Unmarshal(env.Page, &p); err != nil {
		t.Fatalf("decode page: %v\n%s", err, env.Page)
	}
	return p
}

func TestHistoryListsEveryBatchWithItsStatus(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)

	env, res := s.runJSON("history")
	if res.exit != 0 || !env.OK || env.Action != "history" {
		t.Fatalf("empty history: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var empty historyData
	decodeData(t, env, &empty)
	if len(empty.Batches) != 0 {
		t.Fatalf("empty history batches = %+v", empty.Batches)
	}
	if _, err := os.Stat(s.env["EVALSPAN_HOME"]); !os.IsNotExist(err) {
		t.Errorf("history created EVALSPAN_HOME on empty home: %v", err)
	}

	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeSuite("evals/geo.json", oneCaseSuite)
	planPath := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	passRes := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if passRes.exit != 0 {
		t.Fatalf("pass run: exit %d\n%s%s", passRes.exit, passRes.stdout, passRes.stderr)
	}
	passBatch := decodeResult(t, passRes.stdout)

	replay.setRun(answerEvents("Lindmark"), "", 0)
	failRes := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if failRes.exit != 1 {
		t.Fatalf("fail run: exit %d\n%s%s", failRes.exit, failRes.stdout, failRes.stderr)
	}
	failBatch := decodeResult(t, failRes.stdout)

	unfinishedID := "b-20260101-000001-00000001"
	unfinishedDir := filepath.Join(s.env["EVALSPAN_HOME"], "batches", unfinishedID)
	if err := os.MkdirAll(unfinishedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unfinishedDir, "format.json"), []byte("{\"format\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	corruptID := "b-20260101-000002-00000002"
	corruptDir := filepath.Join(s.env["EVALSPAN_HOME"], "batches", corruptID)
	if err := os.MkdirAll(corruptDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corruptDir, "result.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	nullFmtID := "b-20260101-000003-00000003"
	nullFmtDir := filepath.Join(s.env["EVALSPAN_HOME"], "batches", nullFmtID)
	if err := os.MkdirAll(nullFmtDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nullFmtDir, "format.json"), []byte("{\"format\":null}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	badPlanID := "b-20260101-000004-00000004"
	badPlanDir := filepath.Join(s.env["EVALSPAN_HOME"], "batches", badPlanID)
	if err := os.MkdirAll(badPlanDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badPlanDir, "format.json"), []byte("{\"format\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badPlanDir, "plan.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	passFmt := filepath.Join(passBatch.Folder, "format.json")
	if err := os.WriteFile(passFmt, []byte("{\"format\":99}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	lockFile, err := os.Open(unfinishedDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lockFile.Close()
		t.Fatal(err)
	}
	lockedEnv, lockedRes := s.runJSON("history")
	_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
	_ = lockFile.Close()
	if lockedRes.exit != 0 || !lockedEnv.OK {
		t.Fatalf("locked history: exit %d\n%s", lockedRes.exit, lockedRes.stdout)
	}
	var lockedGot historyData
	decodeData(t, lockedEnv, &lockedGot)
	lockedByID := map[string]historyEntry{}
	for _, b := range lockedGot.Batches {
		lockedByID[b.ID] = b
	}
	if b := lockedByID[unfinishedID]; b.Status != "running" {
		t.Errorf("locked batch status = %q, want running (%+v)", b.Status, b)
	}

	sharedLock, err := os.Open(unfinishedDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(sharedLock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		_ = sharedLock.Close()
		t.Fatal(err)
	}
	sharedEnv, sharedRes := s.runJSON("history")
	_ = syscall.Flock(int(sharedLock.Fd()), syscall.LOCK_UN)
	_ = sharedLock.Close()
	if sharedRes.exit != 0 || !sharedEnv.OK {
		t.Fatalf("shared-locked history: exit %d\n%s", sharedRes.exit, sharedRes.stdout)
	}
	var sharedGot historyData
	decodeData(t, sharedEnv, &sharedGot)
	for _, b := range sharedGot.Batches {
		if b.ID == unfinishedID && b.Status != "unfinished" {
			t.Errorf("shared-locked batch status = %q, want unfinished (%+v)", b.Status, b)
		}
	}

	if b := lockedByID[passBatch.Batch]; b.Status != "unreadable" || b.Format == nil || *b.Format != 99 || b.Problem == "" {
		t.Errorf("unsupported format with valid result = %+v", b)
	}
	mismatchShowEnv, mismatchShowRes := s.runJSON("show", passBatch.Batch)
	expectError(t, mismatchShowEnv, mismatchShowRes, 6, "batch_unreadable")
	if err := os.WriteFile(passFmt, []byte("{\"format\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if restored, out := s.runJSON("show", passBatch.Batch); out.exit != 0 || !restored.OK {
		t.Fatalf("restored format: %s", out.stdout)
	}

	if err := os.Chmod(passFmt, 0o666); err != nil {
		t.Fatal(err)
	}
	unsafeFmtEnv, unsafeFmtRes := s.runJSON("show", passBatch.Batch)
	expectError(t, unsafeFmtEnv, unsafeFmtRes, 2, "home_writable_by_others")
	if err := os.Chmod(passFmt, 0o600); err != nil {
		t.Fatal(err)
	}
	if okFmtEnv, okFmtRes := s.runJSON("show", passBatch.Batch); okFmtRes.exit != 0 || !okFmtEnv.OK {
		t.Fatalf("show after restoring format.json 0600: exit %d\n%s", okFmtRes.exit, okFmtRes.stdout)
	}

	launchesBefore := replay.runs()
	describeBefore := replay.launches()

	env, res = s.runJSON("history")
	if res.exit != 0 || !env.OK || env.Action != "history" {
		t.Fatalf("history: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var got historyData
	decodeData(t, env, &got)
	if len(got.Batches) != 6 {
		t.Fatalf("history len = %d, want 6: %+v", len(got.Batches), got.Batches)
	}
	byID := map[string]historyEntry{}
	for _, b := range got.Batches {
		byID[b.ID] = b
	}
	if b := byID[passBatch.Batch]; b.Status != "finished" || b.Outcome != "passed" || b.ExitCode == nil || *b.ExitCode != 0 {
		t.Errorf("passed batch in history = %+v", b)
	}
	if b := byID[failBatch.Batch]; b.Status != "finished" || b.Outcome != "failed" || b.ExitCode == nil || *b.ExitCode != 1 {
		t.Errorf("failed batch in history = %+v", b)
	}
	if b := byID[unfinishedID]; b.Status != "unfinished" || b.ExitCode != nil {
		t.Errorf("unfinished batch in history = %+v", b)
	}
	if b := byID[corruptID]; b.Status != "unreadable" || b.Problem == "" {
		t.Errorf("corrupt batch in history = %+v", b)
	}
	if b := byID[nullFmtID]; b.Status != "unreadable" || !strings.Contains(b.Problem, "null") {
		t.Errorf("null format.json batch = %+v, want unreadable mentioning null", b)
	}
	if b := byID[badPlanID]; b.Status != "unreadable" || b.Problem == "" {
		t.Errorf("corrupt plan.json batch = %+v, want unreadable with problem", b)
	}
	if replay.runs() != launchesBefore || replay.launches() != describeBefore {
		t.Errorf("history invoked adapter: runs %d->%d, launches %d->%d", launchesBefore, replay.runs(), describeBefore, replay.launches())
	}

	plain := s.run("history")
	if plain.exit != 0 || !strings.Contains(plain.stdout, passBatch.Batch) || !strings.Contains(plain.stdout, failBatch.Batch) || !strings.Contains(plain.stdout, "unfinished") || !strings.Contains(plain.stdout, "unreadable") {
		t.Errorf("plain history:\n%s\nstderr:\n%s", plain.stdout, plain.stderr)
	}

	limEnv, limRes := s.runJSON("history", "--limit", "2")
	expectError(t, limEnv, limRes, 2, "invalid_flag")
	curEnv, curRes := s.runJSON("history", "--cursor", "abc")
	expectError(t, curEnv, curRes, 2, "invalid_flag")

	if err := os.Chmod(unfinishedDir, 0o777); err != nil {
		t.Fatal(err)
	}
	unsafeEnv, unsafeRes := s.runJSON("history")
	expectError(t, unsafeEnv, unsafeRes, 2, "home_writable_by_others")
	if err := os.Chmod(unfinishedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if okEnv, okRes := s.runJSON("history"); okRes.exit != 0 || !okEnv.OK {
		t.Fatalf("history after restoring 0700: exit %d\n%s", okRes.exit, okRes.stdout)
	}
}

func decodeWarnings(t *testing.T, env envelope) []string {
	t.Helper()
	if len(env.Warnings) == 0 {
		return nil
	}
	var w []string
	if err := json.Unmarshal(env.Warnings, &w); err != nil {
		t.Fatalf("decode warnings: %v\n%s", err, env.Warnings)
	}
	return w
}

func assertProviderWarning(t *testing.T, env envelope, plain string) {
	t.Helper()
	warnings := decodeWarnings(t, env)
	found := false
	for _, w := range warnings {
		lower := strings.ToLower(w)
		if strings.Contains(lower, "coding agent") && strings.Contains(lower, "provider") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("JSON warnings missing coding-agent provider warning: %v", warnings)
	}
	if plain != "" {
		lower := strings.ToLower(plain)
		if !strings.Contains(lower, "coding agent") || !strings.Contains(lower, "provider") {
			t.Errorf("plain output missing coding-agent provider warning:\n%s", plain)
		}
	}
}

type showBatchData struct {
	Batch       string `json:"batch"`
	Outcome     string `json:"outcome"`
	ExitCode    int    `json:"exitCode"`
	Evaluations []struct {
		ID     string `json:"id"`
		Target string `json:"target"`
		Trials []struct {
			ID       string `json:"id"`
			Case     string `json:"case"`
			Trial    int    `json:"trial"`
			Findings []struct {
				ID      string `json:"id"`
				Check   string `json:"check"`
				Outcome string `json:"outcome"`
			} `json:"findings"`
		} `json:"trials"`
	} `json:"evaluations"`
}

type evidenceRefJSON struct {
	ID           string `json:"id"`
	EvidenceKind string `json:"evidenceKind"`
	Label        string `json:"label"`
	Path         string `json:"path"`
	Size         int    `json:"size"`
}

type gradeRecordJSON struct {
	Target   string `json:"target"`
	Case     string `json:"case"`
	Trial    int    `json:"trial"`
	Check    string `json:"check"`
	Assessor string `json:"assessor"`
	Outcome  string `json:"outcome"`
	Reason   string `json:"reason"`
	Time     string `json:"time"`
}

func TestShowOpensEveryIDKindAndExitsZeroOnFailedResult(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "capital and note",
      "prompt": "PROMPT_CANARY_7788: write a note and name the capital of Veloria.",
      "checks": [
        {"name": "names-capital", "type": "regex", "pattern": "Port Amsel"},
        {"name": "wrote-note", "type": "file_exists", "path": "notes/out.txt"}
      ]
    }
  ]
}`
	s.writeSuite("evals/geo.json", suite)
	planPath := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setRunWith(answerEvents("ANSWER_CANARY_9911: Lindmark."), map[string]any{
		"harnessOutput": "TRACE_CANARY_4455\nraw trace line\n",
		"writeFiles":    map[string]string{"notes/out.txt": "FILE_CANARY_6622\n"},
	})
	replay.register("replay")

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 1 {
		t.Fatalf("run: exit %d, want 1\n%s%s", res.exit, res.stdout, res.stderr)
	}
	ran := decodeResult(t, res.stdout)

	if err := os.Remove(replay.fixture); err != nil {
		t.Fatal(err)
	}
	runsBefore := replay.runs()
	launchesBefore := replay.launches()

	batchEnv, batchRes := s.runJSON("show", ran.Batch)
	if batchRes.exit != 0 || !batchEnv.OK || batchEnv.Action != "show" {
		t.Fatalf("show batch: exit %d\n%s%s", batchRes.exit, batchRes.stdout, batchRes.stderr)
	}
	plainBatch := s.run("show", ran.Batch)
	if plainBatch.exit != 0 {
		t.Fatalf("plain show batch: exit %d\n%s", plainBatch.exit, plainBatch.stderr)
	}
	assertProviderWarning(t, batchEnv, plainBatch.stdout)

	var bd showBatchData
	decodeData(t, batchEnv, &bd)
	if bd.ExitCode != 1 || bd.Outcome != "failed" {
		t.Fatalf("batch data = %+v", bd)
	}
	evalID := bd.Evaluations[0].ID
	trialID := bd.Evaluations[0].Trials[0].ID
	findingFailID := bd.Evaluations[0].Trials[0].Findings[0].ID
	findingPassID := bd.Evaluations[0].Trials[0].Findings[1].ID
	if evalID == "" || trialID == "" || findingFailID == "" || findingPassID == "" {
		t.Fatalf("missing IDs in show batch: eval=%q trial=%q f1=%q f2=%q", evalID, trialID, findingFailID, findingPassID)
	}

	evalEnv, evalRes := s.runJSON("show", evalID)
	if evalRes.exit != 0 || !evalEnv.OK {
		t.Fatalf("show evaluation: exit %d\n%s", evalRes.exit, evalRes.stdout)
	}
	plainEval := s.run("show", evalID)
	if plainEval.exit != 0 {
		t.Fatalf("plain show evaluation: exit %d\n%s", plainEval.exit, plainEval.stderr)
	}
	assertProviderWarning(t, evalEnv, plainEval.stdout)
	var evalView struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Batch  string `json:"batch"`
		Target string `json:"target"`
		Trials []struct {
			ID string `json:"id"`
		} `json:"trials"`
	}
	decodeData(t, evalEnv, &evalView)
	if evalView.Kind != "evaluation" || evalView.ID != evalID || evalView.Batch != ran.Batch || evalView.Target != "main" || len(evalView.Trials) != 1 || evalView.Trials[0].ID != trialID {
		t.Errorf("evaluation view = %+v", evalView)
	}

	trialEnv, trialRes := s.runJSON("show", trialID)
	if trialRes.exit != 0 || !trialEnv.OK {
		t.Fatalf("show trial: exit %d\n%s", trialRes.exit, trialRes.stdout)
	}
	plainTrial := s.run("show", trialID)
	if plainTrial.exit != 0 {
		t.Fatalf("plain show trial: exit %d\n%s", plainTrial.exit, plainTrial.stderr)
	}
	assertProviderWarning(t, trialEnv, plainTrial.stdout)
	var trialView struct {
		Kind     string            `json:"kind"`
		ID       string            `json:"id"`
		Batch    string            `json:"batch"`
		Evidence []evidenceRefJSON `json:"evidence"`
	}
	decodeData(t, trialEnv, &trialView)
	if trialView.Kind != "trial" || trialView.ID != trialID || len(trialView.Evidence) < 5 {
		t.Fatalf("trial view = %+v", trialView)
	}
	evByKind := map[string]evidenceRefJSON{}
	for _, ev := range trialView.Evidence {
		key := ev.EvidenceKind
		if ev.Path != "" {
			key += ":" + ev.Path
		}
		evByKind[key] = ev
	}
	for _, wantKey := range []string{"prompt", "answer", "harness-output", "events", "request", "changed-file:notes/out.txt"} {
		if _, ok := evByKind[wantKey]; !ok {
			t.Errorf("trial evidence missing %q: %+v", wantKey, trialView.Evidence)
		}
	}

	findingEnv, findingRes := s.runJSON("show", findingPassID)
	if findingRes.exit != 0 || !findingEnv.OK {
		t.Fatalf("show finding: exit %d\n%s", findingRes.exit, findingRes.stdout)
	}
	plainFinding := s.run("show", findingPassID)
	if plainFinding.exit != 0 {
		t.Fatalf("plain show finding: exit %d\n%s", plainFinding.exit, plainFinding.stderr)
	}
	assertProviderWarning(t, findingEnv, plainFinding.stdout)
	for _, leaked := range []string{"PROMPT_CANARY_7788", "ANSWER_CANARY_9911", "TRACE_CANARY_4455", "FILE_CANARY_6622", "names-capital"} {
		if strings.Contains(findingRes.stdout, leaked) {
			t.Errorf("show finding JSON leaked %q:\n%s", leaked, findingRes.stdout)
		}
		if strings.Contains(plainFinding.stdout, leaked) {
			t.Errorf("show finding plain text leaked %q:\n%s", leaked, plainFinding.stdout)
		}
	}
	var findingView struct {
		Kind     string            `json:"kind"`
		ID       string            `json:"id"`
		Finding  resultFinding     `json:"finding"`
		Grades   []gradeRecordJSON `json:"grades"`
		Evidence []evidenceRefJSON `json:"evidence"`
	}
	decodeData(t, findingEnv, &findingView)
	if findingView.Kind != "finding" || findingView.ID != findingPassID || findingView.Finding.Check != "wrote-note" || findingView.Finding.Outcome != "passed" || len(findingView.Grades) != 1 {
		t.Errorf("finding view = %+v", findingView)
	}

	for _, tc := range []struct {
		key    string
		canary string
	}{
		{"prompt", "PROMPT_CANARY_7788"},
		{"answer", "ANSWER_CANARY_9911"},
		{"harness-output", "TRACE_CANARY_4455"},
		{"changed-file:notes/out.txt", "FILE_CANARY_6622"},
	} {
		ref, ok := evByKind[tc.key]
		if !ok {
			continue
		}
		evEnv, evRes := s.runJSON("show", ref.ID)
		if evRes.exit != 0 || !evEnv.OK {
			t.Fatalf("show evidence %s: exit %d\n%s", tc.key, evRes.exit, evRes.stdout)
		}
		plainEv := s.run("show", ref.ID)
		if plainEv.exit != 0 {
			t.Fatalf("plain show evidence %s: exit %d\n%s", tc.key, plainEv.exit, plainEv.stderr)
		}
		assertProviderWarning(t, evEnv, plainEv.stdout)
		var evDetail struct {
			Kind         string `json:"kind"`
			ID           string `json:"id"`
			EvidenceKind string `json:"evidenceKind"`
			Content      string `json:"content"`
			Scrubbed     bool   `json:"scrubbed"`
		}
		decodeData(t, evEnv, &evDetail)
		if evDetail.Kind != "evidence" || evDetail.ID != ref.ID || evDetail.Scrubbed || !strings.Contains(evDetail.Content, tc.canary) {
			t.Errorf("evidence %s = %+v", tc.key, evDetail)
		}
	}

	suffix := strings.TrimPrefix(ran.Batch, "b-")
	for _, bogus := range []string{
		"evaluation-" + suffix + "-0000000000000000",
		"trial-" + suffix + "-0000000000000000",
		"finding-" + suffix + "-0000000000000000",
		"evidence-" + suffix + "-0000000000000000",
		"finding-../../etc-0000000000000000",
	} {
		bEnv, bRes := s.runJSON("show", bogus)
		expectError(t, bEnv, bRes, 2, "not_found")
	}

	if replay.runs() != runsBefore || replay.launches() != launchesBefore {
		t.Errorf("show invoked adapter: runs %d->%d, launches %d->%d", runsBefore, replay.runs(), launchesBefore, replay.launches())
	}
	prevEnv, prevRes := s.runJSON("preview", planPath)
	if prevRes.exit == 0 || prevEnv.OK {
		t.Fatalf("control: preview succeeded despite removed adapter fixture")
	}
}

func TestFindingIDStaysStableAfterNewGrade(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	planPath := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	replay := s.newReplayAdapter("replay", answerEvents("Lindmark"), "", 0)
	replay.register("replay")

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 1 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	ran := decodeResult(t, res.stdout)

	env1, r1 := s.runJSON("show", ran.Batch)
	if r1.exit != 0 {
		t.Fatalf("show batch: %s", r1.stdout)
	}
	var bd showBatchData
	decodeData(t, env1, &bd)
	findingID := bd.Evaluations[0].Trials[0].Findings[0].ID
	if findingID == "" {
		t.Fatal("missing finding ID")
	}

	gradesPath := filepath.Join(ran.Folder, "grades.jsonl")
	extraGrade := `{"attempt":1,"target":"main","case":"geo:7","trial":1,"check":"names-capital","assessor":"maintainer","outcome":"passed","reason":"accepted after review","time":"2026-12-28T10:30:00Z"}` + "\n"
	f, err := os.OpenFile(gradesPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(extraGrade); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	env2, r2 := s.runJSON("show", findingID)
	if r2.exit != 0 || !env2.OK {
		t.Fatalf("show finding after new grade: exit %d\n%s", r2.exit, r2.stdout)
	}
	var fv struct {
		ID      string            `json:"id"`
		Finding resultFinding     `json:"finding"`
		Grades  []gradeRecordJSON `json:"grades"`
	}
	decodeData(t, env2, &fv)
	if fv.ID != findingID || fv.Finding.Check != "names-capital" || len(fv.Grades) != 2 {
		t.Fatalf("finding after new grade = %+v", fv)
	}
	if fv.Grades[0].Assessor != "evalspan" || fv.Grades[1].Assessor != "maintainer" || fv.Grades[1].Outcome != "passed" {
		t.Errorf("grades = %+v", fv.Grades)
	}

	valid := strings.TrimSuffix(extraGrade, "\n")
	for _, suffix := range []string{"", "\n"} {
		for _, change := range [][2]string{
			{`"attempt":1`, `"attempt":97`}, {`"attempt":1`, `"attempt":null`},
			{`"main"`, `"other"`}, {`"geo:7"`, `"geo:8"`}, {`"trial":1`, `"trial":2`},
			{`"names-capital"`, `"other"`}, {`"passed"`, `"invalid"`},
			{`"reason"`, `"unknown"`}, {`"trial":1`, `"trial":1,"trial":1`}, {`"trial":1`, `"trial":!`},
		} {
			bad := strings.Replace(valid, change[0], change[1], 1)
			if err := os.WriteFile(gradesPath, []byte(extraGrade+bad+suffix), 0o600); err != nil {
				t.Fatal(err)
			}
			env, out := s.runJSON("show", findingID)
			expectError(t, env, out, 6, "batch_unreadable")
		}
		if err := os.WriteFile(gradesPath, []byte(valid+suffix), 0o600); err != nil {
			t.Fatal(err)
		}
		env, out := s.runJSON("show", findingID)
		decodeData(t, env, &fv)
		if out.exit != 0 || len(fv.Grades) != 1 || fv.Grades[0].Assessor != "maintainer" || strings.Contains(out.stdout, "half-written") {
			t.Fatalf("valid grade with suffix %q: %s", suffix, out.stdout)
		}
	}
	if err := os.WriteFile(gradesPath, []byte(extraGrade+`{"attempt":`), 0o600); err != nil {
		t.Fatal(err)
	}
	partial, out := s.runJSON("show", findingID)
	decodeData(t, partial, &fv)
	if out.exit != 0 || len(fv.Grades) != 1 || !strings.Contains(string(partial.Warnings), "half-written") {
		t.Fatalf("interrupted grade: %s", out.stdout)
	}
}

type findingsViewData struct {
	Kind     string            `json:"kind"`
	Batch    string            `json:"batch"`
	Findings []findingItemJSON `json:"findings"`
}

type findingItemJSON struct {
	ID            string            `json:"id"`
	Batch         string            `json:"batch"`
	EvaluationID  string            `json:"evaluationId"`
	TrialID       string            `json:"trialId"`
	Target        string            `json:"target"`
	Model         string            `json:"model"`
	ReportedModel *string           `json:"reportedModel"`
	Case          string            `json:"case"`
	Tags          []string          `json:"tags"`
	Trial         int               `json:"trial"`
	TrialStatus   string            `json:"trialStatus"`
	Check         string            `json:"check"`
	Actor         string            `json:"actor"`
	Outcome       string            `json:"outcome"`
	Evidence      []evidenceRefJSON `json:"evidence"`
}

func TestShowFiltersAloneAndTogetherIncludingTagAndChange(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "---\nname: verifier\n---\nVerify carefully.\n", 0o600)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "name": "capital check",
      "tags": ["geo", "smoke"],
      "prompt": "Name the capital of Veloria.",
      "checks": [
        {"name": "names-capital", "type": "regex", "pattern": "Port Amsel"},
        {"name": "verifier-read", "type": "tool_used", "tool": "Read", "actor": "verifier", "min": 1}
      ]
    },
    {
      "id": 2,
      "name": "river check",
      "tags": ["hydro"],
      "prompt": "Name the river in Veloria.",
      "checks": [
        {"name": "names-river", "type": "regex", "pattern": "Amsel River"}
      ]
    }
  ]
}`
	s.writeSuite("evals/geo.json", suite)
	planJSON := `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {
    "agents": {"verifier": {"definition": "agents/verifier.md", "allow": ["Read"]}}
  },
  "targets": {
    "alpha": {"adapter": "replay", "model": "model-alpha"},
    "beta": {"adapter": "replay", "model": "model-beta"}
  }
}`
	planPath := s.writePlan("plan.json", planJSON)

	delegatedPass := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"model-alpha","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		`{"type":"request","id":"req-agent","agent":"caller","tool":"Agent","input":{"subagent_type":"verifier"},"equivalent":{"tool":"Agent","input":{"subagent_type":"verifier"}}}`,
		`{"type":"agent","id":"ag-1","name":"verifier","createdBy":"req-agent"}`,
		`{"type":"request","id":"req-read","agent":"ag-1","tool":"Read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"req-read","status":"succeeded"}`,
		`{"type":"result","request":"req-agent","status":"succeeded"}`,
		`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}
	wrongModelEvents := answerEventsFor("model-rogue", "low", "Amsel River")

	replay := s.newReplayAdapter("replay", nil, "", 0)
	actorDescribe := `{"contractVersions":[1],"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"},"capabilities":["answer","requests","results","delegation","agents"],"settings":[{"name":"effort","values":["low","high"]}],"shortModelNames":["swift","steady"]}`
	fx := map[string]any{
		"describe": json.RawMessage(actorDescribe),
		"runs": []map[string]any{
			{"when": map[string]any{"case": "geo:1", "model": "model-alpha"}, "events": rawEvents(delegatedPass)},
			{"when": map[string]any{"case": "geo:2", "model": "model-alpha"}, "events": rawEvents(answerEventsFor("model-alpha", "low", "Wrong River"))},
			{"when": map[string]any{"case": "geo:1", "model": "model-beta"}, "events": rawEvents(answerEventsFor("model-beta", "low", "Lindmark"))},
			{"when": map[string]any{"case": "geo:2", "model": "model-beta"}, "events": rawEvents(wrongModelEvents)},
		},
	}
	encodedFx, err := json.Marshal(fx)
	if err != nil {
		t.Fatal(err)
	}
	replay.writeFixture(string(encodedFx))
	replay.register("replay")

	prevEnv, prevRes := s.runJSON("preview", planPath, "--tag", "smoke")
	if prevRes.exit != 0 || !prevEnv.OK {
		t.Fatalf("preview --tag smoke: exit %d\n%s", prevRes.exit, prevRes.stdout)
	}
	var prevData struct {
		Cases []struct {
			Case string   `json:"case"`
			Tags []string `json:"tags"`
		} `json:"cases"`
	}
	decodeData(t, prevEnv, &prevData)
	if len(prevData.Cases) != 1 || prevData.Cases[0].Case != "geo:1" {
		t.Fatalf("preview --tag smoke cases = %+v", prevData.Cases)
	}

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 4 {
		t.Fatalf("run: exit %d, want 4\n%s%s", res.exit, res.stdout, res.stderr)
	}
	ran := decodeResult(t, res.stdout)

	query := func(args ...string) (findingsViewData, envelope) {
		t.Helper()
		full := append([]string{"show", ran.Batch}, args...)
		env, out := s.runJSON(full...)
		if out.exit != 0 || !env.OK {
			t.Fatalf("show %v: exit %d\n%s%s", args, out.exit, out.stdout, out.stderr)
		}
		var d findingsViewData
		decodeData(t, env, &d)
		if d.Kind != "findings" {
			t.Fatalf("show %v kind = %q, want findings", args, d.Kind)
		}
		return d, env
	}

	dCase, _ := query("--case", "geo:2")
	if len(dCase.Findings) != 2 {
		t.Errorf("--case geo:2 = %d findings, want 2: %+v", len(dCase.Findings), dCase.Findings)
	}
	for _, f := range dCase.Findings {
		if f.Case != "geo:2" {
			t.Errorf("--case geo:2 matched %q", f.Case)
		}
	}

	dTarget, _ := query("--target", "alpha")
	if len(dTarget.Findings) != 3 {
		t.Errorf("--target alpha = %d findings, want 3", len(dTarget.Findings))
	}
	for _, f := range dTarget.Findings {
		if f.Target != "alpha" {
			t.Errorf("--target alpha matched %q", f.Target)
		}
	}

	dModelPlanned, _ := query("--model", "model-alpha")
	if len(dModelPlanned.Findings) != 3 {
		t.Errorf("--model model-alpha = %d findings, want 3", len(dModelPlanned.Findings))
	}
	for _, f := range dModelPlanned.Findings {
		if f.Model != "model-alpha" {
			t.Errorf("--model model-alpha matched model %q", f.Model)
		}
	}
	dModelReported, _ := query("--model", "model-rogue")
	if len(dModelReported.Findings) != 1 || dModelReported.Findings[0].Case != "geo:2" || dModelReported.Findings[0].Target != "beta" {
		t.Errorf("--model model-rogue = %+v", dModelReported.Findings)
	}

	dAgent, _ := query("--agent", "verifier")
	if len(dAgent.Findings) != 2 {
		t.Errorf("--agent verifier = %d findings, want 2: %+v", len(dAgent.Findings), dAgent.Findings)
	}
	for _, f := range dAgent.Findings {
		if f.Check != "verifier-read" {
			t.Errorf("--agent verifier matched unexpected check %q", f.Check)
		}
	}
	dCaller, _ := query("--agent", "caller")
	if len(dCaller.Findings) != 4 {
		t.Errorf("--agent caller = %d findings, want 4 (all last_message checks): %+v", len(dCaller.Findings), dCaller.Findings)
	}
	for _, f := range dCaller.Findings {
		if f.Check == "verifier-read" {
			t.Errorf("--agent caller matched delegated verifier-read check: %+v", f)
		}
	}

	dTag, _ := query("--tag", "smoke")
	if len(dTag.Findings) != 4 {
		t.Errorf("--tag smoke = %d findings, want 4", len(dTag.Findings))
	}
	for _, f := range dTag.Findings {
		if f.Case != "geo:1" {
			t.Errorf("--tag smoke matched %q", f.Case)
		}
	}
	dTagOr, _ := query("--tag", "smoke", "--tag", "hydro")
	if len(dTagOr.Findings) != 6 {
		t.Errorf("--tag smoke --tag hydro = %d findings, want 6", len(dTagOr.Findings))
	}
	dTagMissing, _ := query("--tag", "nonexistent")
	if len(dTagMissing.Findings) != 0 {
		t.Errorf("--tag nonexistent = %d findings, want 0", len(dTagMissing.Findings))
	}

	dCheck, _ := query("--check", "names-river")
	if len(dCheck.Findings) != 2 {
		t.Errorf("--check names-river = %d findings, want 2", len(dCheck.Findings))
	}
	for _, f := range dCheck.Findings {
		if f.Check != "names-river" {
			t.Errorf("--check names-river matched %q", f.Check)
		}
	}

	dOutcome, _ := query("--outcome", "failed")
	if len(dOutcome.Findings) != 2 {
		t.Errorf("--outcome failed = %d findings, want 2: %+v", len(dOutcome.Findings), dOutcome.Findings)
	}
	for _, f := range dOutcome.Findings {
		if f.Outcome != "failed" {
			t.Errorf("--outcome failed matched %q", f.Outcome)
		}
	}

	dStatus, _ := query("--status", "set aside")
	if len(dStatus.Findings) != 1 || dStatus.Findings[0].Target != "beta" || dStatus.Findings[0].Case != "geo:2" {
		t.Errorf("--status 'set aside' = %+v", dStatus.Findings)
	}

	dChange, _ := query("--change", "skill-revision")
	if len(dChange.Findings) != 0 {
		t.Errorf("--change skill-revision = %d findings, want 0", len(dChange.Findings))
	}

	dCombined, _ := query("--target", "alpha", "--tag", "geo", "--agent", "verifier", "--outcome", "passed", "--status", "completed", "--check", "verifier-read", "--case", "geo:1", "--model", "model-alpha")
	if len(dCombined.Findings) != 1 || dCombined.Findings[0].Check != "verifier-read" {
		t.Errorf("combined filter = %+v", dCombined.Findings)
	}

	unfilteredEnv, _ := s.runJSON("show", ran.Batch)
	var bd showBatchData
	decodeData(t, unfilteredEnv, &bd)
	var unfilteredID string
	for _, ev := range bd.Evaluations {
		if ev.Target == "alpha" {
			for _, tr := range ev.Trials {
				if tr.Case == "geo:1" {
					for _, fn := range tr.Findings {
						if fn.Check == "verifier-read" {
							unfilteredID = fn.ID
						}
					}
				}
			}
		}
	}
	if unfilteredID == "" || dCombined.Findings[0].ID != unfilteredID {
		t.Errorf("finding ID changed after filtering: unfiltered=%q filtered=%q", unfilteredID, dCombined.Findings[0].ID)
	}

	badOutcomeEnv, badOutcomeRes := s.runJSON("show", ran.Batch, "--outcome", "bogus")
	expectError(t, badOutcomeEnv, badOutcomeRes, 2, "invalid_flag")
	badStatusEnv, badStatusRes := s.runJSON("show", ran.Batch, "--status", "bogus")
	expectError(t, badStatusEnv, badStatusRes, 2, "invalid_flag")
	badChangeEnv, badChangeRes := s.runJSON("show", ran.Batch, "--change", "bogus")
	expectError(t, badChangeEnv, badChangeRes, 2, "invalid_flag")
	skillOnShowEnv, skillOnShowRes := s.runJSON("show", ran.Batch, "--skill", "anything")
	expectError(t, skillOnShowEnv, skillOnShowRes, 2, "invalid_flag")
}

func TestShowCompactRegexFindingsLinkToEvidenceWithoutExcerpts(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := s.writeSuite("evals/data.json", `{"version":1,"evals":[{"id":1,"prompt":"Write a note.","checks":[
		{"name":"answer","type":"regex","pattern":"sample"},
		{"name":"trace","type":"regex","pattern":"sample","target":"trace"},
		{"name":"file","type":"regex","pattern":"sample","target":{"source":"file","path":"note.txt"}}
	]}]}`)
	plan := s.writePlan("plan.json", planFor(suite, "replay"))
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, map[string]any{
		"events": rawEvents(answerEvents("sample ANSWER_MARKER")), "harnessOutput": "sample TRACE_MARKER",
		"writeFiles": map[string]string{"note.txt": "sample FILE_MARKER"},
	})
	r, res := runConfirmed(t, s, plan)
	if res.exit != 0 {
		t.Fatalf("run: %s", res.stdout)
	}
	env, out := s.runJSON("show", r.Batch, "--limit", "3")
	var d findingsViewData
	decodeData(t, env, &d)
	if out.exit != 0 || len(d.Findings) != 3 || strings.Contains(out.stdout, "_MARKER") {
		t.Fatalf("compact regex results: %s", out.stdout)
	}
	for _, f := range d.Findings {
		marker := strings.ToUpper(f.Check) + "_MARKER"
		_, detail := s.runJSON("show", f.ID)
		if detail.exit != 0 || !strings.Contains(detail.stdout, marker) || len(f.Evidence) == 0 {
			t.Fatalf("missing excerpt or evidence for %s: %s", f.Check, detail.stdout)
		}
	}
	first, _ := s.runJSON("show", r.Batch, "--limit", "1")
	cursor := decodePage(t, first).NextCursor
	path := filepath.Join(r.Folder, "attempts", "1", "events.jsonl")
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"removed", "resized", "restored"} {
		switch change {
		case "resized":
			if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		case "restored":
			if err := os.Rename(path+".original", path); err != nil {
				t.Fatal(err)
			}
		}
		env, out := s.runJSON("show", r.Batch, "--cursor", cursor)
		if change != "restored" {
			expectError(t, env, out, 2, "results_changed")
		} else if out.exit != 0 || !strings.Contains(out.stdout, d.Findings[1].ID) {
			t.Fatalf("restored evidence: %s", out.stdout)
		}
	}
}

func TestShowPaginationDefaultLimit50BoundsAndTwoFindingsWithoutTrial(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	var checks []map[string]any
	for i := 1; i <= 55; i++ {
		checks = append(checks, map[string]any{
			"name":   fmt.Sprintf("check-%02d", i),
			"type":   "file_exists",
			"path":   "notes/out.txt",
			"exists": true,
		})
	}
	suiteBytes, err := json.Marshal(map[string]any{
		"version": 1,
		"evals": []map[string]any{{
			"id":     1,
			"name":   "many checks",
			"prompt": "PROMPT_CANARY_PAGE_9182: create notes/out.txt.",
			"checks": checks,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.writeSuite("evals/many.json", string(suiteBytes))
	planPath := s.writePlan("plan.json", planFor("evals/many.json", "replay"))
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setRunWith(answerEvents("ANSWER_CANARY_PAGE_7364: created the file."), map[string]any{
		"harnessOutput": "TRACE_CANARY_PAGE_5541\n",
		"writeFiles":    map[string]string{"notes/out.txt": "FILE_CANARY_PAGE_3320\n"},
	})
	replay.register("replay")

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	ran := decodeResult(t, res.stdout)

	p1Env, p1Res := s.runJSON("show", ran.Batch)
	if p1Res.exit != 0 || !p1Env.OK {
		t.Fatalf("default show page 1: exit %d\n%s", p1Res.exit, p1Res.stdout)
	}
	p1 := decodePage(t, p1Env)
	var p1Batch showBatchData
	decodeData(t, p1Env, &p1Batch)
	if p1.Limit != 50 || p1.Returned != 50 || p1.Total != 55 || p1.NextCursor == "" || len(p1Batch.Evaluations[0].Trials[0].Findings) != 50 {
		t.Fatalf("default page 1 = page:%+v findings:%d", p1, len(p1Batch.Evaluations[0].Trials[0].Findings))
	}

	p2Env, p2Res := s.runJSON("show", ran.Batch, "--cursor", p1.NextCursor)
	if p2Res.exit != 0 || !p2Env.OK {
		t.Fatalf("default show page 2: exit %d\n%s", p2Res.exit, p2Res.stdout)
	}
	p2 := decodePage(t, p2Env)
	var p2Batch showBatchData
	decodeData(t, p2Env, &p2Batch)
	if p2.Limit != 50 || p2.Returned != 5 || p2.Total != 55 || p2.NextCursor != "" || len(p2Batch.Evaluations[0].Trials[0].Findings) != 5 {
		t.Fatalf("default page 2 = page:%+v findings:%d", p2, len(p2Batch.Evaluations[0].Trials[0].Findings))
	}
	seenIDs := map[string]bool{}
	for _, f := range p1Batch.Evaluations[0].Trials[0].Findings {
		seenIDs[f.ID] = true
	}
	for _, f := range p2Batch.Evaluations[0].Trials[0].Findings {
		if seenIDs[f.ID] {
			t.Errorf("duplicate finding ID across default pages: %s", f.ID)
		}
		seenIDs[f.ID] = true
	}
	if len(seenIDs) != 55 {
		t.Errorf("total distinct findings across default pages = %d, want 55", len(seenIDs))
	}

	for _, bad := range [][]string{
		{"show", ran.Batch, "--limit", "0"},
		{"show", ran.Batch, "--limit", "-1"},
		{"show", ran.Batch, "--limit", "201"},
		{"show", ran.Batch, "--limit", "abc"},
		{"show", ran.Batch, "--limit="},
		{"show", ran.Batch, "--limit", "2", "--limit", "3"},
	} {
		bEnv, bRes := s.runJSON(bad...)
		expectError(t, bEnv, bRes, 2, "invalid_flag")
	}

	maxEnv, maxRes := s.runJSON("show", ran.Batch, "--limit", "200")
	if maxRes.exit != 0 || !maxEnv.OK {
		t.Fatalf("--limit 200: exit %d\n%s", maxRes.exit, maxRes.stdout)
	}
	maxP := decodePage(t, maxEnv)
	if maxP.Limit != 200 || maxP.Returned != 55 || maxP.Total != 55 || maxP.NextCursor != "" {
		t.Errorf("--limit 200 page = %+v", maxP)
	}

	twoEnv, twoRes := s.runJSON("show", ran.Batch, "--limit", "2")
	if twoRes.exit != 0 || !twoEnv.OK {
		t.Fatalf("--limit 2: exit %d\n%s", twoRes.exit, twoRes.stdout)
	}
	twoP := decodePage(t, twoEnv)
	var twoData findingsViewData
	decodeData(t, twoEnv, &twoData)
	if twoData.Kind != "findings" || len(twoData.Findings) != 2 || twoP.Limit != 2 || twoP.Returned != 2 || twoP.Total != 55 || twoP.NextCursor == "" {
		t.Fatalf("--limit 2 = %+v page=%+v", twoData, twoP)
	}
	for _, leaked := range []string{"PROMPT_CANARY_PAGE_9182", "ANSWER_CANARY_PAGE_7364", "TRACE_CANARY_PAGE_5541", "FILE_CANARY_PAGE_3320", "check-03", "check-55"} {
		if strings.Contains(twoRes.stdout, leaked) {
			t.Errorf("--limit 2 leaked trial content %q:\n%s", leaked, twoRes.stdout)
		}
	}

	nextEnv, nextRes := s.runJSON("show", ran.Batch, "--cursor", twoP.NextCursor)
	if nextRes.exit != 0 || !nextEnv.OK {
		t.Fatalf("findings page 2: exit %d\n%s", nextRes.exit, nextRes.stdout)
	}
	var nextData findingsViewData
	decodeData(t, nextEnv, &nextData)
	if nextData.Kind != "findings" || len(nextData.Findings) != 2 || nextData.Findings[0].Check != "check-03" || nextData.Findings[1].Check != "check-04" {
		t.Fatalf("findings page 2 = %+v", nextData)
	}

	badCurEnv, badCurRes := s.runJSON("show", ran.Batch, "--cursor", "not-valid-base64!")
	expectError(t, badCurEnv, badCurRes, 2, "cursor_invalid")

	incompleteCur := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"a":"show","w":"batch","h":"deadbeef","o":0,"l":50}`))
	incCurEnv, incCurRes := s.runJSON("show", ran.Batch, "--cursor", incompleteCur)
	expectError(t, incCurEnv, incCurRes, 2, "cursor_invalid")

	rawP1Cur, err := base64.RawURLEncoding.DecodeString(p1.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	atEndCur := base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(rawP1Cur), `"o":50`, `"o":55`, 1)))
	atEndEnv, atEndRes := s.runJSON("show", ran.Batch, "--cursor", atEndCur)
	expectError(t, atEndEnv, atEndRes, 2, "cursor_invalid")

	batchWithLimEnv, batchWithLimRes := s.runJSON("show", ran.Batch, "--limit", "2", "--cursor", p1.NextCursor)
	if batchWithLimRes.exit != 0 || !batchWithLimEnv.OK {
		t.Fatalf("continue batch cursor with --limit 2: exit %d\n%s", batchWithLimRes.exit, batchWithLimRes.stdout)
	}
	var bwl struct {
		Kind        string `json:"kind"`
		Batch       string `json:"batch"`
		Evaluations []struct {
			Trials []struct {
				Findings []struct {
					Check string `json:"check"`
				} `json:"findings"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, batchWithLimEnv, &bwl)
	if bwl.Kind != "" || bwl.Batch != ran.Batch || len(bwl.Evaluations) != 1 || len(bwl.Evaluations[0].Trials[0].Findings) != 2 || bwl.Evaluations[0].Trials[0].Findings[0].Check != "check-51" {
		t.Fatalf("continuing batch cursor with --limit switched view or dropped findings: %s", batchWithLimRes.stdout)
	}
	bwlPage := decodePage(t, batchWithLimEnv)
	if bwlPage.NextCursor == "" {
		t.Fatalf("expected nextCursor after 52/55 findings")
	}
	bwlNextEnv, bwlNextRes := s.runJSON("show", ran.Batch, "--cursor", bwlPage.NextCursor)
	if bwlNextRes.exit != 0 || !bwlNextEnv.OK {
		t.Fatalf("page 3 from batch cursor: exit %d\n%s", bwlNextRes.exit, bwlNextRes.stdout)
	}
	var bwlNext struct {
		Kind        string `json:"kind"`
		Batch       string `json:"batch"`
		Evaluations []struct {
			Trials []struct {
				Findings []struct {
					Check string `json:"check"`
				} `json:"findings"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, bwlNextEnv, &bwlNext)
	if bwlNext.Kind != "" || len(bwlNext.Evaluations) != 1 || len(bwlNext.Evaluations[0].Trials[0].Findings) != 2 || bwlNext.Evaluations[0].Trials[0].Findings[0].Check != "check-53" {
		t.Fatalf("page 3 batch view = %s", bwlNextRes.stdout)
	}

	mismatchFilterEnv, mismatchFilterRes := s.runJSON("show", ran.Batch, "--outcome", "passed", "--cursor", twoP.NextCursor)
	expectError(t, mismatchFilterEnv, mismatchFilterRes, 2, "cursor_invalid")

	trialID := p1Batch.Evaluations[0].Trials[0].ID
	mismatchScopeEnv, mismatchScopeRes := s.runJSON("show", trialID, "--cursor", twoP.NextCursor)
	expectError(t, mismatchScopeEnv, mismatchScopeRes, 2, "cursor_invalid")

	gradesPath := filepath.Join(ran.Folder, "grades.jsonl")
	extraGrade := `{"attempt":1,"target":"main","case":"geo:1","trial":1,"check":"check-01","assessor":"maintainer","outcome":"passed","reason":"verified","time":"2026-12-28T11:00:00Z"}` + "\n"
	gf, err := os.OpenFile(gradesPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gf.WriteString(extraGrade); err != nil {
		_ = gf.Close()
		t.Fatal(err)
	}
	if err := gf.Close(); err != nil {
		t.Fatal(err)
	}

	changedEnv, changedRes := s.runJSON("show", ran.Batch, "--limit", "2", "--cursor", twoP.NextCursor)
	expectError(t, changedEnv, changedRes, 2, "results_changed")
	if !strings.Contains(strings.ToLower(changedEnv.Error.Message), "start again") && !strings.Contains(strings.ToLower(changedEnv.Error.NextAction), "start from the first page") {
		t.Errorf("results_changed error didn't ask to start again: %+v", changedEnv.Error)
	}

	restartEnv, restartRes := s.runJSON("show", ran.Batch, "--limit", "2")
	if restartRes.exit != 0 || !restartEnv.OK {
		t.Fatalf("restart after results_changed: exit %d\n%s", restartRes.exit, restartRes.stdout)
	}
}

func TestShowEvidenceSafetyBinaryAndTamperedIDs(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	planPath := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	rawBinary := []byte{0xff, 0xfe, 0x00, 0x01, 0x42}
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setRunWith(answerEvents("Port Amsel"), map[string]any{
		"harnessOutput": "raw-trace\n",
		"writeFiles":    map[string]string{"bin.dat": "placeholder"},
	})
	replay.register("replay")

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	ran := decodeResult(t, res.stdout)
	binPath := filepath.Join(ran.Folder, "attempts", "1", "changed-files", "bin.dat")
	if err := os.WriteFile(binPath, rawBinary, 0o600); err != nil {
		t.Fatal(err)
	}

	batchEnv, _ := s.runJSON("show", ran.Batch)
	var bd showBatchData
	decodeData(t, batchEnv, &bd)
	trialID := bd.Evaluations[0].Trials[0].ID

	attemptDir := filepath.Join(ran.Folder, "attempts", "1")
	telemetryPath := filepath.Join(attemptDir, "telemetry-0001.json")
	if err := os.WriteFile(telemetryPath, []byte(`{"sample":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	trialEnv, _ := s.runJSON("show", trialID)
	var tv struct {
		Evidence []evidenceRefJSON `json:"evidence"`
	}
	decodeData(t, trialEnv, &tv)
	var binEvID, traceEvID, telemetryID string
	for _, ev := range tv.Evidence {
		if ev.EvidenceKind == "changed-file" && ev.Path == "bin.dat" {
			binEvID = ev.ID
		}
		if ev.EvidenceKind == "harness-output" {
			traceEvID = ev.ID
		}
		if ev.EvidenceKind == "telemetry" {
			telemetryID = ev.ID
		}
	}
	if binEvID == "" || traceEvID == "" || telemetryID == "" {
		t.Fatalf("missing binary/trace evidence refs: %+v", tv.Evidence)
	}

	binEnv, binRes := s.runJSON("show", binEvID)
	if binRes.exit != 0 || !binEnv.OK {
		t.Fatalf("show binary evidence: exit %d\n%s", binRes.exit, binRes.stdout)
	}
	var binDetail struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		Size     int    `json:"size"`
	}
	decodeData(t, binEnv, &binDetail)
	decoded, err := base64.StdEncoding.DecodeString(binDetail.Content)
	if err != nil || binDetail.Encoding != "base64" || binDetail.Size != len(rawBinary) || !bytes.Equal(decoded, rawBinary) {
		t.Errorf("binary evidence = %+v decoded=%x err=%v", binDetail, decoded, err)
	}

	tracePath := filepath.Join(ran.Folder, "attempts", "1", "harness-output")
	if err := os.Chmod(tracePath, 0o666); err != nil {
		t.Fatal(err)
	}
	unsafeEnv, unsafeRes := s.runJSON("show", traceEvID)
	expectError(t, unsafeEnv, unsafeRes, 2, "home_writable_by_others")
	if err := os.Chmod(tracePath, 0o600); err != nil {
		t.Fatal(err)
	}
	if okEnv, okRes := s.runJSON("show", traceEvID); okRes.exit != 0 || !okEnv.OK {
		t.Fatalf("restored 0600 trace failed: exit %d\n%s", okRes.exit, okRes.stdout)
	}

	for _, path := range []string{tracePath, binPath, telemetryPath} {
		if err := os.Truncate(path, (64<<20)+1); err != nil {
			t.Fatal(err)
		}
	}
	for path, id := range map[string]string{tracePath: traceEvID, binPath: binEvID, telemetryPath: telemetryID} {
		large, out := s.runJSON("show", id)
		expectError(t, large, out, 6, "batch_unreadable")
		if !strings.Contains(large.Error.Message, "67108864") {
			t.Errorf("missing size limit for %s: %s", id, out.stdout)
		}
		if err := os.WriteFile(path, []byte("small again"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, small := s.runJSON("show", id); small.exit != 0 || !strings.Contains(small.stdout, "small again") {
			t.Fatalf("small file %s: %s", id, small.stdout)
		}
	}
	secretTarget := s.writeFile("outside-secret.txt", "TOP_SECRET_OUTSIDE", 0o600)
	for path, id := range map[string]string{tracePath: traceEvID, binPath: binEvID, telemetryPath: telemetryID} {
		if err := os.Rename(path, path+".original"); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(secretTarget, path); err != nil {
			t.Fatal(err)
		}
		linked, out := s.runJSON("show", id)
		expectError(t, linked, out, 6, "batch_unreadable")
		if strings.Contains(out.stdout+out.stderr, "TOP_SECRET_OUTSIDE") {
			t.Fatalf("hard link to outside file leaked via %s", id)
		}
		if err := os.Rename(path+".original", path); err != nil {
			t.Fatal(err)
		}
		if restored, out := s.runJSON("show", id); !restored.OK || out.exit != 0 {
			t.Fatalf("restored evidence %s: %s", id, out.stdout)
		}
	}

	name := "bad\x1b[31m\nforged"
	bad := filepath.Join(filepath.Dir(binPath), name)
	if err := os.Rename(binPath, bad); err != nil {
		t.Fatal(err)
	}
	chmod(t, bad, 0o666)
	for _, tc := range []struct {
		code string
		exit int
	}{{"home_writable_by_others", 2}, {"batch_unreadable", 6}} {
		if tc.exit == 6 {
			if err := os.Remove(bad); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(secretTarget, bad); err != nil {
				t.Fatal(err)
			}
		}
		env, out := s.runJSON("show", trialID)
		expectError(t, env, out, tc.exit, tc.code)
		if !strings.Contains(env.Error.Message, name) || (tc.exit == 2 && !strings.Contains(env.Error.NextAction, name)) {
			t.Fatalf("JSON lost filename: %s", out.stdout)
		}
		plain := s.run("show", trialID)
		if plain.exit != tc.exit || strings.Contains(plain.stderr, "\x1b") || strings.Contains(plain.stderr, "\nforged") || !strings.Contains(plain.stderr, `bad\x1b[31m\nforged`) {
			t.Errorf("unsafe or missing terminal diagnostic: %q", plain.stderr)
		}
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(tracePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretTarget, tracePath); err != nil {
		t.Fatal(err)
	}
	symEnv, symRes := s.runJSON("show", traceEvID)
	expectError(t, symEnv, symRes, 6, "batch_unreadable")
	if strings.Contains(symRes.stdout, "TOP_SECRET_OUTSIDE") || strings.Contains(symRes.stderr, "TOP_SECRET_OUTSIDE") {
		t.Errorf("symlink target leaked!")
	}

	writeDoc := savedResultWriter(t, ran.Folder)
	writeDoc(func(doc map[string]any) {
		doc["evaluations"].([]any)[0].(map[string]any)["id"] = "evaluation-20260101-000000-00000000-deadbeefdeadbeef"
	})
	tamperEnv, tamperRes := s.runJSON("show", ran.Batch)
	expectError(t, tamperEnv, tamperRes, 6, "batch_unreadable")
}

func TestShowEvaluationAndTrialPlainTextMatchesBatchFields(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Check metadata parity.",
      "checks": [
        {"name": "weighted-check", "type": "regex", "pattern": "Port Amsel", "weight": 2, "arm": "with-only"}
      ]
    }
  ]
}`
	s.writeSuite("evals/meta.json", suite)
	planPath := s.writePlan("plan.json", planFor("evals/meta.json", "replay"))
	events := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","effort":"high","tools":[],"skills":[],"permissionMode":"default","invokedSkills":["release-notes"],"missing":["model"]}`,
		`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"command":"deploy"},"equivalent":{"tool":"Bash","input":{"command":"deploy"}}}`,
		`{"type":"result","request":"r-1","status":"failed"}`,
		`{"type":"refusal","request":"r-1"}`,
		`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}
	replay := s.newReplayAdapter("replay", events, "", 0)
	replay.register("replay")

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	ran := decodeResult(t, res.stdout)
	batchEnv, _ := s.runJSON("show", ran.Batch)
	var bd showBatchData
	decodeData(t, batchEnv, &bd)
	evalID := bd.Evaluations[0].ID
	trialID := bd.Evaluations[0].Trials[0].ID

	for _, tc := range []struct {
		label string
		id    string
	}{
		{"evaluation", evalID},
		{"trial", trialID},
	} {
		plain := s.run("show", tc.id)
		if plain.exit != 0 {
			t.Fatalf("plain show %s: exit %d\n%s", tc.label, plain.exit, plain.stderr)
		}
		for _, want := range []string{
			"weight 2",
			"arm with-only",
			"prompt invoked skills: release-notes",
			"refusals (enforcement that worked): 1",
			"model: not reported",
			"effort: high",
		} {
			if !strings.Contains(plain.stdout, want) {
				t.Errorf("plain show %s missing %q:\n%s", tc.label, want, plain.stdout)
			}
		}
	}

	replay.setRun(answerEvents("Port Amsel"), "", 0)
	s.writeSuite("evals/meta.json", oneCaseSuite)
	control, result := runConfirmed(t, s, planPath)
	if result.exit != 0 {
		t.Fatalf("metadata control: %s", result.stdout)
	}
	controlEnv, _ := s.runJSON("show", control.Batch)
	decodeData(t, controlEnv, &bd)
	for _, id := range []string{bd.Evaluations[0].ID, bd.Evaluations[0].Trials[0].ID} {
		plain := s.run("show", id)
		if plain.exit != 0 || !strings.Contains(plain.stdout, "model: replay-model-1") {
			t.Fatalf("missing reported model: %s%s", plain.stdout, plain.stderr)
		}
		for _, absent := range []string{"model: not reported", "prompt invoked skills:", "refusals (", "weight 2", "arm with-only", "effort: high"} {
			if strings.Contains(plain.stdout, absent) {
				t.Errorf("plain show %s unexpectedly includes %q:\n%s", id, absent, plain.stdout)
			}
		}
	}
}

func TestShowMultiTargetPaginationPreservesBatchAndEvaluationSummaries(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	var checksA, checksB []map[string]any
	for i := 1; i <= 20; i++ {
		checksA = append(checksA, map[string]any{
			"name": fmt.Sprintf("ca-%02d", i), "type": "regex", "pattern": "Port Amsel",
		})
	}
	for i := 1; i <= 15; i++ {
		checksB = append(checksB, map[string]any{
			"name": fmt.Sprintf("cb-%02d", i), "type": "regex", "pattern": "Port Amsel",
		})
	}
	s1Bytes, err := json.Marshal(map[string]any{
		"version": 1,
		"evals":   []map[string]any{{"id": 1, "prompt": "Suite 1", "checks": checksA}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s2Bytes, err := json.Marshal(map[string]any{
		"version": 1,
		"evals":   []map[string]any{{"id": 1, "prompt": "Suite 2", "checks": checksB}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.writeSuite("evals/s1.json", string(s1Bytes))
	s.writeSuite("evals/s2.json", string(s2Bytes))
	multiPlan := s.writePlan("multi.json", `{
  "version": 1,
  "suites": {
    "s1": {"format": "evalspan", "file": "evals/s1.json"},
    "s2": {"format": "evalspan", "file": "evals/s2.json"}
  },
  "targets": {
    "alpha": {"adapter": "replay", "model": "model-a"},
    "beta": {"adapter": "replay", "model": "model-b"}
  }
}`)
	singlePlan := s.writePlan("single.json", `{
  "version": 1,
  "suites": {
    "s1": {"format": "evalspan", "file": "evals/s1.json"},
    "s2": {"format": "evalspan", "file": "evals/s2.json"}
  },
  "targets": {
    "alpha": {"adapter": "replay", "model": "model-a"}
  }
}`)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	basicDescribe := `{"contractVersions":[1],"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"},"capabilities":["answer"],"settings":[{"name":"effort","values":["low","high"]}],"shortModelNames":["swift","steady"]}`
	fx := map[string]any{
		"describe": json.RawMessage(basicDescribe),
		"runs": []map[string]any{
			{"when": map[string]any{"model": "model-a"}, "events": rawEvents(answerEventsFor("model-a", "low", "Port Amsel"))},
			{"when": map[string]any{"model": "model-b"}, "events": rawEvents(answerEventsFor("model-b", "low", "Port Amsel"))},
		},
	}
	rawFx, err := json.Marshal(fx)
	if err != nil {
		t.Fatal(err)
	}
	replay.writeFixture(string(rawFx))
	replay.register("replay")

	multiRes := s.runAnswering("y\n", "--json", "1", "run", multiPlan)
	if multiRes.exit != 0 {
		t.Fatalf("multi run: exit %d\n%s%s", multiRes.exit, multiRes.stdout, multiRes.stderr)
	}
	multiRan := decodeResult(t, multiRes.stdout)
	p1Env, p1Res := s.runJSON("show", multiRan.Batch)
	if p1Res.exit != 0 || !p1Env.OK {
		t.Fatalf("multi show p1: exit %d\n%s", p1Res.exit, p1Res.stdout)
	}
	p1 := decodePage(t, p1Env)
	if p1.Total != 70 || p1.NextCursor == "" {
		t.Fatalf("multi page 1 = %+v", p1)
	}
	p2Plain := s.run("show", multiRan.Batch, "--cursor", p1.NextCursor)
	if p2Plain.exit != 0 {
		t.Fatalf("multi show p2 plain: exit %d\n%s", p2Plain.exit, p2Plain.stderr)
	}
	for _, want := range []string{
		"Evaluation alpha (replay, model-a)",
		"Evaluation beta (replay, model-b)",
		"Batch " + multiRan.Batch + ": passed",
		"checks: 70 passed, 0 failed",
	} {
		if !strings.Contains(p2Plain.stdout, want) {
			t.Errorf("multi show p2 plain missing %q:\n%s", want, p2Plain.stdout)
		}
	}
	batchIdx := strings.Index(p2Plain.stdout, "Batch "+multiRan.Batch+": passed")
	if batchIdx < 0 || strings.Contains(p2Plain.stdout[batchIdx:], "Suite s1") {
		t.Errorf("multi show p2 printed single-target suite summary under multi-target Batch:\n%s", p2Plain.stdout[max(batchIdx, 0):])
	}

	singleRes := s.runAnswering("y\n", "--json", "1", "run", singlePlan)
	if singleRes.exit != 0 {
		t.Fatalf("single run: exit %d\n%s%s", singleRes.exit, singleRes.stdout, singleRes.stderr)
	}
	singleRan := decodeResult(t, singleRes.stdout)
	singlePlain := s.run("show", singleRan.Batch)
	if singlePlain.exit != 0 {
		t.Fatalf("single show plain: exit %d\n%s", singlePlain.exit, singlePlain.stderr)
	}
	singleBatchIdx := strings.Index(singlePlain.stdout, "Batch "+singleRan.Batch+": passed")
	if singleBatchIdx < 0 || !strings.Contains(singlePlain.stdout[singleBatchIdx:], "Suite s1") || strings.Contains(singlePlain.stdout, "Evaluation alpha") {
		t.Errorf("control single-target show plain unexpected:\n%s", singlePlain.stdout)
	}
}

func TestShowAdapterCorruptedHarnessOutputAndControls(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	outsideSecret := s.writeFile("outside-secret.txt", "OUTSIDE_ADAPTER_SECRET_8811\n", 0o600)
	adapterScript := s.writeFile("bin/rogue-adapter.sh", `#!/bin/sh
if [ "$1" = "describe" ]; then
  printf '%s\n' '{"contractVersions":[1],"adapter":{"name":"rogue","version":"0.1.0"},"harness":{"name":"Rogue Harness","version":"1.0.0"},"capabilities":["answer"],"settings":[{"name":"effort","values":["low"]}],"shortModelNames":["short"]}'
  exit 0
fi
if [ "$1" = "run" ]; then
  req=$(cat)
  ho=$(printf '%s' "$req" | sed -n 's/.*"harnessOutput":"\([^"]*\)".*/\1/p')
  case "$req" in
    *'"attempt":1,'*)
      rm -f "$ho"
      ln -s "`+outsideSecret+`" "$ho"
      ;;
    *)
      printf 'CLEAN_TRACE_2233\n' > "$ho"
      ;;
  esac
  printf '%s\n' '{"type":"start","contract":1,"adapter":{"name":"rogue","version":"0.1.0"},"harness":{"name":"Rogue Harness","version":"1.0.0"}}'
  printf '%s\n' '{"type":"settings","model":"model-a","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}'
  printf '%s\n' '{"type":"message","agent":"caller","text":"Port Amsel","final":true}'
  printf '%s\n' '{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}'
  exit 0
fi
exit 2
`, 0o700)
	regEnv, regRes := s.runJSON("adapter", "register", "rogue", adapterScript)
	if regRes.exit != 0 || !regEnv.OK {
		t.Fatalf("register rogue: exit %d\n%s%s", regRes.exit, regRes.stdout, regRes.stderr)
	}

	s.writeSuite("evals/two.json", `{
  "version": 1,
  "evals": [
    {"id": 1, "prompt": "Case one prompt", "checks": [{"name": "c1", "type": "regex", "pattern": "Port Amsel"}]},
    {"id": 2, "prompt": "Case two prompt", "checks": [{"name": "c2", "type": "regex", "pattern": "Port Amsel"}]}
  ]
}`)
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "evals/two.json"}},
  "targets": {"main": {"adapter": "rogue", "model": "model-a"}}
}`)

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 3 {
		t.Fatalf("run: exit %d, want 3\n%s%s", res.exit, res.stdout, res.stderr)
	}
	ran := decodeResult(t, res.stdout)
	batchEnv, batchRes := s.runJSON("show", ran.Batch)
	if batchRes.exit != 0 || !batchEnv.OK {
		t.Fatalf("show batch: exit %d\n%s", batchRes.exit, batchRes.stdout)
	}
	var bd showBatchData
	decodeData(t, batchEnv, &bd)
	t1ID := bd.Evaluations[0].Trials[0].ID
	t2ID := bd.Evaluations[0].Trials[1].ID
	f1ID := bd.Evaluations[0].Trials[0].Findings[0].ID

	t1Env, t1Res := s.runJSON("show", t1ID)
	if t1Res.exit != 0 || !t1Env.OK {
		t.Fatalf("show adapter-error trial 1: exit %d\n%s", t1Res.exit, t1Res.stdout)
	}
	if strings.Contains(t1Res.stdout, "OUTSIDE_ADAPTER_SECRET_8811") {
		t.Fatalf("trial 1 leaked symlink target")
	}
	var t1View struct {
		Evidence []evidenceRefJSON `json:"evidence"`
	}
	decodeData(t, t1Env, &t1View)
	for _, ev := range t1View.Evidence {
		if ev.EvidenceKind == "harness-output" {
			t.Errorf("corrupted harness-output should be omitted from adapter-error trial refs: %+v", t1View.Evidence)
		}
	}

	if f1Env, f1Res := s.runJSON("show", f1ID); f1Res.exit != 0 || !f1Env.OK {
		t.Fatalf("show adapter-error finding 1: exit %d\n%s", f1Res.exit, f1Res.stdout)
	}
	if incEnv, incRes := s.runJSON("show", ran.Batch, "--outcome", "inconclusive"); incRes.exit != 0 || !incEnv.OK {
		t.Fatalf("show --outcome inconclusive: exit %d\n%s", incRes.exit, incRes.stdout)
	}

	t2Env, t2Res := s.runJSON("show", t2ID)
	if t2Res.exit != 0 || !t2Env.OK {
		t.Fatalf("show healthy trial 2: exit %d\n%s", t2Res.exit, t2Res.stdout)
	}
	var t2View struct {
		Evidence []evidenceRefJSON `json:"evidence"`
	}
	decodeData(t, t2Env, &t2View)
	var t2PromptID, t2TraceID string
	for _, ev := range t2View.Evidence {
		if ev.EvidenceKind == "prompt" {
			t2PromptID = ev.ID
		}
		if ev.EvidenceKind == "harness-output" {
			t2TraceID = ev.ID
		}
	}
	if t2PromptID == "" || t2TraceID == "" {
		t.Fatalf("missing trial 2 evidence refs: %+v", t2View.Evidence)
	}
	if evEnv, evRes := s.runJSON("show", t2PromptID); evRes.exit != 0 || !evEnv.OK {
		t.Fatalf("show healthy trial 2 prompt blocked by trial 1 symlink: exit %d\n%s", evRes.exit, evRes.stdout)
	}

	t1TracePath := filepath.Join(ran.Folder, "attempts", "1", "harness-output")
	if err := os.Remove(t1TracePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(t1TracePath, []byte("world-writable"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(t1TracePath, 0o666); err != nil {
		t.Fatal(err)
	}
	unsafeEnv, unsafeRes := s.runJSON("show", t1ID)
	expectError(t, unsafeEnv, unsafeRes, 2, "home_writable_by_others")
	if os.Geteuid() != 0 {
		chmod(t, t1TracePath, 0o000)
		denied, out := s.runJSON("show", t1ID)
		expectError(t, denied, out, 6, "batch_unreadable")
	}
	chmod(t, t1TracePath, 0o600)
	if _, out := s.runJSON("show", t1ID); out.exit != 0 || !strings.Contains(out.stdout, `"evidenceKind":"harness-output"`) {
		t.Fatalf("restored adapter-error evidence: %s", out.stdout)
	}

	t2TracePath := filepath.Join(ran.Folder, "attempts", "2", "harness-output")
	if err := os.Remove(t2TracePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, t2TracePath); err != nil {
		t.Fatal(err)
	}
	symEnv, symRes := s.runJSON("show", t2TraceID)
	expectError(t, symEnv, symRes, 6, "batch_unreadable")
	if strings.Contains(symRes.stdout, "OUTSIDE_ADAPTER_SECRET_8811") {
		t.Fatalf("healthy trial symlink leaked secret")
	}
}

func TestTagFilterBeforeAgentSelectionAndAliasCollisions(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "---\nname: verifier\n---\nVerify.\n", 0o600)
	s.writeFile("agents/a.md", "---\nname: shared-fm\n---\nAlpha.\n", 0o600)
	s.writeFile("agents/b.md", "---\nname: shared-fm\n---\nBeta.\n", 0o600)
	s.writeFile("agents/c.md", "---\nname: beta\n---\nGamma.\n", 0o600)

	s.writeSuite("evals/order.json", `{
  "version": 1,
  "evals": [
    {"id": 1, "tags": ["a"], "prompt": "Case 1", "checks": [{"name": "c1", "type": "regex", "pattern": "x", "actor": "caller"}]},
    {"id": 2, "tags": ["b"], "prompt": "Case 2", "checks": [{"name": "c2", "type": "tool_used", "tool": "Read", "actor": "verifier"}]}
  ]
}`)
	orderPlan := s.writePlan("order.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "evals/order.json"}},
  "targets": {
    "alpha": {"adapter": "replay", "model": "model-a"},
    "beta": {"adapter": "replay", "model": "model-b", "agents": {"verifier": {"definition": "agents/verifier.md", "allow": ["Read"]}}}
  }
}`)

	s.writeSuite("evals/aliases.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Test agent aliases",
      "checks": [
        {"name": "alpha-check", "type": "tool_used", "tool": "Read", "actor": "alpha", "min": 1},
        {"name": "beta-check", "type": "tool_used", "tool": "Read", "actor": "beta", "min": 1},
        {"name": "gamma-check", "type": "tool_used", "tool": "Read", "actor": "gamma", "min": 1}
      ]
    }
  ]
}`)
	aliasPlan := s.writePlan("aliases.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "evals/aliases.json"}},
  "targets": {
    "t": {
      "adapter": "replay",
      "model": "model-a",
      "agents": {
        "alpha": {"definition": "agents/a.md", "allow": ["Read"]},
        "beta": {"definition": "agents/b.md", "allow": ["Read"]},
        "gamma": {"definition": "agents/c.md", "allow": ["Read"]}
      }
    }
  }
}`)

	replay := s.newReplayAdapter("replay", answerEventsFor("model-a", "low", "Port Amsel"), "", 0)
	replay.register("replay")

	prevEnv, prevRes := s.runJSON("preview", orderPlan, "--agent", "caller", "--agent", "verifier", "--tag", "b")
	if prevRes.exit != 0 || !prevEnv.OK {
		t.Fatalf("preview --agent caller --agent verifier --tag b: exit %d\n%s", prevRes.exit, prevRes.stdout)
	}
	var prevData struct {
		Targets []struct {
			Name string `json:"name"`
		} `json:"targets"`
		Cases []struct {
			Case string `json:"case"`
		} `json:"cases"`
	}
	decodeData(t, prevEnv, &prevData)
	if len(prevData.Targets) != 1 || prevData.Targets[0].Name != "beta" || len(prevData.Cases) != 1 || prevData.Cases[0].Case != "s:2" {
		t.Errorf("preview --tag b selected %+v, want target beta and case s:2", prevData)
	}

	ctrlAEnv, ctrlARes := s.runJSON("preview", orderPlan, "--agent", "caller", "--agent", "verifier", "--tag", "a")
	if ctrlARes.exit != 0 || !ctrlAEnv.OK {
		t.Fatalf("control preview --tag a: exit %d\n%s", ctrlARes.exit, ctrlARes.stdout)
	}
	var ctrlAData struct {
		Targets []struct {
			Name string `json:"name"`
		} `json:"targets"`
	}
	decodeData(t, ctrlAEnv, &ctrlAData)
	if len(ctrlAData.Targets) != 2 {
		t.Errorf("control preview --tag a targets = %+v, want 2", ctrlAData.Targets)
	}

	emptyEnv, emptyRes := s.runJSON("preview", orderPlan, "--agent", "verifier", "--tag", "a")
	expectError(t, emptyEnv, emptyRes, 2, "selection_empty")

	runRes := s.runAnswering("y\n", "--json", "1", "run", aliasPlan)
	if runRes.exit != 3 {
		t.Fatalf("alias run: exit %d, want 3\n%s%s", runRes.exit, runRes.stdout, runRes.stderr)
	}
	ran := decodeResult(t, runRes.stdout)

	queryChecks := func(agent string) []string {
		t.Helper()
		env, out := s.runJSON("show", ran.Batch, "--agent", agent)
		if out.exit != 0 || !env.OK {
			t.Fatalf("show --agent %s: exit %d\n%s", agent, out.exit, out.stdout)
		}
		var d findingsViewData
		decodeData(t, env, &d)
		var names []string
		for _, f := range d.Findings {
			names = append(names, f.Check)
		}
		return names
	}
	if got := queryChecks("shared-fm"); len(got) != 2 || got[0] != "alpha-check" || got[1] != "beta-check" {
		t.Errorf("show --agent shared-fm = %v, want [alpha-check beta-check]", got)
	}
	if got := queryChecks("beta"); len(got) != 1 || got[0] != "beta-check" {
		t.Errorf("show --agent beta = %v, want [beta-check] (gamma must not collide)", got)
	}
	if got := queryChecks("gamma"); len(got) != 1 || got[0] != "gamma-check" {
		t.Errorf("control show --agent gamma = %v, want [gamma-check]", got)
	}
	writePlan := savedDocumentWriter(t, filepath.Join(ran.Folder, "plan.json"))
	for _, name := range []string{"", "bad/name", "t", "T"} {
		writePlan(func(doc map[string]any) {
			targets := doc["targets"].([]any)
			target := targets[0].(map[string]any)
			dup := make(map[string]any)
			for k, v := range target {
				dup[k] = v
			}
			dup["name"] = name
			doc["targets"] = append(targets, dup)
		})
		env, out := s.runJSON("show", ran.Batch, "--agent", "shared-fm")
		expectError(t, env, out, 6, "batch_unreadable")
	}
	writePlan(func(map[string]any) {})
	if got := queryChecks("shared-fm"); len(got) != 2 {
		t.Errorf("restored aliases = %v", got)
	}
}
