package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func statisticsComparison(t *testing.T, s *sandbox, args ...string) compareStatsReport {
	t.Helper()
	env, out := s.runJSON(append([]string{"compare"}, args...)...)
	if out.exit != 0 || !env.OK {
		t.Fatalf("compare: %s %s", out.stdout, out.stderr)
	}
	var rep compareStatsReport
	decodeData(t, env, &rep)
	return rep
}

func TestStatisticsCheckCompletenessAndDerivedRounding(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("geo.json", oneCaseSuite)
	a := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	a.register("replay")
	plan := s.writePlan("p.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},"targets":{"one":{"adapter":"replay","model":"replay-model-1"}}}`)
	r, out := runConfirmed(t, s, plan)
	if out.exit != 0 {
		t.Fatal(out.stdout)
	}
	id := r.Evaluations[0].ID
	assertReadable := func(want bool) {
		t.Helper()
		for _, args := range [][]string{{"show", id}, {"compare", id, id, "--change", "model"}} {
			env, res := s.runJSON(args...)
			if !want {
				expectError(t, env, res, 6, "batch_unreadable")
				continue
			}
			if res.exit != 0 || !env.OK || !strings.Contains(string(env.Data), `"passRate":1`) {
				t.Fatalf("%s: %s", args, res.stdout)
			}
		}
	}
	write := savedResultWriter(t, r.Folder)
	for _, change := range []float64{1e-15, 1e-6} {
		write(func(doc map[string]any) {
			ev := doc["evaluations"].([]any)[0].(map[string]any)
			ci := ev["statistics"].(map[string]any)["suite"].(map[string]any)["passRateCI"].(map[string]any)
			ci["lower"] = ci["lower"].(float64) + change
		})
		assertReadable(change < 1e-10)
	}
	write(func(map[string]any) {})
	assertReadable(true)
	savedDocumentWriter(t, filepath.Join(r.Folder, "plan.json"))(func(doc map[string]any) {
		c := doc["cases"].([]any)[0].(map[string]any)
		checks := c["checks"].([]any)
		c["checks"] = append(checks, map[string]any{"name": "required", "type": "regex", "category": "correctness", "expected": "second answer", "pattern": "second"})
	})
	assertReadable(false)
}

func TestStatisticsSkillAvailabilityArms(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("tasks.json", `{"version":1,"evals":[
		{"id":1,"prompt":"Task","checks":[{"name":"task","type":"regex","pattern":"OK"},{"name":"load","type":"tool_used","tool":"Skill"},{"name":"extra","type":"regex","pattern":"absent","arm":"with-only"}]},
		{"id":2,"prompt":"Both","checks":[{"name":"task","type":"regex","pattern":"OK"},{"name":"load","type":"tool_used","tool":"Skill","arm":"both"}]},
		{"id":3,"prompt":"Skill alone","checks":[{"name":"load","type":"tool_used","tool":"Skill"}]}
	]}`)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nGuidance\n", 0600)
	a := s.newReplayAdapter("replay", nil, "", 0)
	a.register("replay")
	run := func(target, skills string) string {
		t.Helper()
		events := eventsWithSettings("Replay Harness", "7.2.0", "replay-model-1", "low", nil, "OK")
		events[1] = strings.Replace(events[1], `"skills":[]`, `"skills":`+skills, 1)
		a.setRun(events, "", 0)
		p := s.writePlan("plan.json", fmt.Sprintf(`{"version":1,"trials":2,"suites":{"tasks":{"format":"evalspan","file":"tasks.json"}},"defaults":{"adapter":"replay","model":"replay-model-1"},"targets":{"one":%s}}`, target))
		r, out := runConfirmed(t, s, p)
		if out.exit != 4 {
			t.Fatalf("run: %d %s", out.exit, out.stdout)
		}
		return r.Evaluations[0].ID
	}
	base := run(`{}`, `[]`)
	cand := run(`{"skills":{"alpha":{"path":"skills/alpha"}}}`, `["alpha"]`)
	for _, change := range []string{"skill-availability", "all-skills-availability"} {
		rep := statisticsComparison(t, s, base, cand, "--change", change)
		if len(rep.Cases) != 3 || len(rep.Statistics.Activation) == 0 || string(rep.Statistics.Activation) == "null" {
			t.Fatalf("%s missing cases or activation: %+v", change, rep)
		}
		for i, cs := range rep.Cases {
			for _, side := range []reliabilityStatsJSON{cs.Statistics.Baseline, cs.Statistics.Candidate} {
				if i == 0 {
					assertNear(t, "shared task", side.PassRate, 1, 0)
				} else if side.PassRate != nil || side.UndecidedTrials != 2 {
					t.Errorf("%s must not pass: %+v", cs.Case, side)
				}
			}
		}
	}
}

func TestStatisticsSuiteBreakdownAndRepeatedCaseICC(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	for _, alias := range []string{"east", "west"} {
		s.writeSuite(alias+".json", `{"version":1,"evals":[
			{"id":1,"runs":2,"prompt":"A","checks":[{"name":"ok","type":"regex","pattern":"OK"}]},
			{"id":2,"runs":2,"prompt":"B","checks":[{"name":"ok","type":"regex","pattern":"OK"}]},
			{"id":3,"runs":1,"prompt":"C","checks":[{"name":"ok","type":"regex","pattern":"OK"}]}
		]}`)
	}
	a := s.newReplayAdapter("replay", nil, "", 0)
	var runs []map[string]any
	for _, model := range []string{"model-base", "model-cand"} {
		for _, alias := range []string{"east", "west"} {
			for i := 1; i <= 3; i++ {
				answer := "NO"
				if i == 1 || i == 3 && (alias == "east") == (model == "model-base") {
					answer = "OK"
				}
				tokens := int64(10)
				if answer == "OK" {
					tokens = 20
				}
				events := usageEventsFor(model, answer, tokens, 0, nil, nil)
				runs = append(runs, map[string]any{"when": map[string]any{"model": model, "case": fmt.Sprintf("%s:%d", alias, i)}, "events": rawEvents(events)})
			}
		}
	}
	a.setFixtureRuns(runs, nil)
	a.register("replay")
	p := s.writePlan("p.json", `{"version":1,"suites":{"east":{"format":"evalspan","file":"east.json"},"west":{"format":"evalspan","file":"west.json"}},"defaults":{"adapter":"replay"},"targets":{"base":{"model":"model-base"},"cand":{"model":"model-cand"}}}`)
	r, out := runConfirmed(t, s, p)
	if out.exit != 1 {
		t.Fatal(out.stdout)
	}
	ids := evalIDByTarget(t, r)
	env, shown := s.runJSON("show", ids["base"])
	if shown.exit != 0 {
		t.Fatal(shown.stdout)
	}
	var view struct {
		Suites []struct {
			Statistics evaluationStatisticsJSON `json:"statistics"`
		} `json:"suites"`
	}
	decodeData(t, env, &view)
	if len(view.Suites) != 2 {
		t.Fatal(shown.stdout)
	}
	assertNear(t, "show repeated cases", view.Suites[0].Statistics.Suite.Consistency, 1, 0)
	rep := statisticsComparison(t, s, ids["base"], ids["cand"], "--change", "model")
	assertNear(t, "overall", rep.Statistics.Delta.PassRate, 0, 0)
	if len(rep.Statistics.Suites) != 2 {
		t.Fatalf("suites: %+v", rep.Statistics.Suites)
	}
	for i, alias := range []string{"east", "west"} {
		suite := rep.Statistics.Suites[i]
		if suite.Suite != alias || suite.Baseline.K != nil {
			t.Fatalf("%s: %+v", alias, suite)
		}
		want := []float64{-0.2, 0.2}[i]
		assertNear(t, alias, suite.Delta.PassRate, want, 1e-12)
		assertNear(t, alias, suite.Usage.InputTokens.TotalDelta, want*50, 0)
		assertNear(t, alias, suite.Baseline.Consistency, 1, 0)
		assertNear(t, alias, suite.Candidate.Consistency, 1, 0)
		assertNear(t, alias, suite.Delta.Consistency, 0, 0)
	}
	plain := s.run("compare", ids["base"], ids["cand"], "--change", "model")
	if plain.exit != 0 || !strings.Contains(plain.stdout, "Suite east:") || !strings.Contains(plain.stdout, "Suite west:") || strings.Count(plain.stdout, "single-trial limits:") != 1 {
		t.Fatal(plain.stdout)
	}
}

func TestStatisticsExactTokensAndAsymmetricEstimates(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("geo.json", oneCaseSuite)
	a := s.newReplayAdapter("replay", nil, "", 0)
	const n = 1 << 53
	a.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "model-base"}, "events": rawEvents(usageEventsFor("model-base", "Port Amsel", n, n+1, floatPtr(0.01), boolPtr(true)))},
		{"when": map[string]any{"model": "model-cand"}, "events": rawEvents(usageEventsFor("model-cand", "Port Amsel", n+1, n, nil, nil))},
		{"when": map[string]any{"model": "model-unknown"}, "events": rawEvents(usageEventsFor("model-unknown", "Port Amsel", n, n, floatPtr(0), nil))},
	}, nil)
	a.register("replay")
	p := s.writePlan("p.json", `{"version":1,"trials":5,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},"defaults":{"adapter":"replay"},"targets":{"base":{"model":"model-base"},"cand":{"model":"model-cand"},"unknown":{"model":"model-unknown"}}}`)
	r, out := runConfirmed(t, s, p)
	if out.exit != 0 {
		t.Fatal(out.stdout)
	}
	ids := evalIDByTarget(t, r)
	for _, reverse := range []bool{false, true} {
		base, cand, sign := ids["base"], ids["cand"], 1.0
		text := "$0.01 (estimated) -> n/a"
		if reverse {
			base, cand, sign = cand, base, -sign
			text = "n/a -> $0.01 (estimated)"
		}
		u := statisticsComparison(t, s, base, cand, "--change", "model").Statistics.Usage
		assertNear(t, "inputs", u.InputTokens.Delta, sign, 0)
		assertNear(t, "total inputs", u.InputTokens.TotalDelta, sign*5, 0)
		assertNear(t, "outputs", u.OutputTokens.Delta, -sign, 0)
		assertNear(t, "total outputs", u.OutputTokens.TotalDelta, -sign*5, 0)
		known, missing := u.Cost.BaselineEstimated, u.Cost.CandidateEstimated
		if reverse {
			known, missing = missing, known
		}
		if known == nil || !*known || missing != nil || u.Cost.Estimated == nil || !*u.Cost.Estimated || u.Cost.Delta != nil || u.Cost.UnknownReason == nil {
			t.Errorf("cost: %+v", u.Cost)
		}
		plain := s.run("compare", base, cand, "--change", "model")
		if plain.exit != 0 || !strings.Contains(plain.stdout, text+" (delta n/a") || !strings.Contains(plain.stdout, "9007199254740993") {
			t.Errorf("%s", plain.stdout)
		}
	}
	plain := s.run("compare", ids["unknown"], ids["cand"], "--change", "model")
	if plain.exit != 0 || !strings.Contains(plain.stdout, "$0 (estimate status unknown) -> n/a") {
		t.Fatal(plain.stdout)
	}
}

func TestStatisticsPooledRatesAndCancellation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("tasks.json", `{"version":1,"evals":[
		{"id":1,"tags":["unequal"],"runs":6,"prompt":"A","checks":[{"name":"ok","type":"regex","pattern":"OK"}]},
		{"id":2,"tags":["unequal"],"runs":2,"prompt":"B","checks":[{"name":"ok","type":"regex","pattern":"OK"}]},
		{"id":3,"tags":["equal"],"runs":3,"prompt":"C","checks":[{"name":"ok","type":"regex","pattern":"OK"}]},
		{"id":4,"tags":["equal"],"runs":3,"prompt":"D","checks":[{"name":"ok","type":"regex","pattern":"OK"}]}
	]}`)
	a := s.newReplayAdapter("replay", nil, "", 0)
	var runs []map[string]any
	for model, passes := range map[string][]int{"model-base": {4, 0, 1, 3}, "model-cand": {0, 2, 2, 2}} {
		for i, n := range passes {
			for trial := 1; trial <= n; trial++ {
				runs = append(runs, map[string]any{"when": map[string]any{"model": model, "case": fmt.Sprintf("tasks:%d", i+1), "trial": trial}, "events": rawEvents(answerEventsFor(model, "low", "OK"))})
			}
		}
		runs = append(runs, map[string]any{"when": map[string]any{"model": model}, "events": rawEvents(answerEventsFor(model, "low", "NO"))})
	}
	a.setFixtureRuns(runs, nil)
	a.register("replay")
	p := s.writePlan("p.json", `{"version":1,"suites":{"tasks":{"format":"evalspan","file":"tasks.json"}},"defaults":{"adapter":"replay"},"targets":{"base":{"model":"model-base"},"cand":{"model":"model-cand"}}}`)
	r, out := runConfirmed(t, s, p)
	if out.exit != 1 {
		t.Fatal(out.stdout)
	}
	ids := evalIDByTarget(t, r)
	for tag, want := range map[string]float64{"unequal": -0.25, "equal": 0} {
		args := []string{ids["base"], ids["cand"], "--change", "model", "--tag", tag}
		rep := statisticsComparison(t, s, args...)
		assertNear(t, tag, rep.Statistics.Delta.PassRate, want, 0)
		assertNear(t, tag, rep.Statistics.Tags[0].Delta.PassRate, want, 0)
		plain := s.run(append([]string{"compare"}, args...)...)
		if plain.exit != 0 || !strings.Contains(plain.stdout, fmt.Sprintf("delta passRate=%g\n", want)) || !strings.Contains(plain.stdout, fmt.Sprintf("delta (candidate - baseline): passRate=%g,", want)) {
			t.Errorf("%s: %s", tag, plain.stdout)
		}
	}
}
