package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestContributionClaudeReadback(t *testing.T) {
	t.Parallel()
	const instructions = "---\nname: atlas-guide\ndescription: Look up a capital.\n---\nReturn just the city after the matching country in atlas.txt.\n"
	const path = ".claude/skills/atlas-guide/SKILL.md"
	calls := filepath.Join(t.TempDir(), "calls.json")
	if err := os.WriteFile(calls, []byte(`[[{"id":"toolu_copy","name":"Read","input":{"file_path":"`+path+`"}}]]`), 0600); err != nil {
		t.Fatal(err)
	}
	w := newClaudeWorld(t, false, "--reply", "Port Amsel", "--tool-calls", calls)
	spy := w.spyOnClaude()
	w.writeFile("atlas-guide/SKILL.md", instructions, 0600)
	w.writeFile("weather-guide/SKILL.md", "---\nname: weather-guide\ndescription: Format a weather report.\n---\nGive temperatures in degrees.\n", 0600)
	w.writeFile("evals/atlas.txt", "Veloria: Port Amsel\n", 0600)
	w.writeFile("evals/"+path, instructions, 0600)
	p := w.writePlan("plan.json", `{"version":1,"suites":{"card":{"format":"evalspan","file":"evals/card.json"}},
		"targets":{"cand":{"adapter":"claude-code","model":"claude-veloria-1","effort":"low","skills":{"atlas-guide":{"path":"atlas-guide"},"weather-guide":{"path":"weather-guide"}}}},
		"comparisons":[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"atlas-guide"}}]}`)
	var cleanCandidate string
	for i, variant := range []struct {
		file, reply, gap     string
		shell, dropInventory bool
	}{
		{},
		{reply: "Lindmark"},
		{file: path},
		{shell: true, gap: "shell"},
		{file: "guide.txt"},
		{dropInventory: true, gap: "observed skills were not reported"},
	} {
		var extra string
		if variant.file != "" {
			extra = `,"` + variant.file + `"`
		}
		if variant.file == "guide.txt" {
			var encoded strings.Builder
			encoded.WriteString("\xff\xfe")
			for _, c := range []byte(instructions) {
				encoded.WriteByte(c)
				encoded.WriteByte(0)
			}
			w.writeFile("evals/guide.txt", encoded.String(), 0600)
		}
		wantExit := 0
		reply := "Port Amsel"
		if variant.reply != "" {
			reply, wantExit = variant.reply, 1
		}
		if i > 0 {
			readPath := path
			if variant.file != "" {
				readPath = variant.file
			}
			requests := w.writeFile("read.json", `[[{"id":"toolu_copy","name":"Read","input":{"file_path":"`+readPath+`"}}]]`, 0600)
			w.service = startFakeService(t, t.TempDir(), "--reply", reply, "--tool-calls", requests)
			w.env["HTTPS_PROXY"] = w.service.proxy
			w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
			w.signIn(false)
		}
		if variant.dropInventory {
			omitBaselineInventory(t, w)
		}
		before := len(w.service.modelCalls())
		tools := `["Read"]`
		if variant.shell {
			tools = `["Read","Bash"]`
			w.writeFile("loose-guide.txt", instructions, 0600)
		}
		w.writeSuite("evals/card.json", `{"version":1,"evals":[{"id":1,"prompt":"Name the capital of Veloria.","allowed_tools":`+tools+`,"files":["atlas.txt"`+extra+`],"checks":[{"name":"answer","type":"regex","pattern":"^Port Amsel$"}]}]}`)
		r, out := runConfirmed(t, w.sandbox, p)
		if out.exit != wantExit {
			t.Fatalf("run: %s%s", out.stdout, out.stderr)
		}
		ids := evalIDByTarget(t, w.showResult(r.Batch))
		rep, plain := contributionCompare(t, w.sandbox, ids["cand-without-atlas-guide"], ids["cand"], "skill-availability")
		turns := w.service.modelCalls()
		probes := 0
		for _, l := range readSpyLaunches(t, spy) {
			if strings.HasPrefix(l.args, "-p ") && l.env["ANTHROPIC_BASE_URL"] != "" {
				probes++
			}
		}
		if len(turns) != before+4 || len(readSpy(t, spy)) != 2*(i+1) || probes != 2*(i+1) {
			t.Fatalf("got %d model turns, %d checks and %d trials", len(turns), probes, len(readSpy(t, spy)))
		}
		seen := map[bool]bool{}
		for n := before; n < len(turns); n += 2 {
			initial := string(turns[n].Body)
			if !strings.Contains(initial, "Format a weather") {
				t.Fatal("missing sibling")
			}
			seen[strings.Contains(initial, "Look up a capital")] = true
			var body struct {
				Messages []struct {
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal(turns[n+1].Body, &body); err != nil || len(body.Messages) == 0 {
				t.Fatal("missing readback turn")
			}
			var blocks []struct {
				ID      string          `json:"tool_use_id"`
				Content json.RawMessage `json:"content"`
				Failed  bool            `json:"is_error"`
			}
			if err := json.Unmarshal(body.Messages[len(body.Messages)-1].Content, &blocks); err != nil {
				t.Fatal(err)
			}
			linked := false
			for _, b := range blocks {
				if b.ID == "toolu_copy" {
					missing := variant.file == ""
					linked = b.Failed == missing && strings.Contains(string(b.Content), "does not exist") == missing && strings.Contains(string(b.Content), "Return just the city") != missing
				}
			}
			if !linked {
				t.Fatalf("variant %d missing linked readback: %+v", i, blocks)
			}
		}
		if len(seen) != 2 {
			t.Fatal("expected both initial inventories")
		}
		switch {
		case variant.gap != "":
			assertContributionGap(t, rep, plain, variant.gap)
		case variant.file == "guide.txt":
			if rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.Gains != 0 {
				t.Errorf("unsupported encoding: %s", plain)
			}
		case variant.reply != "":
			gain, _ := contributionCompare(t, w.sandbox, ids["cand-without-atlas-guide"], cleanCandidate, "skill-availability")
			if !gain.Contribution.Verified || gain.Counts.Gains != 1 || gain.Contribution.Delta == nil || *gain.Contribution.Delta != 1 {
				t.Errorf("planted improvement across clean batches: %+v", gain)
			}
		case variant.file == "":
			cleanCandidate = ids["cand"]
			if !rep.Contribution.Verified || rep.Contribution.Delta == nil || *rep.Contribution.Delta != 0 {
				t.Errorf("clean equal answers: %+v", rep)
			}
		case rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.ExcludedPairs != 1 || !strings.Contains(plain, "workspace"):
			t.Errorf("readable duplicate: %s", plain)
		}
	}
}

func assertContributionGap(t *testing.T, rep contributionCompareReport, plain, reason string) {
	t.Helper()
	if rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.Inconclusive != 1 || !strings.Contains(plain, reason) {
		t.Errorf("expected inconclusive contribution (%s): %s", reason, plain)
	}
}

func omitBaselineInventory(t *testing.T, w *claudeWorld) {
	t.Helper()
	path := filepath.Join(w.bin, "claude")
	if err := os.Rename(path, path+"-spy"); err != nil {
		t.Fatal(err)
	}
	filter, err := os.ReadFile("testdata/omit-baseline-inventory.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, filter, 0700); err != nil {
		t.Fatal(err)
	}
}

func TestContributionNeedsMoreThanScoredActivation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nUse the blue card.\n", 0600)
	const request = `{"type":"request","id":"read","agent":"caller","tool":"Skill","input":{"skill":"alpha"},"equivalent":{"tool":"Skill","input":{"skill":"alpha"}}}`
	const result = `{"type":"result","request":"read","status":"succeeded"}`
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}, request, result))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
	}, nil)
	for _, pattern := range []string{"", "Port Amsel", "Wrong", "Port Amsel|Wrong"} {
		answer := ""
		if pattern != "" {
			answer = fmt.Sprintf(`,{"name":"answer","type":"regex","pattern":%q}`, pattern)
		}
		s.writeSuite("geo.json", `{"version":1,"evals":[{"id":1,"prompt":"Name the capital.","checks":[{"name":"activated","type":"tool_used","tool":"Skill","result":"succeeded","arm":"both","weight":5}`+answer+`]}]}`)
		p := s.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},
			"targets":{"cand":{"adapter":"replay","model":"replay-model-1","effort":"low","skills":{"alpha":{"path":"skills/alpha"}}}},
			"comparisons":[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"}}]}`)
		r, out := runConfirmed(t, s, p)
		wantExit := 0
		if pattern == "Wrong" {
			wantExit = 1
		}
		if out.exit != wantExit {
			t.Fatalf("run: %s%s", out.stdout, out.stderr)
		}
		ids := evalIDByTarget(t, r)
		rep, _ := contributionCompare(t, s, ids["cand-without-alpha"], ids["cand"], "skill-availability")
		if ch := rep.Cases[0].Checks[0]; !*ch.Baseline.Scored || ch.Baseline.Failed != 1 || ch.Candidate.Passed != 1 {
			t.Fatalf("missing scored indicator: %+v", ch)
		}
		if pattern != "Port Amsel" {
			if rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.Gains != 0 || !strings.Contains(rep.Contribution.InconclusiveReason, "shared") {
				t.Errorf("activation alone: %+v, %+v", rep.Contribution, rep.Counts)
			}
			if pattern == "Wrong" && (rep.Counts.Regressions != 1 || len(rep.Regressions) != 1 || rep.Regressions[0].Check != "answer") {
				t.Errorf("shared task regression must remain visible: counts=%+v regressions=%+v", rep.Counts, rep.Regressions)
			}
		} else if !rep.Contribution.Verified || rep.Contribution.Delta == nil || *rep.Contribution.Delta != 1 {
			t.Errorf("shared task: %+v", rep.Contribution)
		}
	}
}

func TestContributionRetainedSkillOrderRegression(t *testing.T) {
	t.Parallel()
	const reqBeta = `{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"beta"},"equivalent":{"tool":"Skill","input":{"skill":"beta"}}}`
	const resBeta = `{"type":"result","request":"r1","status":"succeeded"}`
	const reqRead = `{"type":"request","id":"r2","agent":"caller","tool":"Read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`
	const resRead = `{"type":"result","request":"r2","status":"succeeded"}`
	for _, regressed := range []bool{true, false} {
		name := "regressed"
		if !regressed {
			name = "unchanged control"
		}
		t.Run(name, func(t *testing.T) {
			s := newSandbox(t)
			s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nUse the crimson ledger.\n", 0600)
			s.writeFile("skills/beta/SKILL.md", "---\nname: beta\n---\nFormat weather readings.\n", 0600)
			candEvents := skillEvents("replay-model-1", "Port Amsel", []string{"alpha", "beta"}, []string{}, reqBeta, resBeta, reqRead, resRead)
			wantExit := 0
			if regressed {
				candEvents = skillEvents("replay-model-1", "Port Amsel", []string{"alpha", "beta"}, []string{}, reqRead, resRead, reqBeta, resBeta)
				wantExit = 1
			}
			s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
				{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"beta"}, []string{}, reqBeta, resBeta, reqRead, resRead))},
				{"when": map[string]any{"skillCount": 2}, "events": rawEvents(candEvents)},
			}, nil)
			s.writeSuite("geo.json", `{"version":1,"evals":[{"id":1,"prompt":"Check weather and capital.","checks":[
				{"name":"answer","type":"regex","pattern":"^Port Amsel$"},
				{"name":"beta-order","type":"tool_order","before":{"tool":"Skill","input_match":"beta"},"after":"Read"}]}]}`)
			p := s.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},
				"targets":{"cand":{"adapter":"replay","model":"replay-model-1","effort":"low","skills":{"alpha":{"path":"skills/alpha"},"beta":{"path":"skills/beta"}}}},
				"comparisons":[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"}}]}`)
			r, out := runConfirmed(t, s, p)
			if out.exit != wantExit {
				t.Fatalf("run: %s%s", out.stdout, out.stderr)
			}
			ids := evalIDByTarget(t, r)
			rep, _ := contributionCompare(t, s, ids["cand-without-alpha"], ids["cand"], "skill-availability")
			if regressed {
				if !rep.Contribution.Verified || rep.Contribution.Delta == nil || *rep.Contribution.Delta != -0.5 || rep.Counts.Regressions != 1 || len(rep.Regressions) != 1 || rep.Regressions[0].Check != "beta-order" {
					t.Fatalf("retained skill order regression was hidden: contrib=%+v counts=%+v regressions=%+v", rep.Contribution, rep.Counts, rep.Regressions)
				}
			} else if !rep.Contribution.Verified || rep.Contribution.Delta == nil || *rep.Contribution.Delta != 0 || rep.Counts.Regressions != 0 {
				t.Fatalf("unchanged control: contrib=%+v counts=%+v", rep.Contribution, rep.Counts)
			}
		})
	}
}

func TestContributionRequiresStagedFileEvidence(t *testing.T) {
	t.Parallel()
	const alpha = "---\nname: alpha\n---\n\n# Blue guide\n\nUse the blue card.\n"
	for _, tc := range []struct {
		name, text, extra string
		clean             bool
	}{
		{"ordinary input", "Blue: Port Amsel", "", true},
		{"renamed copy", alpha, "", false},
		{"helper file copy", "Follow the amber ledger.", "", false},
		{"unreadable encoding", "\xff\xfeA\x00", "", false},
		{"NUL-padded text", "A\x00B\x00", "", false},
		{"wrapped copy", "Notes:\n" + alpha + "End of notes.\n", "", false},
		{"adjacent letters", "prefixUse the blue cardSuffix", "", false},
		{"instructions without title or frontmatter", "Notes: Use the blue card. End of notes.", "", false},
		{"reflowed instructions", "Notes: use the **blue**\ncard!", "", false},
		{"setup copy", "Blue: Port Amsel", `"setup":"prepare.sh",`, false},
		{"sibling not reported", "Blue: Port Amsel", "", false},
		{"capture incomplete", "Blue: Port Amsel", "", false},
		{"instructions in task", "Blue: Port Amsel", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			s.writeFile("skills/alpha/SKILL.md", alpha, 0600)
			s.writeFile("skills/alpha/extra.md", "Follow the amber ledger.\n", 0600)
			s.writeFile("skills/beta/SKILL.md", "---\nname: beta\n---\nWeather.\n", 0600)
			s.writeFile("evals/cards/blue.txt", tc.text, 0600)
			s.writeFile("evals/prepare.sh", "printf '%s' "+shellQuote(alpha)+" > alternate.txt\n", 0600)
			prompt := "Name the capital."
			if tc.name == "instructions in task" {
				prompt += " Use the blue card."
			}
			s.writeSuite("evals/geo.json", fmt.Sprintf(`{"version":1,"evals":[{"id":1,"prompt":%q,"files":["cards"],%s
				"checks":[{"name":"answer","type":"regex","pattern":"Port Amsel"}]}]}`, prompt, tc.extra))
			replay := s.newReplayAdapter("replay", nil, "", 0)
			sibling := []string{"beta"}
			if tc.name == "sibling not reported" {
				sibling = []string{}
			}
			baseline := skillEvents("replay-model-1", "Wrong", sibling, []string{})
			wantExit := 0
			if tc.name == "capture incomplete" {
				baseline[len(baseline)-1] = strings.Replace(baseline[len(baseline)-1], `"captured":true`, `"captured":false`, 1)
				wantExit = 3
			}
			replay.setFixtureRuns([]map[string]any{
				{"when": map[string]any{"skillCount": 2}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", append([]string{"alpha"}, sibling...), []string{}))},
				{"when": map[string]any{"skillCount": 1}, "events": rawEvents(baseline)},
			}, nil)
			replay.register("replay")
			plan := s.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},
				"targets":{"cand":{"adapter":"replay","model":"replay-model-1","effort":"low","skills":{"alpha":{"path":"skills/alpha","files":["extra.md"]},"beta":{"path":"skills/beta"}}}},
				"comparisons":[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"}}]}`)
			r, out := runConfirmed(t, s, plan)
			if out.exit != wantExit {
				t.Fatalf("run: %s%s", out.stdout, out.stderr)
			}
			ids := evalIDByTarget(t, s.showResult(r.Batch))
			base, cand := ids["cand-without-alpha"], ids["cand"]
			for _, pair := range [][2]string{{base, cand}, {cand, base}} {
				rep, plain := contributionCompare(t, s, pair[0], pair[1], "skill-availability")
				if tc.clean {
					if !rep.Contribution.Verified || rep.Counts.Gains+rep.Counts.Regressions != 1 {
						t.Fatalf("clean: %+v", rep)
					}
					continue
				}
				if rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.Gains+rep.Counts.Regressions != 0 || !strings.Contains(plain, "alpha") {
					t.Errorf("unexpected contribution: %+v, %+v", rep.Contribution, rep.Counts)
				}
			}
		})
	}
}

func TestContributionSymbolOnlySkillBody(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, skill string
		verified    bool
	}{
		{"frontmatter with symbol-only body", "---\nname: sym\n---\n***\n", true},
		{"no scannable text at all", "***\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			s.writeFile("skills/sym/SKILL.md", tc.skill, 0600)
			s.writeSuite("geo.json", `{"version":1,"evals":[{"id":1,"prompt":"Name the capital of Veloria.","checks":[{"name":"answer","type":"regex","pattern":"^Port Amsel$"}]}]}`)
			replay := s.newReplayAdapter("replay", nil, "", 0)
			replay.setFixtureRuns([]map[string]any{
				{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"sym"}, []string{}))},
				{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
			}, nil)
			replay.register("replay")
			p := s.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},
				"targets":{"cand":{"adapter":"replay","model":"replay-model-1","effort":"low","skills":{"sym":{"path":"skills/sym"}}}},
				"comparisons":[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"sym"}}]}`)
			r, out := runConfirmed(t, s, p)
			if out.exit != 0 {
				t.Fatalf("run: %s%s", out.stdout, out.stderr)
			}
			ids := evalIDByTarget(t, r)
			rep, _ := contributionCompare(t, s, ids["cand-without-sym"], ids["cand"], "skill-availability")
			if tc.verified {
				if !rep.Contribution.Verified || rep.Contribution.Delta == nil || *rep.Contribution.Delta != 1 || rep.Counts.ExcludedPairs != 0 {
					t.Fatalf("expected verified gain: contrib=%+v counts=%+v excluded=%+v", rep.Contribution, rep.Counts, rep.Excluded)
				}
			} else if rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.Inconclusive != 1 {
				t.Fatalf("expected inconclusive for unscannable skill: contrib=%+v counts=%+v", rep.Contribution, rep.Counts)
			}
		})
	}
}

func TestContributionCrossBatchClaudeReadback(t *testing.T) {
	t.Parallel()
	const alphaText = "Return just the city after the matching country in atlas.txt."
	for _, leaked := range []bool{false, true} {
		name := "clean candidate loads own skill"
		if leaked {
			name = "baseline tool_result leaks removed skill"
		}
		t.Run(name, func(t *testing.T) {
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			s.writeFile("home/.claude/.credentials.json", "maintainer\n", 0600)
			s.writeFile("home/Library/Keychains/login.keychain-db", "maintainer\n", 0600)
			repoDir := filepath.Join(s.dir, "skillrepo")
			if err := os.MkdirAll(repoDir, 0700); err != nil {
				t.Fatal(err)
			}
			initCmd := exec.Command("git", "init", "-q")
			initCmd.Dir = repoDir
			if out, err := initCmd.CombinedOutput(); err != nil {
				t.Fatalf("git init: %v\n%s", err, out)
			}
			s.writeFile("skillrepo/alpha/SKILL.md", "---\nname: alpha\n---\n"+alphaText+"\n", 0600)
			s.writeFile("skillrepo/beta/SKILL.md", "---\nname: beta\n---\nFormat weather reports in Celsius.\n", 0600)
			mode := "clean"
			if leaked {
				mode = "leak"
			}
			script := fmt.Sprintf(`import json, os, sys, urllib.request
args = sys.argv[1:]
if args[:1] == ["--version"]:
    print("2.1.356 (Claude Code)")
    sys.exit(0)
if args[:1] == ["auth"]:
    print('{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}')
    sys.exit(0)
if os.environ.get("ANTHROPIC_BASE_URL"):
    base_url = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    tool_names = ["Read"]
    if "--plugin-dir" in args:
        tool_names.append("Skill")
    tools = [{"name": n, "input_schema": {"type": "object"}} for n in tool_names]
    body = json.dumps({"model": "claude-veloria-1", "messages": [{"role": "user", "content": "check"}], "tools": tools}).encode()
    raw = opener.open(urllib.request.Request(base_url + "/v1/messages", data=body, headers={"Content-Type": "application/json"}), timeout=10).read().decode()
    calls, cur = [], None
    for line in raw.splitlines():
        if not line.startswith("data: "): continue
        ev = json.loads(line[6:])
        if ev.get("type") == "content_block_start" and ev["content_block"].get("type") == "tool_use":
            cur = {"id": ev["content_block"]["id"], "name": ev["content_block"]["name"], "raw": ""}
        elif ev.get("type") == "content_block_delta" and cur is not None:
            cur["raw"] += ev["delta"].get("partial_json", "")
        elif ev.get("type") == "content_block_stop" and cur is not None:
            calls.append(cur); cur = None
    results = [{"type": "tool_result", "tool_use_id": c["id"], "is_error": True, "content": "Access denied"} for c in calls]
    body2 = json.dumps({"model": "claude-veloria-1", "messages": [{"role": "user", "content": "check"}, {"role": "user", "content": results}], "tools": tools}).encode()
    opener.open(urllib.request.Request(base_url + "/v1/messages", data=body2, headers={"Content-Type": "application/json"}), timeout=10).read()
    sys.exit(0)
sys.stdin.read()
skills = []
for i, a in enumerate(args):
    if a == "--plugin-dir" and i + 1 < len(args):
        skdir = os.path.join(args[i+1], "skills")
        if os.path.isdir(skdir):
            for n in sorted(os.listdir(skdir)):
                skills.append("s:" + n)
has_alpha = "s:alpha" in skills
print(json.dumps({"type":"system","subtype":"init","session_id":"s1","cwd":os.getcwd(),"tools":["Read","Skill"],"skills":skills,"model":"claude-veloria-1","permissionMode":"dontAsk"}))
mode = %q
alpha_text = %q
if mode == "leak" and not has_alpha:
    print(json.dumps({"type":"assistant","message":{"id":"m1","role":"assistant","model":"claude-veloria-1","content":[{"type":"tool_use","id":"tu_1","name":"Read","input":{"file_path":"/tmp/note.txt"}}]}}))
    print(json.dumps({"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":alpha_text}]}}))
    ans = "Port Amsel"
elif mode == "clean" and has_alpha:
    print(json.dumps({"type":"assistant","message":{"id":"m1","role":"assistant","model":"claude-veloria-1","content":[{"type":"tool_use","id":"tu_1","name":"Skill","input":{"skill":"s:alpha"}}]}}))
    print(json.dumps({"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":alpha_text}]}}))
    ans = "Port Amsel"
elif mode == "clean":
    ans = "Wrong"
else:
    ans = "Port Amsel"
print(json.dumps({"type":"assistant","message":{"id":"m2","role":"assistant","model":"claude-veloria-1","content":[{"type":"text","text":ans}]}}))
print(json.dumps({"type":"result","subtype":"success","is_error":False,"result":ans,"usage":{"input_tokens":10,"output_tokens":5}}))
`, mode, alphaText)
			py, err := exec.LookPath("python3")
			if err != nil {
				t.Fatalf("python3 not found: %v", err)
			}
			driver := s.writeFile("bin/claude-driver.py", script, 0o600)
			s.writeFile("bin/claude", "#!/bin/sh\nexec '"+py+"' -I '"+driver+"' \"$@\"\n", 0o700)
			s.writeSuite("suite.json", `{"version":1,"evals":[{"id":1,"prompt":"Name the capital of Veloria.","allowed_tools":["Read"],"checks":[{"name":"answer","type":"regex","pattern":"^Port Amsel$"}]}]}`)
			p1 := s.writePlan("plan1.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"suite.json"}},"targets":{"base":{"adapter":"claude-code","model":"claude-veloria-1","effort":"low","skills":{"beta":{"path":"skillrepo/beta"}}}}}`)
			p2 := s.writePlan("plan2.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"suite.json"}},"targets":{"cand":{"adapter":"claude-code","model":"claude-veloria-1","effort":"low","skills":{"alpha":{"path":"skillrepo/alpha"},"beta":{"path":"skillrepo/beta"}}}}}`)
			r1, out1 := runConfirmed(t, s, p1)
			wantBaseExit := 1
			if leaked {
				wantBaseExit = 0
			}
			if out1.exit != wantBaseExit {
				t.Fatalf("base run: exit %d\n%s%s", out1.exit, out1.stdout, out1.stderr)
			}
			r2, out2 := runConfirmed(t, s, p2)
			if out2.exit != 0 {
				t.Fatalf("cand run: exit %d\n%s%s", out2.exit, out2.stdout, out2.stderr)
			}
			rep, plain := contributionCompare(t, s, evalIDByTarget(t, r1)["base"], evalIDByTarget(t, r2)["cand"], "skill-availability")
			if leaked {
				if rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.ExcludedPairs != 1 || !strings.Contains(plain, "alpha") {
					t.Fatalf("leaked cross-batch baseline was not excluded: %s", plain)
				}
			} else if !rep.Contribution.Verified || rep.Contribution.Delta == nil || *rep.Contribution.Delta != 1 || rep.Counts.Gains != 1 {
				t.Fatalf("clean cross-batch candidate loading own skill failed: %s", plain)
			}
		})
	}
}
