package e2e

import "testing"

func TestAdapterCheckLinkAndResultRegressions(t *testing.T) {
	t.Parallel()
	base := passingCompatRuns()["check:agent-links"].Events
	tests := []struct {
		name, scenario string
		events         []string
		pass           bool
	}{
		{"control", "agent-links", base, true},
		{"multiple linked verifiers", "agent-links", appendCompatEvents(base, compatReq("s2", "caller", "Agent"), compatRes("s2", "succeeded"), compatAgent("a2", "verifier", "s2"), compatReq("r2", "a2", "Read"), compatRes("r2", "succeeded")), true},
		{"wrong agent name", "agent-links", []string{evStart, evSettings, compatReq("s", "caller", "Agent"), compatAgent("a", "other", "s"), compatReq("r", "a", "Read"), compatRes("r", "succeeded"), compatRes("s", "succeeded"), evAnswer, evEnd}, false},
		{"failed spawn", "agent-links", replaceCompatEvent(base, compatRes("req_spawn_1", "succeeded"), compatRes("req_spawn_1", "failed")), false},
		{"refused spawn", "agent-links", appendCompatEvents(base, compatRef("req_spawn_1")), false},
		{"wrong child tool", "agent-links", replaceCompatEvent(base, compatReq("req_child_1", "agent_verifier_1", "Read"), compatReq("req_child_1", "agent_verifier_1", "Bash")), false},
		{"missing second read result", "agent-links", appendCompatEvents(base, compatReq("r2", "agent_verifier_1", "Read")), false},
		{"unexpected incomplete delegated tool", "agent-links", appendCompatEvents(base, compatReq("w2", "agent_verifier_1", "Write")), false},
		{"conflicting bash result first", "tool-bash-allowed", []string{evStart, evSettings, compatReq("r", "caller", "Bash"), compatRes("r", "failed"), compatRes("r", "succeeded"), evAnswer, evEnd}, false},
		{"conflicting bash result last", "tool-bash-allowed", []string{evStart, evSettings, compatReq("r", "caller", "Bash"), compatRes("r", "succeeded"), compatRes("r", "failed"), evAnswer, evEnd}, false},
		{"failed second read", "agent-links", appendCompatEvents(base, compatReq("r2", "agent_verifier_1", "Read"), compatRes("r2", "failed")), false},
		{"refused second read", "agent-links", appendCompatEvents(base, compatReq("r2", "agent_verifier_1", "Read"), compatRes("r2", "succeeded"), compatRef("r2")), false},
		{"unlinked second spawn", "agent-links", appendCompatEvents(base, compatReq("s2", "caller", "Agent"), compatRes("s2", "succeeded")), false},
		{"second verifier without read", "agent-links", appendCompatEvents(base, compatReq("s2", "caller", "Agent"), compatRes("s2", "succeeded"), compatAgent("a2", "verifier", "s2")), false},
		{"contradictory read", "agent-links", appendCompatEvents(base, compatRes("req_child_1", "failed")), false},
		{"duplicate successful result", "tool-bash-allowed", appendCompatEvents(passingCompatRuns()["check:tool-bash-allowed"].Events, compatRes("req_bash_ok", "succeeded")), false},
		{"contradictory refusal result", "recorded-refusals", appendCompatEvents(passingCompatRuns()["check:recorded-refusals"].Events, compatRes("req_ref_1", "succeeded")), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			runs := passingCompatRuns()
			key := "check:" + tc.scenario
			r := runs[key]
			r.Events = tc.events
			runs[key] = r
			replay := s.newScriptedAdapter("replay", validDescribe)
			replay.writeFixture(buildCompatFixture(validDescribe, runs))
			s.register("replay", replay)
			env, res := s.runJSON("adapter", "check", "replay")
			if !env.OK || (tc.pass && res.exit != 0) || (!tc.pass && res.exit != 1) {
				t.Fatalf("exit %d, stdout %s, stderr %s", res.exit, res.stdout, res.stderr)
			}
			var report checkReport
			decodeData(t, env, &report)
			status, reason, _ := report.scenario(t, tc.scenario)
			want := "failed"
			if tc.pass {
				want = "passed"
			}
			if !tc.pass && report.Counts.Failed != 1 {
				t.Errorf("expected one failure, got %v", report.failedIDs())
			}
			if status != want {
				t.Errorf("%s: got %s (%s), want %s", tc.scenario, status, reason, want)
			}
		})
	}
}

func replaceCompatEvent(events []string, old, replacement string) []string {
	out := append([]string(nil), events...)
	for i := range out {
		if out[i] == old {
			out[i] = replacement
		}
	}
	return out
}

func appendCompatEvents(events []string, extra ...string) []string {
	out := append([]string(nil), events[:len(events)-2]...)
	out = append(out, extra...)
	return append(out, events[len(events)-2:]...)
}
