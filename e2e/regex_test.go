package e2e

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRegexOnTheFinalAnswerMatchesAsJavaScriptDoes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, answer, check, outcome string
	}{
		{"found", "Port Amsel", `"pattern": "Amsel"`, "passed"},
		{"not found", "Lindmark", `"pattern": "Amsel"`, "failed"},
		{"case needs the i flag", "port amsel", `"pattern": "Port Amsel"`, "failed"},
		{"i flag", "port amsel", `"pattern": "Port Amsel", "flags": "i"`, "passed"},
		{"lookbehind", "Port Amsel", `"pattern": "(?<=Port )Amsel"`, "passed"},
		{"lookbehind, other prefix", "Lindmark Amsel", `"pattern": "(?<=Port )Amsel"`, "failed"},
		{"negative lookahead", "Port Amselby", `"pattern": "Amsel(?!by)"`, "failed"},
		{"negative lookahead, other suffix", "Port Amsel.", `"pattern": "Amsel(?!by)"`, "passed"},
		{"not_contains absent", "Lindmark", `"pattern": "Amsel", "match": "not_contains"`, "passed"},
		{"not_contains present", "Port Amsel", `"pattern": "Amsel", "match": "not_contains"`, "failed"},
		{"count exact", "a, a, a", `"pattern": "a", "match": "count:3"`, "passed"},
		{"count one short", "a, a", `"pattern": "a", "match": "count:3"`, "failed"},
		{"count one over", "a, a, a, a", `"pattern": "a", "match": "count:3"`, "failed"},
		{"paired JSON surrogates", "🌋", `"pattern": "^\ud83c\udf0b$"`, "passed"},
		{"escaped backslash then emoji", `\🌋`, `"pattern": "^\\\\🌋$"`, "passed"},
		{"literal replacement character", "�", `"pattern": "�"`, "passed"},
		{"emoji is two units", "🌋", `"pattern": "^..$"`, "passed"},
		{"emoji is not one unit", "🌋", `"pattern": "^.$"`, "failed"},
		{"escaped emoji", "🌋", `"pattern": "^\\🌋$"`, "passed"},
		{"escaped emoji, other emoji", "🌊", `"pattern": "^\\🌋$"`, "failed"},
		{"U+FFFF kept", "a\uffffb", `"pattern": "a\uffffb"`, "passed"},
		{"U+FFFF not dropped", "ab", `"pattern": "a\uffffb"`, "failed"},
		{"dot stops at a newline", "Port\nAmsel", `"pattern": "Port.Amsel"`, "failed"},
		{"s flag", "Port\nAmsel", `"pattern": "Port.Amsel", "flags": "s"`, "passed"},
		{"runaway search is a grader error", strings.Repeat("a", 40) + "b", `"pattern": "^(a+)+$"`, "grader error"},
		{"same pattern, short answer", "aaaa", `"pattern": "^(a+)+$"`, "passed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			replay := s.newReplayAdapter("replay", answerEvents(tc.answer), "", 0)
			replay.register("replay")
			suite := strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, tc.check, 1)
			planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", suite), "replay"))
			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			r := decodeResult(t, res.stdout)
			if got := r.onlyTrial(t).Findings[0]; got.Outcome != tc.outcome {
				t.Errorf("outcome %q (%s), want %q", got.Outcome, got.Reason, tc.outcome)
			}
		})
	}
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
	for _, check := range []string{`"pattern": "Port ("`, `"pattern": "x", "flags": "q"`, `"pattern": "x", "match": "count:many"`, `"pattern": "x", "match": ""`} {
		quoted, _ := json.Marshal(check)
		t.Run(string(quoted), func(t *testing.T) {
			t.Parallel()
			previewError(t, planFor("evals/geo.json", "replay"), strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, check, 1), "case_invalid", "names-capital")
		})
	}
	t.Run("corrected input", func(t *testing.T) {
		t.Parallel()
		previewOK(t, planFor("evals/geo.json", "replay"), strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, `"pattern": "Port \\(", "flags": "i", "match": "count:1"`, 1))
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
