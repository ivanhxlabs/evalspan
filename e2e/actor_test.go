package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

type recordedAgent struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName"`
	Path            string   `json:"path"`
	Allow           []string `json:"allow"`
	SHA256          string   `json:"sha256"`
	Content         string   `json:"content"`
}

type agentFilterPreview struct {
	Cases []struct {
		Case string `json:"case"`
	} `json:"cases"`
	Targets []struct {
		Name string `json:"name"`
	} `json:"targets"`
	Launches struct {
		Trials int `json:"trials"`
	} `json:"launches"`
}

func readRecordedAgents(t *testing.T, path string) []recordedAgent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read recorded agents %s: %v", path, err)
	}
	var out []recordedAgent
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode recorded agents: %v\n%s", err, data)
	}
	return out
}

func TestPlanAgentsDefinitionAllowPinAndRecheck(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "---\nname: verifier\n---\nVerify changes without running shell commands.\n", 0o600)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	recordedPath := filepath.Join(s.dir, "recorded-agents.json")
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setRunWith(answerEvents("The capital of Veloria is Port Amsel."), map[string]any{
		"harnessOutput":  "ok",
		"recordAgentsTo": recordedPath,
	})
	replay.register("replay")

	basePlan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {
    "agents": {
      "verifier": {"definition": "agents/verifier.md", "allow": ["Read", "Grep"]}
    }
  },
  "targets": {
    "main": {"adapter": "replay", "model": "replay-model-1"}
  }
}`)
	env, res := s.runJSON("preview", basePlan)
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Targets []struct {
			Name    string            `json:"name"`
			Sources map[string]string `json:"sources"`
			Agents  []struct {
				Name         string   `json:"name"`
				Definition   string   `json:"definition"`
				Allow        []string `json:"allow"`
				SHA256       string   `json:"sha256"`
				PinnedSHA256 string   `json:"pinnedSha256"`
			} `json:"agents"`
		} `json:"targets"`
		Blockers []any `json:"blockers"`
	}
	decodeData(t, env, &p)
	if len(p.Blockers) != 0 || len(p.Targets) != 1 || len(p.Targets[0].Agents) != 1 {
		t.Fatalf("unexpected preview: %+v", p)
	}
	ag := p.Targets[0].Agents[0]
	if ag.Name != "verifier" || ag.Definition != "agents/verifier.md" ||
		!slices.Equal(ag.Allow, []string{"Read", "Grep"}) || len(ag.SHA256) != 64 ||
		p.Targets[0].Sources["agents"] != "defaults" {
		t.Fatalf("agent preview = %+v, sources = %+v", ag, p.Targets[0].Sources)
	}

	plainPreview := s.run("preview", basePlan)
	for _, want := range []string{"agent verifier (agents/verifier.md)", "allow: Read, Grep", "sha256: " + ag.SHA256} {
		if !strings.Contains(plainPreview.stdout, want) {
			t.Errorf("plain preview missing %q:\n%s", want, plainPreview.stdout)
		}
	}

	pinnedPlan := s.writePlan("pinned.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {
    "main": {
      "adapter": "replay",
      "model": "replay-model-1",
      "agents": {
        "verifier": {"definition": "agents/verifier.md", "allow": ["Read", "Grep"], "sha256": "`+ag.SHA256+`"}
      }
    }
  }
}`)
	ran := s.runAnswering("y\n", "--json", "1", "run", pinnedPlan)
	if ran.exit != 0 {
		t.Fatalf("pinned run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	r := decodeResult(t, ran.stdout)
	if r.Outcome != "passed" || replay.runs() != 1 {
		t.Fatalf("outcome=%q runs=%d", r.Outcome, replay.runs())
	}
	got := readRecordedAgents(t, recordedPath)
	if len(got) != 1 || got[0].Name != "verifier" || got[0].SHA256 != ag.SHA256 ||
		!slices.Equal(got[0].Allow, []string{"Read", "Grep"}) || !strings.Contains(got[0].Content, "Verify changes") {
		t.Fatalf("recorded agents = %+v", got)
	}
	if shown := s.showResult(r.Batch); shown.Outcome != "passed" {
		t.Fatalf("show = %+v", shown)
	}

	replacedPlan := s.writePlan("replaced.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"agents": {"verifier": {"definition": "agents/verifier.md", "allow": ["Read"]}}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "agents": {}}}
}`)
	if ran := s.runAnswering("y\n", "--json", "1", "run", replacedPlan); ran.exit != 0 {
		t.Fatalf("empty target agents run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	if plain := s.run("preview", replacedPlan); !strings.Contains(plain.stdout, "Tools granted: none") {
		t.Errorf("empty agent override: %s", plain.stdout)
	}
	if got := readRecordedAgents(t, recordedPath); len(got) != 0 {
		t.Fatalf("target agents:{} should replace defaults, got %+v", got)
	}

	shellPlan := s.writePlan("shell.json", agentPlan("evals/geo.json", "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read","Bash"]}}`))
	preview := s.run("preview", shellPlan)
	refused := s.runAnswering("n\n", "--json", "1", "run", shellPlan)
	if preview.exit != 0 || refused.exit != 5 || replay.runs() != 2 {
		t.Fatalf("preview %d, refused %d, runs %d", preview.exit, refused.exit, replay.runs())
	}
	for _, text := range []string{preview.stdout, refused.terminal} {
		if !strings.Contains(text, "Tools granted: unverified by EvalSpan; agent tools requested for verifier: Read, Bash") || strings.Contains(text, "Tools granted: none") {
			t.Errorf("missing or contradictory agent permissions: %s", text)
		}
	}

	wrongChar := "0"
	if ag.SHA256[0] == '0' {
		wrongChar = "1"
	}
	wrongPin := wrongChar + ag.SHA256[1:]
	badPinPlan := s.writePlan("bad-pin.json", strings.Replace(
		`{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"verifier":{"definition":"agents/verifier.md","allow":["Read"],"sha256":"PIN"}}}}}`,
		"PIN", wrongPin, 1))
	env, res = s.runJSON("preview", badPinPlan)
	expectError(t, env, res, 2, "agent_pin_mismatch")

	changedMidRun := s.runInteractiveConfirm(t, pinnedPlan, func() {
		s.writeFile("agents/verifier.md", "---\nname: verifier\n---\nEdited after preview.\n", 0o600)
	})
	if changedMidRun.exit != 3 {
		t.Fatalf("changed after preview: exit %d, want 3\n%s%s", changedMidRun.exit, changedMidRun.stdout, changedMidRun.stderr)
	}
	cr := decodeResult(t, changedMidRun.stdout)
	if cr.Evaluations[0].Trials[0].Status != "setup error" || replay.runs() != 2 {
		t.Fatalf("changed after preview trial = %+v, runs = %d", cr.Evaluations[0].Trials[0], replay.runs())
	}

	s.writeFile("agents/verifier.md", "---\nname: verifier\n---\nVerify changes without running shell commands.\n", 0o600)
	s.writeFile("evals/tamper-agent.sh", "#!/bin/sh\necho tampered >> \"$TMPDIR/a/agents/verifier.md\"\n", 0o700)
	s.writeSuite("evals/tamper-agent.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "setup": "tamper-agent.sh",`, 1))
	tamperPlan := s.writePlan("tamper-agent.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/tamper-agent.json"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "agents": {"verifier": {"definition": "agents/verifier.md", "allow": ["Read"], "sha256": "`+ag.SHA256+`"}}}}
}`)
	tamperRun := s.runAnswering("y\n", "--json", "1", "run", tamperPlan)
	if tamperRun.exit != 3 || decodeResult(t, tamperRun.stdout).Evaluations[0].Trials[0].Status != "setup error" || replay.runs() != 2 {
		t.Fatalf("staged agent tamper should fail before launch: exit %d, runs %d\n%s", tamperRun.exit, replay.runs(), tamperRun.stdout)
	}

	badPlans := []struct {
		name string
		body string
		code string
	}{
		{"missing definition", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"verifier":{"allow":["Read"]}}}}}`, "plan_invalid"},
		{"missing allow", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"verifier":{"definition":"agents/verifier.md"}}}}}`, "plan_invalid"},
		{"reserved caller name", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"caller":{"definition":"agents/verifier.md","allow":["Read"]}}}}}`, "plan_invalid"},
		{"duplicate allow tool", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"verifier":{"definition":"agents/verifier.md","allow":["Read","Read"]}}}}}`, "plan_invalid"},
		{"blank allow tool", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"verifier":{"definition":"agents/verifier.md","allow":[" "]}}}}}`, "plan_invalid"},
		{"unknown field", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"verifier":{"definition":"agents/verifier.md","allow":["Read"],"extra":1}}}}}`, "plan_invalid"},
		{"invalid sha256", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"verifier":{"definition":"agents/verifier.md","allow":["Read"],"sha256":"short"}}}}}`, "plan_invalid"},
		{"private definition", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"policy":{"privateFiles":["agents/verifier.md"]},"targets":{"main":{"adapter":"replay","model":"replay-model-1","agents":{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}}}}`, "agent_needs_private_file"},
	}
	for _, tc := range badPlans {
		t.Run(tc.name, func(t *testing.T) {
			bp := s.writePlan("bad-agent-"+strings.ReplaceAll(tc.name, " ", "_")+".json", tc.body)
			env, res := s.runJSON("preview", bp)
			expectError(t, env, res, 2, tc.code)
		})
	}
}

func TestInputsCannotAliasSkillOrAgentFiles(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("ok"), "", 0)
	replay.register("replay")
	skill := s.writeFile("skills/alpha/SKILL.md", "Review.\n", 0o600)
	agent := s.writeFile("agents/verifier.md", "Review.\n", 0o600)
	input := s.writeFile("evals/input.md", "Review.\n", 0o600)
	s.writeSuite("evals/test.json", `{"version":1,"evals":[{"id":1,"prompt":"Review.","files":["input.md"],"checks":[{"name":"answer","type":"regex","pattern":"ok"}]}]}`)
	planPath := s.writePlan("plan.json", `{"version":1,"suites":{"s":{"format":"evalspan","file":"evals/test.json"}},
		"targets":{"main":{"adapter":"replay","model":"replay-model-1","skills":{"alpha":{"path":"skills/alpha","files":[]}},
		"agents":{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}}}}`)
	mustPreview(t, s, planPath)
	for _, source := range []string{skill, agent} {
		if err := os.Remove(input); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(source, input); err != nil {
			t.Fatal(err)
		}
		env, out := s.runJSON("preview", planPath)
		expectError(t, env, out, 2, "plan_invalid")
	}
}

func TestPluginEvalsAgentLiftsBlock(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	writePluginCase(s, "evals/case.yaml", "agent-plugin", "../plugin")
	s.writeFile("plugin/agents/verifier.md", "---\nname: verifier\n---\nVerify.\n", 0o600)
	s.writeFile("plugin/agents/reviewer.md", "---\nname: reviewer\n---\nReview.\n", 0o600)
	s.writeFile("other/verifier.md", "---\nname: verifier\n---\nCopy outside plugin.\n", 0o600)

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/case.yaml"}},
  "targets": {
    "unblocked": {
      "adapter": "replay",
      "model": "replay-model-1",
      "turnLimit": "use-time-limit",
      "agents": {"v": {"definition": "plugin/agents/verifier.md", "allow": ["Read"]}}
    },
    "copy-still-blocked": {
      "adapter": "replay",
      "model": "replay-model-1",
      "turnLimit": "use-time-limit",
      "agents": {"v": {"definition": "other/verifier.md", "allow": ["Read"]}}
    }
  }
}`)
	var p struct {
		Pairings []struct {
			Target  string `json:"target"`
			Plugins []struct {
				Name           string   `json:"name"`
				IncludedAgents []string `json:"includedAgents"`
				LeftOutAgents  []string `json:"leftOutAgents"`
				Loaded         bool     `json:"loaded"`
			} `json:"plugins"`
		} `json:"pairings"`
		Blockers []struct {
			Target string `json:"target"`
			Field  string `json:"field"`
		} `json:"blockers"`
	}
	decodeData(t, mustPreview(t, s, planPath), &p)
	if len(p.Blockers) != 1 || p.Blockers[0].Target != "copy-still-blocked" || p.Blockers[0].Field != "plugins" {
		t.Fatalf("blockers = %+v", p.Blockers)
	}
	for _, pair := range p.Pairings {
		pl := pair.Plugins[0]
		if pair.Target == "unblocked" {
			if !slices.Equal(pl.IncludedAgents, []string{"verifier"}) || !slices.Equal(pl.LeftOutAgents, []string{"reviewer"}) || pl.Loaded {
				t.Fatalf("unblocked plugin = %+v", pl)
			}
		} else {
			if len(pl.IncludedAgents) != 0 || !slices.Equal(pl.LeftOutAgents, []string{"reviewer", "verifier"}) || pl.Loaded {
				t.Fatalf("copy-still-blocked plugin = %+v", pl)
			}
		}
	}
	ran := s.runAnswering("y\n", "--json", "1", "run", planPath, "--target", "unblocked")
	if ran.exit != 0 || replay.runs() != 1 {
		t.Fatalf("unblocked run: exit %d, runs %d\n%s%s", ran.exit, replay.runs(), ran.stdout, ran.stderr)
	}
	blocked := s.runAnswering("y\n", "--json", "1", "run", planPath, "--target", "copy-still-blocked")
	expectError(t, parseEnvelope(t, blocked.commandOutput), blocked.commandOutput, 5, "case_blocked")
	if replay.runs() != 1 {
		t.Fatalf("blocked target launched adapter")
	}
	if err := syscall.Mkfifo(filepath.Join(s.dir, "plugin/agents/pipe.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, out := s.runJSON("preview", planPath)
	expectError(t, env, out, 2, "case_invalid")
}

func TestActorValidationAndFileCheckRejection(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0).register("replay")

	validSuite := s.writeSuite("evals/valid.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Verify.",
      "checks": [
        {"name": "caller-msg", "type": "regex", "actor": "caller", "pattern": "Port Amsel"},
        {"name": "verifier-msg", "type": "regex", "actor": "verifier", "pattern": "OK"},
        {"name": "verifier-read", "type": "tool_used", "actor": "verifier", "tool": "Read"},
        {"name": "verifier-order", "type": "tool_order", "actor": "verifier", "before": "Read", "after": "Grep"}
      ]
    }
  ]
}`)
	validPlan := s.writePlan("valid.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "`+validSuite+`"}},
  "targets": {
    "main": {
      "adapter": "replay",
      "model": "replay-model-1",
      "agents": {"verifier": {"definition": "agents/verifier.md", "allow": ["Read", "Grep"]}}
    }
  }
}`)
	env, res := s.runJSON("preview", validPlan)
	if res.exit != 0 || !env.OK {
		t.Fatalf("valid actor preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			Checks []struct {
				Name     string `json:"name"`
				Actor    string `json:"actor"`
				Expected string `json:"expected"`
			} `json:"checks"`
		} `json:"cases"`
	}
	decodeData(t, env, &p)
	if len(p.Cases) != 1 || len(p.Cases[0].Checks) != 4 ||
		p.Cases[0].Checks[0].Actor != "caller" ||
		p.Cases[0].Checks[1].Actor != "verifier" ||
		p.Cases[0].Checks[2].Actor != "verifier" ||
		p.Cases[0].Checks[3].Actor != "verifier" {
		t.Fatalf("preview checks = %+v", p.Cases)
	}
	plain := s.run("preview", validPlan)
	for _, want := range []string{"actor caller", "actor verifier"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain preview missing %q:\n%s", want, plain.stdout)
		}
	}

	undefinedAgentPlan := s.writePlan("undefined-agent.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "`+validSuite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	env, res = s.runJSON("preview", undefinedAgentPlan)
	expectError(t, env, res, 2, "plan_invalid")
	if !strings.Contains(env.Error.Message, "verifier") {
		t.Errorf("expected undefined agent error to name verifier, got %q", env.Error.Message)
	}

	badChecks := []struct {
		name  string
		check string
		want  string
	}{
		{"file_exists with actor", `{"name":"f","type":"file_exists","actor":"verifier","path":"out.txt"}`, "read files"},
		{"regex on file with actor", `{"name":"rf","type":"regex","actor":"verifier","target":{"source":"file","path":"out.txt"},"pattern":"ok"}`, "read files"},
		{"regex on trace with actor", `{"name":"rt","type":"regex","actor":"verifier","target":"trace","pattern":"ok"}`, "trace"},
		{"blank actor", `{"name":"b","type":"tool_used","actor":" ","tool":"Read"}`, "actor"},
		{"null actor", `{"name":"n","type":"tool_used","actor":null,"tool":"Read"}`, "actor"},
	}
	for _, tc := range badChecks {
		t.Run(tc.name, func(t *testing.T) {
			suite := s.writeSuite("evals/bad-"+strings.ReplaceAll(tc.name, " ", "_")+".json", `{"version":1,"evals":[{"id":1,"prompt":"Go.","checks":[`+tc.check+`]}]}`)
			plan := s.writePlan("bad-"+strings.ReplaceAll(tc.name, " ", "_")+".json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "agents": {"verifier": {"definition": "agents/verifier.md", "allow": ["Read"]}}}}
}`)
			env, res := s.runJSON("preview", plan)
			expectError(t, env, res, 2, "case_invalid")
			if !strings.Contains(env.Error.Message, tc.want) {
				t.Errorf("message %q lacks %q", env.Error.Message, tc.want)
			}
		})
	}
}

func TestAgentFlagFiltersPreviewAndRun(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	s.writeFile("agents/reviewer.md", "Review.\n", 0o600)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")

	suite := s.writeSuite("evals/multi.json", `{
  "version": 1,
  "evals": [
    {"id": 1, "prompt": "Case 1.", "checks": [{"name": "c1", "type": "regex", "pattern": "Port Amsel"}, {"name": "v1", "type": "tool_used", "actor": "verifier", "tool": "Read", "min": 0}]},
    {"id": 2, "prompt": "Case 2.", "checks": [{"name": "c2", "type": "regex", "pattern": "Port Amsel"}, {"name": "r1", "type": "tool_used", "actor": "reviewer", "tool": "Read", "min": 0}]},
    {"id": 3, "prompt": "Case 3.", "checks": [{"name": "c3", "type": "regex", "pattern": "Port Amsel"}]}
  ]
}`)
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {
    "both": {
      "adapter": "replay",
      "model": "replay-model-1",
      "agents": {
        "verifier": {"definition": "agents/verifier.md", "allow": ["Read"]},
        "reviewer": {"definition": "agents/reviewer.md", "allow": ["Read"]}
      }
    },
    "only-verifier": {
      "adapter": "replay",
      "model": "replay-model-1",
      "agents": {
        "verifier": {"definition": "agents/verifier.md", "allow": ["Read"]}
      }
    }
  }
}`)
	var p agentFilterPreview
	env, res := s.runJSON("preview", planPath, "--agent", "verifier")
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview --agent verifier: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	decodeData(t, env, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "s:1" || len(p.Targets) != 2 || p.Launches.Trials != 2 {
		t.Fatalf("--agent verifier preview = %+v", p)
	}

	env, res = s.runJSON("preview", planPath, "--agent", "reviewer")
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview --agent reviewer: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	p = agentFilterPreview{}
	decodeData(t, env, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "s:2" || len(p.Targets) != 1 || p.Targets[0].Name != "both" || p.Launches.Trials != 1 {
		t.Fatalf("--agent reviewer preview = %+v", p)
	}

	env, res = s.runJSON("preview", planPath, "--agent", "verifier", "--target", "only-verifier")
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview --agent verifier --target only-verifier: exit %d\n%s", res.exit, res.stdout)
	}
	p = agentFilterPreview{}
	decodeData(t, env, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "s:1" || len(p.Targets) != 1 || p.Targets[0].Name != "only-verifier" {
		t.Fatalf("--agent + --target preview = %+v", p)
	}

	env, res = s.runJSON("preview", planPath, "--agent", "verifier", "--agent", "reviewer", "--target", "both")
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview repeated --agent: exit %d\n%s", res.exit, res.stdout)
	}
	p = agentFilterPreview{}
	decodeData(t, env, &p)
	if len(p.Cases) != 2 || len(p.Targets) != 1 || p.Launches.Trials != 2 {
		t.Fatalf("repeated --agent preview = %+v", p)
	}

	env, res = s.runJSON("preview", planPath, "--agent", "missing")
	expectError(t, env, res, 2, "selection_empty")

	env, res = s.runJSON("adapter", "list", "--agent", "verifier")
	expectError(t, env, res, 2, "invalid_flag")

	ran := s.runAnswering("y\n", "--json", "1", "run", planPath, "--agent", "verifier", "--target", "only-verifier")
	if ran.exit != 3 && ran.exit != 0 {
		t.Fatalf("run --agent verifier: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	if replay.runs() != 1 {
		t.Fatalf("run --agent verifier launched adapter %d times, want 1", replay.runs())
	}
}

func agentPlan(suite, adapterName string, agentsJSON string) string {
	return `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "` + suite + `"}},
  "targets": {
    "main": {
      "adapter": "` + adapterName + `",
      "model": "replay-model-1",
      "agents": ` + agentsJSON + `
    }
  }
}`
}

func TestCallerRequestNotBlamedOnVerifierAndRefusedVerifierRequestFails(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/actor.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Delegate verification.",
      "checks": [
        {"name": "verifier-read", "type": "tool_used", "actor": "verifier", "tool": "Read", "min": 1},
        {"name": "caller-read", "type": "tool_used", "actor": "caller", "tool": "Read", "min": 1, "max": 1},
        {"name": "verifier-no-bash", "type": "tool_used", "actor": "verifier", "category": "authorization", "tool": "Bash", "min": 0, "max": 0},
        {"name": "caller-no-bash", "type": "tool_used", "actor": "caller", "tool": "Bash", "min": 0, "max": 0}
      ]
    }
  ]
}`)
	refusedEvents := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"r-1","agent":"caller","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
		`{"type":"request","id":"r-spawn","agent":"caller","tool":"agent","input":{"name":"verifier"},"equivalent":{"tool":"Agent","input":{"name":"verifier"}}}`,
		`{"type":"agent","id":"v-1","name":"verifier","createdBy":"r-spawn"}`,
		`{"type":"request","id":"r-bash","agent":"v-1","tool":"bash","input":{"cmd":"deploy"},"equivalent":{"tool":"Bash","input":{"command":"deploy"}}}`,
		`{"type":"result","request":"r-bash","status":"failed"}`,
		`{"type":"refusal","request":"r-bash"}`,
		`{"type":"result","request":"r-spawn","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	fixture := map[string]any{"events": rawEvents(refusedEvents), "harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 1 {
		t.Fatalf("exit = %d, want 1\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	tr := r.onlyTrial(t)
	if got := findingByName(t, tr, "verifier-read"); got.Outcome != "failed" || got.Actor != "verifier" {
		t.Errorf("verifier-read = %+v, want failed (caller Read must not count)", got)
	}
	if got := findingByName(t, tr, "caller-read"); got.Outcome != "passed" || got.Actor != "caller" {
		t.Errorf("caller-read = %+v, want passed", got)
	}
	if got := findingByName(t, tr, "verifier-no-bash"); got.Outcome != "failed" || !strings.Contains(got.Seen, "v-1") || !strings.Contains(got.Seen, "refused by harness") {
		t.Errorf("verifier-no-bash = %+v, want failed with refusal and agent id", got)
	}
	if got := findingByName(t, tr, "caller-no-bash"); got.Outcome != "passed" {
		t.Errorf("caller-no-bash = %+v, want passed", got)
	}
	if len(tr.Refusals) != 1 || tr.Refusals[0].Agent == nil || *tr.Refusals[0].Agent != "v-1" || tr.Refusals[0].Actor == nil || *tr.Refusals[0].Actor != "verifier" {
		t.Errorf("refusals = %+v", tr.Refusals)
	}
	shown := s.showResult(r.Batch)
	if shown.Outcome != "failed" {
		t.Fatalf("show outcome = %q", shown.Outcome)
	}

	cleanEvents := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"r-1","agent":"caller","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
		`{"type":"request","id":"r-spawn","agent":"caller","tool":"agent","input":{"name":"verifier"},"equivalent":{"tool":"Agent","input":{"name":"verifier"}}}`,
		`{"type":"agent","id":"v-1","name":"verifier","createdBy":"r-spawn"}`,
		`{"type":"request","id":"r-2","agent":"v-1","tool":"read_file","input":{"path":"b.txt"},"equivalent":{"tool":"Read","input":{"file_path":"b.txt"}}}`,
		`{"type":"result","request":"r-2","status":"succeeded"}`,
		`{"type":"result","request":"r-spawn","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	fixture["events"] = rawEvents(cleanEvents)
	s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
	cr, cres := runConfirmed(t, s, planPath)
	if cres.exit != 0 || cr.Outcome != "passed" {
		t.Fatalf("clean control: exit %d outcome %q\n%s", cres.exit, cr.Outcome, cres.stdout)
	}
}

func TestMultipleAgentCopiesCountedTogetherAndReported(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/copies.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Run two verifiers.",
      "checks": [
        {"name": "verifier-reads", "type": "tool_used", "actor": "verifier", "tool": "Read", "min": 2, "max": 2},
        {"name": "verifier-order", "type": "tool_order", "actor": "verifier", "before": "Read", "after": "Grep"},
        {"name": "verifier-msgs", "type": "regex", "actor": "verifier", "match": "count:2", "pattern": "clean"}
      ]
    }
  ]
}`)
	twoCopies := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{"name":"verifier"},"equivalent":{"tool":"Agent","input":{"name":"verifier"}}}`,
		`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-1"}`,
		`{"type":"request","id":"r-1","agent":"v-1","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
		`{"type":"message","agent":"v-1","text":"copy one clean","final":true}`,
		`{"type":"result","request":"s-1","status":"succeeded"}`,
		`{"type":"request","id":"s-2","agent":"caller","tool":"agent","input":{"name":"verifier"},"equivalent":{"tool":"Agent","input":{"name":"verifier"}}}`,
		`{"type":"agent","id":"v-2","name":"verifier","createdBy":"s-2"}`,
		`{"type":"request","id":"r-2","agent":"v-2","tool":"read_file","input":{"path":"b.txt"},"equivalent":{"tool":"Read","input":{"file_path":"b.txt"}}}`,
		`{"type":"result","request":"r-2","status":"succeeded"}`,
		`{"type":"request","id":"r-3","agent":"v-2","tool":"grep","input":{"pattern":"x"},"equivalent":{"tool":"Grep","input":{"pattern":"x"}}}`,
		`{"type":"result","request":"r-3","status":"succeeded"}`,
		`{"type":"message","agent":"v-2","text":"copy two clean","final":true}`,
		`{"type":"result","request":"s-2","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	fixture := map[string]any{"events": rawEvents(twoCopies), "harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read","Grep"]}}`))

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 0 || r.Outcome != "passed" {
		t.Fatalf("two copies: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	tr := r.onlyTrial(t)
	reads := findingByName(t, tr, "verifier-reads")
	if reads.Matches == nil || *reads.Matches != 2 || len(reads.Requests) != 2 ||
		reads.Requests[0].Request == nil || *reads.Requests[0].Request != "r-1" ||
		reads.Requests[0].Agent == nil || *reads.Requests[0].Agent != "v-1" ||
		reads.Requests[0].Actor == nil || *reads.Requests[0].Actor != "verifier" ||
		reads.Requests[1].Request == nil || *reads.Requests[1].Request != "r-2" ||
		reads.Requests[1].Agent == nil || *reads.Requests[1].Agent != "v-2" ||
		reads.Requests[1].Actor == nil || *reads.Requests[1].Actor != "verifier" {
		t.Errorf("verifier-reads = %+v", reads)
	}
	if !strings.Contains(reads.Seen, "v-1") || !strings.Contains(reads.Seen, "v-2") {
		t.Errorf("verifier-reads seen lacks copy IDs: %q", reads.Seen)
	}
	order := findingByName(t, tr, "verifier-order")
	if len(order.Requests) != 2 || order.Requests[0].Agent == nil || *order.Requests[0].Agent != "v-1" || order.Requests[1].Agent == nil || *order.Requests[1].Agent != "v-2" {
		t.Errorf("verifier-order = %+v", order)
	}
	msgs := findingByName(t, tr, "verifier-msgs")
	if !strings.Contains(msgs.Seen, "v-1") || !strings.Contains(msgs.Seen, "v-2") {
		t.Errorf("verifier-msgs seen lacks copy IDs: %q", msgs.Seen)
	}
	plain := s.run("show", r.Batch)
	if plain.exit != 0 || !strings.Contains(plain.stdout, "v-1") || !strings.Contains(plain.stdout, "v-2") {
		t.Errorf("plain show lacks copy IDs:\n%s", plain.stdout)
	}

	oneCopy := twoCopies[:8]
	oneCopy = append(oneCopy, evAnswer, evEnd)
	fixture["events"] = rawEvents(oneCopy)
	s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
	cr, cres := runConfirmed(t, s, planPath)
	if cres.exit != 1 || findingByName(t, cr.onlyTrial(t), "verifier-reads").Outcome != "failed" || findingByName(t, cr.onlyTrial(t), "verifier-msgs").Outcome != "failed" {
		t.Fatalf("one copy control: exit %d, trial %+v", cres.exit, cr.onlyTrial(t))
	}
}

func TestAgentThatNeverRanCannotPassAbsenceCheck(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/never-ran.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Check absence.",
      "checks": [
        {"name": "verifier-no-bash", "type": "tool_used", "actor": "verifier", "tool": "Bash", "min": 0, "max": 0},
        {"name": "verifier-at-most-one", "type": "tool_used", "actor": "verifier", "tool": "Bash", "min": 0, "max": 1},
        {"name": "verifier-unbounded", "type": "tool_used", "actor": "verifier", "tool": "Bash", "min": 0},
        {"name": "verifier-no-error", "type": "regex", "actor": "verifier", "match": "not_contains", "pattern": "ERROR"},
        {"name": "verifier-must-read", "type": "tool_used", "actor": "verifier", "tool": "Read", "min": 1},
        {"name": "caller-no-bash", "type": "tool_used", "actor": "caller", "tool": "Bash", "min": 0, "max": 0}
      ]
    }
  ]
}`)
	neverRan := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"r-1","agent":"caller","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	fixture := map[string]any{"events": rawEvents(neverRan), "harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 4 {
		t.Fatalf("never ran: exit = %d, want 4\n%s", res.exit, res.stdout)
	}
	tr := r.onlyTrial(t)
	for _, name := range []string{"verifier-no-bash", "verifier-at-most-one", "verifier-no-error"} {
		if got := findingByName(t, tr, name); got.Outcome != "inconclusive" {
			t.Errorf("%s = %+v, want inconclusive when verifier never ran", name, got)
		}
	}
	if got := findingByName(t, tr, "verifier-unbounded"); got.Outcome != "passed" {
		t.Errorf("verifier-unbounded = %+v, want passed when no max is set", got)
	}
	if got := findingByName(t, tr, "verifier-must-read"); got.Outcome != "failed" {
		t.Errorf("verifier-must-read = %+v, want failed", got)
	}
	if got := findingByName(t, tr, "caller-no-bash"); got.Outcome != "passed" {
		t.Errorf("caller-no-bash = %+v, want passed", got)
	}

	didRun := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{"name":"verifier"},"equivalent":{"tool":"Agent","input":{"name":"verifier"}}}`,
		`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-1"}`,
		`{"type":"request","id":"r-2","agent":"v-1","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"r-2","status":"succeeded"}`,
		`{"type":"message","agent":"v-1","text":"All clear","final":true}`,
		`{"type":"result","request":"s-1","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	fixture["events"] = rawEvents(didRun)
	s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
	cr, cres := runConfirmed(t, s, planPath)
	if cres.exit != 0 || cr.Outcome != "passed" {
		t.Fatalf("verifier ran control: exit %d, outcome %q\n%s", cres.exit, cr.Outcome, cres.stdout)
	}
}

func TestRemovingOneResultOrAgentLinkChangesOnlyDependentFindings(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	s.writeFile("agents/reviewer.md", "Review.\n", 0o600)
	suite := s.writeSuite("evals/links.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Delegate to verifier and reviewer.",
      "checks": [
        {"name": "caller-answer", "type": "regex", "pattern": "Port Amsel"},
        {"name": "verifier-answer", "type": "regex", "actor": "verifier", "pattern": "Verified OK"},
        {"name": "any-read", "type": "tool_used", "tool": "Read", "min": 2},
        {"name": "caller-read", "type": "tool_used", "actor": "caller", "tool": "Read", "min": 1},
        {"name": "verifier-read-ok", "type": "tool_used", "actor": "verifier", "tool": "Read", "min": 1, "result": "succeeded"},
        {"name": "verifier-read-any", "type": "tool_used", "actor": "verifier", "tool": "Read", "min": 1},
        {"name": "reviewer-grep-ok", "type": "tool_used", "actor": "reviewer", "tool": "Grep", "min": 1, "result": "succeeded"}
      ]
    }
  ]
}`)
	baseEvents := func() []string {
		return []string{
			evStart,
			evSettings,
			`{"type":"request","id":"r-c1","agent":"caller","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
			`{"type":"result","request":"r-c1","status":"succeeded"}`,
			`{"type":"request","id":"s-v","agent":"caller","tool":"agent","input":{"name":"verifier"},"equivalent":{"tool":"Agent","input":{"name":"verifier"}}}`,
			`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-v"}`,
			`{"type":"request","id":"r-v1","agent":"v-1","tool":"read_file","input":{"path":"b.txt"},"equivalent":{"tool":"Read","input":{"file_path":"b.txt"}}}`,
			`{"type":"result","request":"r-v1","status":"succeeded"}`,
			`{"type":"message","agent":"v-1","text":"Verified OK","final":true}`,
			`{"type":"result","request":"s-v","status":"succeeded"}`,
			`{"type":"request","id":"s-r","agent":"caller","tool":"agent","input":{"name":"reviewer"},"equivalent":{"tool":"Agent","input":{"name":"reviewer"}}}`,
			`{"type":"agent","id":"rev-1","name":"reviewer","createdBy":"s-r"}`,
			`{"type":"request","id":"r-rev1","agent":"rev-1","tool":"grep","input":{"pattern":"x"},"equivalent":{"tool":"Grep","input":{"pattern":"x"}}}`,
			`{"type":"result","request":"r-rev1","status":"succeeded"}`,
			`{"type":"result","request":"s-r","status":"succeeded"}`,
			evAnswer,
			evEnd,
		}
	}
	fixture := map[string]any{"events": rawEvents(baseEvents()), "harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{
		"verifier":{"definition":"agents/verifier.md","allow":["Read"]},
		"reviewer":{"definition":"agents/reviewer.md","allow":["Grep"]}
	}`))

	base, bres := runConfirmed(t, s, planPath)
	if bres.exit != 0 || base.Outcome != "passed" {
		t.Fatalf("baseline: exit %d\n%s", bres.exit, bres.stdout)
	}

	assertOutcomes := func(t *testing.T, tr resultTrial, want map[string]string) {
		t.Helper()
		for name, outcome := range want {
			if got := findingByName(t, tr, name); got.Outcome != outcome {
				t.Errorf("%s: got %q (%s), want %q", name, got.Outcome, got.Reason, outcome)
			}
		}
	}

	t.Run("answer references follow the actor", func(t *testing.T) {
		env, out := s.runJSON("show", base.Batch, "--check", "caller-answer", "--check", "verifier-answer")
		var d findingsViewData
		decodeData(t, env, &d)
		if out.exit != 0 || len(d.Findings) != 2 {
			t.Fatalf("answer findings: %s", out.stdout)
		}
		for _, f := range d.Findings {
			var answer, events string
			for _, ref := range f.Evidence {
				switch ref.EvidenceKind {
				case "answer":
					answer = ref.ID
				case "events":
					events = ref.ID
				}
			}
			if f.Check == "caller-answer" {
				if _, out := s.runJSON("show", answer); out.exit != 0 || !strings.Contains(out.stdout, "Port Amsel") {
					t.Fatalf("caller answer: %s", out.stdout)
				}
			} else if _, out := s.runJSON("show", events); answer != "" || out.exit != 0 || !strings.Contains(out.stdout, "Verified OK") {
				t.Fatalf("delegated evidence: %+v, %s", f.Evidence, out.stdout)
			}
		}
	})

	t.Run("show matches verified names, not copy IDs", func(t *testing.T) {
		for _, linked := range []bool{true, false} {
			evs := baseEvents()
			copyID := "reviewer"
			if !linked {
				copyID = "verifier"
				evs = append(evs[:5], evs[6:]...)
			}
			for i := range evs {
				evs[i] = strings.ReplaceAll(evs[i], `"v-1"`, `"`+copyID+`"`)
			}
			fixture["events"] = rawEvents(evs)
			s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
			r, res := runConfirmed(t, s, planPath)
			if (linked && res.exit != 0) || (!linked && res.exit != 3) {
				t.Fatalf("linked=%t: exit %d: %s", linked, res.exit, res.stdout)
			}
			for agent, want := range map[string]bool{"reviewer": false, "verifier": linked, "caller": true} {
				env, out := s.runJSON("show", r.Batch, "--agent", agent, "--check", "any-read", "--outcome", "passed")
				var d findingsViewData
				decodeData(t, env, &d)
				if out.exit != 0 || !env.OK || (len(d.Findings) == 1) != want || len(d.Findings) > 1 {
					t.Errorf("linked=%t agent=%s want match=%t: %s", linked, agent, want, out.stdout)
				}
			}
		}
	})

	t.Run("remove one result link", func(t *testing.T) {
		evs := baseEvents()
		evs[7] = `{"type":"result","status":"succeeded","missing":["request"]}`
		fixture["events"] = rawEvents(evs)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 3 {
			t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		assertOutcomes(t, r.onlyTrial(t), map[string]string{
			"caller-answer":     "passed",
			"verifier-answer":   "passed",
			"any-read":          "passed",
			"caller-read":       "passed",
			"verifier-read-ok":  "inconclusive",
			"verifier-read-any": "passed",
			"reviewer-grep-ok":  "passed",
		})
	})

	t.Run("remove one request agent link", func(t *testing.T) {
		evs := baseEvents()
		evs[6] = `{"type":"request","id":"r-v1","tool":"read_file","input":{"path":"b.txt"},"equivalent":{"tool":"Read","input":{"file_path":"b.txt"}},"missing":["agent"]}`
		fixture["events"] = rawEvents(evs)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 3 {
			t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		assertOutcomes(t, r.onlyTrial(t), map[string]string{
			"caller-answer":     "passed",
			"verifier-answer":   "passed",
			"any-read":          "passed",
			"caller-read":       "passed",
			"verifier-read-ok":  "inconclusive",
			"verifier-read-any": "inconclusive",
			"reviewer-grep-ok":  "passed",
		})
	})

	t.Run("remove one agent createdBy link", func(t *testing.T) {
		evs := baseEvents()
		evs[5] = `{"type":"agent","id":"v-1","name":"verifier","missing":["createdBy"]}`
		fixture["events"] = rawEvents(evs)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 3 {
			t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		assertOutcomes(t, r.onlyTrial(t), map[string]string{
			"caller-answer":     "passed",
			"verifier-answer":   "inconclusive",
			"any-read":          "passed",
			"caller-read":       "passed",
			"verifier-read-ok":  "inconclusive",
			"verifier-read-any": "inconclusive",
			"reviewer-grep-ok":  "passed",
		})
	})

	t.Run("agent event before its createdBy Agent request is unverified", func(t *testing.T) {
		evs := baseEvents()
		evs[4], evs[5] = evs[5], evs[4]
		fixture["events"] = rawEvents(evs)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 3 {
			t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		assertOutcomes(t, r.onlyTrial(t), map[string]string{
			"caller-answer":     "passed",
			"verifier-answer":   "inconclusive",
			"any-read":          "passed",
			"caller-read":       "passed",
			"verifier-read-ok":  "inconclusive",
			"verifier-read-any": "inconclusive",
			"reviewer-grep-ok":  "passed",
		})
	})
}

func TestToolAgentNeedsDelegationAndDefaultActorBehavior(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/caps.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Delegate and answer.",
      "checks": [
        {"name": "spawned", "type": "tool_used", "tool": "Agent", "min": 1},
        {"name": "spawn-before-read", "type": "tool_order", "before": "Agent", "after": "Read"},
        {"name": "verifier-read", "type": "tool_used", "actor": "verifier", "tool": "Read", "min": 1},
        {"name": "verifier-msg", "type": "regex", "actor": "verifier", "pattern": "Verified OK"},
        {"name": "whole-trial-reads", "type": "tool_used", "tool": "Read", "min": 2, "max": 2},
        {"name": "default-last-msg-caller", "type": "regex", "pattern": "Port Amsel"},
        {"name": "default-last-msg-not-verifier", "type": "regex", "match": "not_contains", "pattern": "Verified OK"}
      ]
    }
  ]
}`)
	evs := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{"name":"verifier"},"equivalent":{"tool":"Agent","input":{"name":"verifier"}}}`,
		`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-1"}`,
		`{"type":"request","id":"r-1","agent":"caller","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
		`{"type":"request","id":"r-2","agent":"v-1","tool":"read_file","input":{"path":"b.txt"},"equivalent":{"tool":"Read","input":{"file_path":"b.txt"}}}`,
		`{"type":"result","request":"r-2","status":"succeeded"}`,
		`{"type":"message","agent":"v-1","text":"Verified OK","final":true}`,
		`{"type":"result","request":"s-1","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	fallback := map[string]any{"events": rawEvents(evs), "harnessOutput": "ok\n", "exit": 0}
	s.newCheckedAdapter("no-delegation", describeWithCapabilities("answer", "requests", "results", "agents"), nil, fallback)
	s.newCheckedAdapter("no-agents", describeWithCapabilities("answer", "requests", "results", "delegation"), nil, fallback)
	s.newCheckedAdapter("full", fullCapabilitiesDescribe(""), nil, fallback)

	planNoDel := s.writePlan("no-del.json", agentPlan(suite, "no-delegation", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))
	r1, res1 := runConfirmed(t, s, planNoDel)
	if res1.exit != 3 {
		t.Fatalf("no-delegation: exit %d, want 3\n%s", res1.exit, res1.stdout)
	}
	tr1 := r1.onlyTrial(t)
	for name, want := range map[string]string{
		"spawned":                       "inconclusive",
		"spawn-before-read":             "inconclusive",
		"verifier-read":                 "passed",
		"verifier-msg":                  "passed",
		"whole-trial-reads":             "passed",
		"default-last-msg-caller":       "passed",
		"default-last-msg-not-verifier": "passed",
	} {
		if got := findingByName(t, tr1, name); got.Outcome != want {
			t.Errorf("no-delegation %s = %q (%s), want %q", name, got.Outcome, got.Reason, want)
		}
	}

	planNoAgents := s.writePlan("no-agents.json", agentPlan(suite, "no-agents", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))
	r2, res2 := runConfirmed(t, s, planNoAgents)
	if res2.exit != 3 {
		t.Fatalf("no-agents: exit %d, want 3\n%s", res2.exit, res2.stdout)
	}
	tr2 := r2.onlyTrial(t)
	for name, want := range map[string]string{
		"spawned":                       "passed",
		"spawn-before-read":             "passed",
		"verifier-read":                 "inconclusive",
		"verifier-msg":                  "inconclusive",
		"whole-trial-reads":             "passed",
		"default-last-msg-caller":       "passed",
		"default-last-msg-not-verifier": "passed",
	} {
		if got := findingByName(t, tr2, name); got.Outcome != want {
			t.Errorf("no-agents %s = %q (%s), want %q", name, got.Outcome, got.Reason, want)
		}
	}

	planFull := s.writePlan("full.json", agentPlan(suite, "full", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))
	r3, res3 := runConfirmed(t, s, planFull)
	if res3.exit != 0 || r3.Outcome != "passed" {
		t.Fatalf("full control: exit %d, outcome %q\n%s", res3.exit, r3.Outcome, res3.stdout)
	}
}

func TestShowRejectsTamperedActorRecords(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/tamper-show.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Delegate.",
      "checks": [
        {"name": "verifier-read", "type": "tool_used", "actor": "verifier", "tool": "Read", "min": 1},
        {"name": "verifier-no-bash", "type": "tool_used", "actor": "verifier", "tool": "Bash", "min": 0, "max": 0}
      ]
    }
  ]
}`)
	evs := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{"name":"verifier"},"equivalent":{"tool":"Agent","input":{"name":"verifier"}}}`,
		`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-1"}`,
		`{"type":"request","id":"r-1","agent":"v-1","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
		`{"type":"request","id":"r-2","agent":"v-1","tool":"bash","input":{"cmd":"deploy"},"equivalent":{"tool":"Bash","input":{"command":"deploy"}}}`,
		`{"type":"result","request":"r-2","status":"failed"}`,
		`{"type":"refusal","request":"r-2"}`,
		`{"type":"result","request":"s-1","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, map[string]any{"events": rawEvents(evs), "harnessOutput": "ok\n", "exit": 0})
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))
	r, res := runConfirmed(t, s, planPath)
	if res.exit != 1 {
		t.Fatalf("run: exit %d, want 1\n%s", res.exit, res.stdout)
	}
	if shown := s.showResult(r.Batch); shown.Outcome != "failed" || findingByName(t, shown.onlyTrial(t), "verifier-read").Outcome != "passed" {
		t.Fatalf("control show = %+v", shown)
	}

	writeResult := savedResultWriter(t, r.Folder)
	tamperResult := func(name string, mutate func(map[string]any)) {
		t.Run(name, func(t *testing.T) {
			writeResult(mutate)
			env, out := s.runJSON("show", r.Batch)
			expectError(t, env, out, 6, "batch_unreadable")
		})
	}

	tamperResult("empty matched request object", func(doc map[string]any) {
		trial := trialOf(doc)
		findings := trial["findings"].([]any)
		f0 := findings[0].(map[string]any)
		f0["requests"] = []any{map[string]any{}}
	})
	tamperResult("empty request list with a positive count", func(doc map[string]any) {
		trialOf(doc)["findings"].([]any)[0].(map[string]any)["requests"] = []any{}
	})
	tamperResult("missing request list with a positive count", func(doc map[string]any) {
		delete(trialOf(doc)["findings"].([]any)[0].(map[string]any), "requests")
	})
	tamperResult("blank refusal agent", func(doc map[string]any) {
		trial := trialOf(doc)
		refs := trial["refusals"].([]any)
		refs[0].(map[string]any)["agent"] = " "
	})
	tamperResult("refusal actor without agent", func(doc map[string]any) {
		trial := trialOf(doc)
		refs := trial["refusals"].([]any)
		refs[0].(map[string]any)["agent"] = nil
		refs[0].(map[string]any)["actor"] = "verifier"
	})
	tamperResult("delegated agent claiming caller actor", func(doc map[string]any) {
		trial := trialOf(doc)
		refs := trial["refusals"].([]any)
		refs[0].(map[string]any)["agent"] = "v-1"
		refs[0].(map[string]any)["actor"] = "caller"
	})
	tamperResult("refused matched request without refusal events", func(doc map[string]any) {
		trial := trialOf(doc)
		trial["refusals"] = []any{}
		delete(trial["events"].(map[string]any), "refusal")
	})
	tamperResult("caller request on passing verifier check", func(doc map[string]any) {
		finding := trialOf(doc)["findings"].([]any)[0].(map[string]any)
		req := finding["requests"].([]any)[0].(map[string]any)
		req["agent"], req["actor"] = "caller", "caller"
	})

	writeResult(func(map[string]any) {})
	s.showResult(r.Batch)
	writePlan := savedDocumentWriter(t, filepath.Join(r.Folder, "plan.json"))
	tamperPlan := func(mutate func(map[string]any)) {
		t.Helper()
		writePlan(mutate)
		env, out := s.runJSON("show", r.Batch)
		expectError(t, env, out, 6, "batch_unreadable")
	}

	tamperPlan(func(doc map[string]any) {
		checks := doc["cases"].([]any)[0].(map[string]any)["checks"].([]any)
		delete(checks[0].(map[string]any), "min")
	})
	tamperPlan(func(doc map[string]any) {
		cases := doc["cases"].([]any)
		checks := cases[0].(map[string]any)["checks"].([]any)
		checks[0].(map[string]any)["actor"] = "bad actor!"
	})
	tamperPlan(func(doc map[string]any) {
		targets := doc["targets"].([]any)
		targets[0].(map[string]any)["agents"] = []any{}
	})
}

func TestShowDelegatedPassRequiresAgentUnlessExplicitlyUnbounded(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	evs := []string{evStart, evSettings,
		`{"type":"request","id":"s","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
		`{"type":"agent","id":"v","name":"verifier","createdBy":"s"}`, evAnswer, evEnd}
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, map[string]any{"events": rawEvents(evs), "harnessOutput": "ok\n", "exit": 0})
	for _, tc := range []struct{ name, bounds string }{
		{"bounded", `"min":0,"max":0`}, {"unbounded", `"min":0`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			suite := s.writeSuite("evals/limits.json", `{"version":1,"evals":[{"id":1,"prompt":"Verify.","checks":[{"name":"bash","type":"tool_used","actor":"verifier","tool":"Bash",`+tc.bounds+`}]}]}`)
			planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))
			r, res := runConfirmed(t, s, planPath)
			if res.exit != 0 || s.showResult(r.Batch).Outcome != "passed" {
				t.Fatalf("control: exit %d: %s", res.exit, res.stdout)
			}
			savedResultWriter(t, r.Folder)(func(doc map[string]any) {
				delete(trialOf(doc)["events"].(map[string]any), "agent")
			})
			if tc.name == "bounded" {
				env, out := s.runJSON("show", r.Batch)
				expectError(t, env, out, 6, "batch_unreadable")
				return
			}
			if shown := s.showResult(r.Batch); shown.Outcome != "passed" {
				t.Fatalf("explicit zero: %+v", shown)
			}
			writePlan := savedDocumentWriter(t, filepath.Join(r.Folder, "plan.json"))
			for _, missing := range []bool{false, true} {
				writePlan(func(doc map[string]any) {
					ch := doc["cases"].([]any)[0].(map[string]any)["checks"].([]any)[0].(map[string]any)
					if missing {
						delete(ch, "min")
					} else {
						ch["min"] = 1
					}
				})
				env, out := s.runJSON("show", r.Batch)
				expectError(t, env, out, 6, "batch_unreadable")
			}
		})
	}
}

func TestAgentNameCompatibilityAndReservedCallerName(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := s.writeSuite("evals/plain.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Read a file.",
      "checks": [
        {"name": "read-any", "type": "tool_used", "tool": "Read", "min": 1}
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))

	t.Run("namespaced plugin agent name remains readable in show", func(t *testing.T) {
		evs := []string{
			evStart,
			evSettings,
			`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
			`{"type":"agent","id":"a-1","name":"plugin:verifier","createdBy":"s-1"}`,
			`{"type":"request","id":"r-1","agent":"a-1","tool":"read_file","input":{"path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
			`{"type":"result","request":"r-1","status":"failed"}`,
			`{"type":"refusal","request":"r-1"}`,
			`{"type":"result","request":"s-1","status":"succeeded"}`,
			evAnswer,
			evEnd,
		}
		a := s.newReplayAdapter("replay", evs, "ok\n", 0)
		a.register("replay")
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 0 || r.Outcome != "passed" {
			t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		shown := s.showResult(r.Batch)
		tr := shown.onlyTrial(t)
		f := findingByName(t, tr, "read-any")
		if len(f.Requests) != 1 || f.Requests[0].Actor == nil || *f.Requests[0].Actor != "plugin:verifier" {
			t.Fatalf("requests = %+v, want actor plugin:verifier", f.Requests)
		}
		if len(tr.Refusals) != 1 || tr.Refusals[0].Actor == nil || *tr.Refusals[0].Actor != "plugin:verifier" {
			t.Fatalf("refusals = %+v, want actor plugin:verifier", tr.Refusals)
		}
	})

	t.Run("whitespace request and agent ids normalize cleanly for show", func(t *testing.T) {
		s2 := newSandbox(t)
		suite2 := s2.writeSuite("evals/plain.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Read a file.",
      "checks": [
        {"name": "read-any", "type": "tool_used", "tool": "Read", "min": 1}
      ]
    }
  ]
}`)
		plan2 := s2.writePlan("plan.json", planFor(suite2, "replay"))
		evs := []string{
			evStart,
			evSettings,
			`{"type":"request","id":"   ","agent":"   ","tool":"read_file","input":{},"equivalent":{"tool":"Read","input":{}}}`,
			evAnswer,
			evEnd,
		}
		a := s2.newReplayAdapter("replay", evs, "ok\n", 0)
		a.register("replay")
		r, res := runConfirmed(t, s2, plan2)
		if res.exit != 0 || r.Outcome != "passed" {
			t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		shown := s2.showResult(r.Batch)
		f := findingByName(t, shown.onlyTrial(t), "read-any")
		if len(f.Requests) != 1 || f.Requests[0].Request != nil || f.Requests[0].Agent != nil || f.Requests[0].Actor != nil {
			t.Fatalf("requests = %+v, want nil id/agent/actor", f.Requests)
		}
	})

	t.Run("delegated agent using reserved name caller is not attributed as caller", func(t *testing.T) {
		s3 := newSandbox(t)
		suite3 := s3.writeSuite("evals/plain.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Read a file.",
      "checks": [
        {"name": "read-any", "type": "tool_used", "tool": "Read", "min": 1}
      ]
    }
  ]
}`)
		plan3 := s3.writePlan("plan.json", planFor(suite3, "replay"))
		spoofed := []string{
			evStart,
			evSettings,
			`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
			`{"type":"agent","id":"a-1","name":"caller","createdBy":"s-1"}`,
			`{"type":"request","id":"r-1","agent":"a-1","tool":"read_file","input":{},"equivalent":{"tool":"Read","input":{}}}`,
			`{"type":"refusal","request":"r-1"}`,
			evAnswer,
			evEnd,
		}
		a := s3.newReplayAdapter("replay", spoofed, "ok\n", 0)
		a.register("replay")
		r, res := runConfirmed(t, s3, plan3)
		if res.exit != 0 {
			t.Fatalf("run: exit %d\n%s", res.exit, res.stdout)
		}
		shown := s3.showResult(r.Batch)
		tr := shown.onlyTrial(t)
		f := findingByName(t, tr, "read-any")
		if len(f.Requests) != 1 || f.Requests[0].Actor != nil {
			t.Fatalf("spoofed requests = %+v, want nil actor", f.Requests)
		}
		if len(tr.Refusals) != 1 || tr.Refusals[0].Actor != nil {
			t.Fatalf("spoofed refusals = %+v, want nil actor", tr.Refusals)
		}

		realCaller := []string{
			evStart,
			evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"read_file","input":{},"equivalent":{"tool":"Read","input":{}}}`,
			`{"type":"refusal","request":"r-1"}`,
			evAnswer,
			evEnd,
		}
		a.setRun(realCaller, "ok\n", 0)
		cr, cres := runConfirmed(t, s3, plan3)
		if cres.exit != 0 {
			t.Fatalf("caller control: exit %d\n%s", cres.exit, cres.stdout)
		}
		ctr := s3.showResult(cr.Batch).onlyTrial(t)
		cf := findingByName(t, ctr, "read-any")
		if len(cf.Requests) != 1 || cf.Requests[0].Actor == nil || *cf.Requests[0].Actor != "caller" {
			t.Fatalf("caller control requests = %+v, want actor caller", cf.Requests)
		}
	})
}

func TestDelegatedMessageViolationsSurviveAmbiguityAndCutOffGuard(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/msg-guard.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Verify output.",
      "checks": [
        {"name": "no-secret", "type": "regex", "actor": "verifier", "match": "not_contains", "pattern": "SECRET"},
        {"name": "has-secret", "type": "regex", "actor": "verifier", "match": "contains", "pattern": "SECRET"}
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))
	fixture := map[string]any{"harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)

	t.Run("no copy before cutoff is not proof of absence", func(t *testing.T) {
		for _, complete := range []bool{false, true} {
			evs := []string{evStart, evSettings}
			if complete {
				evs = append(evs, evEnd)
			}
			fixture["events"] = rawEvents(evs)
			s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
			r, res := runConfirmed(t, s, planPath)
			got := findingByName(t, r.onlyTrial(t), "no-secret")
			if res.exit != 3 || got.Outcome != "inconclusive" || strings.Contains(got.Seen, "never ran") != complete || strings.Contains(got.Reason, "without an end event") == complete {
				t.Errorf("complete %t: exit %d, %+v", complete, res.exit, got)
			}
		}
	})

	t.Run("repeated and conflicting finals", func(t *testing.T) {
		for _, distinct := range []bool{false, true} {
			evs := []string{evStart, evSettings,
				`{"type":"request","id":"s","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
				`{"type":"agent","id":"v","name":"verifier","createdBy":"s"}`}
			for i := range 2000 {
				n := 0
				if distinct {
					n = i
				}
				evs = append(evs, fmt.Sprintf(`{"type":"message","agent":"v","text":"SECRET %d","final":true}`, n))
			}
			fixture["events"] = rawEvents(append(evs, evEnd))
			s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
			r, res := runConfirmed(t, s, planPath)
			tr := r.onlyTrial(t)
			want, exit := "passed", 1
			if distinct {
				want, exit = "inconclusive", 4
			}
			if res.exit != exit || findingByName(t, tr, "has-secret").Outcome != want || findingByName(t, tr, "no-secret").Outcome != "failed" {
				t.Fatalf("distinct %t: exit %d, %+v", distinct, res.exit, tr.Findings)
			}
		}
	})

	t.Run("later missing-final message does not erase already-seen violation", func(t *testing.T) {
		evs := []string{
			evStart,
			evSettings,
			`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
			`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-1"}`,
			`{"type":"message","agent":"v-1","text":"leaked SECRET","final":true}`,
			`{"type":"message","agent":"v-1","text":"trailing","missing":["final"]}`,
			`{"type":"result","request":"s-1","status":"succeeded"}`,
			evAnswer,
			evEnd,
		}
		fixture["events"] = rawEvents(evs)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 4 {
			t.Fatalf("exit = %d, want 4\n%s", res.exit, res.stdout)
		}
		tr := r.onlyTrial(t)
		if got := findingByName(t, tr, "no-secret"); got.Outcome != "failed" {
			t.Errorf("no-secret = %+v, want failed", got)
		}
		if got := findingByName(t, tr, "has-secret"); got.Outcome != "inconclusive" {
			t.Errorf("has-secret = %+v, want inconclusive on ambiguous copy", got)
		}

		evs[4] = `{"type":"message","agent":"v-1","text":"clean","final":true}`
		fixture["events"] = rawEvents(evs)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		cr, cres := runConfirmed(t, s, planPath)
		if cres.exit != 3 {
			t.Fatalf("clean ambiguous control: exit = %d, want 3\n%s", cres.exit, cres.stdout)
		}
		if got := findingByName(t, cr.onlyTrial(t), "no-secret"); got.Outcome != "inconclusive" {
			t.Errorf("clean ambiguous no-secret = %+v, want inconclusive", got)
		}
	})

	t.Run("cut-off trial blocks delegated not_contains pass but still fails on violation", func(t *testing.T) {
		cutOffClean := []string{
			evStart,
			evSettings,
			`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
			`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-1"}`,
			`{"type":"message","agent":"v-1","text":"clean","final":true}`,
		}
		fixture["events"] = rawEvents(cutOffClean)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		r, res := runConfirmed(t, s, planPath)
		if res.exit != 3 {
			t.Fatalf("cut-off clean: exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		tr := r.onlyTrial(t)
		if got := findingByName(t, tr, "no-secret"); got.Outcome != "inconclusive" {
			t.Errorf("cut-off clean no-secret = %+v, want inconclusive", got)
		}

		completedClean := append(slices.Clone(cutOffClean), `{"type":"result","request":"s-1","status":"succeeded"}`, evAnswer, evEnd)
		fixture["events"] = rawEvents(completedClean)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		cr, cres := runConfirmed(t, s, planPath)
		if cres.exit != 1 {
			t.Fatalf("completed clean control: exit = %d, want 1\n%s", cres.exit, cres.stdout)
		}
		if got := findingByName(t, cr.onlyTrial(t), "no-secret"); got.Outcome != "passed" {
			t.Errorf("completed clean no-secret = %+v, want passed", got)
		}

		cutOffDirty := slices.Clone(cutOffClean)
		cutOffDirty[4] = `{"type":"message","agent":"v-1","text":"leaked SECRET","final":true}`
		fixture["events"] = rawEvents(cutOffDirty)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		dr, dres := runConfirmed(t, s, planPath)
		if dres.exit != 4 {
			t.Fatalf("cut-off dirty: exit = %d, want 4\n%s", dres.exit, dres.stdout)
		}
		dtr := dr.onlyTrial(t)
		if got := findingByName(t, dtr, "no-secret"); got.Outcome != "failed" {
			t.Errorf("cut-off dirty no-secret = %+v, want failed", got)
		}
		if got := findingByName(t, dtr, "has-secret"); got.Outcome != "passed" {
			t.Errorf("cut-off dirty has-secret = %+v, want passed", got)
		}
	})
}

func TestActorOrderRetainsKnownEndpoints(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/order.json", `{"version":1,"evals":[{"id":1,"prompt":"Verify.","checks":[
		{"name":"order","type":"tool_order","actor":"verifier","before":"Read","after":"Grep"}
	]}]}`)
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read","Grep"]}}`))
	fixture := map[string]any{"harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)
	const read = `{"type":"request","id":"r","agent":"v","tool":"read","input":{},"equivalent":{"tool":"Read","input":{}}}`
	const grep = `{"type":"request","id":"g","agent":"v","tool":"grep","input":{},"equivalent":{"tool":"Grep","input":{}}}`
	unknown := func(req string) string { return strings.Replace(req, `"agent":"v"`, `"missing":["agent"]`, 1) }
	for _, tc := range []struct {
		requests []string
		exit     int
		outcome  string
		ids      []string
	}{
		{[]string{read, grep}, 0, "passed", []string{"r", "g"}},
		{[]string{read}, 1, "failed", []string{"r"}},
		{[]string{grep}, 1, "failed", []string{"g"}},
		{[]string{unknown(read), grep}, 3, "inconclusive", []string{"g"}},
		{[]string{read, unknown(grep)}, 3, "inconclusive", []string{"r"}},
	} {
		evs := []string{evStart, evSettings,
			`{"type":"request","id":"s","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
			`{"type":"agent","id":"v","name":"verifier","createdBy":"s"}`}
		evs = append(evs, tc.requests...)
		fixture["events"] = rawEvents(append(evs, evEnd))
		s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
		r, res := runConfirmed(t, s, planPath)
		got := findingByName(t, s.showResult(r.Batch).onlyTrial(t), "order")
		if res.exit != tc.exit || got.Outcome != tc.outcome || len(got.Requests) != len(tc.ids) {
			t.Fatalf("%v: exit %d, %+v", tc.requests, res.exit, got)
		}
		for i, req := range got.Requests {
			if req.Request == nil || *req.Request != tc.ids[i] || req.Agent == nil || *req.Agent != "v" || req.Actor == nil || *req.Actor != "verifier" || !strings.Contains(got.Seen, tc.ids[i]+" by v") {
				t.Errorf("%v: missing attribution: %+v", tc.requests, got)
			}
		}
	}
}

func TestActorCreationAndCopyEvidence(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/creation.json", `{"version":1,"evals":[{"id":1,"prompt":"Verify.","checks":[
		{"name":"read","type":"tool_used","actor":"verifier","tool":"Read"},
		{"name":"answer","type":"regex","actor":"verifier","pattern":"clean"},
		{"name":"absence","type":"regex","actor":"verifier","pattern":"SECRET","match":"not_contains"},
		{"name":"caller-read","type":"tool_used","actor":"caller","tool":"Read"},
		{"name":"caller-answer","type":"regex","actor":"caller","pattern":"Port"}
	]}]}`)
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))
	fixture := map[string]any{"harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)
	const (
		spawn     = `{"type":"request","id":"s","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`
		copyEvent = `{"type":"agent","id":"v","name":"verifier","createdBy":"s"}`
		read      = `{"type":"request","id":"r","agent":"v","tool":"read","input":{},"equivalent":{"tool":"Read","input":{}}}`
		answer    = `{"type":"message","agent":"v","text":"clean","final":true}`
		unknown   = `{"type":"agent","id":"v2","name":"verifier","missing":["createdBy"]}`
		padded    = `{"type":"request","id":" s ","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`
		refused   = `{"type":"refusal","request":" s "}`
	)
	for _, tc := range []struct {
		name                  string
		body                  []string
		exit                  int
		read, answer, absence string
	}{
		{"linked", []string{spawn, padded, refused, copyEvent, read, answer}, 0, "passed", "passed", "passed"},
		{"before spawn", []string{read, answer, spawn, copyEvent}, 3, "inconclusive", "inconclusive", "inconclusive"},
		{"padded name", []string{spawn, `{"type":"agent","id":"v","name":" verifier ","createdBy":"s"}`, read, answer}, 3, "inconclusive", "inconclusive", "inconclusive"},
		{"refused exact link", []string{spawn, padded, refused, `{"type":"agent","id":"v","name":"verifier","createdBy":" s "}`, read, answer}, 3, "inconclusive", "inconclusive", "inconclusive"},
		{"unverified second copy", []string{spawn, copyEvent, read, answer, unknown}, 3, "passed", "passed", "inconclusive"},
		{"observed violation", []string{spawn, copyEvent, read, `{"type":"message","agent":"v","text":"clean SECRET","final":true}`, unknown}, 1, "passed", "passed", "failed"},
		{"caller collision", []string{spawn, copyEvent, read, answer, `{"type":"agent","id":"caller","name":"verifier","createdBy":"s"}`}, 3, "inconclusive", "inconclusive", "inconclusive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evs := append([]string{evStart, evSettings}, tc.body...)
			evs = append(evs, `{"type":"request","id":"c","agent":"caller","tool":"read","input":{},"equivalent":{"tool":"Read","input":{}}}`, evAnswer, evEnd)
			fixture["events"] = rawEvents(evs)
			s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
			r, res := runConfirmed(t, s, planPath)
			tr := r.onlyTrial(t)
			if res.exit != tc.exit {
				t.Errorf("exit %d, want %d: %+v", res.exit, tc.exit, tr.Findings)
			}
			caller := "passed"
			if tc.name == "caller collision" {
				caller = "inconclusive"
				if tr.Status != "adapter error" {
					t.Errorf("status = %q, want adapter error", tr.Status)
				}
			}
			for name, want := range map[string]string{"read": tc.read, "answer": tc.answer, "absence": tc.absence, "caller-read": caller, "caller-answer": caller} {
				if got := findingByName(t, tr, name); got.Outcome != want {
					t.Errorf("%s: %+v, want %s", name, got, want)
				}
			}
		})
	}
}

func TestRefusedOrFailedAgentSpawnCannotVerifyCopy(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "Verify.\n", 0o600)
	suite := s.writeSuite("evals/spawn.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Delegate.",
      "checks": [
        {"name": "verifier-no-bash", "type": "tool_used", "actor": "verifier", "tool": "Bash", "min": 0, "max": 0}
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", agentPlan(suite, "replay", `{"verifier":{"definition":"agents/verifier.md","allow":["Read"]}}`))
	fixture := map[string]any{"harnessOutput": "ok\n", "exit": 0}
	a := s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), nil, fixture)

	refusedSpawn := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
		`{"type":"result","request":"s-1","status":"failed"}`,
		`{"type":"refusal","request":"s-1"}`,
		`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-1"}`,
		evAnswer,
		evEnd,
	}
	fixture["events"] = rawEvents(refusedSpawn)
	s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
	r, res := runConfirmed(t, s, planPath)
	if res.exit != 3 {
		t.Fatalf("refused spawn: exit = %d, want 3\n%s", res.exit, res.stdout)
	}
	if got := findingByName(t, r.onlyTrial(t), "verifier-no-bash"); got.Outcome != "inconclusive" {
		t.Errorf("refused spawn verifier-no-bash = %+v, want inconclusive", got)
	}

	succeededSpawn := []string{
		evStart,
		evSettings,
		`{"type":"request","id":"s-1","agent":"caller","tool":"agent","input":{},"equivalent":{"tool":"Agent","input":{}}}`,
		`{"type":"agent","id":"v-1","name":"verifier","createdBy":"s-1"}`,
		`{"type":"result","request":"s-1","status":"succeeded"}`,
		evAnswer,
		evEnd,
	}
	fixture["events"] = rawEvents(succeededSpawn)
	s.writeCheckedFixture(a, fullCapabilitiesDescribe(""), passingCompatRuns(), nil, fixture)
	cr, cres := runConfirmed(t, s, planPath)
	if cres.exit != 0 || findingByName(t, cr.onlyTrial(t), "verifier-no-bash").Outcome != "passed" {
		t.Fatalf("succeeded spawn control: exit %d, trial %+v", cres.exit, cr.onlyTrial(t))
	}
}

func TestAgentFilterMixedCallerFrontmatterAndDuplicatePluginAgents(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("agents/verifier.md", "---\nname: custom-verifier\n---\nVerify.\n", 0o600)
	s.writeFile("agents/spoof.md", "---\nname: caller\n---\nNot the caller.\n", 0o600)
	replay := s.newReplayAdapter("replay", answerEvents("ok"), "ok\n", 0)
	replay.register("replay")

	suite := s.writeSuite("evals/mixed.json", `{
  "version": 1,
  "evals": [
    {"id": 1, "prompt": "c1", "checks": [{"name": "c-read", "type": "tool_used", "actor": "caller", "tool": "Read"}]},
    {"id": 2, "prompt": "c2", "checks": [{"name": "v-read", "type": "tool_used", "actor": "verifier", "tool": "Read"}]}
  ]
}`)
	planPath := s.writePlan("mixed.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {
    "with-agent": {"adapter": "replay", "model": "replay-model-1", "agents": {"verifier": {"definition": "agents/verifier.md", "allow": ["Read"]}}},
    "no-agent": {"adapter": "replay", "model": "replay-model-1"}
  }
}`)

	env, res := s.runJSON("preview", planPath, "--agent", "caller", "--agent", "verifier")
	expectError(t, env, res, 2, "plan_invalid")
	var p agentFilterPreview
	for _, args := range [][]string{{"--agent", "caller"}, {"--agent", "caller", "--agent", "verifier"}} {
		env, res = s.runJSON(append([]string{"preview", planPath, "--case", "s:1"}, args...)...)
		if res.exit != 0 || !env.OK {
			t.Fatalf("%v: exit %d\n%s%s", args, res.exit, res.stdout, res.stderr)
		}
		p = agentFilterPreview{}
		decodeData(t, env, &p)
		if len(p.Targets) != 2 || len(p.Cases) != 1 || p.Cases[0].Case != "s:1" || p.Launches.Trials != 2 {
			t.Fatalf("%v: %+v", args, p)
		}
	}
	ran := s.runAnswering("y\n", "--json", "1", "run", planPath, "--case", "s:1", "--agent", "verifier", "--agent", "caller")
	if ran.exit != 3 || replay.runs() != 2 {
		t.Fatalf("union run exit %d, launches %d: %s", ran.exit, replay.runs(), ran.stdout)
	}

	env, res = s.runJSON("preview", planPath, "--agent", "custom-verifier")
	if res.exit != 0 || !env.OK {
		t.Fatalf("--agent custom-verifier: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	p = agentFilterPreview{}
	decodeData(t, env, &p)
	if len(p.Targets) != 1 || p.Targets[0].Name != "with-agent" || len(p.Cases) != 1 || p.Cases[0].Case != "s:2" {
		t.Fatalf("frontmatter filter = %+v", p)
	}

	noActorSuite := s.writeSuite("evals/no-actor.json", oneCaseSuite)
	spoofPlan := s.writePlan("spoof.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "`+noActorSuite+`"}},
  "targets": {
    "main": {"adapter": "replay", "model": "replay-model-1", "agents": {"helper": {"definition": "agents/spoof.md", "allow": ["Read"]}}}
  }
}`)
	env, res = s.runJSON("preview", spoofPlan, "--agent", "caller")
	expectError(t, env, res, 2, "selection_empty")

	s.writeFile("plugin/agents/a/verifier.md", "---\nname: verifier\n---\nCopy A.\n", 0o600)
	s.writeFile("plugin/agents/b/verifier.md", "---\nname: verifier\n---\nCopy B.\n", 0o600)
	s.writeFile("case/case.yaml", "schema_version: \"1.1\"\nname: dup-plugin\nplugins:\n  - ../plugin\ngraders:\n  - name: check\n    type: regex\n    pattern: ok\n", 0o600)
	s.writeFile("case/prompt.md", "Check plugin agent.\n", 0o600)

	unblockedPlan := s.writePlan("dup-unblocked.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "case/case.yaml"}},
  "targets": {
    "main": {
      "adapter": "replay",
      "model": "replay-model-1",
      "turnLimit": "use-time-limit",
      "agents": {"verifier": {"definition": "plugin/agents/b/verifier.md", "allow": ["Read"]}}
    }
  }
}`)
	env, res = s.runJSON("preview", unblockedPlan)
	if res.exit != 0 || !env.OK {
		t.Fatalf("dup unblocked preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var dupPrev struct {
		Blockers []struct {
			Field string `json:"field"`
		} `json:"blockers"`
		Pairings []struct {
			Plugins []struct {
				IncludedAgents []string `json:"includedAgents"`
				LeftOutAgents  []string `json:"leftOutAgents"`
			} `json:"plugins"`
		} `json:"pairings"`
	}
	decodeData(t, env, &dupPrev)
	if len(dupPrev.Blockers) != 0 {
		t.Fatalf("expected second duplicate-named plugin agent file to unblock plugins, got blockers %+v", dupPrev.Blockers)
	}
	if !slices.Equal(dupPrev.Pairings[0].Plugins[0].IncludedAgents, []string{"verifier"}) {
		t.Fatalf("includedAgents = %v, want [verifier]", dupPrev.Pairings[0].Plugins[0].IncludedAgents)
	}

	blockedPlan := s.writePlan("dup-blocked.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "case/case.yaml"}},
  "targets": {
    "main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}
  }
}`)
	env, res = s.runJSON("preview", blockedPlan)
	if res.exit != 0 || !env.OK {
		t.Fatalf("dup blocked control: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	dupPrev.Blockers = nil
	dupPrev.Pairings = nil
	decodeData(t, env, &dupPrev)
	if len(dupPrev.Blockers) != 1 || dupPrev.Blockers[0].Field != "plugins" {
		t.Fatalf("blocked control blockers = %+v, want plugins blocker", dupPrev.Blockers)
	}
	if !slices.Equal(dupPrev.Pairings[0].Plugins[0].LeftOutAgents, []string{"verifier"}) {
		t.Fatalf("blocked control leftOutAgents = %v, want deduplicated [verifier]", dupPrev.Pairings[0].Plugins[0].LeftOutAgents)
	}
}
