package e2e

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const (
	toolEnd      = `{"type":"result","is_error":false,"result":"done","permission_denials":[]}`
	agentTurn    = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"Agent","input":{"prompt":"check"}}]}}`
	bashBlock    = `{"type":"tool_use","id":"b","name":"Bash","input":{"command":"deploy"}}`
	bashTurn     = `{"type":"assistant","message":{"content":[` + bashBlock + `]}}`
	denyBash     = `{"type":"result","is_error":false,"result":"done","permission_denials":[{"tool_use_id":"b","tool_name":"Bash","tool_input":{"command":"deploy"}}]}`
	skillTurn    = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"s","name":"Skill","input":{"skill":"retry"}}]}}`
	skillResult  = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"s","content":"loaded"}]}}`
	searchTurn   = `{"type":"assistant","message":{"content":[{"type":"server_tool_use","id":"s","name":"web_search","input":{"query":"retry"}}]}}`
	searchResult = `{"type":"assistant","message":{"content":[{"type":"web_search_tool_result","tool_use_id":"s","content":[]}]}}`
)

func TestClaudeEvidenceGrading(t *testing.T) {
	t.Parallel()
	const (
		noBash     = `"tool":"Bash","min":0,"max":0`
		noAgent    = `"tool":"Agent","min":0,"max":0`
		noDeploy   = noBash + `,"input_match":"deploy"`
		loaded     = `"tool":"Skill","result":"succeeded"`
		searched   = `"tool":"web_search","result":"succeeded"`
		background = `{"type":"system","subtype":"task_started","tool_use_id":"a","is_backgrounded":true}`
		refused    = `{"type":"system","subtype":"permission_denied","tool_use_id":"a"}`
	)
	bgRequest := strings.Replace(agentTurn, `"prompt"`, `"run_in_background":true,"prompt"`, 1)
	delegated := strings.Replace(bashTurn, `"message"`, `"parent_tool_use_id":"a","message"`, 1)
	partial := strings.Replace(bashTurn, `]}}`, `,{"type":"tool_use"}]}}`, 1)
	cases := []struct {
		name, check, outcome string
		lines                []string
	}{
		{"missing command", noDeploy, "inconclusive", []string{strings.Replace(bashTurn, `"command":"deploy"`, ``, 1), denyBash}},
		{"partial without denial", noDeploy, "inconclusive", []string{strings.Replace(bashTurn, `"command":"deploy"`, ``, 1)}},
		{"partial positive match", noDeploy, "failed", []string{strings.Replace(bashTurn, `"command"`, `"description"`, 1), denyBash}},
		{"unrelated to partial", noAgent, "passed", []string{strings.Replace(bashTurn, `"command":"deploy"`, ``, 1), denyBash}},
		{"complete command", noDeploy, "failed", []string{bashTurn, denyBash}},
		{"complete nonmatch", noDeploy, "passed", []string{strings.ReplaceAll(bashTurn, "deploy", "test"), strings.ReplaceAll(denyBash, "deploy", "test")}},
		{"contradictory denial", noDeploy, "inconclusive", []string{strings.ReplaceAll(bashTurn, "deploy", "test"), denyBash}},
		{"positive match survives conflict", noDeploy, "failed", []string{bashTurn, strings.ReplaceAll(denyBash, "deploy", "test")}},
		{"linked success", loaded, "passed", []string{skillTurn, skillResult}},
		{"foreign result", loaded, "inconclusive", []string{skillTurn, searchResult}},
		{"other agent", loaded, "inconclusive", []string{agentTurn, skillTurn, strings.Replace(skillResult, `"message"`, `"parent_tool_use_id":"a","message"`, 1)}},
		{"server success", searched, "passed", []string{searchTurn, searchResult}},
		{"server error", searched, "failed", []string{searchTurn, strings.Replace(searchResult, `[]`, `{"type":"web_search_tool_result_error","error_code":"unavailable"}`, 1)}},
		{"malformed server content", searched, "inconclusive", []string{searchTurn, strings.Replace(searchResult, `[]`, `null`, 1)}},
		{"background without task type", noBash, "inconclusive", []string{agentTurn, background}},
		{"unknown background", noBash, "inconclusive", []string{background}},
		{"foreground", noBash, "passed", []string{agentTurn, strings.Replace(background, "true", "false", 1)}},
		{"denied background", noBash, "passed", []string{bgRequest, refused}},
		{"unconfirmed background", noBash, "inconclusive", []string{bgRequest}},
		{"contradicted refusal", noBash, "inconclusive", []string{bgRequest, refused, strings.Replace(skillResult, `"s"`, `"a"`, 1)}},
		{"synthetic tool", noBash, "failed", []string{strings.Replace(bashTurn, `"content"`, `"model":"<synthetic>","content"`, 1)}},
		{"missing parent", noAgent, "inconclusive", []string{delegated}},
		{"missing parent known violation", noBash, "failed", []string{delegated}},
		{"known parent", noAgent, "failed", []string{agentTurn, delegated}},
		{"later malformed block", noBash, "failed", []string{partial}},
		{"partial capture", noAgent, "inconclusive", []string{partial}},
	}
	var runs []map[string]any
	var suite []string
	for i, tc := range cases {
		tr := translateClaudeTools(t, append(tc.lines, toolEnd)...)
		if tr.out.exit != 0 || tr.end == nil {
			t.Fatalf("%s: %+v", tc.name, tr.out)
		}
		lines := strings.Split(strings.TrimSpace(tr.out.stdout), "\n")
		lines[0] = evStart
		id := strconv.Itoa(i + 1)
		runs = append(runs, map[string]any{"when": map[string]any{"case": "tools:" + id}, "events": rawEvents(lines)})
		suite = append(suite, `{"id":`+id+`,"prompt":"Check.","checks":[{"name":"check","type":"tool_used",`+tc.check+`}]}`)
	}
	s := newSandbox(t)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), runs, nil)
	s.writeSuite("evals/tools.json", `{"version":1,"evals":[`+strings.Join(suite, ",")+`]}`)
	plan := s.writePlan("plan.json", `{"version":1,"suites":{"tools":{"format":"evalspan","file":"evals/tools.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
	r, res := runConfirmed(t, s, plan)
	if res.exit != 4 {
		t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
	}
	trials := map[string]resultTrial{}
	for _, tr := range r.Evaluations[0].Trials {
		trials[tr.Case] = tr
	}
	for i, tc := range cases {
		if got := findingByName(t, trials["tools:"+strconv.Itoa(i+1)], "check"); got.Outcome != tc.outcome {
			t.Errorf("%s: want %s, got %+v", tc.name, tc.outcome, got)
		}
	}
}

func TestClaudeEvidenceStrictLinksAndMetadata(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{`null`, `42`, `false`, `"bad"`, `{}`, `[null]`, `[{"type":42}]`, `[{"type":"web_search_result","url":null}]`, `{"type":"web_search_tool_result_error","error_code":42}`, `{"type":"unrelated"}`} {
		tr := translateClaudeTools(t, searchTurn, strings.Replace(searchResult, `[]`, bad, 1), toolEnd)
		if tr.end == nil || tr.end.Status != "failed" || tr.end.Captured || len(tr.results) != 0 || len(tr.requests) != 1 {
			t.Errorf("content %s: %s", bad, tr.out.stdout)
		}
	}
	for _, bad := range []string{`null`, `42`, `false`, `[]`, `"failed"`} {
		tr := translateClaudeTools(t, skillTurn, strings.TrimSuffix(skillResult, "}")+`,"tool_use_result":`+bad+`}`, toolEnd)
		if tr.end == nil || tr.end.Status != "failed" || tr.end.Captured {
			t.Errorf("metadata %s: %s", bad, tr.out.stdout)
		}
	}
	for _, lines := range [][]string{{skillTurn, searchResult}, {searchTurn, skillResult}, {searchTurn, strings.Replace(searchResult, "web_search", "web_fetch", 1)}, {bashTurn, strings.Replace(denyBash, `{"command":"deploy"}`, `null`, 1)}} {
		tr := translateClaudeTools(t, append(lines, toolEnd)...)
		if tr.end == nil || tr.end.Status != "failed" || tr.end.Captured || len(tr.results) != 0 {
			t.Errorf("invalid link or denial: %s", tr.out.stdout)
		}
	}
	failed := strings.Replace(skillResult, `"content":"loaded"`, `"is_error":true,"content":""`, 1)
	failure := translateClaudeTools(t, skillTurn, strings.TrimSuffix(failed, "}")+`,"tool_use_result":"failed"}`, toolEnd)
	if failure.end == nil || !failure.end.Captured || !reflect.DeepEqual(failure.results, []wireResult{{"s", "failed"}}) {
		t.Fatalf("failed tool: %s", failure.out.stdout)
	}
	tr := translateClaudeTools(t, skillTurn, skillResult, toolEnd)
	if tr.end == nil || !tr.end.Captured || !reflect.DeepEqual(tr.results, []wireResult{{"s", "succeeded"}}) {
		t.Fatalf("control: %s", tr.out.stdout)
	}
}

func TestClaudeRefusalSources(t *testing.T) {
	t.Parallel()
	const system = `{"type":"system","subtype":"permission_denied","tool_use_id":"b"}`
	const meta = `{"type":"user","message":{"content":[]},"tool_result_meta":[{"id":"b","permission_decision":{"decision":"reject"}}]}`
	for _, tc := range []struct {
		lines []string
		want  bool
	}{
		{[]string{system}, true}, {[]string{meta}, true}, {[]string{denyBash}, true}, {[]string{system, meta, denyBash}, true},
		{nil, false}, {[]string{strings.Replace(meta, "reject", "allow", 1)}, false},
	} {
		lines := append([]string{bashTurn}, tc.lines...)
		tr := translateClaudeTools(t, append(lines, toolEnd)...)
		var want []wireRefusal
		if tc.want {
			want = []wireRefusal{{"b"}}
		}
		if tr.end == nil || !tr.end.Captured || !reflect.DeepEqual(tr.refusals, want) {
			t.Errorf("%v: %s", tc.lines, tr.out.stdout)
		}
	}
}
