package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSavedPlanIdentityRejectsUnknownCasesAndChecks(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")

	s.writeFile("identity/case.yaml", `schema_version: "1.1"
name: identity-case
runs: 1
plugins: []
execution:
  prompt: Capital of Veloria?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
    arm: both
  - name: answer-format
    type: regex
    pattern: Port
    arm: with-only
`, 0o600)
	planPath := s.writePlan("identity.json", pluginEvalsPlan("identity/case.yaml"))

	ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if ran.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	if got := replay.runs(); got != 1 {
		t.Fatalf("replay runs = %d, want 1", got)
	}
	var runData struct {
		Batch  string `json:"batch"`
		Folder string `json:"folder"`
	}
	decodeData(t, parseEnvelope(t, ran.commandOutput), &runData)
	resultFile := filepath.Join(runData.Folder, "result.json")
	orig, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}

	tampers := []struct {
		name    string
		replace []string
	}{
		{"case missing from saved plan", []string{`"case": "pe:identity-case"`, `"case": "pe:ghost-case"`}},
		{"check missing from saved plan with flipped arm", []string{`"check": "answer-format",`, `"check": "ghost-check",`, `"arm": "with-only"`, `"arm": "both"`}},
		{"check type differs from saved plan", []string{`"type": "regex",`, `"type": "tool_order",`}},
		{"check category differs from saved plan", []string{`"category": "correctness",`, `"category": "adherence",`}},
	}
	for _, tc := range tampers {
		t.Run(tc.name, func(t *testing.T) {
			tampered := string(orig)
			for i := 0; i < len(tc.replace); i += 2 {
				if !strings.Contains(tampered, tc.replace[i]) {
					t.Fatalf("result.json lacks %q", tc.replace[i])
				}
				tampered = strings.Replace(tampered, tc.replace[i], tc.replace[i+1], 1)
			}
			if err := os.WriteFile(resultFile, []byte(tampered), 0o600); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(resultFile, orig, 0o600); err != nil {
					t.Fatal(err)
				}
			}()
			env, res := s.runJSON("show", runData.Batch)
			if res.exit == 0 {
				t.Fatalf("show accepted the tampered result (exit 0)")
			}
			expectError(t, env, res, 6, "batch_unreadable")
		})
	}

	shownEnv, shownRes := s.runJSON("show", runData.Batch)
	if shownRes.exit != 0 {
		t.Fatalf("control show: exit %d\n%s%s", shownRes.exit, shownRes.stdout, shownRes.stderr)
	}
	var shown struct {
		Evaluations []struct {
			Trials []struct {
				Case     string `json:"case"`
				Findings []struct {
					Check string `json:"check"`
					Arm   string `json:"arm"`
				} `json:"findings"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, shownEnv, &shown)
	trial := shown.Evaluations[0].Trials[0]
	if trial.Case != "pe:identity-case" || len(trial.Findings) != 2 ||
		trial.Findings[0].Check != "names-capital" || trial.Findings[1].Check != "answer-format" || trial.Findings[1].Arm != "with-only" {
		t.Fatalf("control show trial = %+v", trial)
	}
}
