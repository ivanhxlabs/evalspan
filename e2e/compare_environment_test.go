package e2e

import (
	"strings"
	"testing"
)

func TestCompareCaseEnvironmentEvidence(t *testing.T) {
	t.Parallel()
	stream := postTelemetry + "\npost '" + startRecord("gpt-veloria-1", "low") + "'\n" + codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
	w, plan := offlineCodex(t, codexSignedInStatus, stream)

	run := func(env string) string {
		t.Helper()
		suite := claudeSuite
		if env != "" {
			suite = strings.Replace(suite, `"id": 7,`, `"id": 7, "env": {"EVAL_REGION": "`+env+`"},`, 1)
		}
		w.writeSuite("evals/geo.json", suite)
		out := w.runAnswering("y\n", "--json", "1", "run", plan)
		if out.exit != 0 {
			t.Fatalf("run: exit %d: %s %s", out.exit, out.stdout, out.stderr)
		}
		r := decodeResult(t, out.stdout)
		if len(r.Evaluations) != 1 {
			t.Fatalf("evaluations: %+v", r.Evaluations)
		}
		return r.Evaluations[0].ID
	}
	base := run("private-env-alpha")
	same := run("private-env-alpha")
	different := run("private-env-beta")
	empty := run("")
	emptyAgain := run("")

	for _, tc := range []struct {
		name, a, b, change string
		compared, excluded int
		unverifiable       bool
	}{
		{"same batch", base, base, "model", 1, 0, false},
		{"no environment", empty, emptyAgain, "model", 1, 0, false},
		{"equal values across batches", base, same, "model", 0, 1, true},
		{"different values across batches", base, different, "model", 0, 1, true},
		{"environment on one side", base, empty, "model", 0, 1, true},
		{"full configuration", base, different, "full-configuration", 1, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, out := w.runJSON("compare", tc.a, tc.b, "--change", tc.change)
			if out.exit != 0 || !env.OK {
				t.Fatalf("compare: exit %d: %s %s", out.exit, out.stdout, out.stderr)
			}
			var report compareReport
			decodeData(t, env, &report)
			if report.Counts.ComparedCases != tc.compared || report.Counts.ExcludedPairs != tc.excluded {
				t.Errorf("counts: %+v", report.Counts)
			}
			hasNote := strings.Contains(strings.Join(report.Unverifiable, " "), "environment values cannot be verified")
			if hasNote != tc.unverifiable {
				t.Errorf("unverifiable: %v", report.Unverifiable)
			}
			if tc.unverifiable && !strings.Contains(strings.Join(report.Disclosures, " "), "environment values cannot be verified") {
				t.Errorf("disclosures: %v", report.Disclosures)
			}
			plain := w.run("compare", tc.a, tc.b, "--change", tc.change)
			if plain.exit != 0 {
				t.Fatalf("plain compare: exit %d: %s %s", plain.exit, plain.stdout, plain.stderr)
			}
			for _, secret := range []string{"private-env-alpha", "private-env-beta"} {
				if strings.Contains(out.stdout+out.stderr+plain.stdout+plain.stderr, secret) {
					t.Error("comparison disclosed an environment value")
				}
			}
		})
	}
}
