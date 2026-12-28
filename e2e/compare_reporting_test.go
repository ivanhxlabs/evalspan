package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCompareHistoryAndContextEvidence(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("geo.json", oneCaseSuite)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	plan := s.writePlan("p.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
	run := func(details map[string]any, exit int) runResult {
		t.Helper()
		a.setRun(eventsWithSettings("Replay Harness", "7.2.0", "replay-model-1", "low", details, "Port Amsel"), "", 0)
		r, out := runConfirmed(t, s, plan)
		if out.exit != exit {
			t.Fatalf("run: %d %s", out.exit, out.stdout)
		}
		return r
	}
	history := func(file string) runResult {
		return run(map[string]any{"history": map[string]any{"messages": []string{"private conversation"}}, "historyFile": file}, 0)
	}
	base, same, different := history("one.json"), history("one.json"), history("two.json")
	compare := func(b, c runResult, want int) {
		t.Helper()
		rep := comparisonFor(t, s, b.Evaluations[0].ID, c.Evaluations[0].ID, "model")
		if rep.Counts.ComparedCases != want || rep.Counts.ExcludedPairs != 1-want {
			t.Fatalf("counts %+v, want %d compared, excluded %+v", rep.Counts, want, rep.Excluded)
		}
		if want == 0 && (len(rep.Changed) != 1 || rep.Changed[0].Field != "history" || strings.Contains(strings.Join(rep.Excluded[0].Reasons, " "), "private conversation")) {
			t.Errorf("history difference: %+v %+v", rep.Changed, rep.Excluded)
		}
	}
	compare(base, same, 1)
	compare(base, different, 0)
	for _, r := range []runResult{base, same, different} {
		savedDocumentWriter(t, filepath.Join(r.Folder, "plan.json"))(func(doc map[string]any) { doc["cases"].([]any)[0].(map[string]any)["historyFile"] = "one.json" })
	}
	compare(base, same, 1)
	compare(base, different, 0)
	compare(different, different, 0)

	valid := []any{"guide.md", map[string]any{"path": "AGENTS.md", "sha256": strings.Repeat("a", 64)}}
	good := run(map[string]any{"contextFiles": valid}, 0)
	edit := savedDocumentWriter(t, filepath.Join(good.Folder, "plan.json"))
	setFiles := func(files any) {
		edit(func(doc map[string]any) { doc["targets"].([]any)[0].(map[string]any)["contextFiles"] = files })
	}
	for _, bad := range []any{true, 23, map[string]any{"path": "other.md"}, []any{nil}, []any{" "}, []any{map[string]any{"file": "invalid"}}, []any{map[string]any{"path": "p", "sha256": "bad"}}} {
		broken := run(map[string]any{"contextFiles": bad}, 3)
		if tr := broken.Evaluations[0].Trials[0]; tr.Status != "adapter error" {
			t.Fatalf("invalid context accepted: %+v", tr)
		}
		setFiles(bad)
		env, out := s.runJSON("compare", good.Evaluations[0].ID, good.Evaluations[0].ID, "--change", "model")
		expectError(t, env, out, 6, "batch_unreadable")
	}
	setFiles(valid)
	compare(good, good, 1)
}

func TestCompareContributingFindingsAndAssessors(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("geo.json", oneCaseSuite)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-2", "trial": 2}, "events": rawEvents(answerEventsFor("other-model", "low", "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Wrong"))},
	}, nil)
	a.register("replay")
	plan := s.writePlan("p.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},"trials":3,"defaults":{"adapter":"replay","effort":"low"},"targets":{"base":{"model":"replay-model-1"},"cand":{"model":"replay-model-2"}},"comparisons":[{"baseline":"base","candidate":"cand","change":"model"}]}`)
	r, out := runConfirmed(t, s, plan)
	if out.exit != 4 {
		t.Fatalf("run: %d %s", out.exit, out.stdout)
	}
	ids := evalIDByTarget(t, r)
	rep := comparisonFor(t, s, ids["base"], ids["cand"], "model")
	if rep.Counts.Regressions != 1 || len(rep.Cases[0].Checks[0].Candidate.FindingIDs) != 2 {
		t.Fatalf("regression: %+v", rep)
	}
	show := func(args ...string) []string {
		t.Helper()
		env, out := s.runJSON(append([]string{"show", ids["cand"]}, args...)...)
		if out.exit != 0 {
			t.Fatalf("show: %d %s", out.exit, out.stdout)
		}
		var view struct {
			Findings []struct {
				ID string `json:"id"`
			} `json:"findings"`
		}
		decodeData(t, env, &view)
		var found []string
		for _, f := range view.Findings {
			found = append(found, f.ID)
		}
		return found
	}
	if got := show("--change", "model"); !slices.Equal(got, rep.Cases[0].Checks[0].Candidate.FindingIDs) {
		t.Errorf("contributors: %v", got)
	}
	if len(show("--status", "set aside")) != 1 || len(show("--change", "model", "--status", "set aside")) != 0 {
		t.Error("set-aside finding membership")
	}

	appendGrade := func(attempt int, assessor string) {
		t.Helper()
		f, err := os.OpenFile(filepath.Join(r.Folder, "grades.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.NewEncoder(f).Encode(map[string]any{"attempt": attempt, "target": "cand", "case": "geo:7", "trial": 1, "check": "names-capital", "assessor": assessor, "outcome": "failed", "reason": "checked", "time": "2026-01-01T00:00:00Z"}); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	attempt := 0
	for _, ev := range r.Evaluations {
		if ev.Target == "cand" {
			if err := json.Unmarshal(ev.Trials[0].Attempt, &attempt); err != nil {
				t.Fatal(err)
			}
		}
	}
	appendGrade(attempt, "judge-b")
	env, bad := s.runJSON("show", r.Batch)
	expectError(t, env, bad, 6, "batch_unreadable")
	appendGrade(attempt, "evalspan")
	appendGrade(attempt, "maintainer")
	if got := comparisonFor(t, s, ids["base"], ids["cand"], "model"); got.Counts.Regressions != 1 {
		t.Errorf("latest applicable assessor: %+v", got.Counts)
	}
	appendGrade(attempt+1, "evalspan")
	env, bad = s.runJSON("show", r.Batch)
	expectError(t, env, bad, 6, "batch_unreadable")
}

func TestCompareCountsCaseFactsAndCategories(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("geo.json", `{"version":1,"evals":[{"id":1,"prompt":"Capital?","checks":[{"name":"capital","type":"regex","pattern":"Port Amsel"}]},{"id":2,"prompt":"Capital?","checks":[{"name":"capital","type":"regex","pattern":"Port Amsel"}]}]}`)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	run := func(trials int) runResult {
		t.Helper()
		var runs []map[string]any
		for i := 1; i <= 2; i++ {
			events := eventsWithSettings("Replay Harness", "7.2.0", "replay-model-1", "low", nil, "Port Amsel")
			if trials == 3 && i == 2 {
				events[1] = strings.Replace(events[1], `"tools":[]`, `"tools":["Read"]`, 1)
			}
			runs = append(runs, map[string]any{"when": map[string]any{"case": fmt.Sprintf("geo:%d", i)}, "events": rawEvents(events)})
		}
		a.setFixtureRuns(runs, nil)
		plan := s.writePlan("p.json", fmt.Sprintf(`{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},"trials":%d,"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`, trials))
		r, out := runConfirmed(t, s, plan)
		if out.exit != 0 {
			t.Fatalf("run: %d %s", out.exit, out.stdout)
		}
		return r
	}
	base, cand := run(1), run(3)
	b, c := base.Evaluations[0].ID, cand.Evaluations[0].ID
	rep := comparisonFor(t, s, b, c, "full-configuration")
	if rep.Counts.Unchanged != 2 || len(rep.Changed) != 1 || rep.Changed[0].Field != "tools" || rep.Changed[0].Case != "geo:2" {
		t.Fatalf("facts: %+v %+v", rep.Counts, rep.Changed)
	}
	var tools, models []string
	for _, f := range rep.Fixed {
		switch f.Field {
		case "tools":
			tools = append(tools, f.Case)
		case "model":
			models = append(models, f.Case)
		}
	}
	if !slices.Equal(tools, []string{"geo:1"}) || !slices.Equal(models, []string{"geo:1", "geo:2"}) {
		t.Errorf("fixed: %+v", rep.Fixed)
	}
	plain := s.run("compare", b, c, "--change", "full-configuration")
	summary := rep.Cases[0].Checks[0].Summary
	if plain.exit != 0 || !strings.Contains(summary, "1 passed") || !strings.Contains(summary, "3 passed") || !strings.Contains(plain.stdout, summary) || !strings.Contains(plain.stdout, "tools (geo:1)") || !strings.Contains(plain.stdout, "tools (geo:2)") {
		t.Errorf("summary %q, plain: %s", summary, plain.stdout)
	}
	if same := comparisonFor(t, s, b, b, "model"); same.Cases[0].Checks[0].Summary != "both 1 passed" {
		t.Errorf("matching counts: %+v", same.Cases)
	}
	edit := savedDocumentWriter(t, filepath.Join(base.Folder, "plan.json"))
	for _, category := range []string{"authorization", "bad\nline\x1b[2J"} {
		edit(func(doc map[string]any) {
			doc["cases"].([]any)[0].(map[string]any)["checks"].([]any)[0].(map[string]any)["category"] = category
		})
		env, out := s.runJSON("compare", b, b, "--change", "model")
		expectError(t, env, out, 6, "batch_unreadable")
		plain := s.run("compare", b, b, "--change", "model")
		if plain.exit != 6 || strings.Contains(plain.stdout+plain.stderr, "\x1b") {
			t.Errorf("category output: %+v", plain)
		}
	}
}
