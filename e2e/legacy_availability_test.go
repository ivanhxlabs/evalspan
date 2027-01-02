package e2e

import (
	"encoding/json"
	"testing"
)

func runOrdinaryAvailability(t *testing.T, s *sandbox, change string, baselineSkills, candidateEvents []string) runResult {
	t.Helper()
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", baselineSkills, []string{}))},
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(candidateEvents)},
	}, nil)
	replay.register("replay")
	plan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"base": {}, "cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"baseline": "base", "candidate": "cand", "change": "`+change+`"}]
}`)
	ran, out := runConfirmed(t, s, plan)
	if out.exit != 1 {
		t.Fatalf("ordinary baseline should fail: exit %d\n%s", out.exit, out.stdout)
	}
	return ran
}

const (
	legacyAvailabilityGain     = `{"cases":1,"comparedCases":1,"comparedChecks":1,"regressions":0,"gains":1,"unchanged":0,"inconclusive":0,"excludedPairs":0}`
	legacyAvailabilityExcluded = `{"cases":1,"comparedCases":0,"comparedChecks":0,"regressions":0,"gains":0,"unchanged":0,"inconclusive":0,"excludedPairs":1}`
)

func seedAvailabilitySummary00c2fc8(t *testing.T, ran runResult, counts string) {
	t.Helper()
	savedResultWriter(t, ran.Folder)(func(doc map[string]any) {
		cmp := doc["comparisons"].([]any)[0].(map[string]any)
		delete(cmp, "contributionStatus")
		delete(cmp, "contributionReason")
		cmp["counts"] = json.RawMessage(counts)
	})
}

func TestContributionBeforeFileInventory(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	ran := runOrdinaryAvailability(t, s, "skill-availability", []string{}, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))
	ids := evalIDByTarget(t, ran)
	compare := func() contributionCompareReport {
		t.Helper()
		rep, _ := contributionCompare(t, s, ids["base"], ids["cand"], "skill-availability")
		return rep
	}
	if rep := compare(); !rep.Contribution.Verified || rep.Counts.Gains != 1 {
		t.Fatalf("current evidence: %+v", rep)
	}
	seed := savedResultWriter(t, ran.Folder)
	seed(func(doc map[string]any) {
		for _, ev := range doc["evaluations"].([]any) {
			if ev.(map[string]any)["target"] == "base" {
				trial := ev.(map[string]any)["trials"].([]any)[0].(map[string]any)
				files := trial["fileInventory"].(map[string]any)
				files["copies"] = map[string]bool{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa": false}
			}
		}
	})
	bad, cmd := s.runJSON("show", ran.Batch)
	expectError(t, bad, cmd, 6, "batch_unreadable")
	seed(func(doc map[string]any) {
		for _, ev := range doc["evaluations"].([]any) {
			for _, trial := range ev.(map[string]any)["trials"].([]any) {
				trial.(map[string]any)["fileInventory"] = nil
			}
		}
	})
	nullEnv, nullCmd := s.runJSON("show", ran.Batch)
	expectError(t, nullEnv, nullCmd, 6, "batch_unreadable")
	seed(func(doc map[string]any) {
		ev := doc["evaluations"].([]any)[0].(map[string]any)
		trial := ev["trials"].([]any)[0].(map[string]any)
		delete(trial, "fileInventory")
	})
	mixedEnv, mixedCmd := s.runJSON("show", ran.Batch)
	expectError(t, mixedEnv, mixedCmd, 6, "batch_unreadable")
	withoutInventory := func(doc map[string]any) {
		for _, ev := range doc["evaluations"].([]any) {
			for _, trial := range ev.(map[string]any)["trials"].([]any) {
				delete(trial.(map[string]any), "fileInventory")
			}
		}
	}
	seed(withoutInventory)
	var shown struct {
		Comparisons []struct {
			Status string              `json:"contributionStatus"`
			Counts struct{ Gains int } `json:"counts"`
		} `json:"comparisons"`
	}
	if err := json.Unmarshal(s.showResult(ran.Batch).rawData, &shown); err != nil {
		t.Fatal(err)
	}
	if len(shown.Comparisons) != 1 || shown.Comparisons[0].Status != "inconclusive" || shown.Comparisons[0].Counts.Gains != 0 {
		t.Fatalf("stale gain in show: %+v", shown)
	}
	if rep := compare(); rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.Gains != 0 || rep.Counts.Inconclusive != 1 {
		t.Fatalf("missing inventory: %+v", rep)
	}
	seed(func(doc map[string]any) {
		withoutInventory(doc)
		cmp := doc["comparisons"].([]any)[0].(map[string]any)
		delete(cmp, "contributionStatus")
		cmp["counts"] = json.RawMessage(legacyAvailabilityGain)
	})
	if err := json.Unmarshal(s.showResult(ran.Batch).rawData, &shown); err != nil || shown.Comparisons[0].Counts.Gains != 0 {
		t.Fatalf("gain predating contribution summaries: %+v, %v", shown, err)
	}
	seed(func(doc map[string]any) {
		withoutInventory(doc)
		doc["comparisons"].([]any)[0].(map[string]any)["counts"] = json.RawMessage(legacyAvailabilityExcluded)
	})
	env, out := s.runJSON("show", ran.Batch)
	expectError(t, env, out, 6, "batch_unreadable")
}

func TestLegacyAvailabilityPromptInvocation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	ran := runOrdinaryAvailability(t, s, "skill-availability", []string{}, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{"alpha"}))
	seedAvailabilitySummary00c2fc8(t, ran, legacyAvailabilityGain)
	ids := evalIDByTarget(t, s.showResult(ran.Batch))
	rep, _ := contributionCompare(t, s, ids["base"], ids["cand"], "skill-availability")
	if rep.Counts.ExcludedPairs != 1 || rep.Counts.Gains != 0 || rep.Contribution == nil || rep.Contribution.Verified || rep.Contribution.Delta != nil {
		t.Fatalf("historical gain must not count as contribution for a prompt invocation: %+v", rep)
	}

	seedAvailabilitySummary00c2fc8(t, ran, `{"cases":1,"comparedCases":1,"comparedChecks":1,"regressions":1,"gains":0,"unchanged":0,"inconclusive":0,"excludedPairs":0}`)
	env, out := s.runJSON("show", ran.Batch)
	expectError(t, env, out, 6, "batch_unreadable")
}

func TestLegacyAvailabilityMissingObservedSkills(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	ran := runOrdinaryAvailability(t, s, "all-skills-availability", nil, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))
	seedAvailabilitySummary00c2fc8(t, ran, legacyAvailabilityExcluded)
	ids := evalIDByTarget(t, s.showResult(ran.Batch))
	rep, _ := contributionCompare(t, s, ids["base"], ids["cand"], "all-skills-availability")
	if rep.Counts.Inconclusive != 1 || rep.Counts.Gains != 0 || rep.Contribution == nil || rep.Contribution.Verified || rep.Contribution.Delta != nil {
		t.Fatalf("missing baseline skills cannot verify contribution: %+v", rep)
	}

	seedAvailabilitySummary00c2fc8(t, ran, `{"cases":1,"comparedCases":1,"comparedChecks":1,"regressions":0,"gains":0,"unchanged":0,"inconclusive":1,"excludedPairs":0}`)
	env, out := s.runJSON("show", ran.Batch)
	expectError(t, env, out, 6, "batch_unreadable")
}

func TestLegacyAvailabilityObservedSkillMismatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, change      string
		base              []string
		counts, malformed string
	}{
		{"single skill must match", "skill-availability", []string{}, legacyAvailabilityExcluded, legacyAvailabilityGain},
		{"all skills did not require a name match", "all-skills-availability", []string{}, legacyAvailabilityGain, legacyAvailabilityExcluded},
		{"all skills required an empty baseline", "all-skills-availability", []string{"other"}, legacyAvailabilityExcluded, legacyAvailabilityGain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			ran := runOrdinaryAvailability(t, s, tc.change, tc.base, skillEvents("replay-model-1", "Port Amsel", []string{"other"}, []string{}))
			seedAvailabilitySummary00c2fc8(t, ran, tc.counts)
			ids := evalIDByTarget(t, s.showResult(ran.Batch))
			rep, _ := contributionCompare(t, s, ids["base"], ids["cand"], tc.change)
			if rep.Counts.ExcludedPairs != 1 || rep.Counts.Gains != 0 {
				t.Fatalf("wrong observed skill must not support contribution: %+v", rep)
			}
			seedAvailabilitySummary00c2fc8(t, ran, tc.malformed)
			env, out := s.runJSON("show", ran.Batch)
			expectError(t, env, out, 6, "batch_unreadable")
		})
	}
}

func TestLegacyAvailabilitySkillToolChange(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	events := skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{})
	events[1] = `{"type":"settings","model":"replay-model-1","effort":"low","tools":["Skill"],"skills":["alpha"],"permissionMode":"default","invokedSkills":[]}`
	ran := runOrdinaryAvailability(t, s, "skill-availability", []string{}, events)
	seedAvailabilitySummary00c2fc8(t, ran, legacyAvailabilityExcluded)
	var result struct {
		Comparisons []compareReport `json:"comparisons"`
	}
	if err := json.Unmarshal(s.showResult(ran.Batch).rawData, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Comparisons) != 1 || result.Comparisons[0].Counts.ExcludedPairs != 1 {
		t.Fatalf("historical tool exclusion was lost: %+v", result.Comparisons)
	}

	seedAvailabilitySummary00c2fc8(t, ran, legacyAvailabilityGain)
	env, out := s.runJSON("show", ran.Batch)
	expectError(t, env, out, 6, "batch_unreadable")
}
