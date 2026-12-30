package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDiffMapRequiresLinuxForPlatformSensitivePaths(t *testing.T) {
	cases := []struct {
		name           string
		paths          []string
		wantReason     string
		wantSubstrings []string
	}{
		{
			name:           "codex sandbox change",
			paths:          []string{"internal/codexcli/sandbox.go"},
			wantReason:     "codex-sandbox-launch",
			wantSubstrings: []string{"TestCodex"},
		},
		{
			name:           "claude launch check change",
			paths:          []string{"internal/claudecode/check.go"},
			wantReason:     "claude-sandbox-launch",
			wantSubstrings: []string{"TestACaseRunsOnClaudeCode", "TestClaude"},
		},
		{
			name:           "shared launch check change",
			paths:          []string{"internal/launchcheck/shell.go"},
			wantReason:     "launch-check-isolation",
			wantSubstrings: []string{"TestCodexGitWritableExceptHooksAndConfig", "TestCodexFileOnlyCheckProbesSiblingImage"},
		},
		{
			name:           "process lifecycle linux group change",
			paths:          []string{"internal/harness/group_linux.go"},
			wantReason:     "process-lifecycle-harness",
			wantSubstrings: []string{"TestACaseRunsOnClaudeCode", "TestCodexGitWritableExceptHooksAndConfig"},
		},
		{
			name:           "home isolation change",
			paths:          []string{"internal/home/open_linux.go"},
			wantReason:     "home-isolation",
			wantSubstrings: []string{"TestEvalspanHome", "TestHomeOthersCanChangeIsRefused"},
		},
		{
			name:           "trial workspace and fakes change",
			paths:          []string{"internal/trial/fakes.go"},
			wantReason:     "trial-workspace-fakes-setup",
			wantSubstrings: []string{"TestCodexDeclaredFakesRunSaveStateAndResistTampering", "TestFakeLaunchIntegrity"},
		},
		{
			name:           "pi harness change",
			paths:          []string{"internal/pi/pi.go"},
			wantReason:     "pi-launch-process",
			wantSubstrings: []string{"TestPi"},
		},
		{
			name:           "batch attempt launch change",
			paths:          []string{"internal/batch/attempt.go"},
			wantReason:     "batch-harness-launch",
			wantSubstrings: []string{"TestACaseRunsOnClaudeCode", "TestCodexGitWritableExceptHooksAndConfig"},
		},
		{
			name:           "linux sandbox infra change",
			paths:          []string{"tools/ci/linux-sandbox.sh"},
			wantReason:     "linux-runner-infra",
			wantSubstrings: []string{"TestACaseRunsOnClaudeCode", "TestCodexGitWritableExceptHooksAndConfig", "TestCodexFileOnlyCheckProbesSiblingImage"},
		},
		{
			name:           "linux runner provision and pre-push infra",
			paths:          []string{"tools/ci/linux-provision-inner.sh", "tools/ci/check-before-push.sh", "tools/ci/testcheck/main.go", "tools/ci/test-lib.sh", "tools/ci/test.sh", "tools/ci/linux-controls.sh", "tools/ci/linux-lib.sh"},
			wantReason:     "linux-runner-infra",
			wantSubstrings: []string{"TestACaseRunsOnClaudeCode", "TestCodexGitWritableExceptHooksAndConfig", "TestCodexFileOnlyCheckProbesSiblingImage"},
		},
		{
			name:           "shared cli signal handling and e2e harness infra",
			paths:          []string{"internal/cli/run.go", "e2e/main_test.go", "e2e/temp_folder_test.go"},
			wantReason:     "process-lifecycle-harness",
			wantSubstrings: []string{"TestACaseRunsOnClaudeCode", "TestCodexGitWritableExceptHooksAndConfig"},
		},
		{
			name:           "arbitrary linux-tagged file",
			paths:          []string{"internal/check/custom_linux.go"},
			wantReason:     "os-specific-code",
			wantSubstrings: []string{"TestACaseRunsOnClaudeCode", "TestCodexGitWritableExceptHooksAndConfig"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := mapDiff(tc.paths, "", false)
			if err != nil {
				t.Fatalf("mapDiff returned error: %v", err)
			}
			if !res.RequireLinux {
				t.Fatalf("expected requireLinux=true for %v, got false", tc.paths)
			}
			if res.Selector == "" {
				t.Fatalf("expected non-empty selector for %v", tc.paths)
			}
			if !containsString(res.Reasons, tc.wantReason) {
				t.Fatalf("expected reason %q in %v", tc.wantReason, res.Reasons)
			}
			for _, sub := range tc.wantSubstrings {
				if !strings.Contains(res.Selector, sub) {
					t.Fatalf("expected selector %q to contain %q", res.Selector, sub)
				}
			}
			if len(res.MatchedPaths) != len(tc.paths) {
				t.Fatalf("expected matchedPaths=%v, got %v", tc.paths, res.MatchedPaths)
			}
		})
	}
}

func TestDiffMapOppositeOutcomeControlUnrelatedPathsDoNotRequireLinux(t *testing.T) {
	paths := []string{
		"README.md",
		"docs/go-ci.md",
		"AGENTS.md",
		"CONTRIBUTING.md",
		"internal/stats/compare.go",
		"internal/check/regex.go",
		"e2e/regex_test.go",
		"e2e/statistics_test.go",
	}
	res, err := mapDiff(paths, "", false)
	if err != nil {
		t.Fatalf("mapDiff returned error: %v", err)
	}
	if res.RequireLinux {
		t.Fatalf("expected requireLinux=false for unrelated paths, got true (reasons=%v, matched=%v)", res.Reasons, res.MatchedPaths)
	}
	if res.Selector != "" {
		t.Fatalf("expected empty selector for unrelated paths, got %q", res.Selector)
	}
	if res.ChangedPaths != len(paths) {
		t.Fatalf("expected changedPaths=%d, got %d", len(paths), res.ChangedPaths)
	}
}

func TestDiffMapOverridesAndValidation(t *testing.T) {
	res, err := mapDiff([]string{"docs/go-ci.md"}, "", true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.RequireLinux {
		t.Fatalf("expected --require-linux override to set requireLinux=true")
	}
	if res.Selector == "" {
		t.Fatalf("expected --require-linux on unrelated diff to populate default real-harness selector")
	}
	if !containsString(res.Reasons, "explicit-require-linux") {
		t.Fatalf("expected explicit-require-linux reason, got %v", res.Reasons)
	}

	custom, err := mapDiff([]string{"internal/codexcli/sandbox.go"}, "^TestCodexGitWritableExceptHooksAndConfig$", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if custom.Selector != "^TestCodexGitWritableExceptHooksAndConfig$" {
		t.Fatalf("expected custom selector override, got %q", custom.Selector)
	}
	if !custom.RequireLinux {
		t.Fatalf("expected codex sandbox diff to keep requireLinux=true with custom selector")
	}

	if _, err := mapDiff([]string{"docs/go-ci.md"}, "[invalid-regex", false); err == nil {
		t.Fatalf("expected invalid selector regex to return an error")
	}
}

func TestDiffMapDeterministicOrderingAndFormatters(t *testing.T) {
	a, err := mapDiff([]string{"internal/pi/pi.go", "internal/codexcli/sandbox.go", "internal/pi/pi.go", ""}, "", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	b, err := mapDiff([]string{"internal/codexcli/sandbox.go", "internal/pi/pi.go"}, "", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if a.Selector != b.Selector || a.ChangedPaths != b.ChangedPaths {
		t.Fatalf("expected deterministic output: %+v vs %+v", a, b)
	}

	js, err := formatOutput(a, "json")
	if err != nil {
		t.Fatalf("json format failed: %v", err)
	}
	var decoded diffResult
	if err := json.Unmarshal([]byte(js), &decoded); err != nil {
		t.Fatalf("invalid json output %q: %v", js, err)
	}
	if !decoded.RequireLinux || decoded.Selector != a.Selector {
		t.Fatalf("decoded json mismatch: %+v", decoded)
	}

	kv, err := formatOutput(a, "kv")
	if err != nil {
		t.Fatalf("kv format failed: %v", err)
	}
	if !strings.Contains(kv, "require_linux=1\n") || !strings.Contains(kv, "selector="+a.Selector+"\n") {
		t.Fatalf("unexpected kv output: %q", kv)
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
