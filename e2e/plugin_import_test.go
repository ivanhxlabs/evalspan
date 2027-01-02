package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pluginCase = `schema_version: "1.1"
name: capital
runs: 1
plugins: []
execution:
  prompt: Name the capital.
graders:
  - name: answer
    type: regex
    pattern: Amsel
`

func TestPluginEvalsTurnLimitConsent(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Amsel"), "", 0)
	replay.register("replay")
	accepted := pluginEvalsPlan("example/case.yaml")
	blocked := s.writePlan("blocked.json", strings.Replace(accepted, `, "turnLimit": "use-time-limit"`, "", 1))
	allowed := s.writePlan("allowed.json", accepted)
	for i, setting := range []string{"", "  max_turns: 10\n"} {
		s.writeFile("example/case.yaml", strings.Replace(pluginCase, "execution:\n", "execution:\n"+setting, 1), 0o600)
		var p struct {
			Blockers []struct{ Field, Target string }
			Targets  []struct{ TurnLimit string }
		}
		decodeData(t, mustPreview(t, s, blocked), &p)
		if len(p.Blockers) != 1 || p.Blockers[0].Field != "max_turns" || p.Blockers[0].Target != "main" {
			t.Fatalf("%q: blockers = %+v", setting, p.Blockers)
		}
		out := s.runAnswering("y\n", "--json", "1", "run", blocked)
		expectError(t, parseEnvelope(t, out.commandOutput), out.commandOutput, 5, "case_blocked")
		if replay.runs() != i {
			t.Fatalf("%q: blocked target ran", setting)
		}
		p.Blockers = nil
		decodeData(t, mustPreview(t, s, allowed), &p)
		if len(p.Blockers) != 0 || p.Targets[0].TurnLimit != "use-time-limit" {
			t.Fatalf("opt-in preview: %+v", p)
		}
		if ran := s.runAnswering("y\n", "--json", "1", "run", allowed); ran.exit != 0 || replay.runs() != i+1 {
			t.Fatalf("opt-in: %s%s", ran.stdout, ran.stderr)
		}
	}
	invalid := s.writePlan("invalid.json", strings.Replace(accepted, "use-time-limit", "ignore", 1))
	env, out := s.runJSON("preview", invalid)
	expectError(t, env, out, 2, "plan_invalid")
}

func TestPluginEvalsSharedMocksAtSuiteBoundary(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	s.writeFile("evals/group/test/case.yaml", pluginCase, 0o600)
	mock := s.writeFile("evals/mocks/server/tool.md", "mock answer", 0o600)
	plans := []string{
		s.writePlan("case.json", pluginEvalsPlan("evals/group/test/case.yaml")),
		s.writePlan("group.json", pluginEvalsPlan("evals/group")),
		s.writeFile("evals/plan.json", pluginEvalsPlan("group/test/case.yaml"), 0o600),
		s.writeFile("evals/group.json", pluginEvalsPlan("group"), 0o600),
		s.writeFile("evals/group/plan.json", pluginEvalsPlan("test"), 0o600),
	}
	for _, plan := range plans {
		env, out := s.runJSON("preview", plan)
		expectError(t, env, out, 2, "case_invalid")
		if !strings.Contains(env.Error.Message, "mocks") {
			t.Fatal(env.Error.Message)
		}
	}
	if err := os.RemoveAll(filepath.Dir(filepath.Dir(mock))); err != nil {
		t.Fatal(err)
	}
	for _, plan := range plans {
		mustPreview(t, s, plan)
	}
}

func TestPluginEvalsYAMLBindingOrder(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	plan := s.writePlan("plan.json", pluginEvalsPlan("example/case.yaml"))
	const source = `schema_version: "1.1"
name: bindings
description: &p required
execution: {prompt: hello}
graders:
  - &original
    name: first
    type: regex
    pattern: *p
  - name: second
    type: regex
    pattern: &p changed
  - name: third
    <<: *original
  - <<: {pattern: &flag i, name: base, type: regex}
    flags: *flag
    name: fourth
  - <<: [*original, {pattern: other}]
    name: fifth
    pattern: *p
`
	s.writeFile("example/case.yaml", source, 0o600)
	var p struct {
		Cases []struct {
			Checks []struct{ Name, Pattern, Flags string }
		}
	}
	decodeData(t, mustPreview(t, s, plan), &p)
	checks := p.Cases[0].Checks
	if len(checks) != 5 || checks[2].Pattern != "required" || checks[2].Name != "third" || checks[3].Name != "fourth" || checks[3].Flags != "i" || checks[4].Pattern != "changed" {
		t.Fatalf("resolved checks: %+v", checks)
	}
	forward := strings.Replace(source, "pattern: &flag i", "pattern: *flag", 1)
	s.writeFile("example/case.yaml", strings.Replace(forward, "flags: *flag", "flags: &flag i", 1), 0o600)
	env, out := s.runJSON("preview", plan)
	expectError(t, env, out, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "unknown YAML alias") {
		t.Fatal(env.Error.Message)
	}
}

func TestPluginEvalsSchemaLimitsAndNumbers(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	plan := s.writePlan("plan.json", pluginEvalsPlan("example/case.yaml"))
	limits := strings.Replace(pluginCase, "runs: 1", "runs: 50", 1)
	limits = strings.Replace(limits, "  prompt:", "  max_turns: 200\n  timeout_seconds: 3600\n  prompt:", 1)
	limits += "    weight: 1.0\n"
	s.writeFile("example/case.yaml", limits, 0o600)
	var p struct {
		Cases []struct{ Trials, MaxTurns, TimeoutSeconds int }
	}
	decodeData(t, mustPreview(t, s, plan), &p)
	if c := p.Cases[0]; c.Trials != 50 || c.MaxTurns != 200 || c.TimeoutSeconds != 3600 {
		t.Fatalf("limits: %+v", c)
	}
	for _, tc := range []struct{ field, good, bad string }{
		{"runs", "50", "51"}, {"max_turns", "200", "201"}, {"timeout_seconds", "3600", "3601"},
		{"runs", "50", "1.0"}, {"runs", "50", "1.0000000000000001"}, {"runs", "50", "!!float 1"},
	} {
		source := strings.Replace(limits, tc.field+": "+tc.good, tc.field+": "+tc.bad, 1)
		s.writeFile("example/case.yaml", source, 0o600)
		env, out := s.runJSON("preview", plan)
		expectError(t, env, out, 2, "case_invalid")
		if !strings.Contains(env.Error.Message, tc.field) {
			t.Errorf("%+v: %s", tc, env.Error.Message)
		}
	}
}

func TestPluginEvalsMarkdownPatternAndRequiredGrader(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	plan := s.writePlan("plan.json", pluginEvalsPlan("example/case.yaml"))
	s.writeFile("example/case.yaml", pluginCase, 0o600)
	if err := os.MkdirAll(filepath.Join(s.dir, "example/graders"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../check.md", filepath.Join(s.dir, "example/graders/port.md")); err != nil {
		t.Fatal(err)
	}
	env, out := s.runJSON("preview", plan)
	expectError(t, env, out, 2, "case_unreadable")
	if !strings.Contains(env.Error.Message, "port.md") {
		t.Fatal(env.Error.Message)
	}
	for _, tc := range []struct {
		pattern, body string
		exit          int
	}{
		{"", `^Port\s+Amsel$`, 0}, {"pattern: Port\n", "", 0}, {"", "Lindmark", 1}, {"", " Port", 1},
	} {
		s.writeFile("example/check.md", "---\ntype: regex\n"+tc.pattern+"---\n\n"+tc.body+"\n", 0o600)
		ran := s.runAnswering("y\n", "--json", "1", "run", plan)
		if ran.exit != tc.exit || decodeResult(t, ran.stdout).Counts["passed"] != 2-tc.exit {
			t.Fatalf("%+v: %s", tc, ran.stdout)
		}
	}
	s.writeFile("example/check.md", "---\ntype: regex\npattern: Port\n---\nLindmark\n", 0o600)
	env, out = s.runJSON("preview", plan)
	expectError(t, env, out, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "pattern") {
		t.Fatal(env.Error.Message)
	}
}

func TestPluginEvalsGraderFieldsAndEndpoints(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	plan := s.writePlan("plan.json", pluginEvalsPlan("example/case.yaml"))
	s.writeFile("example/case.yaml", pluginCase, 0o600)
	var p struct {
		Cases []struct{ Checks []json.RawMessage }
	}
	decodeData(t, mustPreview(t, s, plan), &p)
	yamlCheck := string(p.Cases[0].Checks[0])
	s.writeFile("example/case.yaml", strings.Split(pluginCase, "graders:")[0], 0o600)
	const grader = "example/graders/answer.md"
	s.writeFile(grader, "---\ntype: regex\npattern: Amsel\n---\n", 0o600)
	decodeData(t, mustPreview(t, s, plan), &p)
	if got := string(p.Cases[0].Checks[0]); got != yamlCheck {
		t.Fatalf("Markdown check %s differs from YAML %s", got, yamlCheck)
	}
	const order = "type: tool_order\nbefore: {tool: Read, input_match: notes}\nafter: Edit"
	for _, tc := range []struct{ fields, rejected string }{
		{"type: regex\npattern: Amsel\nname: answer", "name"},
		{"type: regex\npattern: Amsel\ncategory: correctness", "category"},
		{"type: tool_used\ntool: Read\nresult: succeeded", "result"},
		{"type: tool_used\ntool: Read\nactor: caller", "actor"},
		{strings.Replace(order, "notes", "notes, result: succeeded", 1), "result"},
		{strings.Replace(order, "after: Edit", "after: {tool: Edit, result: null}", 1), "result"},
		{strings.Replace(order, "tool: Read, ", "", 1), "tool"},
	} {
		s.writeFile(grader, "---\n"+tc.fields+"\n---\n", 0o600)
		env, out := s.runJSON("preview", plan)
		expectError(t, env, out, 2, "case_invalid")
		if !strings.Contains(env.Error.Message, tc.rejected) {
			t.Errorf("%s: %s", tc.fields, env.Error.Message)
		}
	}
	s.writeFile(grader, "---\n"+order+"\n---\n", 0o600)
	mustPreview(t, s, plan)
	s.writeSuite("native.json", `{"version":1,"evals":[{"id":1,"prompt":"Read notes","checks":[{"name":"order","type":"tool_order","before":{"tool":"Read","input_match":"notes","result":"succeeded"},"after":"Edit"}]}]}`)
	decodeData(t, mustPreview(t, s, s.writePlan("native-plan.json", planFor("native.json", "replay"))), &p)
	if !strings.Contains(string(p.Cases[0].Checks[0]), `"result":"succeeded"`) {
		t.Fatalf("lost native result: %s", p.Cases[0].Checks[0])
	}
}

func TestPluginEvalsSafeYAMLDiagnostics(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	plan := s.writePlan("plan.json", pluginEvalsPlan("example/case.yaml"))
	for _, tc := range []struct{ prompt, want string }{
		{`"already defined \q"`, "invalid YAML syntax at line"},
		{"first\n  prompt: second", "duplicate key"},
	} {
		source := strings.Replace(pluginCase, "Name the capital.", tc.prompt+"\n  env: {EVAL_NOTE: sentinel-value}", 1)
		s.writeFile("example/case.yaml", source, 0o600)
		env, out := s.runJSON("preview", plan)
		expectError(t, env, out, 2, "case_invalid")
		plain := s.run("preview", plan)
		if plain.exit != 2 || !strings.Contains(plain.stderr, tc.want) || !strings.Contains(env.Error.Message, tc.want) {
			t.Fatalf("want %q: %s / %s", tc.want, plain.stderr, out.stdout)
		}
		for _, excerpt := range []string{"already defined", "sentinel-value", "EVAL_NOTE", "prompt:"} {
			if strings.Contains(plain.stdout+plain.stderr+out.stdout+out.stderr, excerpt) {
				t.Errorf("YAML diagnostic included %q", excerpt)
			}
		}
	}
	s.writeFile("example/case.yaml", pluginCase, 0o600)
	mustPreview(t, s, plan)
}
