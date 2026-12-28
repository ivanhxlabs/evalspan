package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func comparisonFor(t *testing.T, s *sandbox, base, candidate, change string) compareReport {
	t.Helper()
	env, out := s.runJSON("compare", base, candidate, "--change", change)
	if out.exit != 0 || !env.OK {
		t.Fatalf("compare exit %d: %s %s", out.exit, out.stdout, out.stderr)
	}
	var rep compareReport
	decodeData(t, env, &rep)
	return rep
}

func TestCompareTrialEvidence(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("geo.json", oneCaseSuite)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	plan := s.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},"trials":3,"defaults":{"adapter":"replay","effort":"low"},"targets":{"base":{"model":"replay-model-1"},"cand":{"model":"replay-model-2"}}}`)
	for _, field := range []string{"stable", "effort", "missing effort", "blank effort", "adapter", "harness", "identity"} {
		t.Run(field, func(t *testing.T) {
			var runs []map[string]any
			for i, model := range []string{"replay-model-1", "replay-model-2"} {
				for trial := 1; trial <= 3; trial++ {
					events := eventsWithSettings("Replay Harness", "7.2.0", model, "low", nil, []string{"Port Amsel", "Wrong"}[i])
					if field == "missing effort" {
						events[1] = strings.Replace(events[1], `"effort":"low"`, `"missing":["effort"]`, 1)
					}
					if field == "blank effort" {
						events[1] = strings.Replace(events[1], `"low"`, `""`, 1)
					}
					if field == "identity" && i == 1 {
						events[0] = strings.Replace(events[0], `"Replay Harness","version":"7.2.0"`, `"Replay","version":"Harness 7.2.0"`, 1)
					}
					if trial > i+1 {
						switch field {
						case "effort":
							events[1] = strings.Replace(events[1], `"low"`, `"high"`, 1)
						case "adapter":
							events[0] = strings.Replace(events[0], "0.3.1", "0.3.2", 1)
						case "harness":
							events[0] = strings.Replace(events[0], "7.2.0", "7.3.0", 1)
						}
					}
					runs = append(runs, map[string]any{"when": map[string]any{"model": model, "trial": trial}, "events": rawEvents(events)})
				}
			}
			a.setFixtureRuns(runs, nil)
			r, out := runConfirmed(t, s, plan)
			if out.exit != 1 {
				t.Fatalf("run: %d %s", out.exit, out.stdout)
			}
			ids := evalIDByTarget(t, r)
			rep := comparisonFor(t, s, ids["base"], ids["cand"], "model")
			if field != "stable" {
				if rep.Counts.ExcludedPairs != 1 || rep.Counts.ComparedChecks != 0 {
					t.Fatalf("controlled: %+v", rep.Counts)
				}
				if strings.Contains(field, "effort") {
					if !strings.Contains(strings.Join(rep.Unverifiable, " "), "effort") {
						t.Errorf("no effort disclosure: %v", rep.Unverifiable)
					}
					for _, f := range rep.Fixed {
						if f.Field == "effort" {
							t.Errorf("unverified effort: %+v", f)
						}
					}
				}
				full := comparisonFor(t, s, ids["base"], ids["cand"], "full-configuration")
				if full.Counts.Regressions != 1 {
					t.Errorf("full: %+v", full.Counts)
				}
				return
			}
			if rep.Counts.Regressions != 1 {
				t.Fatalf("stable: %+v %v", rep.Counts, rep.Excluded)
			}
			for _, model := range []string{"", "different-model"} {
				events := eventsWithSettings("Replay Harness", "7.2.0", model, "low", nil, "Port Amsel")
				if err := os.WriteFile(filepath.Join(r.Folder, "attempts", "1", "events.jsonl"), []byte(strings.Join(events, "\n")+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				env, out := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
				expectError(t, env, out, 6, "batch_unreadable")
			}
		})
	}
}

func TestCompareDriftWithinTagSelection(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("geo.json", `{"version":1,"evals":[
		{"id":1,"prompt":"Capital?","tags":["first"],"checks":[{"name":"capital","type":"regex","pattern":"Port Amsel"}]},
		{"id":2,"prompt":"Capital?","checks":[{"name":"capital","type":"regex","pattern":"Port Amsel"}]}]}`)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(eventsWithSettings("Harness", "1", "replay-model-1", "low", nil, "Port Amsel"))},
		{"when": map[string]any{"case": "geo:2"}, "events": rawEvents(eventsWithSettings("Harness", "2", "replay-model-1", "high", nil, "Port Amsel"))},
	}, nil)
	a.register("replay")
	plan := s.writePlan("p.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
	r, out := runConfirmed(t, s, plan)
	if out.exit != 0 {
		t.Fatal(out.stdout)
	}
	id := r.Evaluations[0].ID
	mixed := comparisonFor(t, s, id, id, "model")
	if mixed.Counts.ExcludedPairs != 2 {
		t.Fatalf("mixed settings: %+v", mixed.Counts)
	}
	for _, ex := range mixed.Excluded {
		reasons := strings.Join(ex.Reasons, " ")
		if !strings.Contains(reasons, "harness") || !strings.Contains(reasons, "effort") {
			t.Errorf("missing drift: %+v", ex)
		}
	}
	env, cmd := s.runJSON("compare", id, id, "--change", "model", "--tag", "first")
	if cmd.exit != 0 {
		t.Fatal(cmd.stdout)
	}
	var one compareReport
	decodeData(t, env, &one)
	if one.Counts.Unchanged != 1 || one.Counts.ExcludedPairs != 0 {
		t.Errorf("stable selection: %+v", one.Counts)
	}
}

func TestCompareSkillIdentityAndDirection(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("geo.json", oneCaseSuite)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alias\n---\nGuidance\n", 0600)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	run := func(planned bool, observed string) string {
		t.Helper()
		events := eventsWithSettings("Replay Harness", "7.2.0", "replay-model-1", "low", nil, "Port Amsel")
		events[1] = strings.Replace(events[1], `"skills":[]`, `"skills":`+observed, 1)
		a.setRun(events, "", 0)
		target := `{}`
		if planned {
			target = `{"skills":{"alpha":{"path":"skills/alpha"}}}`
		}
		plan := s.writePlan("plan.json", fmt.Sprintf(`{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},"defaults":{"adapter":"replay","model":"replay-model-1"},"targets":{"one":%s}}`, target))
		r, out := runConfirmed(t, s, plan)
		if out.exit != 0 {
			t.Fatalf("run: %d %s", out.exit, out.stdout)
		}
		return r.Evaluations[0].ID
	}
	base := run(false, `[]`)
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{base, run(true, `["alpha"]`), 1}, {base, run(true, `["alias"]`), 1}, {base, run(true, `["beta"]`), 0}, {run(false, `["beta"]`), run(true, `[]`), 0},
	} {
		for _, pair := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
			rep := comparisonFor(t, s, pair[0], pair[1], "skill-availability")
			if rep.Counts.ComparedCases != tc.want || rep.Counts.ExcludedPairs != 1-tc.want {
				t.Errorf("counts %+v, want %d compared: %+v", rep.Counts, tc.want, rep.Excluded)
			}
		}
	}
}
