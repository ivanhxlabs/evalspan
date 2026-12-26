package e2e

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestCodexReplayTelemetryLimits(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	raw := s.writeFile("raw/output.jsonl", threadStarted+"\n"+turnCompleted+"\n", 0600)
	replay := func(paths ...string) (int, string, string) {
		t.Helper()
		quoted := make([]string, len(paths))
		for i, p := range paths {
			quoted[i] = strconv.Quote(p)
		}
		req := fmt.Sprintf(`{"contract":1,"harnessVersion":"0.177.4","harnessOutput":%s,"extras":[%s]}`, strconv.Quote(raw), strings.Join(quoted, ","))
		out := s.runWithStdin(req, "adapter-exec", "codex-cli", "translate")
		return out.exit, out.stdout, out.stderr
	}
	t.Run("batch size", func(t *testing.T) {
		const limit = 64 << 20
		const valid = `{"resourceLogs":[]}`
		for _, n := range []int{limit, limit + 1} {
			path := s.writeFile(fmt.Sprintf("size-%d/telemetry-0001.json", n), valid+strings.Repeat(" ", n-len(valid)), 0600)
			exit, stdout, stderr := replay(path)
			if exit != 0 || stderr != "" {
				t.Fatalf("size %d: exit %d stderr %s", n, exit, stderr)
			}
			if n == limit && (!strings.Contains(stdout, `"status":"completed"`) || !strings.Contains(stdout, `"captured":true`)) {
				t.Fatalf("boundary failed: %s", stdout)
			}
			if n > limit && (!strings.Contains(stdout, `"status":"failed"`) || !strings.Contains(stdout, `"captured":false`)) {
				t.Fatalf("oversize accepted: %s", stdout)
			}
		}
	})
	t.Run("start count across batches", func(t *testing.T) {
		const record = `{"attributes":[{"key":"event.name","value":{"stringValue":"codex.conversation_starts"}}]}`
		batch := func(n int) string {
			return `{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + strings.Repeat(record+",", n-1) + record + `]}]}]}`
		}
		first := s.writeFile("count/telemetry-0001.json", batch(65536), 0600)
		second := s.writeFile("count/telemetry-0002.json", batch(1), 0600)
		for _, tc := range []struct {
			paths  []string
			failed bool
		}{{[]string{first}, false}, {[]string{second, first}, true}} {
			exit, stdout, stderr := replay(tc.paths...)
			if exit != 0 || stderr != "" || strings.Contains(stdout, `"status":"completed"`) == tc.failed || strings.Contains(stdout, `"status":"failed"`) != tc.failed || strings.Contains(stdout, `"captured":false`) != tc.failed {
				t.Fatalf("failed=%v exit=%d stdout=%s stderr=%s", tc.failed, exit, stdout, stderr)
			}
		}
	})
}
