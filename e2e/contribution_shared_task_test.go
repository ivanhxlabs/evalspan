package e2e

import (
	"fmt"
	"strings"
	"testing"
)

func TestContributionSharedTaskMatchesPairedCase(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{"alpha"}))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
	}, nil)
	replay.register("replay")
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "cand": {"skills": {"alpha": {"path": "skills/alpha"}}},
    "other": {"skills": {"alpha": {"path": "skills/alpha"}}}
  },
  "comparisons": [{
    "candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"},
    "sharedTasks": {"geo:7": "Name the city on the blue card."}
  }]
}`)
	run := func(prompt, skillName string) map[string]string {
		t.Helper()
		s.writeSuite("evals/geo.json", fmt.Sprintf(`{
  "version": 1,
  "evals": [{"id": 7, "prompt": %q, "skill_name": %q,
    "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]}]
}`, prompt, skillName))
		r, out := runConfirmed(t, s, planPath)
		if out.exit != 0 {
			t.Fatalf("run: exit %d\n%s", out.exit, out.stdout)
		}
		return evalIDByTarget(t, r)
	}

	const geography = "/alpha What is the capital of Veloria?"
	original := run(geography, "alpha")
	baseline := original["cand-without-alpha"]
	control, _ := contributionCompare(t, s, baseline, run(geography, "alpha")["cand"], "skill-availability")
	if control.Counts.ComparedCases != 1 || control.Counts.Gains != 1 || control.Contribution == nil || !control.Contribution.Verified {
		t.Fatalf("matching candidate did not verify: %+v", control)
	}
	assertNear(t, "shared task delta", control.Contribution.Delta, 1, 0)

	checkExcluded := func(candidate, reason string) {
		t.Helper()
		rep, plain := contributionCompare(t, s, baseline, candidate, "skill-availability")
		if rep.Counts.ComparedCases != 0 || rep.Counts.Gains != 0 || rep.Counts.ExcludedPairs != 1 ||
			rep.Contribution == nil || rep.Contribution.Verified || rep.Contribution.Delta != nil || strings.Contains(plain, "Gains:") {
			t.Fatalf("expected exclusion for %s: counts=%+v contribution=%+v", reason, rep.Counts, rep.Contribution)
		}
		if len(rep.Excluded) != 1 || rep.Excluded[0].Case != "geo:7" || !strings.Contains(strings.Join(rep.Excluded[0].Reasons, " "), reason) {
			t.Errorf("missing %s exclusion: %+v", reason, rep.Excluded)
		}
	}
	const translation = "/alpha Translate this into French"
	checkExcluded(run(translation, "alpha")["cand"], "candidate prompt")
	checkExcluded(original["other"], "candidate target")
	checkExcluded(run(geography, "beta")["cand"], "run settings changed")
	checkExcluded(run(translation, "beta")["cand"], "run settings changed")
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nName the city on the blue card.\n", 0600)
	other := run(geography, "alpha")
	cross, _ := contributionCompare(t, s, baseline, other["cand"], "skill-availability")
	if cross.Contribution.Verified || cross.Contribution.Delta != nil || cross.Counts.Gains != 0 {
		t.Errorf("distinct shared task was never scanned for the new instructions: %+v", cross.Contribution)
	}
}
