package e2e

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPiAmbiguousSkillInventoryCannotBecomeEmpty(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	const clean = `{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"},"content":"No skills."}}`
	const ambiguous = `{"type":"message_end","message":{"role":"system","sections":{"preamble":"ok"},"content":[{"type":"text","text":"\u003cavailable_skills\u003ealpha</available_skills>"}]}}`
	const assistant = `{"role":"assistant","provider":"openai","model":"example","stopReason":"stop","content":[{"type":"text","text":"done"}]}`
	translate := func(first, second string) commandOutput {
		t.Helper()
		raw := s.writeFile("pi.jsonl", strings.Join([]string{
			first,
			`{"type":"message_end","message":{"role":"user","content":"hi"}}`,
			`{"type":"message_end","message":` + assistant + `}`,
			second,
			`{"type":"agent_end","messages":[` + assistant + `]}`,
			`{"type":"agent_settled","aborted":false}`,
		}, "\n")+"\n", 0o600)
		return s.runWithStdin(asJSON(map[string]any{"contract": 1, "harnessVersion": "1.12.0", "harnessOutput": raw}), "adapter-exec", "pi", "translate")
	}
	settings := completedSkillSettings(t, translate(clean, clean))
	if settings.Skills == nil || len(settings.Skills) != 0 || settings.Invoked == nil || len(settings.Invoked) != 0 {
		t.Fatalf("consistent empty inventories: %+v", settings)
	}
	const malformed = `{"type":"message_end","message":{"role":"system","sections":{"preamble":"ok"},"content":[{"type":"text","text":4}]}}`
	for _, msg := range []string{ambiguous, strings.Replace(ambiguous, `"sections":{"preamble":"ok"},`, "", 1), malformed} {
		for _, out := range []commandOutput{translate(msg, clean), translate(clean, msg)} {
			if out.exit != 0 || !strings.Contains(out.stdout, `"status":"failed"`) || !strings.Contains(out.stdout, `"captured":false`) || strings.Contains(out.stdout, `"skills":[]`) || strings.Contains(out.stdout, `"invokedSkills":[]`) {
				t.Errorf("conflicting system messages must not prove absence: %+v", out)
			}
		}
	}
}

func TestCodexAmbiguousInventoryCannotVerifySkillAbsence(t *testing.T) {
	t.Parallel()
	const roots = "<skills_instructions>\n### Skill roots\n"
	const system = "- `r0` = `TRIAL_HOME/.codex/skills/.system`\n"
	const workspace = "- `r1` = `WORKSPACE/.agents/skills`\n"
	const available = "### Available skills\n- helper: builtin (file: r0/helper/SKILL.md)\n"
	const end = "### How to use skills\nRead the selected file.\n</skills_instructions>"
	const staged = roots + system + available + "- alpha: staged (file: TRIAL_HOME/.agents/skills/alpha/SKILL.md)\n" + end
	input := func(block string) string {
		return `[{"type":"message","role":"developer","content":[{"type":"input_text","text":` + asJSON(block) + `}]},{"role":"user","content":"Run the launch check."}]`
	}
	for _, tc := range []struct {
		name, baseline string
		inventoryKnown bool
	}{
		{"distinct roots", roots + workspace + system + available + end, true},
		{"unexpected heading hides workspace skill", roots + workspace + system + available + "### More entries\n- alpha: workspace (file: r1/alpha/SKILL.md)\n" + end, false},
		{"duplicate root hides workspace skill", roots + workspace + strings.Replace(system, "r0", "r1", 1) + "### Available skills\n- alpha: workspace (file: r1/alpha/SKILL.md)\n" + end, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkInput := `if [ -d "$HOME/.agents/skills/alpha" ]; then
  input=` + shellQuote(input(staged)) + `
  answer='Port Amsel'
else
  input=` + shellQuote(input(tc.baseline)) + `
  answer='Wrong'
fi
input=$(printf '%s' "$input" | sed "s|TRIAL_HOME|$HOME|g;s|WORKSPACE|$PWD|g")`
			stream := postTelemetry + "post '" + startRecord("gpt-veloria-1", "low") + "'\n" + codexStream(threadStarted) +
				`printf '{"type":"item.completed","item":{"type":"agent_message","text":"%s"}}\n' "$answer"` + "\n" + codexStream(turnCompleted)
			w, _ := offlineCodexWithInput(t, codexSignedInStatus, stream, checkInput)
			w.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
			plan := w.writePlan("compare.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1", "effort": "low", "skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "codex", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
			ran, out := runConfirmed(t, w.sandbox, plan)
			if out.exit != 0 {
				t.Fatalf("run: exit %d\n%s%s", out.exit, out.stdout, out.stderr)
			}
			for _, ev := range ran.Evaluations {
				if ev.Target == "codex-without-alpha" {
					skills := ev.Trials[0].LaunchCheckSkills
					if (skills != nil) != tc.inventoryKnown || skills != nil && len(*skills) != 0 {
						t.Fatalf("only distinct roots may produce an observed empty inventory: %+v", ev)
					}
				}
			}
			ids := evalIDByTarget(t, ran)
			rep, _ := contributionCompare(t, w.sandbox, ids["codex-without-alpha"], ids["codex"], "skill-availability")
			want := "observed skills were not reported"
			if tc.inventoryKnown {
				want = "shell access"
			}
			if rep.Contribution == nil || rep.Contribution.Verified || rep.Counts.Gains != 0 || rep.Counts.Inconclusive != 1 || !strings.Contains(rep.Contribution.InconclusiveReason, want) {
				t.Fatalf("expected %q; got %+v, counts %+v", want, rep.Contribution, rep.Counts)
			}
		})
	}
}

func TestCodexLaunchCheckRequiresReadableInputForSkillEvidence(t *testing.T) {
	t.Parallel()
	const inventory = `{"type":"message","role":"developer","content":"<skills_instructions>\n### Available skills\n</skills_instructions>"}`
	for _, tc := range []struct {
		name, item string
		valid      bool
	}{
		{"readable messages and tool declarations", `{"role":"system","content":"Instructions"},{"role":"user","content":[{"type":"input_text","text":"Run the launch check."}]},{"type":"additional_tools","tools":[]}`, true},
		{"undecodable part beside a second inventory", `{"type":"message","role":"user","content":[{"type":"input_text","text":"<skills_instructions>alpha</skills_instructions>"},{"type":"input_text","text":42}]}`, false},
		{"missing content", `{"type":"message","role":"user"}`, false},
		{"null content", `{"type":"message","role":"user","content":null}`, false},
		{"object content", `{"type":"message","role":"user","content":{"text":"alpha"}}`, false},
		{"empty parts", `{"type":"message","role":"user","content":[]}`, false},
		{"assistant message", `{"type":"message","role":"assistant","content":"alpha"}`, false},
		{"unknown role", `{"type":"message","role":"other","content":"alpha"}`, false},
		{"case variant masks unsupported role", `{"type":"message","role":"other","Role":"user","content":"alpha"}`, false},
		{"missing role", `{"type":"message","content":"alpha"}`, false},
		{"unsupported item", `{"type":"other","role":"user","content":"alpha"}`, false},
		{"code mode tool declaration", `{"type":"additional_tools","id":"setup","role":"developer","tools":[]}`, true},
		{"unsupported tool declaration role", `{"type":"additional_tools","role":"assistant","tools":[]}`, false},
		{"message as tool declaration", `{"type":"additional_tools","tools":[],"role":"user","content":"alpha"}`, false},
		{"unsupported text part", `{"role":"user","content":[{"type":"output_text","text":"alpha"}]}`, false},
		{"untyped text part", `{"role":"user","content":[{"text":"alpha"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stream := codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
			w, plan := offlineCodexWithInput(t, codexSignedInStatus, stream, "input="+shellQuote("["+inventory+","+tc.item+"]"))
			out, trial := w.runBuiltIn(plan)
			launches := countLaunches(t, filepath.Join(w.bin, "prompts"))
			if tc.valid {
				if out.exit != 0 || trial.Status != "completed" || launches != 1 {
					t.Fatalf("valid input: exit %d, trial %+v, prompts %d", out.exit, trial, launches)
				}
			} else if out.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "invalid probe exchange") || launches != 0 {
				t.Fatalf("bad input: exit %d, status %s, problem %q, prompts %d", out.exit, trial.Status, trial.Problem, launches)
			}
		})
	}
}
