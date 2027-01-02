package e2e

import (
	"strings"
	"testing"
)

func TestRegexCreatedPaths(t *testing.T) {
	t.Parallel()
	const check = `{"name":"paths","type":"regex","target":"files","pattern":"^a\\.txt\\nout/z\\.txt$"}`
	const checks = check + `,
		{"name":"count","type":"regex","target":"files","pattern":"\\.txt$","flags":"m","match":"count:2"},
		{"name":"only paths","type":"regex","target":"files","pattern":"Port Amsel|prepared|notes|alias","match":"not_contains"}`
	for _, tc := range []struct {
		name, inputs, outcome string
		extra                 bool
		matches, exit         int
	}{
		{"created", `"files":["fixtures/notes.txt"],`, "passed", false, 2, 0},
		{"edited", `"files":["fixtures/notes.txt","a.txt"],`, "failed", false, 1, 1},
		{"excess", `"files":["fixtures/notes.txt"],`, "failed", true, 3, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, plan := workspaceSetup(t)
			s.writeFile("evals/a.txt", "old", 0o600)
			s.writeFile("evals/setup.sh", "touch prepared.txt\n", 0o600)
			s.writeSuite("evals/geo.json", suiteWith(tc.inputs+`"setup":"setup.sh",`, checks))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			writes := map[string]string{
				"out/z.txt": "Port Amsel", "a.txt": "new", "fixtures/notes.txt": "changed", "link:alias": "a.txt",
			}
			if tc.extra {
				writes["extra.txt"] = "new"
			}
			replay.recordWorkspace(answerEvents("Port Amsel"), writes)
			r, res := runConfirmed(t, s, plan)
			if res.exit != tc.exit {
				t.Fatalf("run: exit %d, want %d\n%s%s", res.exit, tc.exit, res.stdout, res.stderr)
			}
			for _, result := range []runResult{r, s.showResult(r.Batch)} {
				f := result.onlyTrial(t).Findings
				if len(f) != 3 || f[0].Reads != "files" || f[0].Outcome != tc.outcome || f[1].Outcome != tc.outcome || f[2].Outcome != "passed" {
					t.Fatalf("unexpected findings: %+v", f)
				}
				if f[1].Matches == nil || *f[1].Matches != tc.matches {
					t.Errorf("count: %+v, want %d matches", f[1], tc.matches)
				}
			}
		})
	}
	previewError(t, planFor("evals/geo.json", "replay"), suiteWith("", strings.Replace(check, `"target"`, `"actor":"caller","target"`, 1)), "case_invalid", "actor")
}

func TestRegexCreatedPathsEmptyList(t *testing.T) {
	t.Parallel()
	const check = `{"name":"empty","type":"regex","target":"files","pattern":"^$"}`
	for _, tc := range []struct {
		name    string
		writes  map[string]string
		outcome string
		seen    string
		exit    int
	}{
		{"empty", nil, "passed", "files created during the trial (0)", 0},
		{"named none", map[string]string{"none": ""}, "failed", "files created during the trial (1): none", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, plan := workspaceSetup(t)
			replay.recordWorkspace(answerEvents("Port Amsel"), tc.writes)
			s.writeSuite("evals/geo.json", suiteWith("", check))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, res := runConfirmed(t, s, plan)
			if res.exit != tc.exit {
				t.Fatalf("run: exit %d, want %d\n%s%s", res.exit, tc.exit, res.stdout, res.stderr)
			}
			for _, result := range []runResult{r, s.showResult(r.Batch)} {
				f := result.onlyTrial(t).Findings[0]
				if f.Outcome != tc.outcome || f.Seen != tc.seen {
					t.Errorf("got %s, %q; want %s, %q", f.Outcome, f.Seen, tc.outcome, tc.seen)
				}
			}
		})
	}
}

func TestRegexCreatedPathsAbsenceNeedsAList(t *testing.T) {
	t.Parallel()
	const checks = `{"name":"absence","type":"regex","target":"files","pattern":"^draft$","flags":"m","match":"not_contains"}`
	for _, tc := range []struct {
		name    string
		writes  map[string]string
		outcome string
		created string
		exit    int
	}{
		{"empty", nil, "passed", `[]`, 0},
		{"present", map[string]string{"draft": ""}, "failed", `["draft"]`, 1},
		{"unavailable", map[string]string{"unreadable:locked": ""}, "grader error", `null`, 3},
		{"line break in name", map[string]string{"note\ndraft": ""}, "grader error", `["note\ndraft"]`, 3},
		{"carriage return in name", map[string]string{"note\rdraft": ""}, "grader error", `["note\rdraft"]`, 3},
		{"line break in folder", map[string]string{"dir\nname/file.txt": ""}, "grader error", `["dir\nname/file.txt"]`, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, plan := workspaceSetup(t)
			replay.recordWorkspace(answerEvents("Port Amsel"), tc.writes)
			s.writeSuite("evals/geo.json", suiteWith("", checks))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, res := runConfirmed(t, s, plan)
			if res.exit != tc.exit {
				t.Fatalf("run: exit %d, want %d\n%s%s", res.exit, tc.exit, res.stdout, res.stderr)
			}
			for _, result := range []runResult{r, s.showResult(r.Batch)} {
				tr := result.onlyTrial(t)
				if string(tr.Created) != tc.created {
					t.Fatalf("created = %s, want %s", tr.Created, tc.created)
				}
				if f := tr.Findings[0]; f.Outcome != tc.outcome {
					t.Fatalf("got %+v, want %s", f, tc.outcome)
				}
			}
		})
	}
}

func TestPluginEvalsCreatedPathsComparison(t *testing.T) {
	t.Parallel()
	s, replay, plan := workspaceSetup(t)
	s.writePlan("plan.json", pluginEvalsPlan("evals/report"))
	s.writeFile("evals/report/prompt.md", "---\nruns: 1\nplugins: []\n---\nWrite a report.\n", 0o600)
	replay.recordWorkspace(answerEvents("done"), map[string]string{"report.txt": "done"})
	run := func(target, outcome string) string {
		t.Helper()
		s.writeFile("evals/report/graders/report.md", "---\ntype: regex\ntarget: "+target+"\n---\nreport.txt\n", 0o600)
		env, out := s.runJSON("preview", plan)
		var preview struct {
			Cases []struct {
				Checks []struct {
					Target string `json:"target"`
				} `json:"checks"`
			} `json:"cases"`
		}
		decodeData(t, env, &preview)
		if out.exit != 0 || len(preview.Cases) != 1 || len(preview.Cases[0].Checks) != 1 || preview.Cases[0].Checks[0].Target != target {
			t.Fatalf("preview: %s", out.stdout)
		}
		r, _ := runConfirmed(t, s, plan)
		if f := r.onlyTrial(t).Findings[0]; f.Outcome != outcome {
			t.Fatalf("target %s: %+v", target, f)
		}
		return r.Evaluations[0].ID
	}
	base := run("files", "passed")
	for _, tc := range []struct {
		target, outcome string
		compared        int
	}{{"files", "passed", 1}, {"last_message", "failed", 0}} {
		candidate := run(tc.target, tc.outcome)
		env, out := s.runJSON("compare", base, candidate, "--change", "full-configuration")
		if out.exit != 0 {
			t.Fatal(out.stdout)
		}
		var report compareReport
		decodeData(t, env, &report)
		if report.Counts.ComparedChecks != tc.compared || report.Counts.ExcludedPairs != 1-tc.compared {
			t.Errorf("%s: %+v", tc.target, report.Counts)
		}
	}
}
