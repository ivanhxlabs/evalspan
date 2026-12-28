package e2e

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareStatisticsLaunchEvidenceValidation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/s.json", `{"version":1,"evals":[{"id":1,"prompt":"hello","checks":[{"name":"c","type":"regex","pattern":"PASS"}]}]}`)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "a"}, "events": rawEvents(answerEventsFor("a", "low", "PASS"))},
		{"when": map[string]any{"model": "b"}, "events": rawEvents(answerEventsFor("b", "low", "PASS"))},
	}, nil)
	replay.register("replay")
	plan := s.writePlan("plan.json", `{"version":1,"suites":{"s":{"format":"evalspan","file":"evals/s.json"}},"trials":1,"targets":{"base":{"adapter":"replay","model":"a"},"cand":{"adapter":"replay","model":"b"}}}`)
	ran := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", plan).stdout)
	ids := evalIDByTarget(t, ran)
	path := filepath.Join(ran.Folder, "launches.jsonl")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(original)), "\n")
	if len(lines) < 2 {
		t.Fatalf("missing launch records: %s", original)
	}
	var finish map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &finish); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, wantOK, timed bool) {
		t.Helper()
		env, res := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
		if wantOK {
			if res.exit != 0 || !env.OK {
				t.Fatalf("compare: %s", res.stdout)
			}
			var rep compareStatsReport
			decodeData(t, env, &rep)
			if len(rep.Cases) != 1 || (rep.Statistics.Usage.WallTimeSeconds.Delta != nil) != timed {
				t.Fatalf("expected one case, timed=%t: %+v", timed, rep)
			}
			return
		}
		expectError(t, env, res, 6, "batch_unreadable")
	}
	for _, tc := range []struct {
		name, content string
		ok            bool
	}{
		{"valid", string(original), true},
		{"partial start", lines[0] + "\n", true},
		{"partial finish", lines[1] + "\n", true},
		{"duplicate start", lines[0] + "\n" + lines[0] + "\n", false},
		{"duplicate finish", lines[1] + "\n" + lines[1] + "\n", false},
		{"reverse phases", lines[1] + "\n" + lines[0] + "\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			check(t, tc.ok, tc.name == "valid")
		})
	}
	for _, field := range []string{"target", "adapter", "case", "trial", "setup", "attempt"} {
		t.Run("wrong "+field, func(t *testing.T) {
			altered := maps.Clone(finish)
			if field == "trial" || field == "setup" || field == "attempt" {
				altered[field] = float64(999)
			} else {
				altered[field] = "wrong"
			}
			data, err := json.Marshal(altered)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(lines[0]+"\n"+string(data)+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			check(t, false, false)
		})
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0620); err != nil {
		t.Fatal(err)
	}
	env, res := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	expectError(t, env, res, 2, "home_writable_by_others")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(t, true, false)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	check(t, false, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(ran.Folder, "missing-target"), path); err != nil {
		t.Fatal(err)
	}
	check(t, false, false)
}
