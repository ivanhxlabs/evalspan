package e2e

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRetryGuideContributionExample(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	dir, err := filepath.Abs("../examples/retry-guide")
	if err != nil {
		t.Fatal(err)
	}
	replay := &replayAdapter{scriptedAdapter: &scriptedAdapter{
		s: s, fixture: filepath.Join(dir, "replay.json"), log: filepath.Join(s.dir, "launches.log"),
	}, requests: filepath.Join(s.dir, "requests.jsonl")}
	replay.register("replay")
	plan := filepath.Join(dir, "plan.json")
	preview := s.run("preview", plan)
	if preview.exit != 0 || !strings.Contains(preview.stdout, "Launches: 10 trial(s)") ||
		!strings.Contains(preview.stdout, "removing skill retry-guide") || replay.runs() != 0 {
		t.Fatalf("preview: %s%s", preview.stdout, preview.stderr)
	}
	run := s.runAnswering("y\n", "--json", "1", "run", plan)
	if run.exit != 0 || replay.runs() != 10 {
		t.Fatalf("run: exit %d, %d launches: %s%s", run.exit, replay.runs(), run.stdout, run.stderr)
	}
	launches := replay.launches()
	batch := decodeResult(t, run.stdout).Batch
	saved := s.showResult(batch)
	controls := map[string]struct {
		baselineAnswer string
		status         string
		indicators     bool
		noOutcome      bool
		delta          *float64
	}{
		"retry:41": {baselineAnswer: "5", status: "gained", delta: new(1.0)},
		"retry:42": {baselineAnswer: "5", status: "excluded"},
		"retry:43": {baselineAnswer: "5", status: "inconclusive"},
		"retry:61": {baselineAnswer: "30", status: "unchanged", indicators: true, delta: new(0.0)},
		"retry:63": {baselineAnswer: "30", status: "inconclusive", indicators: true, noOutcome: true},
	}
	for _, ev := range saved.Evaluations {
		if len(ev.Trials) != len(controls) {
			t.Fatalf("%s: expected five saved trials", ev.Target)
		}
		for _, trial := range ev.Trials {
			control := controls[trial.Case]
			answer, indicator := "30", "passed"
			if ev.Target == "candidate-without-retry-guide" {
				answer, indicator = control.baselineAnswer, "inconclusive"
			}
			if trial.Answer == nil || *trial.Answer != answer {
				t.Errorf("%s %s: want answer %s", ev.Target, trial.Case, answer)
			}
			if control.indicators {
				for _, check := range []string{"requested", "loaded"} {
					if f := findingByName(t, trial, check); f.Outcome != indicator {
						t.Errorf("%s %s: %+v", ev.Target, trial.Case, f)
					}
				}
			}
			if !control.noOutcome {
				want := map[string]string{"30": "passed", "5": "failed"}[answer]
				if f := findingByName(t, trial, "delay"); f.Outcome != want {
					t.Errorf("%s %s: %+v", ev.Target, trial.Case, f)
				}
			}
		}
	}
	ids := evalIDByTarget(t, saved)
	report, _ := contributionCompare(t, s, ids["candidate-without-retry-guide"], ids["candidate"], "skill-availability")
	if report.Counts.Gains != 1 || len(report.Gains) != 1 || report.Gains[0].Case != "retry:41" ||
		report.Counts.ExcludedPairs != 1 || len(report.Excluded) != 1 || controls[report.Excluded[0].Case].status != "excluded" ||
		!strings.Contains(strings.Join(report.Excluded[0].Reasons, " "), `skill "retry-guide" was already observed on baseline`) ||
		report.Counts.Inconclusive != 1 || report.Contribution == nil || report.Contribution.Verified || report.Contribution.Delta != nil {
		t.Fatalf("unexpected comparison: %+v", report)
	}
	delete(controls, report.Excluded[0].Case)
	for _, row := range report.Cases {
		want, ok := controls[row.Case]
		c := row.Contribution
		if !ok || row.Status != want.status || c == nil || c.Verified != (want.delta != nil) {
			t.Fatalf("unexpected comparison for %s: %s %+v", row.Case, row.Status, c)
		}
		delete(controls, row.Case)
		if want.delta != nil {
			assertNear(t, row.Case, c.Delta, *want.delta, 0)
		} else if c.Delta != nil || c.DeltaReason == nil {
			t.Errorf("%s: expected no delta with a reason: %+v", row.Case, c)
		}
		if want.noOutcome {
			if c.ScoredChecks != 0 || c.ExcludedIndicators != 2 || c.BaselineScore != nil || c.CandidateScore != nil {
				t.Errorf("indicators alone: %+v", c)
			}
		} else if c.ScoredChecks != 1 || (!c.Verified && !strings.Contains(c.InconclusiveReason, "observed skills were not reported")) {
			t.Errorf("%s: unexpected shared outcome: %+v", row.Case, c)
		}
	}
	if len(controls) != 0 {
		t.Errorf("missing compared cases: %v", controls)
	}
	if replay.launches() != launches {
		t.Fatal("saved investigation launched the adapter")
	}
}
