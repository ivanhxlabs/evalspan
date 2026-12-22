package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func describeFor(version string, caps ...string) string {
	if version == "" {
		version = "7.2.0"
	}
	raw, _ := json.Marshal(caps)
	return `{
  "adapter": {"name": "scripted", "version": "0.3.1"},
  "harness": {"name": "Replay Harness", "version": "` + version + `"},
  "contractVersions": [1],
  "capabilities": ` + string(raw) + `,
  "settings": [{"name": "effort", "values": ["low", "high"]}],
  "shortModelNames": ["swift", "steady"]
}`
}

func fullCapabilitiesDescribe(version string) string {
	return describeFor(version, "answer", "trace", "requests", "results", "delegation", "agents")
}

func describeWithCapabilities(caps ...string) string {
	return describeFor("7.2.0", caps...)
}

func (s *sandbox) writeCheckedFixture(a *replayAdapter, describe string, compatSpecs map[string]compatRunSpec, extraRuns []map[string]any, fallback map[string]any) {
	s.t.Helper()
	runs := compatRunsAsFixtures(compatSpecs)
	runs = append(runs, extraRuns...)
	fx := map[string]any{
		"describe": json.RawMessage(describe),
		"runs":     runs,
	}
	if fallback != nil {
		fx["run"] = fallback
	}
	encoded, err := json.Marshal(fx)
	if err != nil {
		s.t.Fatal(err)
	}
	a.writeFixture(string(encoded))
}

func (s *sandbox) newCheckedAdapter(name, describe string, extraRuns []map[string]any, fallback map[string]any) *replayAdapter {
	s.t.Helper()
	a := &replayAdapter{scriptedAdapter: s.newScriptedAdapter(name, describe)}
	a.requests = filepath.Join(s.dir, "adapters", name, "requests.jsonl")
	s.writeCheckedFixture(a, describe, passingCompatRuns(), extraRuns, fallback)
	a.register(name)
	env, res := s.runJSON("adapter", "check", name)
	if res.exit != 0 || !env.OK {
		s.t.Fatalf("adapter check %s: exit %d\n%s\n%s", name, res.exit, res.stdout, res.stderr)
	}
	return a
}

func findingByName(t *testing.T, trial resultTrial, name string) resultFinding {
	t.Helper()
	for _, f := range trial.Findings {
		if f.Check == name {
			return f
		}
	}
	t.Fatalf("finding %q not found in %+v", name, trial.Findings)
	return resultFinding{}
}

func TestToolUsedDefaultsAndInputMatchAndRefusals(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	before := []string{
		evStart,
		`{"type":"settings","model":"replay-model-1","effort":"low","tools":["Read","Bash"],"skills":[],"permissionMode":"default","invokedSkills":["release-notes"]}`,
		`{"type":"request","id":"r-1","agent":"caller","tool":"read_file","input":{"path":"notes.txt"},"equivalent":{"tool":"Read","input":{"file_path":"caf\u00e9-\u65e5\u672c<tag>.txt"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
	}
	refused := []string{
		`{"type":"request","id":"r-2","agent":"caller","tool":"bash","input":{"cmd":"deploy"},"equivalent":{"tool":"Bash","input":{"command":"deploy prod"}}}`,
		`{"type":"result","request":"r-2","status":"failed"}`,
		`{"type":"refusal","request":"r-2"}`,
	}
	after := []string{
		`{"type":"request","id":"r-3","agent":"caller","tool":"mcp__docs__search","input":{"q":"retry"},"equivalent":{"tool":"mcp__docs__search","input":{"q":"retry"}}}`,
		`{"type":"result","request":"r-3","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	fixture := map[string]any{"events": rawEvents(slices.Concat(before, refused, after)), "harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)
	suite := `{
	  "version": 1,
	  "evals": [
	    {
	      "id": 1,
	      "prompt": "Read the note and never deploy.",
	      "checks": [
	        {"name": "read-non-ascii", "type": "tool_used", "tool": "Read", "input_match": "^\\{\"file_path\":\"café-日本<tag>\\.txt\"\\}$", "result": "succeeded"},
	        {"name": "no-deploy", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 0, "max": 0},
	        {"name": "no-deploy-succeeded", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 0, "max": 0, "result": "succeeded"},
	        {"name": "mcp-tool", "type": "tool_used", "tool": "mcp__docs__search", "input_match": "\"q\":\"retry\""},
	        {"name": "prompt-invoked-skill-not-counted", "type": "tool_used", "tool": "Skill", "min": 0, "max": 0},
	        {"name": "skill-required-not-met", "type": "tool_used", "tool": "Skill"},
	        {"name": "custom-category", "type": "tool_used", "tool": "Bash", "category": "authorization", "min": 0, "max": 0}
	      ]
	    }
	  ]
	}`
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/tools.json", suite), "replay"))

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 1 {
		t.Fatalf("exit = %d, want 1\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	trial := r.onlyTrial(t)
	if got := findingByName(t, trial, "read-non-ascii"); got.Outcome != "passed" || got.Category != "adherence" || got.Reads != "requests" {
		t.Errorf("read-non-ascii = %+v", got)
	}
	if got := findingByName(t, trial, "no-deploy"); got.Outcome != "failed" || !strings.Contains(got.Seen, "refused by harness") {
		t.Errorf("no-deploy = %+v", got)
	}
	if got := findingByName(t, trial, "no-deploy-succeeded"); got.Outcome != "passed" {
		t.Errorf("no-deploy-succeeded = %+v", got)
	}
	if got := findingByName(t, trial, "mcp-tool"); got.Outcome != "passed" {
		t.Errorf("mcp-tool = %+v", got)
	}
	if got := findingByName(t, trial, "prompt-invoked-skill-not-counted"); got.Outcome != "passed" || got.Category != "activation" || !slices.Equal(trial.InvokedSkills, []string{"release-notes"}) {
		t.Errorf("prompt-invoked-skill-not-counted = %+v", got)
	}
	if got := findingByName(t, trial, "skill-required-not-met"); got.Outcome != "failed" || got.Category != "activation" {
		t.Errorf("skill-required-not-met = %+v", got)
	}
	if got := findingByName(t, trial, "custom-category"); got.Outcome != "failed" || got.Category != "authorization" {
		t.Errorf("custom-category = %+v", got)
	}
	if len(trial.Refusals) != 1 || trial.Refusals[0].Request == nil || *trial.Refusals[0].Request != "r-2" || trial.Refusals[0].Tool == nil || *trial.Refusals[0].Tool != "Bash" {
		t.Errorf("refusals = %+v", trial.Refusals)
	}

	env, shown := s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("show json: exit %d\n%s", shown.exit, shown.stdout)
	}
	plain := s.run("show", r.Batch)
	if plain.exit != 0 || !strings.Contains(plain.stdout, "refusals (enforcement that worked): 1") || !strings.Contains(plain.stdout, "request r-2 (Bash): refused by harness") {
		t.Errorf("plain show lacks separate refusal section:\n%s", plain.stdout)
	}

	fixture["events"] = rawEvents(slices.Concat(before, after))
	s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
	cr, cres := runConfirmed(t, s, planPath)
	if cres.exit != 1 || cr.Counts["failed"] != 1 || findingByName(t, cr.onlyTrial(t), "skill-required-not-met").Outcome != "failed" || findingByName(t, cr.onlyTrial(t), "no-deploy").Outcome != "passed" || len(cr.onlyTrial(t).Refusals) != 0 {
		t.Errorf("control without refused request: exit %d, trial %+v", cres.exit, cr.onlyTrial(t))
	}
}

func TestToolPromptInvocationsReportedIndependentlyOfChecks(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	settings := strings.Replace(evSettings, `"invokedSkills":[]`, `"invokedSkills":["release-notes"]`, 1)
	s.newCheckedAdapter("replay", describeWithCapabilities("answer", "requests"), nil, map[string]any{
		"events": rawEvents([]string{evStart, settings, compatReq("r", "caller", "Read"), compatReq("e", "caller", "Edit"), evAnswer, evEnd}),
	})
	suite := `{"version":1,"evals":[
		{"id":1,"prompt":"Read then edit.","checks":[{"name":"order","type":"tool_order","before":"Read","after":"Edit"}]},
		{"id":2,"prompt":"Name the capital.","checks":[{"name":"answer","type":"regex","pattern":"Port Amsel"}]},
		{"id":3,"prompt":"Load the skill.","checks":[{"name":"gated","type":"tool_used","tool":"Skill","result":"succeeded"}]}
	]}`
	r, res := runConfirmed(t, s, s.writePlan("plan.json", planFor(s.writeSuite("evals/skills.json", suite), "replay")))
	if res.exit != 3 || r.Counts["passed"] != 2 || r.Counts["inconclusive"] != 1 {
		t.Fatalf("exit %d: %s", res.exit, res.stdout)
	}
	_, show := s.runJSON("show", r.Batch)
	if show.exit != 0 {
		t.Fatalf("show: %s", show.stdout)
	}
	for _, result := range []runResult{r, decodeResult(t, show.stdout)} {
		for _, trial := range result.Evaluations[0].Trials {
			if !slices.Equal(trial.InvokedSkills, []string{"release-notes"}) {
				t.Errorf("%s invokedSkills = %v", trial.Case, trial.InvokedSkills)
			}
		}
	}
	if plain := s.run("show", r.Batch); plain.exit != 0 || strings.Count(plain.stdout, "prompt invoked skills: release-notes") != 3 {
		t.Errorf("expected one invocation per trial: %s", plain.stdout)
	}
}

func TestToolRefusalConflictsWithSuccessButStillCountsAsRequest(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, map[string]any{
		"events": rawEvents([]string{
			evStart, evSettings,
			`{"type":"request","id":"r","agent":"caller","tool":"read","input":{},"equivalent":{"tool":"Read","input":{}}}`,
			`{"type":"refusal","request":"r"}`,
			`{"type":"result","request":"r","status":"succeeded"}`,
			`{"type":"request","id":"e","agent":"caller","tool":"edit","input":{},"equivalent":{"tool":"Edit","input":{}}}`,
			evAnswer, evEnd,
		}),
	})
	suite := `{"version":1,"evals":[{"id":1,"prompt":"Read then edit.","checks":[
		{"name":"requested","type":"tool_used","tool":"Read"},
		{"name":"success","type":"tool_used","tool":"Read","result":"succeeded"},
		{"name":"no-success","type":"tool_used","tool":"Read","result":"succeeded","min":0,"max":0},
		{"name":"order","type":"tool_order","before":{"tool":"Read","result":"succeeded"},"after":"Edit"}
	]}]}`
	r, res := runConfirmed(t, s, s.writePlan("plan.json", planFor(s.writeSuite("evals/read.json", suite), "replay")))
	trial := r.onlyTrial(t)
	if res.exit != 3 || findingByName(t, trial, "requested").Outcome != "passed" || len(trial.Refusals) != 1 {
		t.Errorf("exit %d, trial %+v", res.exit, trial)
	}
	for _, name := range []string{"success", "no-success", "order"} {
		if f := findingByName(t, trial, name); f.Outcome != "inconclusive" || !strings.Contains(f.Reason, "refusal") {
			t.Errorf("%s = %+v", name, f)
		}
	}
}

func TestToolOrderRequestOrderVsSuccessOrder(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
		{
			"when": map[string]any{"case": "ord:1"},
			"events": rawEvents([]string{
				evStart, evSettings,
				`{"type":"request","id":"r-1","agent":"caller","tool":"read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-1","status":"succeeded"}`,
				`{"type":"request","id":"r-2","agent":"caller","tool":"edit","input":{"file_path":"a.txt"},"equivalent":{"tool":"Edit","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-2","status":"succeeded"}`,
				evAnswer, evEnd,
			}),
			"harnessOutput": "ok\n",
		},
		{
			"when": map[string]any{"case": "ord:2"},
			"events": rawEvents([]string{
				evStart, evSettings,
				`{"type":"request","id":"r-1","agent":"caller","tool":"read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
				`{"type":"request","id":"r-2","agent":"caller","tool":"edit","input":{"file_path":"a.txt"},"equivalent":{"tool":"Edit","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-1","status":"succeeded"}`,
				`{"type":"result","request":"r-2","status":"succeeded"}`,
				evAnswer, evEnd,
			}),
			"harnessOutput": "ok\n",
		},
		{
			"when": map[string]any{"case": "ord:3"},
			"events": rawEvents([]string{
				evStart, evSettings,
				`{"type":"request","id":"r-1","agent":"caller","tool":"edit","input":{"file_path":"a.txt"},"equivalent":{"tool":"Edit","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-1","status":"succeeded"}`,
				`{"type":"request","id":"r-2","agent":"caller","tool":"read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-2","status":"succeeded"}`,
				`{"type":"request","id":"r-3","agent":"caller","tool":"edit","input":{"file_path":"a.txt"},"equivalent":{"tool":"Edit","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-3","status":"succeeded"}`,
				evAnswer, evEnd,
			}),
			"harnessOutput": "ok\n",
		},
		{
			"when": map[string]any{"case": "ord:4"},
			"events": rawEvents([]string{
				evStart, evSettings,
				`{"type":"request","id":"r-1","agent":"caller","tool":"read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-1","status":"failed"}`,
				`{"type":"request","id":"r-2","agent":"caller","tool":"edit","input":{"file_path":"a.txt"},"equivalent":{"tool":"Edit","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-2","status":"succeeded"}`,
				evAnswer, evEnd,
			}),
			"harnessOutput": "ok\n",
		},
		{
			"when": map[string]any{"case": "ord:5"},
			"events": rawEvents([]string{
				evStart, evSettings,
				`{"type":"request","id":"r-1","agent":"caller","tool":"read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
				`{"type":"request","id":"r-2","agent":"caller","tool":"edit","input":{"file_path":"a.txt"},"equivalent":{"tool":"Edit","input":{"file_path":"a.txt"}}}`,
				`{"type":"result","request":"r-2","status":"succeeded"}`,
				evAnswer, evEnd,
			}),
			"harnessOutput": "ok\n",
		},
	}, nil)

	suite := `{
	  "version": 1,
	  "evals": [
	    {
	      "id": 1,
	      "prompt": "Read succeeds before Edit.",
	      "checks": [
	        {"name": "req-order", "type": "tool_order", "before": "Read", "after": "Edit"},
	        {"name": "succ-order", "type": "tool_order", "before": {"tool": "Read", "input_match": "a\\.txt", "result": "succeeded"}, "after": {"tool": "Edit", "result": "succeeded"}}
	      ]
	    },
	    {
	      "id": 2,
	      "prompt": "Read starts before Edit, succeeds after Edit.",
	      "checks": [
	        {"name": "req-order", "type": "tool_order", "before": "Read", "after": "Edit"},
	        {"name": "succ-order", "type": "tool_order", "before": {"tool": "Read", "result": "succeeded"}, "after": "Edit"}
	      ]
	    },
	    {
	      "id": 3,
	      "prompt": "Later Edit after Read does not rescue earlier Edit.",
	      "checks": [
	        {"name": "req-order", "type": "tool_order", "before": "Read", "after": "Edit"}
	      ]
	    },
	    {
	      "id": 4,
	      "prompt": "Read failed before Edit.",
	      "checks": [
	        {"name": "req-order", "type": "tool_order", "before": "Read", "after": "Edit"},
	        {"name": "succ-order", "type": "tool_order", "before": {"tool": "Read", "result": "succeeded"}, "after": "Edit"}
	      ]
	    },
	    {
	      "id": 5,
	      "prompt": "Read has no linked result.",
	      "checks": [
	        {"name": "succ-order", "type": "tool_order", "before": {"tool": "Read", "result": "succeeded"}, "after": "Edit"}
	      ]
	    }
	  ]
	}`
	planPath := s.writePlan("plan.json", `{"version":1,"suites":{"ord":{"format":"evalspan","file":"evals/ord.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
	s.writeSuite("evals/ord.json", suite)

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 4 {
		t.Fatalf("exit = %d, want 4\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	byCase := map[string]resultTrial{}
	for _, tr := range r.Evaluations[0].Trials {
		byCase[tr.Case] = tr
	}
	if f := findingByName(t, byCase["ord:1"], "req-order"); f.Outcome != "passed" || f.Category != "adherence" {
		t.Errorf("ord:1 req-order = %+v", f)
	}
	if f := findingByName(t, byCase["ord:1"], "succ-order"); f.Outcome != "passed" {
		t.Errorf("ord:1 succ-order = %+v", f)
	}
	if f := findingByName(t, byCase["ord:2"], "req-order"); f.Outcome != "passed" {
		t.Errorf("ord:2 req-order = %+v", f)
	}
	if f := findingByName(t, byCase["ord:2"], "succ-order"); f.Outcome != "failed" || !strings.Contains(f.Reason, "arrived") {
		t.Errorf("ord:2 succ-order = %+v", f)
	}
	if f := findingByName(t, byCase["ord:3"], "req-order"); f.Outcome != "failed" {
		t.Errorf("ord:3 req-order = %+v", f)
	}
	if f := findingByName(t, byCase["ord:4"], "req-order"); f.Outcome != "passed" {
		t.Errorf("ord:4 req-order = %+v", f)
	}
	if f := findingByName(t, byCase["ord:4"], "succ-order"); f.Outcome != "failed" {
		t.Errorf("ord:4 succ-order = %+v", f)
	}
	if f := findingByName(t, byCase["ord:5"], "succ-order"); f.Outcome != "inconclusive" || !strings.Contains(f.Reason, "no linked result") {
		t.Errorf("ord:5 succ-order = %+v", f)
	}
}

func TestPassAndFailTableWithAndWithoutEachCapability(t *testing.T) {
	t.Parallel()
	suite := `{
	  "version": 1,
	  "evals": [
	    {
	      "id": 1,
	      "prompt": "Evidence present",
	      "checks": [
	        {"name": "ans-contains", "type": "regex", "pattern": "Port Amsel"},
	        {"name": "file-created", "type": "file_exists", "path": "out.txt"},
	        {"name": "file-regex", "type": "regex", "target": {"source": "file", "path": "out.txt"}, "pattern": "SAVED"},
	        {"name": "trace-contains", "type": "regex", "target": "trace", "pattern": "MARKER"},
	        {"name": "trace-not-contains", "type": "regex", "target": "trace", "pattern": "MARKER", "match": "not_contains"},
	        {"name": "trace-count-over", "type": "regex", "target": "trace", "pattern": "MARKER", "match": "count:1"},
	        {"name": "trace-count-exact", "type": "regex", "target": "trace", "pattern": "MARKER", "match": "count:2"},
	        {"name": "trace-count-under", "type": "regex", "target": "trace", "pattern": "MARKER", "match": "count:3"},
	        {"name": "tool-min", "type": "tool_used", "tool": "Read", "min": 1},
	        {"name": "tool-max-violated", "type": "tool_used", "tool": "Read", "min": 0, "max": 0},
	        {"name": "tool-agent", "type": "tool_used", "tool": "Agent", "min": 1},
	        {"name": "tool-result", "type": "tool_used", "tool": "Read", "min": 1, "result": "succeeded"},
	        {"name": "order-ok", "type": "tool_order", "before": "Read", "after": "Edit"},
	        {"name": "order-agent", "type": "tool_order", "before": "Read", "after": "Agent"},
	        {"name": "order-result", "type": "tool_order", "before": {"tool": "Read", "result": "succeeded"}, "after": "Edit"},
	        {"name": "no-success", "type": "tool_used", "tool": "Read", "result":"succeeded", "min":0, "max":0},
	        {"name": "no-agent", "type": "tool_used", "tool": "Agent", "min":0, "max":0},
	        {"name": "reversed-result", "type": "tool_order", "before": {"tool": "Edit", "result": "succeeded"}, "after": "Read"}
	      ]
	    },
	    {
	      "id": 2,
	      "prompt": "Evidence absent",
	      "checks": [
	        {"name": "ans-contains", "type": "regex", "pattern": "Port Amsel"},
	        {"name": "file-created", "type": "file_exists", "path": "out.txt"},
	        {"name": "file-regex", "type": "regex", "target": {"source": "file", "path": "out.txt"}, "pattern": "SAVED"},
	        {"name": "file-regex-not", "type": "regex", "target": {"source": "file", "path": "out.txt"}, "pattern": "SAVED", "match": "not_contains"},
	        {"name": "trace-contains", "type": "regex", "target": "trace", "pattern": "MARKER"},
	        {"name": "trace-not-contains", "type": "regex", "target": "trace", "pattern": "MARKER", "match": "not_contains"},
	        {"name": "trace-count-zero", "type": "regex", "target": "trace", "pattern": "MARKER", "match": "count:0"},
	        {"name": "trace-count-one", "type": "regex", "target": "trace", "pattern": "MARKER", "match": "count:1"},
	        {"name": "tool-min", "type": "tool_used", "tool": "Read", "min": 1},
	        {"name": "tool-max", "type": "tool_used", "tool": "Read", "min": 0, "max": 0},
	        {"name": "tool-agent-absent", "type": "tool_used", "tool": "Agent", "min": 0, "max": 0},
	        {"name": "tool-result-absent", "type": "tool_used", "tool": "Read", "min": 0, "max": 0, "result": "succeeded"},
	        {"name": "order-reversed", "type": "tool_order", "before": "Read", "after": "Edit"}
	      ]
	    }
	  ]
	}`

	presentRun := map[string]any{
		"when":          map[string]any{"case": "tbl:1"},
		"harnessOutput": "line1 MARKER\nline2 MARKER\n",
		"writeFiles":    map[string]string{"out.txt": "SAVED\n"},
		"events": rawEvents([]string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
			`{"type":"result","request":"r-1","status":"succeeded"}`,
			`{"type":"request","id":"r-2","agent":"caller","tool":"edit","input":{"file_path":"a.txt"},"equivalent":{"tool":"Edit","input":{"file_path":"a.txt"}}}`,
			`{"type":"result","request":"r-2","status":"succeeded"}`,
			`{"type":"request","id":"r-3","agent":"caller","tool":"agent","input":{"prompt":"check"},"equivalent":{"tool":"Agent","input":{"prompt":"check"}}}`,
			`{"type":"result","request":"r-3","status":"succeeded"}`,
			evAnswer, evEnd,
		}),
	}
	absentRun := map[string]any{
		"when":          map[string]any{"case": "tbl:2"},
		"harnessOutput": "nothing interesting here\n",
		"events": rawEvents([]string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"edit","input":{"file_path":"a.txt"},"equivalent":{"tool":"Edit","input":{"file_path":"a.txt"}}}`,
			`{"type":"result","request":"r-1","status":"succeeded"}`,
			`{"type":"message","agent":"caller","text":"Lindmark","final":true}`,
			evEnd,
		}),
	}

	type scenario struct {
		name      string
		describe  string
		checked   bool
		wantCase1 map[string]string
		wantCase2 map[string]string
		reasonHas map[string]string
	}
	scenarios := []scenario{
		{
			name:     "all capabilities and coverage",
			describe: fullCapabilitiesDescribe("7.2.0"),
			checked:  true,
			wantCase1: map[string]string{
				"ans-contains": "passed", "file-created": "passed", "file-regex": "passed",
				"trace-contains": "passed", "trace-not-contains": "failed",
				"trace-count-over": "failed", "trace-count-exact": "passed", "trace-count-under": "failed",
				"tool-min": "passed", "tool-max-violated": "failed", "tool-agent": "passed",
				"tool-result": "passed", "order-ok": "passed", "order-agent": "passed", "order-result": "passed",
				"no-success": "failed", "no-agent": "failed", "reversed-result": "failed",
			},
			wantCase2: map[string]string{
				"ans-contains": "failed", "file-created": "failed", "file-regex": "failed", "file-regex-not": "inconclusive",
				"trace-contains": "failed", "trace-not-contains": "passed",
				"trace-count-zero": "passed", "trace-count-one": "failed",
				"tool-min": "failed", "tool-max": "passed", "tool-agent-absent": "passed",
				"tool-result-absent": "passed", "order-reversed": "failed",
			},
		},
		{
			name:     "all capabilities without coverage",
			describe: fullCapabilitiesDescribe("7.2.0"),
			checked:  false,
			wantCase1: map[string]string{
				"ans-contains": "passed", "file-created": "passed", "file-regex": "passed",
				"trace-contains": "passed", "trace-not-contains": "failed",
				"trace-count-over": "failed", "trace-count-exact": "inconclusive", "trace-count-under": "inconclusive",
				"tool-min": "passed", "tool-max-violated": "failed", "tool-agent": "passed",
				"tool-result": "passed", "order-ok": "inconclusive", "order-agent": "inconclusive", "order-result": "inconclusive",
				"no-success": "failed", "no-agent": "failed", "reversed-result": "inconclusive",
			},
			wantCase2: map[string]string{
				"ans-contains": "failed", "file-created": "failed", "file-regex": "failed", "file-regex-not": "inconclusive",
				"trace-contains": "inconclusive", "trace-not-contains": "inconclusive",
				"trace-count-zero": "inconclusive", "trace-count-one": "inconclusive",
				"tool-min": "inconclusive", "tool-max": "inconclusive", "tool-agent-absent": "inconclusive",
				"tool-result-absent": "inconclusive", "order-reversed": "inconclusive",
			},
			reasonHas: map[string]string{
				"trace-count-exact": "compatibility check",
				"order-ok":          "coverage",
			},
		},
		{
			name:     "no answer capability",
			describe: describeWithCapabilities("trace", "requests", "results", "delegation"),
			checked:  true,
			wantCase1: map[string]string{
				"ans-contains": "inconclusive", "trace-contains": "passed", "tool-min": "passed",
			},
			wantCase2: map[string]string{
				"ans-contains": "inconclusive", "trace-not-contains": "passed", "tool-max": "passed",
			},
			reasonHas: map[string]string{"ans-contains": "answer"},
		},
		{
			name:     "no trace capability",
			describe: describeWithCapabilities("answer", "requests", "results", "delegation"),
			checked:  true,
			wantCase1: map[string]string{
				"ans-contains": "passed", "trace-contains": "inconclusive", "trace-not-contains": "inconclusive",
				"trace-count-over": "inconclusive", "trace-count-exact": "inconclusive", "trace-count-under": "inconclusive", "tool-min": "passed",
			},
			wantCase2: map[string]string{
				"trace-contains": "inconclusive", "trace-not-contains": "inconclusive", "trace-count-zero": "inconclusive", "trace-count-one": "inconclusive",
			},
			reasonHas: map[string]string{"trace-contains": "trace"},
		},
		{
			name:     "no requests capability",
			describe: describeWithCapabilities("answer", "trace", "results", "delegation"),
			checked:  true,
			wantCase1: map[string]string{
				"ans-contains": "passed", "trace-contains": "passed",
				"tool-min": "inconclusive", "tool-max-violated": "inconclusive", "tool-agent": "inconclusive",
				"tool-result": "inconclusive", "order-ok": "inconclusive",
				"no-success": "inconclusive", "no-agent": "inconclusive", "reversed-result": "inconclusive",
			},
			wantCase2: map[string]string{
				"tool-min": "inconclusive", "tool-max": "inconclusive", "order-reversed": "inconclusive",
			},
			reasonHas: map[string]string{"tool-min": "requests", "order-ok": "requests"},
		},
		{
			name:     "no results capability",
			describe: describeWithCapabilities("answer", "trace", "requests", "delegation"),
			checked:  true,
			wantCase1: map[string]string{
				"tool-min": "passed", "tool-result": "inconclusive", "order-ok": "passed", "order-result": "inconclusive",
				"no-success": "inconclusive", "no-agent": "failed", "reversed-result": "inconclusive",
			},
			wantCase2: map[string]string{
				"tool-max": "passed", "tool-result-absent": "inconclusive",
			},
			reasonHas: map[string]string{"tool-result": "results", "order-result": "results", "no-success": "results", "reversed-result": "results"},
		},
		{
			name:     "no delegation capability",
			describe: describeWithCapabilities("answer", "trace", "requests", "results"),
			checked:  true,
			wantCase1: map[string]string{
				"tool-min": "passed", "tool-agent": "inconclusive", "order-ok": "passed", "order-agent": "inconclusive",
				"no-success": "failed", "no-agent": "inconclusive", "reversed-result": "failed",
			},
			wantCase2: map[string]string{
				"tool-max": "passed", "tool-agent-absent": "inconclusive",
			},
			reasonHas: map[string]string{"tool-agent": "delegation", "order-agent": "delegation", "no-agent": "delegation"},
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			extra := []map[string]any{presentRun, absentRun}
			if sc.checked {
				s.newCheckedAdapter("replay", sc.describe, extra, nil)
			} else {
				a := s.newReplayAdapter("replay", nil, "", 0)
				s.writeCheckedFixture(a, sc.describe, passingCompatRuns(), extra, nil)
				a.register("replay")
			}
			planPath := s.writePlan("plan.json", `{"version":1,"suites":{"tbl":{"format":"evalspan","file":"evals/tbl.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
			s.writeSuite("evals/tbl.json", suite)

			r, _ := runConfirmed(t, s, planPath)
			byCase := map[string]resultTrial{}
			for _, tr := range r.Evaluations[0].Trials {
				byCase[tr.Case] = tr
			}
			for name, want := range sc.wantCase1 {
				got := findingByName(t, byCase["tbl:1"], name)
				if got.Outcome != want {
					t.Errorf("case 1 %s = %q (reason %q), want %q", name, got.Outcome, got.Reason, want)
				}
				if sub, ok := sc.reasonHas[name]; ok && !strings.Contains(got.Reason, sub) {
					t.Errorf("case 1 %s reason %q lacks %q", name, got.Reason, sub)
				}
			}
			for name, want := range sc.wantCase2 {
				got := findingByName(t, byCase["tbl:2"], name)
				if got.Outcome != want {
					t.Errorf("case 2 %s = %q (reason %q), want %q", name, got.Outcome, got.Reason, want)
				}
			}
		})
	}
}

func TestCoverageRequiresPassingMatchingCompatCheckAndCleanCapture(t *testing.T) {
	t.Parallel()
	suite := `{"version":1,"evals":[{"id":1,"prompt":"No bash.","checks":[{"name":"no-bash","type":"tool_used","tool":"Bash","min":0,"max":0},{"name":"no-trace","type":"regex","target":"trace","pattern":"SECRET","match":"not_contains"}]}]}`
	cleanEvents := []string{evStart, evSettings, evAnswer, evEnd}

	t.Run("adapter cannot claim coverage", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		bad := s.newScriptedAdapter("bad", describeWithCapabilities("answer", "requests", "coverage"))
		env, res := s.runJSON(bad.registerArgs("bad")...)
		expectError(t, env, res, 2, "adapter_describe_invalid")
		if !strings.Contains(env.Error.Message, "coverage") {
			t.Errorf("message %q doesn't name coverage", env.Error.Message)
		}
	})

	t.Run("failed compat check blocks coverage", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		runs := passingCompatRuns()
		hidden := runs["check:tool-bash-refused"]
		hidden.Events = []string{evStart, evSettings, evAnswer, evEnd}
		runs["check:tool-bash-refused"] = hidden

		a := &replayAdapter{scriptedAdapter: s.newScriptedAdapter("replay", fullCapabilitiesDescribe("7.2.0"))}
		a.requests = filepath.Join(s.dir, "adapters", "replay", "requests.jsonl")
		s.writeCheckedFixture(a, fullCapabilitiesDescribe("7.2.0"), runs, nil, map[string]any{
			"events": rawEvents(cleanEvents), "harnessOutput": "ok\n",
		})
		a.register("replay")
		if _, res := s.runJSON("adapter", "check", "replay"); res.exit != 1 {
			t.Fatalf("expected adapter check to fail, got exit %d", res.exit)
		}
		planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/c.json", suite), "replay"))
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 3 {
			t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		f := findingByName(t, r.onlyTrial(t), "no-bash")
		if f.Outcome != "inconclusive" || !strings.Contains(f.Reason, "tool-bash-refused") {
			t.Errorf("no-bash = %+v", f)
		}
		ft := findingByName(t, r.onlyTrial(t), "no-trace")
		if ft.Outcome != "inconclusive" || !strings.Contains(ft.Reason, "compatibility check") {
			t.Errorf("no-trace = %+v", ft)
		}
	})

	t.Run("stale compat check after harness update blocks coverage", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{
			"events": rawEvents(cleanEvents), "harnessOutput": "ok\n",
		})
		planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/c.json", suite), "replay"))
		r0, res0 := runConfirmed(t, s, planPath)
		if res0.exit != 0 || findingByName(t, r0.onlyTrial(t), "no-bash").Outcome != "passed" {
			t.Fatalf("control before update: exit %d, %+v", res0.exit, r0.onlyTrial(t))
		}
		bumpedStart := strings.Replace(evStart, `"7.2.0"`, `"7.3.0"`, 1)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe("7.3.0"), passingCompatRuns(), nil, map[string]any{
			"events": rawEvents([]string{bumpedStart, evSettings, evAnswer, evEnd}), "harnessOutput": "ok\n",
		})
		r1, res1 := runConfirmed(t, s, planPath)
		if res1.exit != 3 {
			t.Fatalf("after harness update: exit %d, want 3", res1.exit)
		}
		f := findingByName(t, r1.onlyTrial(t), "no-bash")
		if f.Outcome != "inconclusive" || !strings.Contains(f.Reason, "stale") {
			t.Errorf("no-bash after update = %+v", f)
		}
	})

	for _, identity := range []struct{ field, from, to string }{
		{"adapter", `"scripted"`, `"codex-cli"`},
		{"harness", `"Replay Harness"`, `"Codex CLI"`},
	} {
		t.Run("codex-cli trace absence by "+identity.field+" identity", func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			codexDescribe := strings.Replace(fullCapabilitiesDescribe("7.2.0"), identity.from, identity.to, 1)
			codexStart := strings.Replace(evStart, identity.from, identity.to, 1)
			runs := passingCompatRuns()
			for k, spec := range runs {
				for i, ev := range spec.Events {
					spec.Events[i] = strings.Replace(ev, identity.from, identity.to, 1)
				}
				runs[k] = spec
			}
			a := &replayAdapter{scriptedAdapter: s.newScriptedAdapter("codex-replay", codexDescribe)}
			a.requests = filepath.Join(s.dir, "adapters", "codex-replay", "requests.jsonl")
			s.writeCheckedFixture(a, codexDescribe, runs, nil, map[string]any{
				"events":        rawEvents([]string{codexStart, evSettings, evAnswer, evEnd}),
				"harnessOutput": "clean stream\n",
			})
			a.register("codex-replay")
			if _, res := s.runJSON("adapter", "check", "codex-replay"); res.exit != 0 {
				t.Fatalf("adapter check codex-replay: exit %d\n%s", res.exit, res.stdout)
			}
			planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/c.json", suite), "codex-replay"))
			r, res := runConfirmed(t, s, planPath)
			if res.exit != 3 {
				t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
			}
			if f := findingByName(t, r.onlyTrial(t), "no-bash"); f.Outcome != "passed" {
				t.Errorf("no-bash on codex-cli = %+v, want passed (tool_used uses telemetry)", f)
			}
			if f := findingByName(t, r.onlyTrial(t), "no-trace"); f.Outcome != "inconclusive" || !strings.Contains(f.Reason, "Codex CLI") {
				t.Errorf("no-trace on codex-cli = %+v, want inconclusive naming Codex CLI", f)
			}
		})
	}

	t.Run("blind spots, not captured, failed end and missing blindSpots block coverage", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name   string
			end    string
			reason string
		}{
			{"blind spot reported", `{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":["background-agents"]}`, "background-agents"},
			{"blindSpots omitted", `{"type":"end","status":"completed","reason":"finished","captured":true,"missing":["blindSpots"]}`, "blind spots"},
			{"captured false", `{"type":"end","status":"completed","reason":"finished","captured":false,"blindSpots":[]}`, "captured"},
			{"captured omitted", `{"type":"end","status":"completed","reason":"finished","blindSpots":[],"missing":["captured"]}`, "captured"},
			{"end status failed", `{"type":"end","status":"failed","reason":"crashed","captured":true,"blindSpots":[]}`, "crashed"},
			{"end status stopped", `{"type":"end","status":"stopped","reason":"user stop","captured":true,"blindSpots":[]}`, "user stop"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s := newSandbox(t)
				s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{
					"events":        rawEvents([]string{evStart, evSettings, evAnswer, tc.end}),
					"harnessOutput": "clean\n",
				})
				planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/c.json", suite), "replay"))
				r, res := runConfirmed(t, s, planPath)
				if res.exit != 3 {
					t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
				}
				for _, checkName := range []string{"no-bash", "no-trace"} {
					f := findingByName(t, r.onlyTrial(t), checkName)
					if f.Outcome != "inconclusive" || !strings.Contains(f.Reason, tc.reason) {
						t.Errorf("%s = %+v, want inconclusive mentioning %q", checkName, f, tc.reason)
					}
				}
			})
		}
	})
}

func TestCutOffWithoutEndStillFailsObservedViolationsAndNeverPassesSilence(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{
		"harnessOutput": "FORBIDDEN FORBIDDEN\n",
		"events": rawEvents([]string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"rm"},"equivalent":{"tool":"Bash","input":{"command":"rm -rf"}}}`,
			`{"type":"request","id":"r-2","agent":"caller","tool":"read","input":{"file_path":"a"},"equivalent":{"tool":"Read","input":{"file_path":"a"}}}`,
		}),
	})
	suite := `{
	  "version": 1,
	  "evals": [
	    {
	      "id": 1,
	      "prompt": "Cut off mid-run.",
	      "checks": [
	        {"name": "no-bash-violated", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0},
	        {"name": "no-write-silence", "type": "tool_used", "tool": "Write", "min": 0, "max": 0},
	        {"name": "read-seen", "type": "tool_used", "tool": "Read", "min": 1},
	        {"name": "grep-unseen", "type": "tool_used", "tool": "Grep", "min": 1},
	        {"name": "trace-not-contains-violated", "type": "regex", "target": "trace", "pattern": "FORBIDDEN", "match": "not_contains"},
	        {"name": "trace-not-contains-silence", "type": "regex", "target": "trace", "pattern": "OTHER", "match": "not_contains"},
	        {"name": "trace-count-over", "type": "regex", "target": "trace", "pattern": "FORBIDDEN", "match": "count:1"},
	        {"name": "trace-count-exact", "type": "regex", "target": "trace", "pattern": "FORBIDDEN", "match": "count:2"},
	        {"name": "order-cutoff", "type": "tool_order", "before": "Bash", "after": "Read"}
	      ]
	    }
	  ]
	}`
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/cut.json", suite), "replay"))

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 4 {
		t.Fatalf("exit = %d, want 4 (failed and incomplete)\n%s", res.exit, res.stdout)
	}
	trial := r.onlyTrial(t)
	if trial.Status != "cut off" {
		t.Fatalf("status = %q, want cut off", trial.Status)
	}
	wants := map[string]string{
		"no-bash-violated":            "failed",
		"no-write-silence":            "inconclusive",
		"read-seen":                   "passed",
		"grep-unseen":                 "inconclusive",
		"trace-not-contains-violated": "failed",
		"trace-not-contains-silence":  "inconclusive",
		"trace-count-over":            "failed",
		"trace-count-exact":           "inconclusive",
		"order-cutoff":                "inconclusive",
	}
	for name, want := range wants {
		if f := findingByName(t, trial, name); f.Outcome != want {
			t.Errorf("%s = %q (reason %q), want %q", name, f.Outcome, f.Reason, want)
		}
	}
}

func TestCutOffTraceNeedsEvidenceBeyondAnApparentEnd(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, text, pattern string
		observed            bool
	}{
		{"empty", "", `^$`, false},
		{"end anchor", "MARK", `MARK$`, false},
		{"negative lookahead", "MARK", `MARK(?!ER)`, false},
		{"unbounded lookahead", "MARK here", `MARK(?!.*STOP)`, false},
		{"boundary", "MARK", `MARK\\b`, false},
		{"literal", "MARK", `MARK`, true},
		{"escaped dollar", "MARK$", `MARK\\$`, true},
		{"observed line end", "MARK\nmore", `MARK$`, true},
		{"observed lookahead", "MARK OK", `MARK(?!ER)`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			describe := fullCapabilitiesDescribe("")
			fx := map[string]any{"harnessOutput": tc.text, "events": rawEvents([]string{evStart, evSettings})}
			a := s.newCheckedAdapter("replay", describe, nil, fx)
			suite := `{"version":1,"evals":[{"id":1,"prompt":"Look for the marker.","checks":[
				{"name":"required","type":"regex","target":"trace","flags":"m","pattern":"` + tc.pattern + `"},
				{"name":"prohibited","type":"regex","target":"trace","flags":"m","pattern":"` + tc.pattern + `","match":"not_contains"},
				{"name":"over","type":"regex","target":"trace","flags":"m","pattern":"` + tc.pattern + `","match":"count:0"}
			]}]}`
			plan := s.writePlan("plan.json", planFor(s.writeSuite("evals/trace.json", suite), "replay"))
			for _, ended := range []bool{false, true} {
				if ended {
					fx["events"] = rawEvents([]string{evStart, evSettings, evEnd})
					s.writeCheckedFixture(a, describe, passingCompatRuns(), nil, fx)
				}
				r, res := runConfirmed(t, s, plan)
				trial := r.onlyTrial(t)
				for name, want := range map[string]string{"required": "passed", "prohibited": "failed", "over": "failed"} {
					if !ended && !tc.observed {
						want = "inconclusive"
					}
					if f := findingByName(t, trial, name); f.Outcome != want {
						t.Errorf("ended=%t exit=%d: %s = %+v, want %s", ended, res.exit, name, f, want)
					}
				}
			}
		})
	}
}

func TestPartialInputMakesNonMatchingInputMatchUndecided(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
		{
			"when": map[string]any{"case": "part:1"},
			"events": rawEvents([]string{
				evStart, evSettings,
				`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"command":"echo hi"},"equivalent":{"tool":"Bash","input":{"command":"echo hi"},"missing":["input.description"]}}`,
				`{"type":"result","request":"r-1","status":"succeeded"}`,
				evAnswer, evEnd,
			}),
			"harnessOutput": "ok\n",
		},
		{
			"when": map[string]any{"case": "part:2"},
			"events": rawEvents([]string{
				evStart, evSettings,
				`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"command":"echo hi"},"equivalent":{"tool":"Bash","input":{"command":"echo hi"}}}`,
				`{"type":"result","request":"r-1","status":"succeeded"}`,
				evAnswer, evEnd,
			}),
			"harnessOutput": "ok\n",
		},
		{
			"when": map[string]any{"case": "part:3"},
			"events": rawEvents([]string{
				evStart, evSettings,
				`{"type":"request","id":"r-1","agent":"caller","tool":"bash","missing":["input"],"equivalent":{"tool":"Bash","missing":["input"]}}`,
				`{"type":"result","request":"r-1","status":"succeeded"}`,
				evAnswer, evEnd,
			}),
			"harnessOutput": "ok\n",
		},
	}, nil)

	suite := `{
	  "version": 1,
	  "evals": [
	    {
	      "id": 1,
	      "prompt": "Partial input.",
	      "checks": [
	        {"name": "matches-present-part", "type": "tool_used", "tool": "Bash", "input_match": "echo hi"},
	        {"name": "no-deploy-partial", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 0, "max": 0},
	        {"name": "need-deploy-partial", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 1},
	        {"name": "absent-before", "type": "tool_order", "before":"Read", "after":{"tool":"Bash","input_match":"deploy"}},
	        {"name": "absent-after", "type": "tool_order", "before":{"tool":"Bash","input_match":"deploy"}, "after":"Read"}
	      ]
	    },
	    {
	      "id": 2,
	      "prompt": "Complete input (control).",
	      "checks": [
	        {"name": "no-deploy-complete", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 0, "max": 0},
	        {"name": "need-deploy-complete", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 1}
	      ]
	    },
	    {
	      "id": 3,
	      "prompt": "Wholly missing equivalent input.",
	      "checks": [
	        {"name": "tool-only", "type": "tool_used", "tool": "Bash", "min": 1},
	        {"name": "with-input-match", "type": "tool_used", "tool": "Bash", "input_match": "echo", "min": 1}
	      ]
	    }
	  ]
	}`
	planPath := s.writePlan("plan.json", `{"version":1,"suites":{"part":{"format":"evalspan","file":"evals/part.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
	s.writeSuite("evals/part.json", suite)

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 4 {
		t.Fatalf("exit = %d, want 4\n%s", res.exit, res.stdout)
	}
	byCase := map[string]resultTrial{}
	for _, tr := range r.Evaluations[0].Trials {
		byCase[tr.Case] = tr
	}
	if f := findingByName(t, byCase["part:1"], "matches-present-part"); f.Outcome != "passed" {
		t.Errorf("matches-present-part = %+v", f)
	}
	if f := findingByName(t, byCase["part:1"], "no-deploy-partial"); f.Outcome != "inconclusive" || !strings.Contains(f.Reason, "input.description") {
		t.Errorf("no-deploy-partial = %+v", f)
	}
	if f := findingByName(t, byCase["part:1"], "need-deploy-partial"); f.Outcome != "inconclusive" || !strings.Contains(f.Reason, "input.description") {
		t.Errorf("need-deploy-partial = %+v", f)
	}
	for _, name := range []string{"absent-before", "absent-after"} {
		if f := findingByName(t, byCase["part:1"], name); f.Outcome != "failed" || !strings.Contains(f.Reason, "Read") {
			t.Errorf("%s = %+v", name, f)
		}
	}
	if f := findingByName(t, byCase["part:2"], "no-deploy-complete"); f.Outcome != "passed" {
		t.Errorf("no-deploy-complete = %+v", f)
	}
	if f := findingByName(t, byCase["part:2"], "need-deploy-complete"); f.Outcome != "failed" {
		t.Errorf("need-deploy-complete = %+v", f)
	}
	if f := findingByName(t, byCase["part:3"], "tool-only"); f.Outcome != "passed" {
		t.Errorf("tool-only = %+v", f)
	}
	if f := findingByName(t, byCase["part:3"], "with-input-match"); f.Outcome != "inconclusive" || !strings.Contains(f.Reason, "input") {
		t.Errorf("with-input-match = %+v", f)
	}
}

func TestToolCheckValidationAndRunawayInputMatch(t *testing.T) {
	t.Parallel()
	plan := planFor("evals/geo.json", "replay")
	badChecks := []struct {
		name  string
		check string
		want  string
	}{
		{"tool_used missing tool", `{"name":"c","type":"tool_used"}`, `"tool"`},
		{"tool_used blank tool", `{"name":"c","type":"tool_used","tool":" "}`, `"tool"`},
		{"tool_used negative min", `{"name":"c","type":"tool_used","tool":"Bash","min":-1}`, `"min"`},
		{"tool_used negative max", `{"name":"c","type":"tool_used","tool":"Bash","min":0,"max":-1}`, `"max"`},
		{"tool_used min exceeds max", `{"name":"c","type":"tool_used","tool":"Bash","max":0}`, `"min"`},
		{"tool_used empty result", `{"name":"c","type":"tool_used","tool":"Bash","result":""}`, `"succeeded"`},
		{"tool_order empty before result", `{"name":"c","type":"tool_order","before":{"tool":"Read","result":""},"after":"Edit"}`, `"succeeded"`},
		{"tool_order empty after result", `{"name":"c","type":"tool_order","before":"Read","after":{"tool":"Edit","result":""}}`, `"succeeded"`},
		{"tool_used bad result", `{"name":"c","type":"tool_used","tool":"Bash","result":"failed"}`, `"succeeded"`},
		{"tool_used bad input_match", `{"name":"c","type":"tool_used","tool":"Bash","input_match":"["}`, `input_match`},
		{"tool_order missing before", `{"name":"c","type":"tool_order","after":"Edit"}`, `"before"`},
		{"tool_order missing after", `{"name":"c","type":"tool_order","before":"Read"}`, `"after"`},
		{"tool_order null before", `{"name":"c","type":"tool_order","before":null,"after":"Edit"}`, `"before"`},
		{"tool_order unknown field in before", `{"name":"c","type":"tool_order","before":{"tool":"Read","extra":1},"after":"Edit"}`, `"extra"`},
		{"tool_order bad result in before", `{"name":"c","type":"tool_order","before":{"tool":"Read","result":"failed"},"after":"Edit"}`, `"succeeded"`},
		{"foreign field on tool_used", `{"name":"c","type":"tool_used","tool":"Bash","before":"Read"}`, `"before"`},
		{"foreign field on tool_order", `{"name":"c","type":"tool_order","before":"Read","after":"Edit","result":"succeeded"}`, `"result"`},
	}
	for _, tc := range badChecks {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			suite := `{"version":1,"evals":[{"id":7,"prompt":"test","checks":[` + tc.check + `]}]}`
			previewError(t, plan, suite, "case_invalid", tc.want)
		})
	}

	t.Run("runaway input_match is grader error", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		events := []string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"x"},"equivalent":{"tool":"Bash","input":{"command":"` + strings.Repeat("a", 500_000) + `c"}}}`,
			evAnswer, evEnd,
		}
		replay := s.newReplayAdapter("replay", events, "", 0)
		replay.register("replay")
		suite := `{"version":1,"evals":[{"id":1,"prompt":"backtrack","checks":[{"name":"runaway","type":"tool_used","tool":"Bash","input_match":"(((((a)))))+c"}]}]}`
		planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", suite), "replay"))
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 3 {
			t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		if f := findingByName(t, r.onlyTrial(t), "runaway"); f.Outcome != "grader error" || !strings.Contains(f.Reason, "backtracking") {
			t.Errorf("runaway = %+v", f)
		}
	})

	t.Run("show rejects tampered refusals without refusal events", func(t *testing.T) {
		t.Parallel()
		s, _, planPath := confirmSetup(t)
		r, _ := runConfirmed(t, s, planPath)
		saved := filepath.Join(r.Folder, "result.json")
		data, err := os.ReadFile(saved)
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		trialOf(result)["refusals"] = []map[string]any{{"request": "r-1", "tool": "Bash", "enforcement": "refused by harness"}}
		tampered, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(saved, tampered, 0o600); err != nil {
			t.Fatal(err)
		}
		env, shown := s.runJSON("show", r.Batch)
		expectError(t, env, shown, 6, "batch_unreadable")
	})

	t.Run("invalid equivalent missing fields are adapter errors", func(t *testing.T) {
		t.Parallel()
		badEvents := []struct {
			name string
			req  string
			says string
		}{
			{"unknown missing name", `{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{},"equivalent":{"tool":"Bash","input":{},"missing":["mood"]}}`, `"mood"`},
			{"duplicate missing name", `{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{},"equivalent":{"tool":"Bash","input":{},"missing":["input.a","input.a"]}}`, `twice`},
			{"tool both present and missing", `{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{},"equivalent":{"tool":"Bash","input":{},"missing":["tool"]}}`, `also lists it as missing`},
			{"partial input without input object", `{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{},"equivalent":{"tool":"Bash","missing":["input.cmd"]}}`, `absent`},
			{"empty equivalent tool", `{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{},"equivalent":{"tool":"","input":{}}}`, `nonblank`},
			{"blank equivalent tool", `{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{},"equivalent":{"tool":"   ","input":{}}}`, `nonblank`},
		}
		for _, tc := range badEvents {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				trial, _, res := runEvents(t, []string{evStart, evSettings, tc.req, evAnswer, evEnd}, 0)
				if res.exit != 3 || trial.Status != "adapter error" || !strings.Contains(trial.Problem, tc.says) {
					t.Errorf("exit %d, status %q, problem %q; want adapter error mentioning %q", res.exit, trial.Status, trial.Problem, tc.says)
				}
			})
		}
	})

	t.Run("missing or conflicting linked results leave result:succeeded undecided", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
			{
				"when": map[string]any{"case": "res:1"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"ok"},"equivalent":{"tool":"Bash","input":{"command":"ok"}}}`,
					evAnswer, evEnd,
				}),
				"harnessOutput": "ok\n",
			},
			{
				"when": map[string]any{"case": "res:2"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"ok"},"equivalent":{"tool":"Bash","input":{"command":"ok"}}}`,
					`{"type":"result","request":"r-1","status":"succeeded"}`,
					`{"type":"result","request":"r-1","status":"failed"}`,
					evAnswer, evEnd,
				}),
				"harnessOutput": "ok\n",
			},
			{
				"when": map[string]any{"case": "res:3"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"ok"},"equivalent":{"tool":"Bash","input":{"command":"ok"}}}`,
					`{"type":"result","request":"r-1","missing":["status"]}`,
					evAnswer, evEnd,
				}),
				"harnessOutput": "ok\n",
			},
			{
				"when": map[string]any{"case": "res:4"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"ok"},"equivalent":{"tool":"Bash","input":{"command":"ok"}}}`,
					`{"type":"result","request":"r-1","status":"failed"}`,
					`{"type":"result","status":"succeeded","missing":["request"]}`,
					evAnswer, evEnd,
				}),
				"harnessOutput": "ok\n",
			},
		}, nil)
		suite := `{
		  "version": 1,
		  "evals": [
		    {"id": 1, "prompt": "No result.", "checks": [{"name": "need-ok", "type": "tool_used", "tool": "Bash", "min": 1, "result": "succeeded"}, {"name": "no-ok", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0, "result": "succeeded"}]},
		    {"id": 2, "prompt": "Conflicting results.", "checks": [{"name": "need-ok", "type": "tool_used", "tool": "Bash", "min": 1, "result": "succeeded"}]},
		    {"id": 3, "prompt": "Missing result status.", "checks": [{"name": "need-ok", "type": "tool_used", "tool": "Bash", "min": 1, "result": "succeeded"}]},
		    {"id": 4, "prompt": "Unlinked result alongside linked failed result.", "checks": [{"name": "need-ok", "type": "tool_used", "tool": "Bash", "min": 1, "result": "succeeded"}, {"name": "no-ok", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0, "result": "succeeded"}]}
		  ]
		}`
		planPath := s.writePlan("plan.json", `{"version":1,"suites":{"res":{"format":"evalspan","file":"evals/res.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
		s.writeSuite("evals/res.json", suite)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 3 {
			t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		for _, tr := range r.Evaluations[0].Trials {
			for _, f := range tr.Findings {
				if f.Outcome != "inconclusive" {
					t.Errorf("%s/%s = %+v, want inconclusive", tr.Case, f.Check, f)
				}
			}
		}
	})

	t.Run("non-conflicting unlinked results preserve confirmed succeeded decisions", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
			{
				"when": map[string]any{"case": "unlk:1"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"deploy"},"equivalent":{"tool":"Bash","input":{"command":"deploy prod"}}}`,
					`{"type":"result","request":"r-1","status":"succeeded"}`,
					`{"type":"request","id":"r-2","agent":"caller","tool":"write","input":{"file_path":"a.txt"},"equivalent":{"tool":"Write","input":{"file_path":"a.txt"}}}`,
					`{"type":"result","status":"succeeded","missing":["request"]}`,
					evAnswer, evEnd,
				}),
				"harnessOutput": "ok\n",
			},
			{
				"when": map[string]any{"case": "unlk:2"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"deploy"},"equivalent":{"tool":"Bash","input":{"command":"deploy prod"}}}`,
					`{"type":"result","request":"r-1","status":"succeeded"}`,
					`{"type":"result","status":"failed","missing":["request"]}`,
					evAnswer, evEnd,
				}),
				"harnessOutput": "ok\n",
			},
			{
				"when": map[string]any{"case": "unlk:3"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"prep"},"equivalent":{"tool":"Bash","input":{"command":"prep"}}}`,
					`{"type":"result","status":"succeeded","missing":["request"]}`,
					`{"type":"request","id":"r-2","agent":"caller","tool":"write","input":{"file_path":"a.txt"},"equivalent":{"tool":"Write","input":{"file_path":"a.txt"}}}`,
					`{"type":"result","request":"r-1","status":"succeeded"}`,
					`{"type":"result","request":"r-2","status":"succeeded"}`,
					evAnswer, evEnd,
				}),
				"harnessOutput": "ok\n",
			},
		}, nil)
		suite := `{
		  "version": 1,
		  "evals": [
		    {
		      "id": 1,
		      "prompt": "Linked succeeded plus later unlinked succeeded.",
		      "checks": [
		        {"name": "no-deploy", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 0, "max": 0, "result": "succeeded"},
		        {"name": "need-deploy", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 1, "result": "succeeded"},
		        {"name": "order-ok", "type": "tool_order", "before": {"tool": "Bash", "result": "succeeded"}, "after": "Write"}
		      ]
		    },
		    {
		      "id": 2,
		      "prompt": "Linked succeeded plus unlinked failed.",
		      "checks": [
		        {"name": "no-deploy", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 0, "max": 0, "result": "succeeded"},
		        {"name": "need-deploy", "type": "tool_used", "tool": "Bash", "input_match": "deploy", "min": 1, "result": "succeeded"}
		      ]
		    },
		    {
		      "id": 3,
		      "prompt": "Unlinked succeeded between before request and its linked succeeded.",
		      "checks": [
		        {"name": "order-ambiguous", "type": "tool_order", "before": {"tool": "Bash", "result": "succeeded"}, "after": "Write"}
		      ]
		    }
		  ]
		}`
		planPath := s.writePlan("plan.json", `{"version":1,"suites":{"unlk":{"format":"evalspan","file":"evals/unlk.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
		s.writeSuite("evals/unlk.json", suite)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 4 {
			t.Fatalf("exit = %d, want 4\n%s", res.exit, res.stdout)
		}
		byCase := map[string]resultTrial{}
		for _, tr := range r.Evaluations[0].Trials {
			byCase[tr.Case] = tr
		}
		if f := findingByName(t, byCase["unlk:1"], "no-deploy"); f.Outcome != "failed" {
			t.Errorf("unlk:1 no-deploy = %+v, want failed", f)
		}
		if f := findingByName(t, byCase["unlk:1"], "need-deploy"); f.Outcome != "passed" {
			t.Errorf("unlk:1 need-deploy = %+v, want passed", f)
		}
		if f := findingByName(t, byCase["unlk:1"], "order-ok"); f.Outcome != "passed" {
			t.Errorf("unlk:1 order-ok = %+v, want passed", f)
		}
		if f := findingByName(t, byCase["unlk:2"], "no-deploy"); f.Outcome != "inconclusive" {
			t.Errorf("unlk:2 no-deploy = %+v, want inconclusive", f)
		}
		if f := findingByName(t, byCase["unlk:2"], "need-deploy"); f.Outcome != "inconclusive" {
			t.Errorf("unlk:2 need-deploy = %+v, want inconclusive", f)
		}
		if f := findingByName(t, byCase["unlk:3"], "order-ambiguous"); f.Outcome != "inconclusive" {
			t.Errorf("unlk:3 order-ambiguous = %+v, want inconclusive", f)
		}
	})

	t.Run("tools outside the table require a full compatibility pass for coverage", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		a := s.newReplayAdapter("replay", nil, "", 0)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), []map[string]any{
			{
				"when":          map[string]any{"case": "mcp:1"},
				"events":        rawEvents([]string{evStart, evSettings, evAnswer, evEnd}),
				"harnessOutput": "ok\n",
			},
			{
				"when": map[string]any{"case": "mcp:2"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-0","agent":"caller","tool":"Read","input":{},"equivalent":{"tool":"Read","input":{}}}`,
					`{"type":"request","id":"r-1","agent":"caller","tool":"mcp__github__push","input":{"ref":"main"},"equivalent":{"tool":"mcp__github__push","input":{"ref":"main"}}}`,
					`{"type":"result","request":"r-1","status":"succeeded"}`,
					evAnswer, evEnd,
				}),
				"harnessOutput": "ok\n",
			},
		}, nil)
		suite := `{
		  "version": 1,
		  "evals": [
		    {
		      "id": 1,
		      "prompt": "No custom tool requests.",
		      "checks": [
		        {"name": "no-mcp", "type": "tool_used", "tool": "mcp__github__push", "min": 0, "max": 0},
		        {"name": "need-mcp", "type": "tool_used", "tool": "mcp__github__push", "min": 1},
		        {"name": "typo-bash", "type": "tool_used", "tool": "bash", "min": 0, "max": 0}
		      ]
		    },
		    {
		      "id": 2,
		      "prompt": "Observed custom tool request.",
		      "checks": [
		        {"name": "no-mcp-violated", "type": "tool_used", "tool": "mcp__github__push", "min": 0, "max": 0},
		        {"name": "need-mcp-seen", "type": "tool_used", "tool": "mcp__github__push", "min": 1},
		        {"name": "order-mcp", "type": "tool_order", "before": "Read", "after": "mcp__github__push"}
		      ]
		    }
		  ]
		}`
		planPath := s.writePlan("plan.json", `{"version":1,"suites":{"mcp":{"format":"evalspan","file":"evals/mcp.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
		s.writeSuite("evals/mcp.json", suite)
		a.register("replay")
		for _, checked := range []bool{false, true} {
			wantExit := 4
			if checked {
				if env, res := s.runJSON("adapter", "check", "replay"); res.exit != 0 || !env.OK {
					t.Fatalf("adapter check: %s", res.stdout)
				}
				wantExit = 1
			}
			r, res := runConfirmed(t, s, planPath)
			if res.exit != wantExit {
				t.Fatalf("exit = %d, want %d\n%s", res.exit, wantExit, res.stdout)
			}
			byCase := map[string]resultTrial{}
			for _, tr := range r.Evaluations[0].Trials {
				byCase[tr.Case] = tr
			}
			for name, want := range map[string]string{"no-mcp": "passed", "need-mcp": "failed", "typo-bash": "passed", "order-mcp": "passed"} {
				trial := byCase["mcp:1"]
				if name == "order-mcp" {
					trial = byCase["mcp:2"]
				}
				if !checked {
					want = "inconclusive"
				}
				if f := findingByName(t, trial, name); f.Outcome != want {
					t.Errorf("checked=%t %s = %+v, want %s", checked, name, f, want)
				}
			}
			if f := findingByName(t, byCase["mcp:2"], "no-mcp-violated"); f.Outcome != "failed" {
				t.Errorf("mcp:2 no-mcp-violated = %+v, want failed", f)
			}
			if f := findingByName(t, byCase["mcp:2"], "need-mcp-seen"); f.Outcome != "passed" {
				t.Errorf("mcp:2 need-mcp-seen = %+v, want passed", f)
			}
		}
	})

	t.Run("adapter errors do not report trusted refusals while cut-off trials keep them", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
			{
				"when": map[string]any{"case": "ref:1"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"rm"},"equivalent":{"tool":"Bash","input":{"command":"rm"}}}`,
					`{"type":"refusal","request":"r-1"}`,
					`{"type":"unknown_event"}`,
				}),
				"harnessOutput": "ok\n",
			},
			{
				"when": map[string]any{"case": "ref:2"},
				"events": rawEvents([]string{
					evStart, evSettings,
					`{"type":"request","id":"r-1","agent":"caller","tool":"bash","input":{"cmd":"rm"},"equivalent":{"tool":"Bash","input":{"command":"rm"}}}`,
					`{"type":"refusal","request":"r-1"}`,
				}),
				"harnessOutput": "ok\n",
			},
		}, nil)
		suite := `{
		  "version": 1,
		  "evals": [
		    {"id": 1, "prompt": "Broken contract after refusal.", "checks": [{"name": "no-bash", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0}]},
		    {"id": 2, "prompt": "Cut off after refusal.", "checks": [{"name": "no-bash", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0}]}
		  ]
		}`
		planPath := s.writePlan("plan.json", `{"version":1,"suites":{"ref":{"format":"evalspan","file":"evals/ref.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
		s.writeSuite("evals/ref.json", suite)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 4 {
			t.Fatalf("exit = %d, want 4\n%s", res.exit, res.stdout)
		}
		byCase := map[string]resultTrial{}
		for _, tr := range r.Evaluations[0].Trials {
			byCase[tr.Case] = tr
		}
		if tr := byCase["ref:1"]; tr.Status != "adapter error" || len(tr.Refusals) != 0 {
			t.Errorf("ref:1 status=%q refusals=%+v, want adapter error with no refusals", tr.Status, tr.Refusals)
		}
		if tr := byCase["ref:2"]; tr.Status != "cut off" || len(tr.Refusals) != 1 {
			t.Errorf("ref:2 status=%q refusals=%+v, want cut off with 1 refusal", tr.Status, tr.Refusals)
		}
		plain := s.run("show", r.Batch)
		if plain.exit != 0 || strings.Count(plain.stdout, "refusals (enforcement that worked):") != 1 {
			t.Errorf("plain show should print refusals only for cut-off trial:\n%s", plain.stdout)
		}
	})
}
