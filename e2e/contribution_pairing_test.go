package e2e

import (
	"fmt"
	"strings"
	"testing"
)

func TestContributionApplicabilityMatchLimit(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/task.json", `{"version":1,"evals":[{"id":1,"prompt":"Solve the task.","checks":[
  {"name":"request","type":"tool_used","tool":"Skill","input_match":"alpha|(((((a)))))+c"},
  {"name":"answer","type":"regex","pattern":"correct"}]}]}`)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 2}, "events": rawEvents(skillEvents("replay-model-1", "correct", []string{"alpha", "beta"}, []string{},
			`{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"alpha"},"equivalent":{"tool":"Skill","input":{"skill":"alpha"}}}`))},
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "wrong", []string{"beta"}, []string{}))},
	}, nil)
	replay.register("replay")
	path := s.writePlan("plan.json", `{
  "version":1, "suites":{"task":{"format":"evalspan","file":"evals/task.json"}},
  "targets":{"cand":{"adapter":"replay","model":"replay-model-1","effort":"low",
    "skills":{"alpha":{"path":"skills/alpha"},"beta":{"path":"skills/beta"}}}},
  "comparisons":[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"}}]
}`)
	for _, n := range []int{3, 500_000} {
		s.writeFile("skills/beta/SKILL.md", "---\nname: "+strings.Repeat("a", n)+"c\n---\nBeta.\n", 0o600)
		r, out := runConfirmed(t, s, path)
		if out.exit != 3 {
			t.Fatalf("expected incomplete baseline: %d %.500s", out.exit, out.stdout)
		}
		ids := evalIDByTarget(t, r)
		rep, _ := contributionCompare(t, s, ids["cand-without-alpha"], ids["cand"], "skill-availability")
		ch := rep.Cases[0].Checks[0]
		if n == 3 {
			if ch.GraderError != "" || ch.Baseline.Applies == nil || !*ch.Baseline.Applies || !rep.Contribution.Verified || rep.Counts.Gains != 1 {
				t.Fatalf("short match: %+v", rep)
			}
		} else if ch.Check != "request" || ch.GraderError == "" || ch.Baseline.GraderErrors != 1 || ch.Baseline.Applies != nil || ch.Baseline.Scored != nil || rep.Contribution.Delta != nil || rep.Counts.Gains != 0 {
			t.Fatalf("matcher failure must not decide applicability or contribution: %+v", rep)
		}
	}
}

func TestContributionRetainedCopies(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	for _, dir := range []string{"alpha", "copy"} {
		s.writeFile("skills/"+dir+"/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	}
	s.writeFile("skills/beta/SKILL.md", "---\nname: beta\n---\nBeta.\n", 0o600)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 2}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha", "beta"}, []string{}))},
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{"beta"}, []string{}))},
	}, nil)
	replay.register("replay")
	s.writeFile("skills/alpha/guide.md", "Extra instructions.\n", 0o600)
	for _, dir := range []string{"alpha", "copy", "beta"} {
		files := `[]`
		if dir == "alpha" {
			files = `["guide.md"]`
		}
		path := s.writePlan(dir+".json", fmt.Sprintf(`{
  "version":1, "suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},
  "targets":{"cand":{"adapter":"replay","model":"replay-model-1","effort":"low",
    "skills":{"alpha":{"path":"skills/alpha","files":[]},"beta":{"path":"skills/%s","files":%s}}}},
  "comparisons":[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"}}]
}`, dir, files))
		r, out := runConfirmed(t, s, path)
		if out.exit != 0 {
			t.Fatalf("%s: %s%s", dir, out.stdout, out.stderr)
		}
		ids := evalIDByTarget(t, r)
		rep, _ := contributionCompare(t, s, ids["cand-without-alpha"], ids["cand"], "skill-availability")
		verified := dir == "beta"
		if rep.Contribution.Verified != verified || (rep.Contribution.Delta != nil) != verified || (rep.Counts.Gains == 1) != verified {
			t.Errorf("retained %s: %+v", dir, rep)
		}
	}
}

func TestContributionPairedWeightsAndPlannedDifference(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.register("replay")
	run := func(name string, first, second int, planned bool, observed []string, answer string) string {
		t.Helper()
		s.writeSuite("evals/"+name+".json", fmt.Sprintf(`{"version":1,"evals":[
  {"id":1,"prompt":"First?","runs":%d,"checks":[{"name":"answer","type":"regex","pattern":"correct"}]},
  {"id":2,"prompt":"Second?","runs":%d,"checks":[{"name":"answer","type":"regex","pattern":"correct"}]}
]}`, first, second))
		skills := `{}`
		if planned {
			skills = `{"alpha":{"path":"skills/alpha"}}`
		}
		path := s.writePlan(name+".json", fmt.Sprintf(`{
  "version":1,"suites":{"geo":{"format":"evalspan","file":"evals/%s.json"}},
  "targets":{"subject":{"adapter":"replay","model":"replay-model-1","effort":"low","skills":%s}}
}`, name, skills))
		replay.setFixtureRuns([]map[string]any{
			{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(skillEvents("replay-model-1", "correct", observed, []string{}))},
			{"when": map[string]any{"case": "geo:2"}, "events": rawEvents(skillEvents("replay-model-1", answer, observed, []string{}))},
		}, nil)
		r, out := runConfirmed(t, s, path)
		if out.exit != 1 && out.exit != 0 {
			t.Fatalf("%s: %s%s", name, out.stdout, out.stderr)
		}
		return evalIDByTarget(t, r)["subject"]
	}
	base := run("base", 1, 3, false, []string{}, "wrong")
	for _, tc := range []struct {
		name, answer string
		planned      bool
		gains        int
		delta        float64
	}{
		{"same", "wrong", true, 0, 0},
		{"gain", "correct", true, 1, 0.5},
		{"unplanned", "correct", false, 0, 0},
	} {
		cand := run(tc.name, 3, 1, tc.planned, []string{"alpha"}, tc.answer)
		rep, _ := contributionCompare(t, s, base, cand, "all-skills-availability")
		if rep.Counts.Gains != tc.gains || rep.Contribution.Verified != tc.planned {
			t.Errorf("%s: %+v", tc.name, rep)
		}
		if tc.planned {
			assertNear(t, tc.name, rep.Contribution.Delta, tc.delta, 1e-9)
		} else if rep.Counts.ExcludedPairs != 2 || rep.Contribution.Delta != nil {
			t.Errorf("unplanned difference scored: %+v", rep)
		}
	}
}
