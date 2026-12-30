package main_test

import (
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type mapping struct {
	ChangedPaths int      `json:"changedPaths"`
	RequireLinux bool     `json:"requireLinux"`
	Selector     string   `json:"selector"`
	Reasons      []string `json:"reasons"`
	MatchedPaths []string `json:"matchedPaths"`
}

func TestDiffMap(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "diffmap")
	build := exec.Command("go", "build", "-o", bin, ".") //nolint:gosec // G204: output is in the test's private directory.
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build diffmap: %v: %s", err, out)
	}
	run := func(t *testing.T, paths string, args ...string) mapping {
		t.Helper()
		cmd := exec.Command(bin, args...) //nolint:gosec // G204: freshly built diffmap and fixed test arguments.
		cmd.Stdin = strings.NewReader(paths)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("diffmap %v: %v: %s", args, err, out)
		}
		var got mapping
		if err := json.Unmarshal(out, &got, json.RejectUnknownMembers(true)); err != nil {
			t.Fatal(err)
		}
		return got
	}

	const codex = "TestCodexGitWritableExceptHooksAndConfig"
	const image = "TestCodexFileOnlyCheckProbesSiblingImage"
	const claude = "TestACaseRunsOnClaudeCode"
	cases := []struct {
		path, reason string
		tests        []string
	}{
		{"internal/codexcli/sandbox.go", "codex-sandbox-launch", []string{codex, image, "TestACaseRunsOnCodexCLI"}},
		{"internal/claudecode/check.go", "claude-sandbox-launch", []string{claude, "TestEachBrokenLaunchSettingBlocksTheTrial"}},
		{"internal/launchcheck/shell.go", "launch-check-isolation", []string{codex, image}},
		{"internal/harness/group_linux.go", "process-lifecycle-harness", []string{claude, codex}},
		{"internal/home/open_linux.go", "home-isolation", []string{"TestHomeOthersCanChangeIsRefused"}},
		{"internal/trial/fakes.go", "trial-workspace-fakes-setup", []string{"TestCodexDeclaredFakesRunSaveStateAndResistTampering", "TestFakeLaunchIntegrity"}},
		{"internal/pi/pi.go", "pi-launch-process", []string{"TestPiRunsWithoutClaudeCode"}},
		{"internal/batch/attempt.go", "batch-harness-launch", []string{claude, codex}},
		{"internal/check/custom_linux.go", "os-specific-code", []string{claude, codex}},
		{"internal/plan/input.go", "input-protection", []string{"TestProtectedAndPrivateInputsAndSetupRejectedWithoutReading", "TestProtectedFilesCannotBeInputsThroughHardLinks"}},
		{"internal/plan/fake.go", "fakes-isolation", []string{"TestPolicyFakesPreviewAndValidation", "TestStagedFakeChangedAfterPreviewBlocksBeforeLaunch", "TestFakeLaunchIntegrity"}},
		{"internal/plan/skill.go", "skill-staging", []string{"TestSkillSourcesStaySeparateFromSignInAndWorkspaceInputs", "TestSkillSecurityAndStrictnessControls"}},
		{"internal/adapter/describe.go", "adapter-describe", []string{"TestDescribeOutputIsBounded", "TestAdapterNeverReceivesEvalSpanHome", "TestListDoesNotLaunchAnAdapterRemovedWhileDescribingAnother"}},
		{"e2e/input_fingerprints_test.go", "input-protection", nil},
		{"e2e/codex_test.go", "codex-sandbox-launch", nil},
		{"e2e/claude_launch_check_darwin_test.go", "claude-sandbox-launch", nil},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			got := run(t, tc.path)
			if !got.RequireLinux || got.Selector == "" || !slices.Contains(got.Reasons, tc.reason) || !slices.Equal(got.MatchedPaths, []string{tc.path}) {
				t.Fatalf("unexpected mapping: %+v", got)
			}
			want := tc.tests
			if want == nil {
				source, err := os.ReadFile(filepath.Join("../../..", tc.path))
				if err != nil {
					t.Fatal(err)
				}
				for _, match := range regexp.MustCompile(`(?m)^func (Test\w+)\(`).FindAllSubmatch(source, -1) {
					want = append(want, string(match[1]))
				}
				if len(want) == 0 {
					t.Fatal("no test declarations found")
				}
			}
			selector := regexp.MustCompile(got.Selector)
			for _, name := range want {
				if !selector.MatchString(name) {
					t.Errorf("%q misses %s", got.Selector, name)
				}
			}
		})
	}
	for _, path := range []string{"tools/ci/linux-sandbox.sh", "tools/ci/linux-provision-inner.sh", "tools/ci/check-before-push.sh", "tools/ci/testcheck/main.go", "tools/ci/test-lib.sh", "tools/ci/test.sh", "tools/ci/linux-controls.sh", "tools/ci/linux-lib.sh", "tools/ci/mise-lib.sh", "tools/ci/diffmap/main.go", "internal/cli/run.go", "e2e/main_test.go", "e2e/temp_folder_test.go"} {
		got := run(t, path)
		selector := regexp.MustCompile(got.Selector)
		if !got.RequireLinux || got.Selector == "" || !selector.MatchString(claude) || !selector.MatchString(codex) || !selector.MatchString(image) {
			t.Errorf("missing platform controls for %s: %+v", path, got)
		}
	}
	unrelated := "README.md\ndocs/go-ci.md\nAGENTS.md\nCONTRIBUTING.md\ninternal/stats/compare.go\ninternal/check/regex.go\ne2e/regex_test.go\ne2e/statistics_test.go"
	if got := run(t, unrelated); got.RequireLinux || got.Selector != "" || got.ChangedPaths != 8 {
		t.Fatalf("unrelated: %+v", got)
	}
	if got := run(t, unrelated, "--require-linux"); !got.RequireLinux || got.Selector == "" || !slices.Contains(got.Reasons, "explicit-require-linux") {
		t.Fatalf("forced: %+v", got)
	}
	if got := run(t, "internal/codexcli/sandbox.go", "--selector", "^"+codex+"$"); !got.RequireLinux || got.Selector != "^"+codex+"$" {
		t.Fatalf("override: %+v", got)
	}
	a := run(t, "internal/pi/pi.go\ninternal/codexcli/sandbox.go\ninternal/pi/pi.go\n\n")
	b := run(t, "internal/codexcli/sandbox.go\ninternal/pi/pi.go")
	if a.Selector != b.Selector || a.ChangedPaths != 2 || !slices.Equal(a.MatchedPaths, b.MatchedPaths) || !slices.Equal(a.Reasons, b.Reasons) {
		t.Fatalf("inconsistent output: %+v vs %+v", a, b)
	}
}
