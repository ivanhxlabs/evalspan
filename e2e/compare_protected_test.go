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

func originalReadEvents(path string, skills ...string) []string {
	input := asJSON(map[string]string{"file_path": path})
	return skillEvents("replay-model-1", "wrong", append([]string{}, skills...), []string{},
		`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+input+`,"equivalent":{"tool":"Read","input":`+input+`}}`,
		`{"type":"result","request":"r1","status":"succeeded"}`,
	)
}

func TestOriginalSkillReadDoesNotImplicateSiblingSkill(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	alpha := s.writeFile("repo/alpha/SKILL.md", "Rule ALPHA.\n", 0600)
	beta := s.writeFile("repo/beta/SKILL.md", "Rule BETA.\n", 0600)
	runGit(t, filepath.Join(s.dir, "repo"), "init", "-b", "main")
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	plan := s.writePlan("p.json", `{
	  "version":1, "suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},
	  "defaults":{"adapter":"replay","model":"replay-model-1"},
	  "targets":{
	    "base":{"skills":{"beta":{"path":"repo/beta"}}},
	    "cand":{"skills":{"alpha":{"path":"repo/alpha"},"beta":{"path":"repo/beta"}}}
	  },
	  "comparisons":[{"baseline":"base","candidate":"cand","change":"skill-availability"}]
	}`)
	basePlan := s.writePlan("base.json", `{
	  "version":1, "suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},
	  "defaults":{"adapter":"replay","model":"replay-model-1"},
	  "targets":{"base":{"skills":{"beta":{"path":"repo/beta"}}}}
	}`)
	for _, tc := range []struct {
		path      string
		unchanged int
	}{{beta, 1}, {alpha, 0}} {
		a.setFixtureRuns([]map[string]any{
			{"when": map[string]any{"skillCount": 1}, "events": rawEvents(originalReadEvents(tc.path, "beta"))},
			{"when": map[string]any{"skillCount": 2}, "events": rawEvents(originalReadEvents(tc.path, "alpha", "beta"))},
		}, nil)
		r, out := runConfirmed(t, s, plan)
		if out.exit != 1 {
			t.Fatalf("run: %d %s", out.exit, out.stdout)
		}
		_, _, trials := decodeProtectedResult(t, out.stdout)
		if !slices.Equal(trials[0].OriginalSkillReads, []string{filepath.Dir(tc.path)}) {
			t.Errorf("read %s: original skills = %v", tc.path, trials[0].OriginalSkillReads)
		}
		ids := evalIDByTarget(t, r)
		base, out := runConfirmed(t, s, basePlan)
		if out.exit != 1 {
			t.Fatalf("base run: %d %s", out.exit, out.stdout)
		}
		for _, id := range []string{ids["base"], base.Evaluations[0].ID} {
			rep := comparisonFor(t, s, id, ids["cand"], "skill-availability")
			if rep.Counts.Unchanged != tc.unchanged || rep.Counts.Inconclusive != 1-tc.unchanged {
				t.Errorf("read %s: %+v", tc.path, rep.Counts)
			}
		}
	}
}

func runSkillComparisonSide(t *testing.T, s *sandbox, a *replayAdapter, withSkill bool, events []string) runResult {
	t.Helper()
	target := `{}`
	if withSkill {
		target = `{"skills":{"alpha":{"path":"skills/alpha"}}}`
	}
	plan := s.writePlan("p.json", `{
	  "version":1, "suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},
	  "defaults":{"adapter":"replay","model":"replay-model-1"}, "targets":{"one":`+target+`}
	}`)
	if events != nil {
		a.setRun(events, "raw", 0)
	}
	r, out := runConfirmed(t, s, plan)
	if out.exit != 0 && out.exit != 1 {
		t.Fatalf("run: %d %s", out.exit, out.stdout)
	}
	return r
}

func TestOriginalSkillReadInLargeSavedEventStream(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	alpha := s.writeFile("skills/alpha/SKILL.md", "Rule ALPHA.\n", 0600)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	cand := runSkillComparisonSide(t, s, a, true, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))
	base := runSkillComparisonSide(t, s, a, false, originalReadEvents(alpha))
	pad := strings.Repeat(" ", 10<<20)
	f, err := os.Create(filepath.Join(base.Folder, "attempts", "1", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range originalReadEvents(alpha) {
		if _, err := fmt.Fprintln(f, pad, event); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	rep := comparisonFor(t, s, base.Evaluations[0].ID, cand.Evaluations[0].ID, "skill-availability")
	if rep.Counts.Gains != 0 || rep.Counts.Inconclusive != 1 {
		t.Errorf("original read: %+v", rep.Counts)
	}
	clean := runSkillComparisonSide(t, s, a, false, answerEvents("wrong"))
	control := comparisonFor(t, s, clean.Evaluations[0].ID, cand.Evaluations[0].ID, "skill-availability")
	if control.Counts.Gains != 1 {
		t.Errorf("clean: %+v", control.Counts)
	}
}

func TestOriginalSkillReadKeepsTagCountsButNotContribution(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", `{"version":1,"evals":[
		{"id":1,"prompt":"Capital?","tags":["shared","read"],"checks":[{"name":"capital","type":"regex","pattern":"Port Amsel"}]},
		{"id":2,"prompt":"Capital again?","tags":["shared","clean"],"checks":[{"name":"capital","type":"regex","pattern":"Port Amsel"}]}
	]}`)
	alpha := s.writeFile("skills/alpha/SKILL.md", "Rule ALPHA.\n", 0600)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	cand := runSkillComparisonSide(t, s, a, true, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))
	a.setFixtureRuns([]map[string]any{{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(originalReadEvents(alpha))}}, map[string]any{"events": rawEvents(answerEvents("Port Amsel"))})
	base := runSkillComparisonSide(t, s, a, false, nil)
	env, cmd := s.runJSON("compare", base.Evaluations[0].ID, cand.Evaluations[0].ID, "--change", "skill-availability")
	if cmd.exit != 0 {
		t.Fatal(cmd.stdout)
	}
	var rep compareStatsReport
	decodeData(t, env, &rep)
	tags := map[string]tagComparisonStatsJSON{}
	for _, tag := range rep.Statistics.Tags {
		tags[tag.Tag] = tag
	}
	read := tags["read"]
	if read.CaseCount != 1 || read.Baseline.FailedTrials != 1 || read.Candidate.PassedTrials != 1 || read.Delta.PassRate != nil || read.Delta.PassRateReason == nil || !strings.Contains(*read.Delta.PassRateReason, "original skill") {
		t.Errorf("read tag: %+v", read)
	}
	if tags["shared"].CaseCount != 2 || tags["shared"].Baseline.Trials != 2 || tags["shared"].Candidate.Trials != 2 {
		t.Errorf("shared tag: %+v", tags["shared"])
	}
	for _, name := range []string{"clean", "shared"} {
		assertNear(t, name, tags[name].Delta.PassRate, 0, 0)
	}
	assertNear(t, "suite", rep.Statistics.Delta.PassRate, 0, 0)
}

func TestOriginalSkillRepositoryInventoryRejectsInvalidPaths(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	alpha := s.writeFile("skills/alpha/SKILL.md", "Rule ALPHA.\n", 0600)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	cand := runSkillComparisonSide(t, s, a, true, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))
	base := runSkillComparisonSide(t, s, a, false, answerEvents("wrong"))
	baseID, candID := base.Evaluations[0].ID, cand.Evaluations[0].ID
	if r := comparisonFor(t, s, baseID, candID, "skill-availability"); r.Counts.Gains != 1 {
		t.Fatalf("clean: %+v", r.Counts)
	}
	file := filepath.Join(cand.Folder, "plan.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var plan map[string]any
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(alpha)
	for _, inventory := range []map[string][]string{
		{}, {dir: {"relative"}}, {dir: {"/"}}, {dir: {"/repo", "/repo"}}, {dir: {"/repo/../repo"}},
	} {
		plan["skillRepositories"] = inventory
		if err := os.WriteFile(file, []byte(asJSON(plan)), 0600); err != nil {
			t.Fatal(err)
		}
		env, cmd := s.runJSON("compare", baseID, candID, "--change", "skill-availability")
		expectError(t, env, cmd, 6, "batch_unreadable")
	}
}

func TestOriginalSkillComparisonIgnoresLinksCreatedAfterTrial(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	alpha := s.writeFile("skills/alpha/SKILL.md", "Rule ALPHA.\n", 0600)
	ordinary := s.writeFile("notes.md", "Rule BETA.\n", 0600)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	cand := runSkillComparisonSide(t, s, a, true, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))
	clean := runSkillComparisonSide(t, s, a, false, originalReadEvents(ordinary))
	read := runSkillComparisonSide(t, s, a, false, originalReadEvents(alpha))
	check := func() {
		t.Helper()
		for _, tc := range []struct {
			base  runResult
			gains int
		}{{clean, 1}, {read, 0}} {
			rep := comparisonFor(t, s, tc.base.Evaluations[0].ID, cand.Evaluations[0].ID, "skill-availability")
			if rep.Counts.Gains != tc.gains || rep.Counts.Inconclusive != 1-tc.gains {
				t.Errorf("want %d gains, got %+v", tc.gains, rep.Counts)
			}
		}
	}
	check()
	if err := os.Remove(ordinary); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alpha, ordinary); err != nil {
		t.Fatal(err)
	}
	check()
}
