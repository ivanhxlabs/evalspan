package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexWriteDenialOverridesOtherWriteGrants(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		model, allow, deny string
	}{
		{"gpt-5.5", "Edit", "Write"},
		{"gpt-6.2-sol", "Write", "Edit"},
		{"gpt-5.5", "Edit", "MultiEdit"},
		{"gpt-5.5", "MultiEdit", "Edit"},
		{"gpt-5.5", "Edit", ""},
		{"gpt-6.2-sol", "Write", ""},
	} {
		t.Run(tc.model+" allow "+tc.allow+" deny "+tc.deny, func(t *testing.T) {
			t.Parallel()
			turns := `[[{"id":"command","name":"exec_command","input":{"cmd":"(echo shell > shell.txt) 2>/dev/null && echo WRITE_OK || echo WRITE_BLOCKED"}}],[{"id":"patch","name":"apply_patch","input":{"patch":"*** Begin Patch\n*** Add File: patch.txt\n+patch\n*** End Patch\n"}}]]`
			turnFile := filepath.Join(t.TempDir(), "turns.json")
			if err := os.WriteFile(turnFile, []byte(turns), 0o600); err != nil {
				t.Fatal(err)
			}
			w := newCodexCheckWorld(t, "--tool-calls", turnFile)
			plan := w.writePlan("plan.json", strings.Replace(w.planText(), "gpt-veloria-1", tc.model, 1))
			settings := `"allowed_tools":["Bash","` + tc.allow + `"],`
			if tc.deny != "" {
				settings += `"disallowed_tools":["` + tc.deny + `"],`
			}
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7,`+settings, 1))
			var preview struct {
				Pairings []struct {
					ToolsGranted string `json:"toolsGranted"`
				} `json:"pairings"`
			}
			decodeData(t, mustPreview(t, w.sandbox, plan), &preview)
			if got := preview.Pairings[0].ToolsGranted; strings.Contains(got, "read-only") != (tc.deny != "") {
				t.Errorf("unexpected tools granted: %s", got)
			}
			res, trial := w.runBuiltIn(plan)
			if res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			outs := w.codexToolOutputs()
			if tc.deny != "" {
				if !strings.Contains(outs["command"], "WRITE_BLOCKED") || !strings.Contains(outs["patch"], "approval request failed") || string(trial.Created) != `[]` {
					t.Errorf("expected refused writes: outputs=%q, created=%s", outs, trial.Created)
				}
			} else if !strings.Contains(outs["command"], "WRITE_OK") || string(trial.Created) != `["patch.txt","shell.txt"]` {
				t.Errorf("expected both writes: outputs=%q, created=%s", outs, trial.Created)
			}
		})
	}
}

func TestCodexNotebookEditDoesNotGrantPatches(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"NotebookEdit", "Edit"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			turns := filepath.Join(t.TempDir(), "turns.json")
			if err := os.WriteFile(turns, []byte(`[[{"id":"patch","name":"apply_patch","input":{"patch":"*** Begin Patch\n*** Add File: patch.txt\n+patch\n*** End Patch\n"}}]]`), 0o600); err != nil {
				t.Fatal(err)
			}
			w := newCodexCheckWorld(t, "--tool-calls", turns)
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["`+tool+`"],`, 1))
			plan := w.writePlan("plan.json", strings.Replace(w.planText(), "gpt-veloria-1", "gpt-5.5", 1))
			var preview struct {
				Pairings []struct{ ToolsGranted string }
			}
			decodeData(t, mustPreview(t, w.sandbox, plan), &preview)
			unmapped := tool == "NotebookEdit"
			if grant := preview.Pairings[0].ToolsGranted; !strings.Contains(grant, "shell disabled") || strings.Contains(grant, "read-only") != unmapped || strings.Contains(grant, "unmapped tools omitted: NotebookEdit") != unmapped {
				t.Errorf("unexpected grant for %s: %s", tool, grant)
			}
			res, trial := w.runBuiltIn(plan)
			patch := w.codexToolOutputs()["patch"]
			if res.exit != 0 || patch == "" || strings.Contains(patch, "approval request failed") != unmapped || strings.Contains(string(trial.Created), "patch.txt") == unmapped {
				t.Fatalf("%s: exit %d, patch %q, created %s", tool, res.exit, patch, trial.Created)
			}
		})
	}
}

func TestCodexPreviewDistinguishesReadOnlyWorkspaceFromDisabledShell(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, settings, grant string
	}{
		{"read through commands", `"allowed_tools":["Read"]`, "shell commands"},
		{"no shell", `"disallowed_tools":["Bash","Write"]`, "shell disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, codexSignedInStatus, "exit 1")
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7,`+tc.settings+`,`, 1))
			var preview struct {
				Targets []struct {
					Warning      string `json:"warning"`
					ToolsGranted string `json:"toolsGranted"`
				} `json:"targets"`
			}
			decodeData(t, mustPreview(t, w.sandbox, plan), &preview)
			target := preview.Targets[0]
			if !strings.Contains(target.Warning, "no tool allowlist") || strings.Contains(target.Warning, "always run commands") {
				t.Errorf("unexpected shell warning: %s", target.Warning)
			}
			if !strings.Contains(target.ToolsGranted, tc.grant) || !strings.Contains(target.ToolsGranted, "read-only") || !strings.Contains(target.ToolsGranted, "TMPDIR") || strings.Contains(target.ToolsGranted, "writes disabled") {
				t.Errorf("unexpected effective grant: %s", target.ToolsGranted)
			}
			refused := w.runAnswering("n\n", "--json", "1", "run", plan)
			if refused.exit != 5 || !strings.Contains(refused.terminal, target.Warning) || !strings.Contains(refused.terminal, target.ToolsGranted) || countLaunches(t, filepath.Join(w.bin, "prompts")) != 0 {
				t.Errorf("confirmation: exit %d: %s", refused.exit, refused.terminal)
			}
		})
	}
}

func TestCodexReadOnlyShellMustRefuseWorkspaceWriteWithoutPatchTool(t *testing.T) {
	t.Parallel()
	const settings = `"allowed_tools":["Read"]`
	runCodexBrokenSettings(t, []codexBrokenSetting{
		{name: "read-only workspace (control)", settings: settings, filter: `pass`},
		{
			name: "workspace writable", settings: settings, problem: "read-only workspace",
			filter: `i = get_c("permissions.trial=")
args[i] = args[i].replace('extends=":read-only"', 'extends=":workspace"').replace('"."="read"', '"."="write"')`,
		},
	})
}

func TestCodexDisabledShellCannotRunThroughCodeMode(t *testing.T) {
	t.Parallel()
	const settings = `"disallowed_tools":["Bash"]`
	runCodexBrokenSettings(t, []codexBrokenSetting{
		{name: "shell disabled (control)", settings: settings, model: "gpt-6.2-sol", filter: `pass`},
		{
			name: "shell still works", settings: settings, model: "gpt-6.2-sol", problem: "shell_tool was disabled",
			filter: `i = args.index("shell_tool"); del args[i-1:i+1]`,
		},
	})
}
