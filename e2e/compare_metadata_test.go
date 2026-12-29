package e2e

import (
	"strings"
	"testing"
)

func TestSettingsMetadataConsistency(t *testing.T) {
	t.Parallel()
	settings := func(details string) string {
		return strings.TrimSuffix(evSettings, "}") + `,"details":` + details + `}`
	}
	cases := []struct {
		name, first, second string
		good                bool
		field               string
	}{
		{"unrelated changes", `{"sampleIndex":1,"contextFiles":["same.md"]}`, `{"sampleIndex":2,"contextFiles":["same.md"]}`, true, ""},
		{"context conflict", `{"contextFiles":["private-alpha"]}`, `{"contextFiles":["private-beta"]}`, false, "contextFiles"},
		{"denied conflict", `{"deniedReads":["private-alpha"]}`, `{"deniedReads":["private-beta"]}`, false, "deniedReads"},
		{"history conflict", `{"history":"private-alpha"}`, `{"history":"private-beta"}`, false, "history"},
		{"history file conflict", `{"historyFile":"private-alpha"}`, `{"historyFile":"private-beta"}`, false, "historyFile"},
		{"duplicate detail", `{"sampleIndex":1}`, `{"sampleIndex":1,"sampleIndex":2}`, false, "duplicate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			trial, result, out := runEvents(t, []string{evStart, settings(tc.first), settings(tc.second), evAnswer, evEnd}, 0)
			if tc.good {
				if out.exit != 0 || result.Outcome != "passed" || trial.Status != "completed" || trial.Events["settings"] != 2 || len(trial.Findings) != 1 || trial.Findings[0].Outcome != "passed" {
					t.Fatalf("exit %d outcome %s trial %+v", out.exit, result.Outcome, trial)
				}
			} else {
				if out.exit != 3 || result.Outcome != "incomplete" || trial.Status != "adapter error" {
					t.Fatalf("exit %d outcome %s trial %+v", out.exit, result.Outcome, trial)
				}
				text := out.stdout + out.stderr
				if !strings.Contains(text, tc.field) || strings.Contains(text, "private-alpha") || strings.Contains(text, "private-beta") {
					t.Fatalf("unsafe or missing diagnostic: %s", text)
				}
			}
		})
	}
}

func TestCompareMetadataRepeatedSettings(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	settings := func(i string) string {
		return strings.TrimSuffix(evSettings, "}") + `,"details":{"sampleIndex":` + i + `,"contextFiles":[]}}`
	}
	replay := s.newReplayAdapter("replay", []string{evStart, settings("1"), settings("2"), evAnswer, evEnd}, "", 0)
	replay.register("replay")
	s.writeSuite("evals/geo.json", oneCaseSuite)
	plan := s.writePlan("compare-plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"defaults":{"adapter":"replay","model":"replay-model-1"},"targets":{"alpha":{},"beta":{}},"comparisons":[{"baseline":"alpha","candidate":"beta","change":"full-configuration"}]}`)
	result, out := runConfirmed(t, s, plan)
	if out.exit != 0 || result.Outcome != "passed" {
		t.Fatalf("run exit %d outcome %s: %s", out.exit, result.Outcome, out.stdout)
	}
	ids := evalIDByTarget(t, result)
	env, res := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "full-configuration")
	if res.exit != 0 || !env.OK {
		t.Fatalf("compare exit %d: %s", res.exit, res.stdout)
	}
	var report compareReport
	decodeData(t, env, &report)
	if report.Counts.ComparedCases != 1 || report.Counts.ExcludedPairs != 0 {
		t.Fatalf("comparison counts %+v", report.Counts)
	}
	replay.setRun([]string{evStart, settings("1"), strings.Replace(settings("2"), `"contextFiles":[]`, `"contextFiles":["different"]`, 1), evAnswer, evEnd}, "", 0)
	broken, badOut := runConfirmed(t, s, plan)
	if badOut.exit != 3 || broken.Outcome != "incomplete" {
		t.Fatalf("conflict run exit %d outcome %s: %s", badOut.exit, broken.Outcome, badOut.stdout)
	}
	brokenIDs := evalIDByTarget(t, broken)
	badEnv, badRes := s.runJSON("compare", ids["alpha"], brokenIDs["beta"], "--change", "full-configuration")
	if badRes.exit != 0 || !badEnv.OK {
		t.Fatalf("conflict compare exit %d: %s", badRes.exit, badRes.stdout)
	}
	var badReport compareReport
	decodeData(t, badEnv, &badReport)
	if badReport.Counts.Inconclusive != 1 || badReport.Counts.Unchanged != 0 {
		t.Fatalf("conflicting trial was not inconclusive: %+v", badReport.Counts)
	}
}
