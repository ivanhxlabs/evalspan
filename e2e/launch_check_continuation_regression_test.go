package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexLaunchCheckFailureContinuesAndHealthyCheckLaunches(t *testing.T) {
	for _, broken := range []bool{true, false} {
		name := "healthy launch check"
		if broken {
			name = "ordinary launch check failure"
		}
		t.Run(name, func(t *testing.T) {
			w, plan := offlineCodex(t, codexSignedInStatus, codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted))
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "runs": 2,`, 1))
			body, err := os.ReadFile(filepath.Join(w.bin, "codex"))
			if err != nil {
				t.Fatal(err)
			}
			check := offlineCodexCheckHandler
			action := `echo check >> "$log/checks"; `
			if broken {
				action += "exit 1; "
			}
			w.writeFile("bin/codex", strings.Replace(string(body), check, `if [ -n "${OPENAI_API_KEY:-}" ]; then `+action+`fi
`+check, 1), 0o700)
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			trials := decodeResult(t, res.stdout).Evaluations[0].Trials
			checks, err := os.ReadFile(filepath.Join(w.bin, "checks"))
			if err != nil {
				t.Fatal(err)
			}
			prompts, err := os.ReadFile(filepath.Join(w.bin, "prompts"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if len(trials) != 2 || strings.Count(string(checks), "check\n") != 2 {
				t.Fatalf("exit %d, checks %q, trials %+v", res.exit, checks, trials)
			}
			if broken {
				if res.exit != 3 || trials[0].Status != "setup error" || trials[1].Status != "setup error" || !strings.Contains(trials[0].Problem, "launch check") || len(prompts) != 0 {
					t.Fatalf("exit %d, prompts %q, trials %+v", res.exit, prompts, trials)
				}
			} else if res.exit != 0 || trials[0].Status != "completed" || trials[1].Status != "completed" || strings.Count(string(prompts), "\n") != 2 {
				t.Fatalf("exit %d, prompts %q, trials %+v", res.exit, prompts, trials)
			}
		})
	}
}
