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
	for _, ev := range saved.Evaluations {
		if len(ev.Trials) != 5 {
			t.Fatalf("%s: expected five saved trials", ev.Target)
		}
		for _, trial := range ev.Trials {
			baseline := ev.Target == "candidate-without-retry-guide"
			if trial.Case == "retry:61" || trial.Case == "retry:63" {
				want := "passed"
				if baseline {
					want = "inconclusive"
				}
				for _, check := range []string{"requested", "loaded"} {
					if f := findingByName(t, trial, check); f.Outcome != want {
						t.Errorf("%s %s: %+v", ev.Target, trial.Case, f)
					}
				}
			}
			if trial.Case != "retry:63" {
				answer, outcome := "30", "passed"
				if baseline && trial.Case != "retry:61" {
					answer, outcome = "5", "failed"
				}
				if trial.Answer == nil || *trial.Answer != answer || findingByName(t, trial, "delay").Outcome != outcome {
					t.Errorf("%s %s: want %s (%s)", ev.Target, trial.Case, answer, outcome)
				}
			}
		}
	}
	ids := evalIDByTarget(t, saved)
	report, _ := contributionCompare(t, s, ids["candidate-without-retry-guide"], ids["candidate"], "skill-availability")
	if report.Counts.Gains != 1 || len(report.Gains) != 1 || report.Gains[0].Case != "retry:41" ||
		report.Counts.ExcludedPairs != 1 || len(report.Excluded) != 1 || report.Excluded[0].Case != "retry:42" ||
		report.Counts.Inconclusive != 1 || report.Contribution == nil || report.Contribution.Verified || report.Contribution.Delta != nil {
		t.Fatalf("unexpected comparison: %+v", report)
	}
	wantStatus := map[string]string{"retry:41": "gained", "retry:43": "inconclusive", "retry:61": "unchanged", "retry:63": "inconclusive"}
	for _, row := range report.Cases {
		if row.Status != wantStatus[row.Case] {
			t.Errorf("%s: unexpected status %s", row.Case, row.Status)
		}
		delete(wantStatus, row.Case)
		c := row.Contribution
		switch row.Case {
		case "retry:41", "retry:61":
			if c == nil || !c.Verified || c.ScoredChecks != 1 {
				t.Fatalf("%s: %+v", row.Case, c)
			}
			want := 1.0
			if row.Case == "retry:61" {
				want = 0
			}
			assertNear(t, row.Case, c.Delta, want, 0)
		case "retry:43":
			if c == nil || c.Verified || c.Delta != nil || !strings.Contains(c.InconclusiveReason, "observed skills were not reported") {
				t.Errorf("missing inventory: %+v", row)
			}
		case "retry:63":
			if c == nil || c.ScoredChecks != 0 || c.ExcludedIndicators != 2 || c.BaselineScore != nil || c.CandidateScore != nil || c.Delta != nil || c.DeltaReason == nil {
				t.Errorf("indicators alone: %+v", c)
			}
		}
	}
	if len(wantStatus) != 0 {
		t.Errorf("missing compared cases: %v", wantStatus)
	}
	if replay.launches() != launches {
		t.Fatal("saved investigation launched the adapter")
	}
}
