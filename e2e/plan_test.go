package e2e

import (
	"strings"
	"testing"
)

func previewIn(t *testing.T, plan, suite string, extraFiles ...string) (envelope, commandOutput, *replayAdapter) {
	t.Helper()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	for _, f := range extraFiles {
		s.writeFile(f, "true\n", 0o600)
	}
	s.writeSuite("evals/geo.json", suite)
	env, res := s.runJSON("preview", s.writePlan("plan.json", plan))
	return env, res, replay
}

func previewError(t *testing.T, plan, suite, code, name string) {
	t.Helper()
	env, res, replay := previewIn(t, plan, suite)
	expectError(t, env, res, 2, code)
	if !strings.Contains(env.Error.Message, name) {
		t.Errorf("message %q doesn't name %s", env.Error.Message, name)
	}
	if replay.runs() != 0 {
		t.Errorf("the adapter ran %d times", replay.runs())
	}
}

func previewOK(t *testing.T, plan, suite string) {
	t.Helper()
	env, res, replay := previewIn(t, plan, suite)
	if res.exit != 0 {
		t.Fatalf("corrected input: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			Case   string `json:"case"`
			Checks []struct {
				Name string `json:"name"`
			} `json:"checks"`
		} `json:"cases"`
		Launches struct {
			Total int `json:"total"`
		} `json:"launches"`
	}
	decodeData(t, env, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "geo:7" || len(p.Cases[0].Checks) != 1 || p.Cases[0].Checks[0].Name != "names-capital" || p.Launches.Total != 1 {
		t.Errorf("corrected input previewed %s", env.Data)
	}
	if replay.runs() != 0 {
		t.Errorf("the adapter ran %d times", replay.runs())
	}
}

func TestPreviewWorksOfflineWithoutATerminal(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			Case   string `json:"case"`
			Prompt string `json:"prompt"`
			Trials int    `json:"trials"`
			Checks []struct {
				Name     string `json:"name"`
				Type     string `json:"type"`
				Pattern  string `json:"pattern"`
				Expected string `json:"expected"`
			} `json:"checks"`
		} `json:"cases"`
		Targets []struct {
			Name    string `json:"name"`
			Adapter string `json:"adapter"`
			Model   string `json:"model"`
		} `json:"targets"`
		Launches struct {
			Trials int `json:"trials"`
			Total  int `json:"total"`
		} `json:"launches"`
	}
	decodeData(t, env, &p)
	if len(p.Cases) != 1 || p.Cases[0].Case != "geo:7" || p.Cases[0].Trials != 1 || !strings.Contains(p.Cases[0].Prompt, "Veloria") {
		t.Errorf("cases = %+v", p.Cases)
	}
	if len(p.Cases[0].Checks) != 1 || p.Cases[0].Checks[0].Name != "names-capital" || p.Cases[0].Checks[0].Pattern != "Port Amsel" {
		t.Errorf("checks = %+v", p.Cases[0].Checks)
	}
	if len(p.Targets) != 1 || p.Targets[0].Name != "main" || p.Targets[0].Adapter != "replay" || p.Targets[0].Model != "replay-model-1" {
		t.Errorf("targets = %+v", p.Targets)
	}
	if p.Launches.Trials != 1 || p.Launches.Total != 1 {
		t.Errorf("launches = %+v", p.Launches)
	}
	if replay.runs() != 0 {
		t.Errorf("preview ran the adapter %d times", replay.runs())
	}
	plain := s.run("preview", planPath)
	for _, want := range []string{"geo:7", "Veloria", "names-capital", "Port Amsel", "main", "replay-model-1", "Launches: 1 trial"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain preview lacks %q:\n%s", want, plain.stdout)
		}
	}

	s.writeSuite("evals/geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "runs": 2,`, 1))
	decodeData(t, mustPreview(t, s, planPath), &p)
	if p.Launches.Total != 2 {
		t.Errorf("runs 2: %d launches", p.Launches.Total)
	}
	s.writePlan("plan.json", strings.Replace(planFor("evals/geo.json", "replay"), `"version": 1,`, `"version": 1, "trials": 3,`, 1))
	decodeData(t, mustPreview(t, s, planPath), &p)
	if p.Launches.Total != 3 {
		t.Errorf("trials 3: %d launches", p.Launches.Total)
	}
}

func TestPreviewCountsLargePlansWithoutLaunching(t *testing.T) {
	t.Parallel()
	s, replay, path := confirmSetup(t)
	plan := strings.Replace(planFor("evals/geo.json", "replay"), `"main":`, `"second":{"adapter":"replay","model":"replay-model-1"}, "main":`, 1)
	s.writePlan("plan.json", strings.Replace(plan, `"version":`, `"trials":1000000000,"version":`, 1))
	var p struct{ Launches struct{ Total int } }
	decodeData(t, mustPreview(t, s, path), &p)
	if p.Launches.Total != 2000000000 || replay.runs() != 0 {
		t.Errorf("preview %+v, launches %d", p, replay.runs())
	}
	s.writePlan("plan.json", strings.Replace(plan, `"version":`, `"trials":9223372036854775807,"version":`, 1))
	env, res := s.runJSON("preview", path)
	expectError(t, env, res, 2, "plan_invalid")
}

func mustPreview(t *testing.T, s *sandbox, planPath string) envelope {
	t.Helper()
	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s", res.exit, res.stdout)
	}
	return env
}

func TestUnknownFieldsAndDuplicateKeysAreErrorsThatNameThem(t *testing.T) {
	t.Parallel()
	plan := planFor("evals/geo.json", "replay")
	t.Run("unknown case field", func(t *testing.T) {
		t.Parallel()
		previewError(t, plan, strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "promt": "typo",`, 1), "case_invalid", `"promt"`)
	})
	t.Run("unknown check field", func(t *testing.T) {
		t.Parallel()
		previewError(t, plan, strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, `"pattern": "Port Amsel", "patern": "x"`, 1), "case_invalid", `"patern"`)
	})
	t.Run("duplicate case key", func(t *testing.T) {
		t.Parallel()
		previewError(t, plan, strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "id": 8,`, 1), "case_invalid", `duplicate key "id"`)
	})
	t.Run("unknown plan field", func(t *testing.T) {
		t.Parallel()
		previewError(t, strings.Replace(plan, `"version": 1,`, `"version": 1, "trails": 2,`, 1), oneCaseSuite, "plan_invalid", `"trails"`)
	})
	t.Run("unknown target field", func(t *testing.T) {
		t.Parallel()
		previewError(t, strings.Replace(plan, `"model": "replay-model-1"`, `"model": "replay-model-1", "modell": "x"`, 1), oneCaseSuite, "plan_invalid", `"modell"`)
	})
	t.Run("duplicate plan key", func(t *testing.T) {
		t.Parallel()
		previewError(t, strings.Replace(plan, `"version": 1,`, `"version": 1, "version": 1,`, 1), oneCaseSuite, "plan_invalid", `duplicate key "version"`)
	})
	t.Run("duplicate check name", func(t *testing.T) {
		t.Parallel()
		two := strings.Replace(oneCaseSuite, `{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}`,
			`{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}, {"name": "names-capital", "type": "regex", "pattern": "Amsel"}`, 1)
		previewError(t, plan, two, "case_invalid", `"names-capital"`)
	})
	t.Run("no checks", func(t *testing.T) {
		t.Parallel()
		previewError(t, plan, strings.Replace(oneCaseSuite, `{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}`, ``, 1), "case_invalid", `"checks"`)
	})
	t.Run("blank prompt", func(t *testing.T) {
		t.Parallel()
		previewError(t, plan, strings.Replace(oneCaseSuite, `"What is the capital of the invented country Veloria?"`, `"  "`, 1), "case_invalid", `"prompt"`)
	})
	t.Run("corrected input", func(t *testing.T) {
		t.Parallel()
		previewOK(t, plan, oneCaseSuite)
	})
}

func TestExplicitNullNeverSelectsADefault(t *testing.T) {
	t.Parallel()
	plan := planFor("evals/geo.json", "replay")
	previewError(t, strings.Replace(plan, `"version":`, `"trials":null,"version":`, 1), oneCaseSuite, "plan_invalid", "trials")
	previewError(t, strings.Replace(plan, `"file":`, `"cases":null,"file":`, 1), oneCaseSuite, "plan_invalid", "cases")
	previewError(t, plan, strings.Replace(oneCaseSuite, `"id":`, `"runs":null,"id":`, 1), "case_invalid", "runs")
	for _, key := range []string{"category", "flags", "match", "target"} {
		previewError(t, plan, strings.Replace(oneCaseSuite, `"pattern":`, `"`+key+`":null,"pattern":`, 1), "case_invalid", key)
	}
	previewOK(t, strings.Replace(plan, `"file":`, `"cases":[7],"file":`, 1),
		strings.Replace(oneCaseSuite, `"pattern":`, `"category":"correctness","flags":"i","match":"contains","pattern":`, 1))
}

func TestSettingsAndChecksNotBuiltYetAreRefusedByName(t *testing.T) {
	t.Parallel()
	plan := planFor("evals/geo.json", "replay")
	check := `{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}`
	for _, typ := range []string{"tool_used", "tool_order", "file_exists", "llm"} {
		t.Run("check type "+typ, func(t *testing.T) {
			t.Parallel()
			previewError(t, plan, strings.Replace(oneCaseSuite, check, `{"name": "c", "type": "`+typ+`"}`, 1), "check_type_not_built", typ)
		})
	}
	for _, field := range []string{`"target": "trace"`, `"actor": "caller"`, `"weight": 2`} {
		name := strings.Split(field, `"`)[1]
		t.Run("check field "+name, func(t *testing.T) {
			t.Parallel()
			code := "check_field_not_built"
			previewError(t, plan, strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, `"pattern": "Port Amsel", `+field, 1), code, name)
		})
	}
	for _, field := range []string{`"files": ["a.txt"]`, `"history": "h.json"`, `"max_turns": 3`} {
		name := strings.Split(field, `"`)[1]
		t.Run("case field "+name, func(t *testing.T) {
			t.Parallel()
			previewError(t, plan, strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, `+field+`,`, 1), "case_field_not_built", name)
		})
	}
	for _, field := range []string{`"defaults": {}`, `"judge": {}`, `"exceptions": []`, `"limits": {}`, `"policy": {}`, `"comparisons": []`, `"mappings": []`} {
		name := strings.Split(field, `"`)[1]
		t.Run("plan setting "+name, func(t *testing.T) {
			t.Parallel()
			previewError(t, strings.Replace(plan, `"version": 1,`, `"version": 1, `+field+`,`, 1), oneCaseSuite, "plan_setting_not_built", name)
		})
	}
	for _, field := range []string{`"limits": null`, `"judge": null`} {
		name := strings.Split(field, `"`)[1]
		t.Run("plan setting "+name+" as null", func(t *testing.T) {
			t.Parallel()
			previewError(t, strings.Replace(plan, `"version": 1,`, `"version": 1, `+field+`,`, 1), oneCaseSuite, "plan_setting_not_built", name)
		})
	}
	t.Run("case field files as null", func(t *testing.T) {
		t.Parallel()
		previewError(t, plan, strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "files": null,`, 1), "case_field_not_built", "files")
	})
	t.Run("check field weight as null", func(t *testing.T) {
		t.Parallel()
		previewError(t, plan, strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"`, `"pattern": "Port Amsel", "weight": null`, 1), "check_field_not_built", "weight")
	})
	t.Run("target setting effort on a registered adapter", func(t *testing.T) {
		t.Parallel()
		previewError(t, strings.Replace(plan, `"model": "replay-model-1"`, `"model": "replay-model-1", "effort": "high"`, 1), oneCaseSuite, "plan_setting_not_built", "effort")
	})
	t.Run("plugin-evals suite", func(t *testing.T) {
		t.Parallel()
		previewError(t, strings.Replace(plan, `"format": "evalspan"`, `"format": "plugin-evals"`, 1), oneCaseSuite, "plan_setting_not_built", "plugin-evals")
	})
	t.Run("unknown check type", func(t *testing.T) {
		t.Parallel()
		previewError(t, plan, strings.Replace(oneCaseSuite, check, `{"name": "c", "type": "script"}`, 1), "case_invalid", `"script"`)
	})
	t.Run("corrected input", func(t *testing.T) {
		t.Parallel()
		previewOK(t, plan, oneCaseSuite)
	})
}

func TestAShortModelNameIsInvalid(t *testing.T) {
	t.Parallel()
	previewError(t, strings.Replace(planFor("evals/geo.json", "replay"), "replay-model-1", "swift", 1), oneCaseSuite, "plan_model_short_name", "swift")
	previewOK(t, planFor("evals/geo.json", "replay"), oneCaseSuite)
}

func TestAProjectFileCanNameAnAdapterButNeverRegisterOne(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	suite := s.writeSuite("evals/geo.json", oneCaseSuite)
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))

	env, res := s.runJSON("preview", planPath)
	expectError(t, env, res, 2, "adapter_not_registered")
	answered := s.runAnswering("y\n", "--json", "1", "run", planPath)
	expectError(t, parseEnvelope(t, answered.commandOutput), answered.commandOutput, 2, "adapter_not_registered")

	withProgram := strings.Replace(planFor(suite, "replay"), `"adapter": "replay",`,
		`"adapter": "replay", "program": "`+scriptedAdapterBin+`",`, 1)
	s.writePlan("plan.json", withProgram)
	env, res = s.runJSON("preview", planPath)
	expectError(t, env, res, 2, "plan_invalid")
	if !strings.Contains(env.Error.Message, `"program"`) {
		t.Errorf("message %q doesn't name program", env.Error.Message)
	}
	s.writePlan("plan.json", strings.Replace(planFor(suite, "replay"), `"version": 1,`,
		`"version": 1, "adapters": {"replay": {"program": "`+scriptedAdapterBin+`"}},`, 1))
	env, res = s.runJSON("preview", planPath)
	expectError(t, env, res, 2, "plan_invalid")
	if replay.launches() != 0 {
		t.Errorf("an unregistered adapter was started %d times", replay.launches())
	}
	if got := s.list(); len(got) != 0 {
		t.Errorf("a plan registered adapters: %v", got)
	}

	s.writePlan("plan.json", planFor(suite, "replay"))
	replay.register("replay")
	if _, res := s.runJSON("preview", planPath); res.exit != 0 {
		t.Errorf("registered: exit %d\n%s", res.exit, res.stdout)
	}
}

func TestSuiteAliasesThatDifferOnlyInCaseAreRefused(t *testing.T) {
	t.Parallel()
	two := `{"version": 1, "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}, "Geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}}`
	previewError(t, two, oneCaseSuite, "plan_invalid", `"Geo"`)
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeSuite("evals/geo.json", oneCaseSuite)
	mustPreview(t, s, s.writePlan("plan.json", strings.Replace(two, `"Geo"`, `"geo2"`, 1)))
}

func TestTheSuggestedRegisterCommandQuotesTheName(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "ghost; touch owned"))
	env, res := s.runJSON("preview", planPath)
	expectError(t, env, res, 2, "adapter_not_registered")
	if !strings.Contains(env.Error.NextAction, `evalspan adapter register 'ghost; touch owned' PROGRAM`) {
		t.Errorf("next action = %q", env.Error.NextAction)
	}
	planPath = s.writePlan("plan.json", planFor("evals/geo.json", "ghost"))
	env, res = s.runJSON("preview", planPath)
	expectError(t, env, res, 2, "adapter_not_registered")
	if !strings.Contains(env.Error.NextAction, "evalspan adapter register ghost PROGRAM") {
		t.Errorf("next action = %q", env.Error.NextAction)
	}
}

func TestSetupAndEnvAreRefusedOnARegisteredAdapter(t *testing.T) {
	t.Parallel()
	plan := planFor("evals/geo.json", "replay")
	for _, field := range []string{`"setup": "setup.sh"`, `"env": {"EVAL_REGION": "north"}`} {
		name := strings.Split(field, `"`)[1]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env, res, replay := previewIn(t, plan, strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, `+field+`,`, 1), "evals/setup.sh")
			expectError(t, env, res, 2, "case_field_not_built")
			if !strings.Contains(env.Error.Message, name) || replay.runs() != 0 {
				t.Errorf("message %q, runs %d", env.Error.Message, replay.runs())
			}
		})
	}
	previewOK(t, plan, oneCaseSuite)
}
