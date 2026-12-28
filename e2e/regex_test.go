package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

type jsPatternRow struct {
	name    string
	pattern string
	flags   string
	input   string
	count   int
}

var regexEnginePatternTable = []jsPatternRow{
	{"lookahead", `ship(?= it)`, "", "ship it, ship them", 1},
	{"lookahead", `ship(?= it)`, "", "ship", 0},
	{"negative lookahead", `ship(?! it)`, "i", "ship it, Ship them", 1},
	{"negative lookahead", `ship(?! it)`, "i", "SHIP IT", 0},
	{"lookahead over lines", `^(?=[\s\S]*\bowner\b)(?![\s\S]*\bTODO\b)[\s\S]*$`, "", "a\nowner b\nc", 1},
	{"lookahead over lines", `^(?=[\s\S]*\bowner\b)(?![\s\S]*\bTODO\b)[\s\S]*$`, "", "owner\nTODO", 0},
	{"lookahead over lines", `^(?=[\s\S]*\bowner\b)(?![\s\S]*\bTODO\b)[\s\S]*$`, "", "", 0},
	{"tempered dot", `begin(?:(?!end)[\s\S])*end`, "", "begin a\nb end end", 1},
	{"tempered dot", `begin(?:(?!end)[\s\S])*end`, "", "begin begin end", 1},
	{"tempered dot", `begin(?:(?!end)[\s\S])*end`, "", "begin", 0},
	{"lookbehind", `(?<=v)\d+`, "", "v12 x34 v5", 2},
	{"lookbehind", `(?<=v)\d+`, "", "12", 0},
	{"negative lookbehind", `(?<!\w)cat\b`, "i", "cat concat Cat", 2},
	{"negative lookbehind", `(?<!\w)cat\b`, "i", "éCat", 1},
	{"variable-length lookbehind", `(?<=id:\s*)\w+`, "", "id:   abc id:def", 2},
	{"variable-length lookbehind", `(?<=id:\s*)\w+`, "", "id: \n x", 1},
	{"lookbehind capture order", `(?<=(\d+)(\d+))$`, "", "1053", 1},
	{"lookbehind backreference", `(?<=\1(a))b`, "", "aab ab", 1},
	{"multiline anchors", `^- .+$`, "m", "- a\n- b\r\n- c\u2028- d\n-e", 4},
	{"multiline anchors", `^- .+$`, "m", "- a", 1},
	{"single-line anchors", `^- .+$`, "", "- a\n- b", 0},
	{"single-line anchors", `^- .+$`, "", "- a", 1},
	{"single-line anchors", `^- .+$`, "", "- a\n", 0},
	{"dollar at final newline", `done$`, "", "done\n", 0},
	{"dollar at final newline", `done$`, "", "done", 1},
	{"empty multiline", `^$`, "m", "\n\na\n", 3},
	{"empty multiline", `^$`, "m", "", 1},
	{"empty multiline", `^$`, "m", "a", 0},
	{"i flag", `straße|readme`, "i", "STRASSE README ReadMe STRAßE", 3},
	{"i flag legacy folding", `[a-z]+`, "i", "Kelvin K ſ ı İ", 2},
	{"mi flags", `^status: ok$`, "mi", "Status: OK\nSTATUS: ok\nstatus: ok.", 2},
	{"exact count", `\bitem\b`, "", "item item\nitem items", 3},
	{"exact count", `\bitem\b`, "", "items", 0},
	{"empty-match count", `x*`, "", "axxb", 4},
	{"empty-match count", `x*`, "", "", 1},
	{"empty-match count", `x*`, "", "😀", 3},
	{"astral, dot", `^.$`, "", "😀", 0},
	{"astral, dot", `^.$`, "", "é", 1},
	{"astral, dot", `^.$`, "", "\u2028", 0},
	{"astral, dot", `^.$`, "", "a", 1},
	{"astral, count dot", `.`, "", "a😀b", 4},
	{"astral class", `[^a]`, "", "a😀", 2},
	{"astral literal", `😀+`, "", "a😀😀b", 2},
	{"astral literal", `😀+`, "", "😀", 1},
	{"astral literal in class", `[😀x]`, "", "😀x😁", 4},
	{"astral lookbehind", `(?<=✅ |🚀 )\w+`, "", "🚀 go ✅ ok ❌ no", 2},
	{"U+FFFF literal", "^[^\uffff]+\uffff", "", "ab\uffffc", 1},
	{"U+FFFF literal", "^[^\uffff]+\uffff", "", "ab", 0},
	{"U+FFFF literal", "^[^\uffff]+\uffff", "", "\uffff", 0},
	{"U+FFFF in class", "[\uffff-]x", "", "\uffffx -x ax", 2},
	{"U+FFFF escape", `\uFFFF`, "", "a\uffffb", 1},
	{"whitespace set", `\s`, "", "\ufeff\u00a0\u0085\u1680\u180e\u2003\u3000\v", 6},
	{"ASCII word and digit", `\w+|\d`, "", "naïve ٣ _1", 3},
	{"word boundary non-ASCII", `\bn`, "", "én n", 2},
	{"named group and \\k", `(?<q>["']).*?\k<q>`, "", `say "it's" 'x'`, 2},
	{"named group and \\k", `(?<q>["']).*?\k<q>`, "", `"`, 0},
	{"numbered backreference", `(\w)\1`, "", "aabbcd", 2},
	{"numbered backreference", `(\w)\1`, "", "abc", 0},
	{"backreference to unset group", `(?:(a)|b)\1`, "", "b", 1},
	{"backreference to unset group", `(?:(a)|b)\1`, "", "aa", 1},
	{"backreference to unset group", `(?:(a)|b)\1`, "", "a", 0},
	{"capture reset in loop", `(?:(a)|(b))+\1$`, "", "ab", 1},
	{"capture reset in loop", `(?:(a)|(b))+\1$`, "", "aba", 0},
	{"Annex B identity escapes", `\-\_\#\"\/\:`, "", `-_#"/:`, 1},
	{"Annex B brace literal", `a{,2}|{x}`, "", `a{,2} {x}`, 2},
	{"Annex B octal", `\101`, "", "A", 1},
	{"Annex B octal", `\101`, "", "101", 0},
	{"class with escapes", `[\w.\-\]]+`, "", "a-b.c]d e", 2},
	{"empty class", `a[]|b[^]`, "", "a b\n", 1},
	{"unicode escape, CJK and dash", `[\u2013\u2014—]|日本`, "", "a–b—c 日本", 3},
	{"lazy and greedy", `<.+?>|\[.+\]`, "", "<a><b> [x][y]", 3},
	{"escaped JSON", `"cmd":"(?:[^"\\]|\\.)*deploy`, "", `{"cmd":"echo \"x\" deploy"}`, 1},
	{"escaped JSON", `"cmd":"(?:[^"\\]|\\.)*deploy`, "", `{"cmd":"a","x":"deploy"}`, 0},
	{"ordered trace lines", `"tool":"A"[^\n]*\n(?:(?!"tool":"B")[\s\S])*"tool":"C"`, "", "{\"tool\":\"A\"}\n{\"tool\":\"X\"}\n{\"tool\":\"C\"}", 1},
	{"ordered trace lines", `"tool":"A"[^\n]*\n(?:(?!"tool":"B")[\s\S])*"tool":"C"`, "", "{\"tool\":\"A\"}\n{\"tool\":\"B\"}\n{\"tool\":\"C\"}", 0},
	{"nested quantifier, benign", `^(?:[a-z]+-?)+$`, "", "a-b-c", 1},
	{"nested quantifier, benign", `^(?:[a-z]+-?)+$`, "", "a--b", 0},
	{"CRLF", `a$\r?\n?b`, "m", "a\r\nb", 1},
	{"CRLF", `a$\r?\n?b`, "m", "a\nb", 1},
}

func TestRegexMatchesRegexEngineExperimentTableAsJavaScriptDoes(t *testing.T) {
	t.Parallel()
	type suiteCheck struct {
		Name    string `json:"name"`
		Type    string `json:"type"`
		Pattern string `json:"pattern"`
		Flags   string `json:"flags,omitempty"`
		Match   string `json:"match"`
	}
	type suiteCase struct {
		ID     int          `json:"id"`
		Name   string       `json:"name"`
		Prompt string       `json:"prompt"`
		Checks []suiteCheck `json:"checks"`
	}
	var evals []suiteCase
	var runs []map[string]any
	for i, row := range regexEnginePatternTable {
		id := i + 1
		checks := []suiteCheck{
			{Name: "exact", Type: "regex", Pattern: row.pattern, Flags: row.flags, Match: fmt.Sprintf("count:%d", row.count)},
			{Name: "over", Type: "regex", Pattern: row.pattern, Flags: row.flags, Match: fmt.Sprintf("count:%d", row.count+1)},
			{Name: "contains", Type: "regex", Pattern: row.pattern, Flags: row.flags, Match: "contains"},
			{Name: "not-contains", Type: "regex", Pattern: row.pattern, Flags: row.flags, Match: "not_contains"},
		}
		if row.count > 0 {
			checks = append(checks, suiteCheck{Name: "under", Type: "regex", Pattern: row.pattern, Flags: row.flags, Match: fmt.Sprintf("count:%d", row.count-1)})
		}
		evals = append(evals, suiteCase{
			ID:     id,
			Name:   row.name,
			Prompt: fmt.Sprintf("Pattern row %d", id),
			Checks: checks,
		})
		runs = append(runs, map[string]any{
			"when":          map[string]any{"case": fmt.Sprintf("js:%d", id)},
			"events":        rawEvents(answerEvents(row.input)),
			"harnessOutput": "",
			"exit":          0,
		})
	}
	suiteJSON, err := json.Marshal(map[string]any{"version": 1, "evals": evals})
	if err != nil {
		t.Fatal(err)
	}
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns(runs, nil)
	replay.register("replay")
	plan := `{"version":1,"suites":{"js":{"format":"evalspan","file":"evals/js.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`
	planPath := s.writePlan("plan.json", plan)
	s.writeSuite("evals/js.json", string(suiteJSON))

	r, res := runConfirmedWithin(t, s, planPath, 3*time.Minute)
	if res.exit != 1 {
		t.Fatalf("exit = %d, want 1\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	if len(r.Evaluations) != 1 {
		t.Fatalf("got %d evaluations, want 1", len(r.Evaluations))
	}
	trials := make(map[string]resultTrial)
	for _, trial := range r.Evaluations[0].Trials {
		if _, exists := trials[trial.Case]; exists {
			t.Fatalf("duplicate trial for %s", trial.Case)
		}
		trials[trial.Case] = trial
	}
	if len(trials) != len(evals) {
		t.Fatalf("got %d trials, want %d", len(trials), len(evals))
	}
	for i, row := range regexEnginePatternTable {
		id := fmt.Sprintf("js:%d", evals[i].ID)
		trial, ok := trials[id]
		if !ok {
			t.Fatalf("missing trial for %s", id)
		}
		if trial.Answer == nil || *trial.Answer != row.input {
			t.Fatalf("%s: expected replay answer %q", id, row.input)
		}
		byName := map[string]resultFinding{}
		for _, f := range trial.Findings {
			byName[f.Check] = f
		}
		expectFinding := func(checkName, wantOutcome string, wantMatches *int) {
			t.Helper()
			f, ok := byName[checkName]
			if !ok {
				t.Errorf("row %d (%s): missing check %q", i+1, row.name, checkName)
				return
			}
			if f.Outcome != wantOutcome {
				t.Errorf("row %d (%s, /%s/%s on %q) %s: outcome %q (%s), want %q", i+1, row.name, row.pattern, row.flags, row.input, checkName, f.Outcome, f.Reason, wantOutcome)
			}
			if wantMatches == nil && f.Matches != nil {
				t.Errorf("%s (%s) %s: unexpected match count %d", id, row.name, checkName, *f.Matches)
			}
			if wantMatches != nil && (f.Matches == nil || *f.Matches != *wantMatches) {
				t.Errorf("%s (%s) %s: finding %+v, want %d matches", id, row.name, checkName, f, *wantMatches)
			}
		}
		n := row.count
		expectFinding("exact", "passed", &n)
		expectFinding("over", "failed", &n)
		if row.count > 0 {
			expectFinding("under", "failed", &n)
			expectFinding("contains", "passed", nil)
			expectFinding("not-contains", "failed", &n)
		} else {
			expectFinding("contains", "failed", &n)
			expectFinding("not-contains", "passed", &n)
		}
	}
	if r.Counts["graderErrors"] != 0 || r.Counts["inconclusive"] != 0 {
		t.Errorf("unexpected errors in counts: %+v", r.Counts)
	}
	shownCount := 0
	cursor := ""
	for {
		args := []string{"show", r.Batch}
		if cursor != "" {
			args = append(args, "--cursor", cursor)
		}
		showEnv, showRes := s.runJSON(args...)
		if showRes.exit != 0 || !showEnv.OK {
			t.Fatalf("show %s: exit %d, ok %v\n%s", r.Batch, showRes.exit, showEnv.OK, showRes.stdout)
		}
		page := decodePage(t, showEnv)
		var sr runResult
		decodeData(t, showEnv, &sr)
		if sr.Batch != r.Batch || sr.Outcome != r.Outcome || sr.ExitCode != r.ExitCode || sr.Counts["checks"] != r.Counts["checks"] {
			t.Fatalf("show %s summary differs from run: %+v vs %+v", r.Batch, sr.Counts, r.Counts)
		}
		for _, ev := range sr.Evaluations {
			for _, tr := range ev.Trials {
				shownCount += len(tr.Findings)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if shownCount != r.Counts["checks"] {
		t.Fatalf("show %s paged %d findings, want %d", r.Batch, shownCount, r.Counts["checks"])
	}
}

func TestRegexOnTheFinalAnswerMatchesAsJavaScriptDoes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, answer, check, outcome string
		exit                         int
	}{
		{"found", "Port Amsel", `"pattern": "Amsel"`, "passed", 0},
		{"not found", "Lindmark", `"pattern": "Amsel"`, "failed", 1},
		{"explicit contains found", "Port Amsel", `"pattern": "Amsel", "match": "contains"`, "passed", 0},
		{"explicit contains not found", "Lindmark", `"pattern": "Amsel", "match": "contains"`, "failed", 1},
		{"explicit last_message target", "Port Amsel", `"pattern": "Amsel", "target": "last_message"`, "passed", 0},
		{"case needs the i flag", "port amsel", `"pattern": "Port Amsel"`, "failed", 1},
		{"i flag", "port amsel", `"pattern": "Port Amsel", "flags": "i"`, "passed", 0},
		{"g flag with contains", "Port Amsel", `"pattern": "Amsel", "flags": "g"`, "passed", 0},
		{"g flag with count", "a, a, a", `"pattern": "a", "flags": "g", "match": "count:3"`, "passed", 0},
		{"g flag with count mismatch", "a, a", `"pattern": "a", "flags": "g", "match": "count:3"`, "failed", 1},
		{"lookbehind", "Port Amsel", `"pattern": "(?<=Port )Amsel"`, "passed", 0},
		{"lookbehind, other prefix", "Lindmark Amsel", `"pattern": "(?<=Port )Amsel"`, "failed", 1},
		{"negative lookahead", "Port Amselby", `"pattern": "Amsel(?!by)"`, "failed", 1},
		{"negative lookahead, other suffix", "Port Amsel.", `"pattern": "Amsel(?!by)"`, "passed", 0},
		{"not_contains absent", "Lindmark", `"pattern": "Amsel", "match": "not_contains"`, "passed", 0},
		{"not_contains present", "Port Amsel", `"pattern": "Amsel", "match": "not_contains"`, "failed", 1},
		{"count zero absent", "Lindmark", `"pattern": "Amsel", "match": "count:0"`, "passed", 0},
		{"count zero present", "Port Amsel", `"pattern": "Amsel", "match": "count:0"`, "failed", 1},
		{"count exact", "a, a, a", `"pattern": "a", "match": "count:3"`, "passed", 0},
		{"count one short", "a, a", `"pattern": "a", "match": "count:3"`, "failed", 1},
		{"count one over", "a, a, a, a", `"pattern": "a", "match": "count:3"`, "failed", 1},
		{"empty pattern on ASCII", "ab", `"pattern": "", "match": "count:3"`, "passed", 0},
		{"empty pattern on ASCII one short", "ab", `"pattern": "", "match": "count:2"`, "failed", 1},
		{"empty pattern on emoji uses UTF-16", "😀", `"pattern": "", "match": "count:3"`, "passed", 0},
		{"surrogate code-unit escape matches emoji", "😀", `"pattern": "\\uD83D"`, "passed", 0},
		{"surrogate code-unit escape misses ASCII", "a", `"pattern": "\\uD83D"`, "failed", 1},
		{"paired JSON surrogates", "🌋", `"pattern": "^\ud83c\udf0b$"`, "passed", 0},
		{"escaped backslash then emoji", `\🌋`, `"pattern": "^\\\\🌋$"`, "passed", 0},
		{"literal replacement character", "\ufffd", `"pattern": "\ufffd"`, "passed", 0},
		{"emoji is two units", "🌋", `"pattern": "^..$"`, "passed", 0},
		{"emoji is not one unit", "🌋", `"pattern": "^.$"`, "failed", 1},
		{"escaped emoji", "🌋", `"pattern": "^\\🌋$"`, "passed", 0},
		{"escaped emoji, other emoji", "🌊", `"pattern": "^\\🌋$"`, "failed", 1},
		{"U+FFFF kept", "a\uffffb", `"pattern": "a\uffffb"`, "passed", 0},
		{"U+FFFF not dropped", "ab", `"pattern": "a\uffffb"`, "failed", 1},
		{"dot stops at LF", "Port\nAmsel", `"pattern": "Port.Amsel"`, "failed", 1},
		{"s flag crosses LF", "Port\nAmsel", `"pattern": "Port.Amsel", "flags": "s"`, "passed", 0},
		{"dot stops at CR", "Port\rAmsel", `"pattern": "Port.Amsel"`, "failed", 1},
		{"s flag crosses CR", "Port\rAmsel", `"pattern": "Port.Amsel", "flags": "s"`, "passed", 0},
		{"dot stops at U+2028", "Port\u2028Amsel", `"pattern": "Port.Amsel"`, "failed", 1},
		{"s flag crosses U+2028", "Port\u2028Amsel", `"pattern": "Port.Amsel", "flags": "s"`, "passed", 0},
		{"dot stops at U+2029", "Port\u2029Amsel", `"pattern": "Port.Amsel"`, "failed", 1},
		{"s flag crosses U+2029", "Port\u2029Amsel", `"pattern": "Port.Amsel", "flags": "s"`, "passed", 0},
		{"multiline matches after lone CR", "Port\rAmsel", `"pattern": "^Amsel$", "flags": "m"`, "passed", 0},
		{"single-line ignores lone CR", "Port\rAmsel", `"pattern": "^Amsel$"`, "failed", 1},
		{"multiline matches after U+2029", "Port\u2029Amsel", `"pattern": "^Amsel$", "flags": "m"`, "passed", 0},
		{"single-line ignores U+2029", "Port\u2029Amsel", `"pattern": "^Amsel$"`, "failed", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r, res := runRegexCheck(t, tc.answer, tc.check)
			if res.exit != tc.exit {
				t.Errorf("exit = %d, want %d\nstdout: %s\nstderr: %s", res.exit, tc.exit, res.stdout, res.stderr)
			}
			if r.ExitCode != tc.exit {
				t.Errorf("result exitCode = %d, want %d", r.ExitCode, tc.exit)
			}
			if got := r.onlyTrial(t).Findings[0]; got.Outcome != tc.outcome {
				t.Errorf("outcome %q (%s), want %q", got.Outcome, got.Reason, tc.outcome)
			}
		})
	}
}

func regexPlan(t *testing.T, answer, check string) (*sandbox, string) {
	t.Helper()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents(answer), "", 0)
	replay.register("replay")
	suite := strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, check, 1)
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", suite), "replay"))
	return s, planPath
}

func runRegexCheck(t *testing.T, answer, check string) (runResult, confirmedOutput) {
	t.Helper()
	s, planPath := regexPlan(t, answer, check)
	return runConfirmed(t, s, planPath)
}

func expectRegexGraderError(t *testing.T, r runResult, res confirmedOutput) {
	t.Helper()
	if res.exit != 3 || r.ExitCode != 3 || r.Outcome != "incomplete" {
		t.Fatalf("exit %d / exitCode %d / outcome %q; want 3 / 3 / incomplete", res.exit, r.ExitCode, r.Outcome)
	}
	if r.Counts["graderErrors"] != 1 || r.Counts["failed"] != 0 || r.Counts["passed"] != 0 {
		t.Errorf("counts = %+v, want 1 graderError and 0 passed/failed", r.Counts)
	}
	trial := r.onlyTrial(t)
	if trial.Status != "completed" || len(trial.Findings) != 1 {
		t.Fatalf("trial status %q with %d findings, want completed with one finding", trial.Status, len(trial.Findings))
	}
	f := trial.Findings[0]
	if f.Check != "names-capital" || f.Outcome != "grader error" || f.Matches != nil {
		t.Errorf("finding = %+v, want names-capital grader error without a match count", f)
	}
}

func TestRegexTotalTimeLimitIsTenSecondsAcrossSearches(t *testing.T) {
	t.Parallel()
	checkTimeout := func(t *testing.T, answer, check string) {
		t.Helper()
		s, planPath := regexPlan(t, answer, check)
		start := time.Now()
		r, res := runConfirmed(t, s, planPath)
		elapsed := time.Since(start)
		expectRegexGraderError(t, r, res)
		if elapsed < 9*time.Second || elapsed >= 25*time.Second {
			t.Errorf("run took %v; expected one 10s matching budget plus CLI and adapter overhead", elapsed)
		}
		showEnv, showRes := s.runJSON("show", r.Batch)
		if showRes.exit != 0 || !showEnv.OK || string(showEnv.Data) != string(r.rawData) {
			t.Errorf("show --json 1: exit %d, ok %v, data differs from run", showRes.exit, showEnv.OK)
		}
		plain := s.run("show", r.Batch)
		if plain.exit != 0 || !strings.Contains(plain.stdout, "GRADER ERROR") || !strings.Contains(plain.stdout, "incomplete") {
			t.Errorf("plain show: exit %d\n%s", plain.exit, plain.stdout)
		}
	}

	for _, match := range []string{"contains", "not_contains", "count:0"} {
		t.Run("single runaway search with "+match, func(t *testing.T) {
			t.Parallel()
			check := fmt.Sprintf(`"pattern": "^(a+)+$", "match": %q`, match)
			checkTimeout(t, strings.Repeat("a", 40)+"b", check)
		})
	}

	t.Run("same single-search pattern finishes on short answer", func(t *testing.T) {
		t.Parallel()
		r, res := runRegexCheck(t, "aaaa", `"pattern": "^(a+)+$"`)
		if res.exit != 0 || r.onlyTrial(t).Findings[0].Outcome != "passed" {
			t.Errorf("exit %d, finding %+v, want passed", res.exit, r.onlyTrial(t).Findings[0])
		}
		r2, res2 := runRegexCheck(t, "aaaa", `"pattern": "^(a+)+$", "match": "not_contains"`)
		if res2.exit != 1 || r2.onlyTrial(t).Findings[0].Outcome != "failed" {
			t.Errorf("not_contains control: exit %d, finding %+v, want failed", res2.exit, r2.onlyTrial(t).Findings[0])
		}
	})

	slowLine := strings.Repeat("a", 16) + "!z"
	const lineCheck = `"pattern": "^(?:(a+)+b|.*z)$", "flags": "m", "match": "count:%d"`
	t.Run("one search under the 10-second limit passes", func(t *testing.T) {
		t.Parallel()
		r, res := runRegexCheck(t, slowLine, fmt.Sprintf(lineCheck, 1))
		f := r.onlyTrial(t).Findings[0]
		if res.exit != 0 || f.Outcome != "passed" || f.Matches == nil || *f.Matches != 1 {
			t.Errorf("exit %d, finding %+v, want passed with 1 match", res.exit, f)
		}
	})

	t.Run("many searches share one 10-second budget", func(t *testing.T) {
		t.Parallel()
		const lines = 8192
		answer := strings.Repeat(slowLine+"\n", lines-1) + slowLine
		checkTimeout(t, answer, fmt.Sprintf(lineCheck, lines))
	})
}

func TestRegexBacktrackingLimitIsTenMillion(t *testing.T) {
	t.Parallel()
	t.Run("over 100k default but under 10M passes", func(t *testing.T) {
		t.Parallel()
		r, res := runRegexCheck(t, strings.Repeat("a", 200_000)+"c", `"pattern": "^(((((a)))))+c$"`)
		if res.exit != 0 || r.onlyTrial(t).Findings[0].Outcome != "passed" {
			t.Errorf("exit %d, finding %+v, want passed", res.exit, r.onlyTrial(t).Findings[0])
		}
	})

	t.Run("over 10M backtracking limit is a grader error with exit 3", func(t *testing.T) {
		t.Parallel()
		s, planPath := regexPlan(t, strings.Repeat("a", 500_000)+"c", `"pattern": "^(((((a)))))+c$"`)
		start := time.Now()
		r, res := runConfirmed(t, s, planPath)
		if elapsed := time.Since(start); elapsed >= 10*time.Second {
			t.Errorf("run took %v; cannot distinguish the stack limit from a timeout", elapsed)
		}
		expectRegexGraderError(t, r, res)
		s.showMatchesRun(r, res, planPath)
	})

	t.Run("not_contains over 10M is a grader error, never no match", func(t *testing.T) {
		t.Parallel()
		r, res := runRegexCheck(t, strings.Repeat("a", 500_000)+"!", `"pattern": "^(((((a)))))+c$", "match": "not_contains"`)
		expectRegexGraderError(t, r, res)
		ctrl, ctrlRes := runRegexCheck(t, strings.Repeat("a", 200_000)+"!", `"pattern": "^(((((a)))))+c$", "match": "not_contains"`)
		if ctrlRes.exit != 0 || ctrl.onlyTrial(t).Findings[0].Outcome != "passed" {
			t.Errorf("control: exit %d, finding %+v, want passed", ctrlRes.exit, ctrl.onlyTrial(t).Findings[0])
		}
	})
}

func TestUnpairedJSONSurrogatesCannotBecomeReplacementCharacters(t *testing.T) {
	t.Parallel()
	for _, escape := range []string{`\ud800`, `\udfff`, `\uD800\u0041`} {
		previewError(t, planFor("evals/geo.json", "replay"), strings.Replace(oneCaseSuite, "Port Amsel", escape, 1), "case_invalid", "unpaired UTF-16")
	}
	previewOK(t, planFor("evals/geo.json", "replay"), strings.Replace(oneCaseSuite, "Port Amsel", `\ud83c\udf0b`, 1))
}

func TestAnInvalidPatternIsAnInvalidCase(t *testing.T) {
	t.Parallel()
	invalidChecks := []string{
		`"pattern": "Port ("`,
		`"pattern": "[😀-😁]"`,
		`"pattern": "\\"`,
		`"pattern": "*"`,
		`"pattern": "x", "flags": "u"`,
		`"pattern": "x", "flags": "iu"`,
		`"pattern": "x", "flags": "y"`,
		`"pattern": "x", "flags": "v"`,
		`"pattern": "x", "flags": "d"`,
		`"pattern": "x", "flags": "q"`,
		`"pattern": "x", "flags": "ii"`,
		`"pattern": "x", "flags": "gg"`,
		`"pattern": "x", "match": "count:many"`,
		`"pattern": "x", "match": "count:-1"`,
		`"pattern": "x", "match": "count:01"`,
		`"pattern": "x", "match": "count:+1"`,
		`"pattern": "x", "match": "found"`,
		`"pattern": "x", "match": ""`,
	}
	for _, check := range invalidChecks {
		quoted, _ := json.Marshal(check)
		t.Run(string(quoted), func(t *testing.T) {
			t.Parallel()
			previewError(t, planFor("evals/geo.json", "replay"), strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, check, 1), "case_invalid", "names-capital")
		})
	}
	t.Run("run refuses invalid pattern and u flag without launching", func(t *testing.T) {
		t.Parallel()
		for _, check := range []string{`"pattern": "Port ("`, `"pattern": "x", "flags": "u"`} {
			s := newSandbox(t)
			replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
			replay.register("replay")
			s.writeSuite("evals/geo.json", strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, check, 1))
			planPath := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			env := parseEnvelope(t, res.commandOutput)
			expectError(t, env, res.commandOutput, 2, "case_invalid")
			if !strings.Contains(env.Error.Message, "names-capital") {
				t.Errorf("message %q doesn't name the check", env.Error.Message)
			}
			if replay.runs() != 0 {
				t.Errorf("adapter ran %d times on invalid plan", replay.runs())
			}
		}
	})
	t.Run("corrected input", func(t *testing.T) {
		t.Parallel()
		previewOK(t, planFor("evals/geo.json", "replay"), strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, `"pattern": "Port \\(", "flags": "imsg", "match": "count:1"`, 1))
	})
}

func TestAnInvalidPatternIsNamedNotQuoted(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeSuite("evals/geo.json", strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, `"pattern": "SECRET-ANSWER-42 ("`, 1))
	env, res := s.runJSON("preview", s.writePlan("plan.json", planFor("evals/geo.json", "replay")))
	expectError(t, env, res, 2, "case_invalid")
	if strings.Contains(res.stdout+res.stderr, "SECRET-ANSWER-42") {
		t.Errorf("the case's pattern reached the output: %s", res.stdout)
	}
	if !strings.Contains(env.Error.Message, "names-capital") || !strings.Contains(env.Error.Message, "pattern") {
		t.Errorf("message %q doesn't name the check and field", env.Error.Message)
	}
}
