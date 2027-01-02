package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func pluginEvalsPlan(file string) string {
	return `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "` + file + `"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`
}

func TestPluginEvalsThreeInputFormsAndExactIdentity(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "pe:yaml-only-case"}, "events": rawEvents(answerEvents("The capital is Port Amsel."))},
		{"when": map[string]any{"case": "pe:md-dir-name"}, "events": rawEvents(answerEvents("River Orin flows east."))},
		{"when": map[string]any{"case": "pe:combined-case"}, "events": rawEvents(answerEvents("Port Amsel sits on River Orin."))},
	}, nil)
	replay.register("replay")

	s.writeFile("evals/yaml-only/case.yaml", `schema_version: "1.1"
name: yaml-only-case
runs: 1
plugins: []
execution:
  prompt: What is the capital of Veloria?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)

	s.writeFile("evals/md-dir-name/prompt.md", `---
runs: 1
plugins: []
---
Which river crosses Veloria?
`, 0o600)
	s.writeFile("evals/md-dir-name/graders/names-river.md", `---
type: regex
pattern: River Orin
---
`, 0o600)

	s.writeFile("evals/combined/case.yaml", `schema_version: "1.1"
name: combined-case
runs: 1
plugins: []
execution:
  prompt: Unused base prompt
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("evals/combined/prompt.md", `---
description: Combined case
---
Name both the capital and river of Veloria.
`, 0o600)
	s.writeFile("evals/combined/graders/names-river.md", `---
type: regex
pattern: River Orin
---
`, 0o600)

	dirPlan := s.writePlan("plan-dir.json", pluginEvalsPlan("evals"))
	env, res := s.runJSON("preview", dirPlan)
	if res.exit != 0 {
		t.Fatalf("preview dir: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			Case   string `json:"case"`
			Prompt string `json:"prompt"`
			Checks []struct {
				Name string `json:"name"`
			} `json:"checks"`
		} `json:"cases"`
		Launches struct {
			Total int `json:"total"`
		} `json:"launches"`
	}
	decodeData(t, env, &p)
	gotRefs := make([]string, 0, len(p.Cases))
	for _, cs := range p.Cases {
		gotRefs = append(gotRefs, cs.Case)
	}
	wantRefs := []string{"pe:combined-case", "pe:md-dir-name", "pe:yaml-only-case"}
	if !slices.Equal(gotRefs, wantRefs) || p.Launches.Total != 3 {
		t.Fatalf("cases = %v (want %v), launches = %d", gotRefs, wantRefs, p.Launches.Total)
	}

	ran := s.runAnswering("y\n", "--json", "1", "run", dirPlan)
	if ran.exit != 0 {
		t.Fatalf("run dir: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	r := decodeResult(t, ran.stdout)
	if r.Outcome != "passed" || r.Counts["plannedTrials"] != 3 || r.Counts["passed"] != 4 || replay.runs() != 3 {
		t.Fatalf("run result: outcome=%q counts=%v runs=%d", r.Outcome, r.Counts, replay.runs())
	}

	shown := s.run("--json", "1", "show", r.Batch)
	if shown.exit != 0 {
		t.Fatalf("show: exit %d\n%s%s", shown.exit, shown.stdout, shown.stderr)
	}
	sr := decodeResult(t, shown.stdout)
	if sr.Outcome != "passed" || len(sr.Evaluations[0].Trials) != 3 {
		t.Fatalf("show result: %+v", sr)
	}

	for _, entry := range []struct {
		file string
		want string
	}{
		{"evals/yaml-only/case.yaml", "pe:yaml-only-case"},
		{"evals/md-dir-name/prompt.md", "pe:md-dir-name"},
		{"evals/combined/case.yaml", "pe:combined-case"},
		{"evals/combined/prompt.md", "pe:combined-case"},
		{"evals/combined", "pe:combined-case"},
	} {
		singlePlan := s.writePlan("single.json", pluginEvalsPlan(entry.file))
		e, o := s.runJSON("preview", singlePlan)
		if o.exit != 0 {
			t.Errorf("preview %s: exit %d\n%s%s", entry.file, o.exit, o.stdout, o.stderr)
			continue
		}
		var sp struct {
			Cases []struct {
				Case string `json:"case"`
			} `json:"cases"`
		}
		decodeData(t, e, &sp)
		if len(sp.Cases) != 1 || sp.Cases[0].Case != entry.want {
			t.Errorf("preview %s: cases = %+v, want [%s]", entry.file, sp.Cases, entry.want)
		}
	}

	planSelect := s.writePlan("select.json", `{
	  "version": 1,
	  "suites": {"pe": {"format": "plugin-evals", "file": "evals", "cases": ["yaml-only-case"]}},
	  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
	}`)
	envSel, resSel := s.runJSON("preview", planSelect)
	if resSel.exit != 0 {
		t.Fatalf("plan cases select: exit %d\n%s", resSel.exit, resSel.stdout)
	}
	decodeData(t, envSel, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "pe:yaml-only-case" {
		t.Fatalf("plan cases select = %+v", p.Cases)
	}

	if err := os.Rename(filepath.Join(s.dir, "evals/yaml-only"), filepath.Join(s.dir, "evals/relocated-folder")); err != nil {
		t.Fatal(err)
	}
	envMoved, resMoved := s.runJSON("preview", dirPlan, "--case", "pe:yaml-only-case")
	if resMoved.exit != 0 {
		t.Fatalf("moved case preview: exit %d\n%s", resMoved.exit, resMoved.stdout)
	}
	decodeData(t, envMoved, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "pe:yaml-only-case" {
		t.Fatalf("moved case identity = %+v", p.Cases)
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "pe:yaml-only-case"}, "events": rawEvents(answerEvents("Lindmark"))},
	}, nil)
	failRun := s.runAnswering("y\n", "--json", "1", "run", dirPlan, "--case", "pe:yaml-only-case")
	if failRun.exit != 1 {
		t.Fatalf("failing control: exit %d, want 1\n%s%s", failRun.exit, failRun.stdout, failRun.stderr)
	}

	s.writeFile("dup-evals/a/case.yaml", `schema_version: "1.1"
name: same-id
execution:
  prompt: First
graders:
  - name: c
    type: regex
    pattern: x
`, 0o600)
	s.writeFile("dup-evals/b/case.yaml", `schema_version: "1.1"
name: same-id
execution:
  prompt: Second
graders:
  - name: c
    type: regex
    pattern: x
`, 0o600)
	dupEnv, dupRes := s.runJSON("preview", s.writePlan("dup.json", pluginEvalsPlan("dup-evals")))
	expectError(t, dupEnv, dupRes, 2, "case_invalid")
	if !strings.Contains(dupEnv.Error.Message, "same-id") {
		t.Errorf("duplicate case message %q doesn't name same-id", dupEnv.Error.Message)
	}

	for _, badVer := range []struct {
		name string
		yaml string
	}{
		{"missing", "name: x\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: hi\n"},
		{"wrong string", "schema_version: \"1.0\"\nname: x\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: hi\n"},
		{"unquoted float", "schema_version: 1.1\nname: x\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: hi\n"},
	} {
		dir := "badver-" + strings.ReplaceAll(badVer.name, " ", "-")
		s.writeFile(dir+"/case.yaml", badVer.yaml, 0o600)
		ve, vr := s.runJSON("preview", s.writePlan(dir+".json", pluginEvalsPlan(dir+"/case.yaml")))
		expectError(t, ve, vr, 2, "case_invalid")
		if !strings.Contains(ve.Error.Message, "schema_version") {
			t.Errorf("%s: message %q doesn't name schema_version", badVer.name, ve.Error.Message)
		}
	}
}

func TestPluginEvalsMergeRulesAndCollisions(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel and River Orin"), "", 0)
	replay.register("replay")

	s.writeFile("override/case.yaml", `schema_version: "1.1"
name: base-name
runs: 2
plugins: []
execution:
  prompt: Base prompt from YAML
graders:
  - name: first-yaml
    type: regex
    pattern: Port Amsel
`, 0o600)
	basePlan := s.writePlan("override.json", pluginEvalsPlan("override/case.yaml"))

	envBase, resBase := s.runJSON("preview", basePlan)
	if resBase.exit != 0 {
		t.Fatalf("base preview: exit %d\n%s", resBase.exit, resBase.stdout)
	}
	var p struct {
		Cases []struct {
			Case            string   `json:"case"`
			Prompt          string   `json:"prompt"`
			Trials          int      `json:"trials"`
			DisallowedTools []string `json:"disallowedTools"`
			Checks          []struct {
				Name string `json:"name"`
			} `json:"checks"`
			Blockers []struct {
				Field string `json:"field"`
			} `json:"blockers"`
		} `json:"cases"`
		Blockers []struct {
			Field string `json:"field"`
		} `json:"blockers"`
	}
	decodeData(t, envBase, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "pe:base-name" || p.Cases[0].Prompt != "Base prompt from YAML" || p.Cases[0].Trials != 2 {
		t.Fatalf("base preview = %+v", p.Cases)
	}

	const header = "---\r\nname: overridden-name\r\n---\r\n"
	s.writeFile("override/prompt.md", header+" \t\r\n", 0o600)
	blank, res := s.runJSON("preview", basePlan)
	expectError(t, blank, res, 2, "case_invalid")
	if !strings.Contains(blank.Error.Message, "prompt") {
		t.Fatal(blank.Error.Message)
	}
	const body = "    Overridden prompt from Markdown  \r\n"
	s.writeFile("override/prompt.md", header+body, 0o600)
	s.writeFile("override/graders/second-md.md", `---
type: regex
pattern: River Orin
---
`, 0o600)
	envMerged, resMerged := s.runJSON("preview", basePlan)
	if resMerged.exit != 0 {
		t.Fatalf("merged preview: exit %d\n%s", resMerged.exit, resMerged.stdout)
	}
	decodeData(t, envMerged, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "pe:overridden-name" || p.Cases[0].Prompt != body || p.Cases[0].Trials != 2 {
		t.Fatalf("merged preview = %+v", p.Cases)
	}
	if len(p.Cases[0].Checks) != 2 || p.Cases[0].Checks[0].Name != "first-yaml" || p.Cases[0].Checks[1].Name != "second-md" {
		t.Fatalf("merged grader order = %+v, want [first-yaml, second-md]", p.Cases[0].Checks)
	}

	ran := s.runAnswering("y\n", "--json", "1", "run", basePlan)
	if ran.exit != 0 {
		t.Fatalf("merged run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	reqs := replay.requestsSent()
	if len(reqs) != 2 || !strings.Contains(reqs[0], `"case":"pe:overridden-name"`) || !strings.Contains(reqs[0], `"prompt":"    Overridden prompt from Markdown  \r\n"`) {
		t.Fatalf("merged run requests = %v", reqs)
	}

	s.writeFile("override/graders/first-yaml.md", `---
type: regex
pattern: duplicate
---
`, 0o600)
	envCol, resCol := s.runJSON("preview", basePlan)
	expectError(t, envCol, resCol, 2, "case_invalid")
	if !strings.Contains(envCol.Error.Message, `"first-yaml"`) {
		t.Errorf("colliding grader message %q doesn't name first-yaml", envCol.Error.Message)
	}
	if err := os.Remove(filepath.Join(s.dir, "override/graders/first-yaml.md")); err != nil {
		t.Fatal(err)
	}
	if _, okRes := s.runJSON("preview", basePlan); okRes.exit != 0 {
		t.Fatalf("control after removing colliding grader failed: exit %d", okRes.exit)
	}

	s.writeFile("disallowed/case.yaml", `schema_version: "1.1"
name: tool-deny
plugins: []
execution:
  prompt: Base
  disallowed_tools:
    - Bash
    - WebFetch
graders:
  - name: c
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("disallowed/prompt.md", `---
disallowed_tools:
  - Edit
  - Bash
---
Check tool deny merge
`, 0o600)
	denyPlan := s.writePlan("disallowed.json", pluginEvalsPlan("disallowed/case.yaml"))
	envDeny, resDeny := s.runJSON("preview", denyPlan)
	if resDeny.exit != 0 {
		t.Fatalf("disallowed preview: exit %d\n%s", resDeny.exit, resDeny.stdout)
	}
	decodeData(t, envDeny, &p)
	wantDenied := []string{"Bash", "WebFetch", "Edit"}
	if !slices.Equal(p.Cases[0].DisallowedTools, wantDenied) {
		t.Fatalf("disallowedTools = %v, want %v", p.Cases[0].DisallowedTools, wantDenied)
	}
	if len(p.Blockers) != 1 || p.Blockers[0].Field != "disallowed_tools" {
		t.Fatalf("blockers = %+v, want [disallowed_tools]", p.Blockers)
	}
	beforeRuns := replay.runs()
	blockedRun := s.runAnswering("y\n", "--json", "1", "run", denyPlan)
	expectError(t, parseEnvelope(t, blockedRun.commandOutput), blockedRun.commandOutput, 5, "case_blocked")
	if !strings.Contains(blockedRun.stdout, "disallowed_tools") || replay.runs() != beforeRuns {
		t.Fatalf("blocked run didn't name disallowed_tools or launched adapter: runs=%d\n%s", replay.runs()-beforeRuns, blockedRun.stdout)
	}
}

func TestPluginEvalsDefaultsAndOverrides(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")

	s.writeFile("defaults/setup.sh", "#!/bin/sh\necho seeded > seeded.txt\n", 0o700)
	s.writeFile("defaults/case.yaml", `schema_version: "1.1"
name: default-limits
plugins: []
execution:
  prompt: Capital of Veloria?
context:
  scaffold_script: ./setup.sh
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
  - name: seeded-file
    type: regex
    target:
      source: file
      path: seeded.txt
    pattern: seeded
`, 0o600)
	defPlan := s.writePlan("defaults.json", pluginEvalsPlan("defaults/case.yaml"))

	env, res := s.runJSON("preview", defPlan)
	if res.exit != 0 {
		t.Fatalf("defaults preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			Trials         int    `json:"trials"`
			TrialsSource   string `json:"trialsSource"`
			MaxTurns       *int   `json:"maxTurns"`
			MaxTurnsSource string `json:"maxTurnsSource"`
			TimeoutSeconds *int   `json:"timeoutSeconds"`
			TimeoutSource  string `json:"timeoutSource"`
			Setup          *struct {
				Script  string `json:"script"`
				Seconds int    `json:"timeoutSeconds"`
			} `json:"setup"`
		} `json:"cases"`
		Launches struct {
			Total int `json:"total"`
		} `json:"launches"`
	}
	decodeData(t, env, &p)
	cs := p.Cases[0]
	if cs.Trials != 3 || cs.TrialsSource != "default" ||
		cs.MaxTurns == nil || *cs.MaxTurns != 10 || cs.MaxTurnsSource != "default" ||
		cs.TimeoutSeconds == nil || *cs.TimeoutSeconds != 300 || cs.TimeoutSource != "default" ||
		cs.Setup == nil || cs.Setup.Seconds != 120 || p.Launches.Total != 3 {
		t.Fatalf("defaults preview = %+v (launches %d)", cs, p.Launches.Total)
	}

	plain := s.run("preview", defPlan)
	for _, want := range []string{"turn limits are not enforced", "3 trial(s) per target (default)", "max 10 turns (default)", "300 s wall time (default)", "120-second limit"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain preview lacks %q:\n%s", want, plain.stdout)
		}
	}

	ran := s.runAnswering("y\n", "--json", "1", "run", defPlan)
	if ran.exit != 0 {
		t.Fatalf("defaults run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	if replay.runs() != 3 {
		t.Fatalf("defaults run launched %d trials, want 3", replay.runs())
	}
	reqs := replay.requestsSent()
	var req map[string]json.RawMessage
	if err := json.Unmarshal([]byte(reqs[0]), &req); err != nil {
		t.Fatal(err)
	}
	if _, has := req["maxTurns"]; has {
		t.Fatalf("contract-1 request unexpectedly included maxTurns: %s", reqs[0])
	}
	if _, has := req["timeoutSeconds"]; has {
		t.Fatalf("contract-1 request unexpectedly included timeoutSeconds: %s", reqs[0])
	}

	s.writeFile("custom/case.yaml", `schema_version: "1.1"
name: custom-limits
runs: 2
execution:
  prompt: Capital of Veloria?
  max_turns: 4
  timeout_seconds: 45
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	customPlan := s.writePlan("custom.json", pluginEvalsPlan("custom/case.yaml"))
	decodeData(t, mustPreview(t, s, customPlan), &p)
	cs = p.Cases[0]
	if cs.Trials != 2 || cs.TrialsSource != "case" ||
		cs.MaxTurns == nil || *cs.MaxTurns != 4 || cs.MaxTurnsSource != "case" ||
		cs.TimeoutSeconds == nil || *cs.TimeoutSeconds != 45 || cs.TimeoutSource != "case" {
		t.Fatalf("custom preview = %+v", cs)
	}

	slowScript := s.writeFile("slow-adapter.sh", `#!/bin/sh
if [ "$1" = "describe" ]; then
  printf '%s\n' '`+strings.ReplaceAll(validDescribe, "\n", " ")+`'
  exit 0
fi
sleep 5
`, 0o700)
	if res := s.run("adapter", "register", "slow", slowScript); res.exit != 0 {
		t.Fatalf("register slow adapter: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	s.writeFile("timeout/case.yaml", `schema_version: "1.1"
name: short-timeout
runs: 1
plugins: []
execution:
  prompt: Capital?
  timeout_seconds: 1
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	timeoutPlan := s.writePlan("timeout.json", `{
	  "version": 1,
	  "suites": {"pe": {"format": "plugin-evals", "file": "timeout/case.yaml"}},
	  "targets": {"main": {"adapter": "slow", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
	}`)
	timedOut := s.runAnswering("y\n", "--json", "1", "run", timeoutPlan)
	if timedOut.exit != 3 {
		t.Fatalf("short timeout run: exit %d, want 3\n%s%s", timedOut.exit, timedOut.stdout, timedOut.stderr)
	}
	tr := decodeResult(t, timedOut.stdout).onlyTrial(t)
	if tr.Status != "adapter error" || !strings.Contains(tr.Problem, "1s") {
		t.Fatalf("short timeout trial = %+v, want adapter error mentioning 1s", tr)
	}

	s.writeFile("huge-timeout/case.yaml", `schema_version: "1.1"
name: huge-timeout
runs: 1
execution:
  prompt: Capital?
  timeout_seconds: 10000000000
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	hugeEnv, hugeRes := s.runJSON("preview", s.writePlan("huge-timeout.json", pluginEvalsPlan("huge-timeout/case.yaml")))
	expectError(t, hugeEnv, hugeRes, 2, "case_invalid")
	if !strings.Contains(hugeEnv.Error.Message, "timeout_seconds") {
		t.Errorf("huge timeout message %q doesn't name timeout_seconds", hugeEnv.Error.Message)
	}
}

func TestPluginEvalsStrictYAMLAndUFFFF(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.register("replay")

	expectReject := func(name, yamlBody, mdBody, wantSubstring string) {
		t.Helper()
		dir := "strict-" + name
		if yamlBody != "" {
			s.writeFile(dir+"/case.yaml", yamlBody, 0o600)
		}
		if mdBody != "" {
			s.writeFile(dir+"/prompt.md", mdBody, 0o600)
		}
		target := dir + "/case.yaml"
		if yamlBody == "" {
			target = dir + "/prompt.md"
		}
		env, res := s.runJSON("preview", s.writePlan(dir+".json", pluginEvalsPlan(target)))
		expectError(t, env, res, 2, "case_invalid")
		if !strings.Contains(strings.ToLower(env.Error.Message), strings.ToLower(wantSubstring)) {
			t.Errorf("%s: message %q doesn't name %q", name, env.Error.Message, wantSubstring)
		}
	}

	expectReject("unknown-top", `schema_version: "1.1"
name: u1
extra_field: oops
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "extra_field")

	expectReject("pass-threshold-yaml", `schema_version: "1.1"
name: pt1
pass_threshold: 0.8
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "pass_threshold")

	expectReject("pass-threshold-md", "", `---
pass_threshold: 0.8
---
Hello
`, "pass_threshold")

	expectReject("dup-key-yaml", `schema_version: "1.1"
name: first
name: second
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "duplicate")

	expectReject("dup-key-nested", `schema_version: "1.1"
name: nested-dup
execution:
  prompt: first
  prompt: second
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "duplicate")

	expectReject("dup-key-quoted", `schema_version: "1.1"
"name": first
name: second
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "duplicate")

	expectReject("unsafe-tag-directive", `%TAG !e! tag:example.com,2000:
---
schema_version: "1.1"
name: !e!foo bar
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "unsafe YAML")

	expectReject("unpaired-surrogate", "schema_version: \"1.1\"\nname: bad-surrogate\nexecution:\n  prompt: \"\\uD800\"\ngraders:\n  - name: c\n    type: regex\n    pattern: hi\n", "", "surrogate")

	expectReject("low-surrogate-crlf-comment", "# comment\r\nschema_version: \"1.1\"\r\nname: bad-crlf\r\nexecution:\r\n  prompt: hi\r\ngraders:\n  - name: c\r\n    type: regex\r\n    pattern: \"\\uDC00\"\r\n", "", "surrogate")

	expectReject("u-surrogate-crlf-comment", "# comment\r\nschema_version: \"1.1\"\r\nname: bad-crlf-u\r\nexecution:\r\n  prompt: hi\r\ngraders:\r\n  - name: c\r\n    type: regex\r\n    pattern: \"\\U0000D800\"\r\n", "", "surrogate")

	expectReject("low-surrogate-after-str-tag", "schema_version: \"1.1\"\nname: bad-tag-surrogate\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: !!str \"\\uDC00\"\n", "", "surrogate")

	expectReject("invalid-unicode-after-str-tag", "schema_version: \"1.1\"\nname: bad-tag-hex\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: !!str \"\\uZZZZ\"\n", "", "unicode escape")

	expectReject("u-out-of-range", "schema_version: \"1.1\"\nname: bad-u-range\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: \"\\U00110000\"\n", "", "out of range")

	expectReject("x-invalid-hex", "schema_version: \"1.1\"\nname: bad-x-hex\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: \"\\xZZ\"\n", "", "hex escape")

	expectReject("bare-eof-tag", "schema_version: \"1.1\"\nname: eof-tag\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: hi\ndescription: !custom", "", "unsafe YAML tag")

	s.writeFile("crlf-valid/case.yaml", "# valid CRLF comment with \"\\uDC00\"\r\nschema_version: \"1.1\"\r\nname: crlf-valid\r\nruns: 1\r\nexecution:\r\n  prompt: |\r\n    literal \"\\uDC00\" and '\\uDC00'\r\ngraders:\r\n  - name: c\r\n    type: regex\r\n    pattern: !!str \"\\x41\\u0042\\U0001F600\"\r\n", 0o600)
	if _, okRes := s.runJSON("preview", s.writePlan("crlf-valid.json", pluginEvalsPlan("crlf-valid/case.yaml"))); okRes.exit != 0 {
		t.Fatalf("valid CRLF/tag/escape control failed: exit %d\n%s%s", okRes.exit, okRes.stdout, okRes.stderr)
	}

	expectReject("invalid-unicode-escape", "schema_version: \"1.1\"\nname: bad-esc\nexecution:\n  prompt: \"\\u12zz\"\ngraders:\n  - name: c\n    type: regex\n    pattern: hi\n", "", "unicode escape")

	expectReject("unsafe-tag-under-null", `schema_version: "1.1"
name: null-nested-tag
description: !!null !evil foo
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "unsafe YAML tag")

	expectReject("str-tag-coercion-num", `schema_version: !!str 1.1
name: coerced-ver
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "requires a string")

	expectReject("str-tag-coercion-null", `schema_version: "1.1"
name: coerced-null
description: !!str null
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "requires a string")

	s.writeFile("yaml-directive/case.yaml", `%YAML 1.2
---
schema_version: "1.1"
name: yaml-ver-directive
runs: 1
execution:
  prompt: Capital of Veloria?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	if _, okRes := s.runJSON("preview", s.writePlan("yaml-dir.json", pluginEvalsPlan("yaml-directive/case.yaml"))); okRes.exit != 0 {
		t.Fatalf("benign %%YAML 1.2 directive failed: exit %d\n%s%s", okRes.exit, okRes.stdout, okRes.stderr)
	}

	expectReject("dup-key-md", "", `---
runs: 1
runs: 2
---
Hello
`, "duplicate")

	expectReject("unsafe-tag-binary", `schema_version: "1.1"
name: !!binary aGVsbG8=
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "unsafe YAML tag")

	expectReject("unsafe-tag-custom", `schema_version: "1.1"
name: !custom foo
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "unsafe YAML tag")

	expectReject("alias-cycle", `schema_version: "1.1"
name: cycle-case
tags: &loop
  - *loop
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "cycle")

	expectReject("excessive-aliases", `schema_version: "1.1"
name: laughs
tags:
  - &a [x, x, x, x, x]
  - &b [*a, *a, *a, *a, *a]
  - &c [*b, *b, *b, *b, *b]
  - &d [*c, *c, *c, *c, *c]
execution:
  prompt: hi
graders:
  - name: c
    type: regex
    pattern: hi
`, "", "excessive YAML aliases")

	s.writeFile("bounded-alias/case.yaml", `schema_version: "1.1"
name: bounded-alias
runs: 1
tags: &shared
  - smoke
execution:
  prompt: Capital of Veloria?
graders:
  - &base
    name: names-capital
    type: regex
    pattern: Port Amsel
  - <<: *base
    name: second-capital
`, 0o600)
	if _, okRes := s.runJSON("preview", s.writePlan("bounded.json", pluginEvalsPlan("bounded-alias/case.yaml"))); okRes.exit != 0 {
		t.Fatalf("bounded alias control failed: exit %d\n%s%s", okRes.exit, okRes.stdout, okRes.stderr)
	}

	const uffff = "\uFFFF"
	s.writeFile("uffff/case.yaml", "schema_version: \"1.1\"\nname: uffff-case\nruns: 1\nplugins: []\nexecution:\n  prompt: Emit sentinel\ngraders:\n  - name: literal-ffff\n    type: regex\n    pattern: 'sentinel"+uffff+"end'\n", 0o600)
	uffffPlan := s.writePlan("uffff.json", pluginEvalsPlan("uffff/case.yaml"))
	envU, resU := s.runJSON("preview", uffffPlan)
	if resU.exit != 0 {
		t.Fatalf("U+FFFF preview: exit %d\n%s%s", resU.exit, resU.stdout, resU.stderr)
	}
	var up struct {
		Cases []struct {
			Checks []struct {
				Pattern string `json:"pattern"`
			} `json:"checks"`
		} `json:"cases"`
	}
	decodeData(t, envU, &up)
	if up.Cases[0].Checks[0].Pattern != "sentinel"+uffff+"end" {
		t.Fatalf("U+FFFF pattern = %q, want %q", up.Cases[0].Checks[0].Pattern, "sentinel"+uffff+"end")
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "pe:uffff-case"}, "events": rawEvents(answerEvents("hit sentinel" + uffff + "end ok"))},
	}, nil)
	passU := s.runAnswering("y\n", "--json", "1", "run", uffffPlan)
	if passU.exit != 0 {
		t.Fatalf("U+FFFF matching run: exit %d\n%s%s", passU.exit, passU.stdout, passU.stderr)
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "pe:uffff-case"}, "events": rawEvents(answerEvents("hit sentinel\uFFFDend ok"))},
	}, nil)
	failU := s.runAnswering("y\n", "--json", "1", "run", uffffPlan)
	if failU.exit != 1 {
		t.Fatalf("U+FFFF non-matching control: exit %d, want 1\n%s%s", failU.exit, failU.stdout, failU.stderr)
	}
}

func TestPluginEvalsUnsupportedFeaturesRejectedByName(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")

	s.writeFile("baseline-yaml/case.yaml", `schema_version: "1.1"
name: has-baseline
execution:
  prompt: Capital?
graders:
  - name: cmp
    type: baseline
    reference: ref.jsonl
`, 0o600)
	env, res := s.runJSON("preview", s.writePlan("b1.json", pluginEvalsPlan("baseline-yaml/case.yaml")))
	expectError(t, env, res, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "baseline") {
		t.Errorf("baseline YAML message %q doesn't name baseline", env.Error.Message)
	}

	s.writeFile("baseline-md/prompt.md", "Capital?\n", 0o600)
	s.writeFile("baseline-md/graders/cmp.md", "---\ntype: baseline\n---\nCompare to ref\n", 0o600)
	env, res = s.runJSON("preview", s.writePlan("b2.json", pluginEvalsPlan("baseline-md/prompt.md")))
	expectError(t, env, res, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "baseline") {
		t.Errorf("baseline MD message %q doesn't name baseline", env.Error.Message)
	}

	s.writeFile("mock-target/case.yaml", `schema_version: "1.1"
name: has-mock-calls
execution:
  prompt: Capital?
graders:
  - name: check-mocks
    type: regex
    target: mock_calls
    pattern: foo
`, 0o600)
	env, res = s.runJSON("preview", s.writePlan("m1.json", pluginEvalsPlan("mock-target/case.yaml")))
	expectError(t, env, res, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "mock_calls") {
		t.Errorf("mock_calls regex message %q doesn't name mock_calls", env.Error.Message)
	}

	s.writeFile("mock-focus/case.yaml", `schema_version: "1.1"
name: has-mock-focus
execution:
  prompt: Capital?
graders:
  - name: judge-mocks
    type: llm
    focus: mock_calls
    criteria: Check calls
`, 0o600)
	env, res = s.runJSON("preview", s.writePlan("m2.json", pluginEvalsPlan("mock-focus/case.yaml")))
	expectError(t, env, res, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "mock_calls") {
		t.Errorf("mock_calls llm focus message %q doesn't name mock_calls", env.Error.Message)
	}

	s.writeFile("with-mocks/case.yaml", `schema_version: "1.1"
name: has-mocks-dir
runs: 1
execution:
  prompt: Capital?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("with-mocks/mocks/srv/tool.md", "---\n---\nmock answer\n", 0o600)
	mocksPlan := s.writePlan("mocks.json", pluginEvalsPlan("with-mocks/case.yaml"))
	env, res = s.runJSON("preview", mocksPlan)
	expectError(t, env, res, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "mocks") {
		t.Errorf("mocks folder message %q doesn't name mocks", env.Error.Message)
	}

	if err := os.RemoveAll(filepath.Join(s.dir, "with-mocks/mocks")); err != nil {
		t.Fatal(err)
	}
	if _, okRes := s.runJSON("preview", mocksPlan); okRes.exit != 0 {
		t.Fatalf("control after removing mocks failed: exit %d\n%s", okRes.exit, okRes.stdout)
	}

	s.writeFile("shared-mocks/case-a/case.yaml", `schema_version: "1.1"
name: case-a
execution:
  prompt: Capital?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("shared-mocks/mocks/srv/tool.md", "---\n---\nmock answer\n", 0o600)
	for _, p := range []string{"shared-mocks", "shared-mocks/case-a/case.yaml"} {
		e, r := s.runJSON("preview", s.writePlan("shared-"+strings.ReplaceAll(p, "/", "-")+".json", pluginEvalsPlan(p)))
		expectError(t, e, r, 2, "case_invalid")
		if !strings.Contains(e.Error.Message, "mocks") {
			t.Errorf("shared mocks (%s) message %q doesn't name mocks", p, e.Error.Message)
		}
	}
	s.writeFile("mock-focus-obj/case.yaml", `schema_version: "1.1"
name: has-mock-focus-obj
execution:
  prompt: Capital?
graders:
  - name: judge-mocks
    type: llm
    focus:
      source: mock_calls
    criteria: Check calls
`, 0o600)
	env, res = s.runJSON("preview", s.writePlan("m3.json", pluginEvalsPlan("mock-focus-obj/case.yaml")))
	expectError(t, env, res, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "mock_calls") {
		t.Errorf("mock_calls llm object focus message %q doesn't name mock_calls", env.Error.Message)
	}

	s.writeSuite("native-mock-target.json", `{"version":1,"evals":[{"id":1,"prompt":"hi","checks":[{"name":"c","type":"regex","target":"mock_calls","pattern":"x"}]}]}`)
	nativeEnv, nativeRes := s.runJSON("preview", s.writePlan("native-mock.json", planFor("native-mock-target.json", "replay")))
	expectError(t, nativeEnv, nativeRes, 2, "case_invalid")
	if !strings.Contains(nativeEnv.Error.Message, "unknown target") {
		t.Errorf("native suite target mock_calls message %q should keep unknown target error", nativeEnv.Error.Message)
	}

	s.writeFile("empty-shared-mocks/case-a/case.yaml", `schema_version: "1.1"
name: case-a
execution:
  prompt: Capital?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	if err := os.MkdirAll(filepath.Join(s.dir, "empty-shared-mocks/mocks"), 0o700); err != nil {
		t.Fatal(err)
	}
	emEnv, emRes := s.runJSON("preview", s.writePlan("empty-shared.json", pluginEvalsPlan("empty-shared-mocks/case-a/case.yaml")))
	expectError(t, emEnv, emRes, 2, "case_invalid")
	if !strings.Contains(emEnv.Error.Message, "mocks") {
		t.Errorf("empty shared mocks message %q doesn't name mocks", emEnv.Error.Message)
	}

	s.writeFile("nested-shared-mocks/group/case-a/case.yaml", `schema_version: "1.1"
name: nested-case-a
execution:
  prompt: Capital?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	if err := os.MkdirAll(filepath.Join(s.dir, "nested-shared-mocks/mocks"), 0o700); err != nil {
		t.Fatal(err)
	}
	nsEnv, nsRes := s.runJSON("preview", s.writePlan("nested-shared.json", pluginEvalsPlan("nested-shared-mocks/group/case-a/case.yaml")))
	expectError(t, nsEnv, nsRes, 2, "case_invalid")
	if !strings.Contains(nsEnv.Error.Message, "mocks") {
		t.Errorf("nested shared mocks message %q doesn't name mocks", nsEnv.Error.Message)
	}

	s.writeFile("unrelated-repo/mocks/db_mock.go", "package mocks\n", 0o600)
	s.writeFile("unrelated-repo/evals/case.yaml", `schema_version: "1.1"
name: unrelated-repo-case
runs: 1
execution:
  prompt: Capital?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	unrelatedPlan := s.writeFile("unrelated-repo/plan.json", pluginEvalsPlan("evals/case.yaml"), 0o600)
	if _, okRes := s.runJSON("preview", unrelatedPlan); okRes.exit != 0 {
		t.Fatalf("unrelated parent repo mocks/ control failed: exit %d\n%s%s", okRes.exit, okRes.stdout, okRes.stderr)
	}

	s.writeFile("file-named-mocks/case-a/case.yaml", `schema_version: "1.1"
name: file-named-mocks-case
runs: 1
execution:
  prompt: Capital?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("file-named-mocks/mocks", "not a folder\n", 0o600)
	if _, okRes := s.runJSON("preview", s.writePlan("file-named-mocks.json", pluginEvalsPlan("file-named-mocks"))); okRes.exit != 0 {
		t.Fatalf("regular file named mocks control failed: exit %d\n%s%s", okRes.exit, okRes.stdout, okRes.stderr)
	}

	s.writeFile("long-grader/prompt.md", "Capital?\n", 0o600)
	s.writeFile("long-grader/graders/"+strings.Repeat("g", 237)+".md", "---\ntype: regex\npattern: Port Amsel\n---\n", 0o600)
	lgEnv, lgRes := s.runJSON("preview", s.writePlan("long-grader.json", pluginEvalsPlan("long-grader")))
	expectError(t, lgEnv, lgRes, 2, "case_invalid")
	if !strings.Contains(lgEnv.Error.Message, "bytes") {
		t.Errorf("long grader filename message %q doesn't mention length limit", lgEnv.Error.Message)
	}

	s.writeFile("unsafe-add-dirs/case.yaml", `schema_version: "1.1"
name: bad-add-dirs
execution:
  prompt: Capital?
context:
  add_dirs: ["../../etc"]
graders:
  - name: c
    type: regex
    pattern: x
`, 0o600)
	udEnv, udRes := s.runJSON("preview", s.writePlan("unsafe-add.json", pluginEvalsPlan("unsafe-add-dirs/case.yaml")))
	expectError(t, udEnv, udRes, 2, "case_invalid")
	if !strings.Contains(udEnv.Error.Message, "add_dirs") {
		t.Errorf("unsafe add_dirs message %q doesn't name add_dirs", udEnv.Error.Message)
	}

	s.writeFile("unsafe-history/case.yaml", `schema_version: "1.1"
name: bad-history
execution:
  prompt: Capital?
context:
  history_file: "../secret.jsonl"
graders:
  - name: c
    type: regex
    pattern: x
`, 0o600)
	uhEnv, uhRes := s.runJSON("preview", s.writePlan("unsafe-hist.json", pluginEvalsPlan("unsafe-history/case.yaml")))
	expectError(t, uhEnv, uhRes, 2, "case_invalid")
	if !strings.Contains(uhEnv.Error.Message, "history_file") {
		t.Errorf("unsafe history_file message %q doesn't name history_file", uhEnv.Error.Message)
	}

	if err := os.MkdirAll(filepath.Join(s.dir, "symlink-loop/sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(s.dir, "symlink-loop"), filepath.Join(s.dir, "symlink-loop/sub/again")); err != nil {
		t.Fatal(err)
	}
	slEnv, slRes := s.runJSON("preview", s.writePlan("symlink-loop.json", pluginEvalsPlan("symlink-loop")))
	expectError(t, slEnv, slRes, 2, "case_invalid")
	if !strings.Contains(slEnv.Error.Message, "cycle") {
		t.Errorf("symlink cycle message %q doesn't name cycle", slEnv.Error.Message)
	}

	if replay.runs() != 0 {
		t.Errorf("rejected features launched adapter %d times", replay.runs())
	}
}

func TestPluginEvalsWeightAndArmAreReadAndKept(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", []string{
		evStart,
		evSettings,
		`{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"retry"},"equivalent":{"tool":"Skill","input":{"skill":"retry"}}}`,
		`{"type":"result","request":"r1","status":"succeeded"}`,
		`{"type":"message","agent":"caller","final":true,"text":"Lindmark"}`,
		evEnd,
	}, "", 0)
	replay.register("replay")

	s.writeFile("weighted/case.yaml", `schema_version: "1.1"
name: weighted-case
runs: 1
plugins: []
execution:
  prompt: Capital?
graders:
  - name: skill-used
    type: tool_used
    tool: Skill
    weight: 3
    arm: both
`, 0o600)
	s.writeFile("weighted/graders/answer-capital.md", `---
type: regex
pattern: Port Amsel
weight: 1.5
arm: with-only
---
`, 0o600)
	planPath := s.writePlan("weighted.json", pluginEvalsPlan("weighted/case.yaml"))

	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			Checks []struct {
				Name   string  `json:"name"`
				Weight float64 `json:"weight"`
				Arm    string  `json:"arm"`
			} `json:"checks"`
		} `json:"cases"`
	}
	decodeData(t, env, &p)
	checks := p.Cases[0].Checks
	if len(checks) != 2 ||
		checks[0].Name != "skill-used" || checks[0].Weight != 3 || checks[0].Arm != "both" ||
		checks[1].Name != "answer-capital" || checks[1].Weight != 1.5 || checks[1].Arm != "with-only" {
		t.Fatalf("preview checks = %+v", checks)
	}

	plainPreview := s.run("preview", planPath)
	if !strings.Contains(plainPreview.stdout, "weight 3, arm both") || !strings.Contains(plainPreview.stdout, "weight 1.5, arm with-only") {
		t.Errorf("plain preview omitted weight/arm:\n%s", plainPreview.stdout)
	}

	ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if ran.exit != 1 {
		t.Fatalf("run: exit %d, want 1\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	var runData struct {
		Batch       string `json:"batch"`
		Folder      string `json:"folder"`
		Evaluations []struct {
			Trials []struct {
				Findings []struct {
					Check   string  `json:"check"`
					Weight  float64 `json:"weight"`
					Arm     string  `json:"arm"`
					Outcome string  `json:"outcome"`
				} `json:"findings"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, parseEnvelope(t, ran.commandOutput), &runData)
	findings := runData.Evaluations[0].Trials[0].Findings
	if len(findings) != 2 ||
		findings[0].Weight != 3 || findings[0].Arm != "both" || findings[0].Outcome != "passed" ||
		findings[1].Weight != 1.5 || findings[1].Arm != "with-only" || findings[1].Outcome != "failed" {
		t.Fatalf("run findings = %+v", findings)
	}

	shownEnv, shownRes := s.runJSON("show", runData.Batch)
	if shownRes.exit != 0 {
		t.Fatalf("show: exit %d\n%s%s", shownRes.exit, shownRes.stdout, shownRes.stderr)
	}
	decodeData(t, shownEnv, &runData)
	findings = runData.Evaluations[0].Trials[0].Findings
	if findings[0].Weight != 3 || findings[0].Arm != "both" || findings[1].Weight != 1.5 || findings[1].Arm != "with-only" {
		t.Fatalf("show findings = %+v", findings)
	}

	resultFile := filepath.Join(runData.Folder, "result.json")
	origResult, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	flippedArm := strings.Replace(string(origResult), `"arm": "with-only"`, `"arm": "both"`, 1)
	if err := os.WriteFile(resultFile, []byte(flippedArm), 0o600); err != nil {
		t.Fatal(err)
	}
	flipEnv, flipRes := s.runJSON("show", runData.Batch)
	expectError(t, flipEnv, flipRes, 6, "batch_unreadable")
	if err := os.WriteFile(resultFile, origResult, 0o600); err != nil {
		t.Fatal(err)
	}

	s.writeFile("bad-arm/case.yaml", `schema_version: "1.1"
name: bad-arm
execution:
  prompt: Capital?
graders:
  - name: c
    type: regex
    pattern: x
    arm: without-only
`, 0o600)
	badEnv, badRes := s.runJSON("preview", s.writePlan("bad-arm.json", pluginEvalsPlan("bad-arm/case.yaml")))
	expectError(t, badEnv, badRes, 2, "case_invalid")
	if !strings.Contains(badEnv.Error.Message, "arm") {
		t.Errorf("bad arm message %q doesn't name arm", badEnv.Error.Message)
	}
}

func TestPluginEvalsPinnedModelShownBesideTargetModel(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
		{"when": map[string]any{"model": "pinned-model-x"}, "events": rawEvents(answerEventsFor("pinned-model-x", "low", "Port Amsel"))},
	}, nil)
	replay.register("replay")

	s.writeFile("pinned/case.yaml", `schema_version: "1.1"
name: pinned-case
runs: 1
plugins: []
execution:
  prompt: Capital of Veloria?
  model: pinned-model-x
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	planPath := s.writePlan("pinned.json", `{
	  "version": 1,
	  "suites": {"pe": {"format": "plugin-evals", "file": "pinned/case.yaml"}},
	  "targets": {
	    "different": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"},
	    "same": {"adapter": "replay", "model": "pinned-model-x", "turnLimit": "use-time-limit"}
	  }
	}`)

	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			PinnedModel string `json:"pinnedModel"`
		} `json:"cases"`
		Pairings []struct {
			Target          string `json:"target"`
			Model           string `json:"model"`
			PinnedModel     string `json:"pinnedModel"`
			PinnedModelNote string `json:"pinnedModelNote"`
		} `json:"pairings"`
	}
	decodeData(t, env, &p)
	if len(p.Cases) != 1 || p.Cases[0].PinnedModel != "pinned-model-x" {
		t.Fatalf("preview case pinnedModel = %+v", p.Cases)
	}
	if len(p.Pairings) != 2 {
		t.Fatalf("pairings = %+v", p.Pairings)
	}
	if p.Pairings[0].Target != "different" || p.Pairings[0].Model != "replay-model-1" || p.Pairings[0].PinnedModel != "pinned-model-x" ||
		!strings.Contains(p.Pairings[0].PinnedModelNote, "another model") {
		t.Fatalf("different pairing = %+v", p.Pairings[0])
	}
	if p.Pairings[1].Target != "same" || p.Pairings[1].Model != "pinned-model-x" || p.Pairings[1].PinnedModel != "pinned-model-x" ||
		p.Pairings[1].PinnedModelNote != "" {
		t.Fatalf("same pairing = %+v", p.Pairings[1])
	}

	plainPreview := s.run("preview", planPath)
	if !strings.Contains(plainPreview.stdout, "target model replay-model-1; case pins model pinned-model-x") ||
		!strings.Contains(plainPreview.stdout, "doesn't reproduce a failure specific to the pinned model") {
		t.Errorf("plain preview missing pinned model note:\n%s", plainPreview.stdout)
	}

	ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if ran.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	var runData struct {
		Batch       string `json:"batch"`
		Folder      string `json:"folder"`
		Outcome     string `json:"outcome"`
		Evaluations []struct {
			Target string `json:"target"`
			Model  string `json:"model"`
			Trials []struct {
				Status          string  `json:"status"`
				PinnedModel     *string `json:"pinnedModel"`
				PinnedModelNote string  `json:"pinnedModelNote"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, parseEnvelope(t, ran.commandOutput), &runData)
	if runData.Outcome != "passed" || len(runData.Evaluations) != 2 {
		t.Fatalf("run outcome = %q, evals = %d", runData.Outcome, len(runData.Evaluations))
	}
	diffTrial := runData.Evaluations[0].Trials[0]
	sameTrial := runData.Evaluations[1].Trials[0]
	if diffTrial.Status != "completed" || diffTrial.PinnedModel == nil || *diffTrial.PinnedModel != "pinned-model-x" ||
		!strings.Contains(diffTrial.PinnedModelNote, "doesn't reproduce a failure specific to the pinned model") {
		t.Fatalf("different target trial = %+v", diffTrial)
	}
	if sameTrial.Status != "completed" || sameTrial.PinnedModel == nil || *sameTrial.PinnedModel != "pinned-model-x" ||
		sameTrial.PinnedModelNote != "" {
		t.Fatalf("same target trial = %+v", sameTrial)
	}

	plainShow := s.run("show", runData.Batch)
	if plainShow.exit != 0 {
		t.Fatalf("show: exit %d\n%s%s", plainShow.exit, plainShow.stdout, plainShow.stderr)
	}
	if !strings.Contains(plainShow.stdout, "pinned model: pinned-model-x (target model replay-model-1") ||
		!strings.Contains(plainShow.stdout, "pinned model: pinned-model-x (matches target model pinned-model-x)") {
		t.Errorf("plain show missing pinned model lines:\n%s", plainShow.stdout)
	}

	batchDir := runData.Folder
	resultFile := filepath.Join(batchDir, "result.json")
	origResult, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	nullPinned := strings.Replace(string(origResult), `"pinnedModel": "pinned-model-x"`, `"pinnedModel": null`, 1)
	if err := os.WriteFile(resultFile, []byte(nullPinned), 0o600); err != nil {
		t.Fatal(err)
	}
	tamperEnv, tamperRes := s.runJSON("show", runData.Batch)
	expectError(t, tamperEnv, tamperRes, 6, "batch_unreadable")
	if err := os.WriteFile(resultFile, origResult, 0o600); err != nil {
		t.Fatal(err)
	}

	droppedNote := strings.Replace(string(origResult), `"pinnedModelNote": "a run on another model doesn't reproduce a failure specific to the pinned model",`, "", 1)
	if err := os.WriteFile(resultFile, []byte(droppedNote), 0o600); err != nil {
		t.Fatal(err)
	}
	dropNoteEnv, dropNoteRes := s.runJSON("show", runData.Batch)
	expectError(t, dropNoteEnv, dropNoteRes, 6, "batch_unreadable")
	if err := os.WriteFile(resultFile, origResult, 0o600); err != nil {
		t.Fatal(err)
	}

	droppedPinned := strings.Replace(droppedNote, `"pinnedModel": "pinned-model-x",`, "", 1)
	if err := os.WriteFile(resultFile, []byte(droppedPinned), 0o600); err != nil {
		t.Fatal(err)
	}
	dropPinnedEnv, dropPinnedRes := s.runJSON("show", runData.Batch)
	expectError(t, dropPinnedEnv, dropPinnedRes, 6, "batch_unreadable")
	if err := os.WriteFile(resultFile, origResult, 0o600); err != nil {
		t.Fatal(err)
	}

	planFile := filepath.Join(batchDir, "plan.json")
	origPlan, err := os.ReadFile(planFile)
	if err != nil {
		t.Fatal(err)
	}
	nullAllowed := strings.Replace(string(origPlan), `"runs": 1,`, `"runs": 1, "allowedTools": null,`, 1)
	if err := os.WriteFile(planFile, []byte(nullAllowed), 0o600); err != nil {
		t.Fatal(err)
	}
	tamperPlanEnv, tamperPlanRes := s.runJSON("show", runData.Batch)
	expectError(t, tamperPlanEnv, tamperPlanRes, 6, "batch_unreadable")
	if err := os.WriteFile(planFile, origPlan, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginEvalsUnappliedFieldsBlockByName(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")

	s.writeFile("suite/clean/case.yaml", `schema_version: "1.1"
name: clean-case
runs: 1
plugins: []
execution:
  prompt: Capital of Veloria?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)

	cases := []struct {
		field string
		yaml  string
	}{
		{"plugins", `schema_version: "1.1"
name: blk-plugins
plugins: ["../.."]
execution:
  prompt: Capital?
graders:
  - name: c
    type: regex
    pattern: Port Amsel
`},
		{"allowed_tools", `schema_version: "1.1"
name: blk-allowed
plugins: []
execution:
  prompt: Capital?
  allowed_tools: [Read, Skill]
graders:
  - name: c
    type: regex
    pattern: Port Amsel
`},
		{"disallowed_tools", `schema_version: "1.1"
name: blk-disallowed
plugins: []
execution:
  prompt: Capital?
  disallowed_tools: [Bash]
graders:
  - name: c
    type: regex
    pattern: Port Amsel
`},
		{"append_system_prompt", `schema_version: "1.1"
name: blk-append
plugins: []
execution:
  prompt: Capital?
  append_system_prompt: Be brief.
graders:
  - name: c
    type: regex
    pattern: Port Amsel
`},
		{"add_dirs", `schema_version: "1.1"
name: blk-add-dirs
plugins: []
execution:
  prompt: Capital?
context:
  add_dirs: [resources]
graders:
  - name: c
    type: regex
    pattern: Port Amsel
`},
		{"history_file", `schema_version: "1.1"
name: blk-history
plugins: []
execution:
  prompt: Capital?
context:
  history_file: prior.jsonl
graders:
  - name: c
    type: regex
    pattern: Port Amsel
`},
	}

	for _, tc := range cases {
		dir := "suite/" + tc.field
		s.writeFile(dir+"/case.yaml", tc.yaml, 0o600)
		if tc.field == "add_dirs" {
			s.writeFile(dir+"/resources/note.txt", "note\n", 0o600)
		}
		planPath := s.writePlan("blk-"+tc.field+".json", pluginEvalsPlan(dir+"/case.yaml"))

		env, res := s.runJSON("preview", planPath)
		if res.exit != 0 {
			t.Fatalf("%s preview: exit %d\n%s%s", tc.field, res.exit, res.stdout, res.stderr)
		}
		var p struct {
			Blockers []struct {
				Field string `json:"field"`
			} `json:"blockers"`
			Launches struct{ Trials, Total int }
			Pairings []struct{ Trials int }
		}
		decodeData(t, env, &p)
		if len(p.Pairings) != 1 || p.Pairings[0].Trials != 0 || p.Launches.Trials != 0 || p.Launches.Total != 0 {
			t.Errorf("%s: blocked pairing counted as launchable: %+v", tc.field, p)
		}
		if len(p.Blockers) != 1 || p.Blockers[0].Field != tc.field {
			t.Fatalf("%s preview blockers = %+v, want [%s]", tc.field, p.Blockers, tc.field)
		}

		ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
		envRun := parseEnvelope(t, ran.commandOutput)
		expectError(t, envRun, ran.commandOutput, 5, "case_blocked")
		if !strings.Contains(envRun.Error.Message, tc.field) {
			t.Errorf("%s blocked run message %q doesn't name %s", tc.field, envRun.Error.Message, tc.field)
		}
	}
	if replay.runs() != 0 {
		t.Fatalf("blocked cases launched adapter %d times", replay.runs())
	}

	suitePlan := s.writePlan("suite-all.json", pluginEvalsPlan("suite"))
	cleanRun := s.runAnswering("y\n", "--json", "1", "run", suitePlan, "--case", "pe:clean-case")
	if cleanRun.exit != 0 || replay.runs() != 1 {
		t.Fatalf("unblocked control: exit %d, runs %d\n%s%s", cleanRun.exit, replay.runs(), cleanRun.stdout, cleanRun.stderr)
	}
}

func TestPluginEvalsHomeDeniedPathsOffline(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	binDir := filepath.Join(s.dir, "fakebin")
	s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.351 (Claude Code)"; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	s.env["PATH"] = binDir + ":" + os.Getenv("PATH")
	homeDir, err := filepath.EvalSymlinks(s.env["HOME"])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(homeDir, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeHomeFile := func(rel, body string, mode os.FileMode) {
		t.Helper()
		full := filepath.Join(homeDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}

	writeHomeFile("case.yaml", "schema_version: \"1.1\"\nname: home-pe\nexecution:\n  prompt: hi\ncontext:\n  scaffold_script: ./setup.sh\n", 0o600)
	writeHomeFile("prompt.md", "Secret prompt\n", 0o600)
	writeHomeFile("graders/check.md", "---\ntype: regex\npattern: SECRET\n---\n", 0o600)
	writeHomeFile("answers.md", "---\ntype: regex\npattern: answer\n---\n", 0o600)
	if err := os.Symlink("../answers.md", filepath.Join(homeDir, "graders/linked.md")); err != nil {
		t.Fatal(err)
	}
	writeHomeFile("setup.sh", "#!/bin/sh\nexit 0\n", 0o700)
	homePlan := filepath.Join(homeDir, "plan.json")
	writeHomeFile("plan.json", `{
	  "version": 1,
	  "suites": {"pe": {"format": "plugin-evals", "file": "case.yaml"}},
	  "targets": {"cc": {"adapter": "claude-code", "model": "claude-sonnet-4-6"}}
	}`, 0o600)

	env, res := s.runJSON("preview", homePlan)
	if res.exit != 0 {
		t.Fatalf("home preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Denied []string `json:"denied"`
	}
	decodeData(t, env, &p)
	for _, rel := range []string{"case.yaml", "prompt.md", "graders", "answers.md", "setup.sh"} {
		want := filepath.Join(homeDir, rel)
		if !slices.Contains(p.Denied, want) {
			t.Errorf("home plugin-evals denied %v missing %s", p.Denied, want)
		}
	}
	if slices.Contains(p.Denied, homeDir) {
		t.Errorf("home plugin-evals must never deny whole home %s", homeDir)
	}

	writeHomeFile("sub/config/case.yaml", "schema_version: \"1.1\"\nname: sub-pe\nexecution:\n  prompt: hi\ngraders:\n  - name: c\n    type: regex\n    pattern: ok\n", 0o600)
	if err := os.Symlink("config/case.yaml", filepath.Join(homeDir, "sub/case.yaml")); err != nil {
		t.Fatal(err)
	}
	writeHomeFile("sub/prompt.md", "Alternate prompt", 0o600)
	writeHomeFile("sub/graders/answer.md", "---\ntype: regex\npattern: ok\n---\n", 0o600)
	subPlan := filepath.Join(homeDir, "sub/plan.json")
	writeHomeFile("sub/plan.json", `{
	  "version": 1,
	  "suites": {"pe": {"format": "plugin-evals", "file": "case.yaml"}},
	  "targets": {"cc": {"adapter": "claude-code", "model": "claude-sonnet-4-6"}}
	}`, 0o600)
	subEnv, subRes := s.runJSON("preview", subPlan)
	if subRes.exit != 0 {
		t.Fatalf("sub control preview: exit %d\n%s%s", subRes.exit, subRes.stdout, subRes.stderr)
	}
	decodeData(t, subEnv, &p)
	if !slices.Contains(p.Denied, filepath.Join(homeDir, "sub")) {
		t.Errorf("subdir control denied %v missing %s", p.Denied, filepath.Join(homeDir, "sub"))
	}
}
