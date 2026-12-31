package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

var defaultLinuxControlTerms = []string{
	"TestACaseRunsOnClaudeCode",
	"TestCodexFileOnlyCheckProbesSiblingImage",
	"TestCodexGitWritableExceptHooksAndConfig",
	"TestPiRunsWithoutClaudeCode",
}

var defaultLinuxControlSelector = strings.Join(defaultLinuxControlTerms, "|")

type diffResult struct {
	ChangedPaths int      `json:"changedPaths"`
	RequireLinux bool     `json:"requireLinux"`
	Selector     string   `json:"selector"`
	Reasons      []string `json:"reasons"`
	MatchedPaths []string `json:"matchedPaths"`
}

type pathRule struct {
	reason string
	match  func(string) bool
	terms  []string
}

var pathRules = []pathRule{
	{
		reason: "codex-sandbox-launch",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/codexcli/") ||
				matchPathGlob(p, "e2e/codex_*.go") ||
				p == "e2e/launch_check_continuation_regression_test.go"
		},
		terms: []string{"Test.*Codex"},
	},
	{
		reason: "claude-sandbox-launch",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/claudecode/") ||
				matchPathGlob(p, "e2e/claude_*.go")
		},
		terms: []string{
			"TestACaseRunsOnClaudeCode",
			"TestASimultaneousRefreshLeavesBothSignedIn",
			"TestATrialStillDoesItsWorkInsideTheSandbox",
			"TestBrokenLaunchSettingsThatOnlyMacOSCanProduceBlockTheTrial",
			"TestClaude",
			"TestEachBrokenLaunchSettingBlocksTheTrial",
			"TestInterruptedTrial",
			"TestRawOutputStorageFailureStopsTheBatch",
			"TestTheLaunchCheckUsesTheShippedFakeModelAndTheTrialsSettings",
		},
	},
	{
		reason: "pi-launch-process",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/pi/") ||
				matchPathGlob(p, "e2e/pi_*.go")
		},
		terms: []string{
			"TestCopiedPiSignInsRaceAndOneRefreshIsRejected",
			"TestPi",
		},
	},
	{
		reason: "launch-check-isolation",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/launchcheck/") ||
				strings.HasPrefix(p, "internal/denied/") ||
				strings.HasPrefix(p, "internal/batch/protected") ||
				p == "e2e/denied_paths_test.go" ||
				p == "e2e/protected_reads_test.go" ||
				p == "e2e/protected_probes_test.go"
		},
		terms: []string{
			"TestClaudeRealProbesSingleFileWorktreeSubmoduleAndHomeRepo",
			"TestClaudeStoppedVsLeakedAndSignInReadControls",
			"TestCodexEachBrokenLaunchSettingBlocksTheTrial",
			"TestCodexFileOnlyCheckProbesSiblingImage",
			"TestCodexGitWritableExceptHooksAndConfig",
			"TestCodexReadProtectionBlocksCommandPatchAndImageView",
			"TestCodexRealProbesWorktreeHomeRepoAndStoppedReads",
			"TestDeniedPathsCoverAllGitLayoutsAndNeverDenyHome",
			"TestDeniedPathsFollowEveryLinkButNeverDenyTheHome",
			"TestEachBrokenLaunchSettingBlocksTheTrial",
			"TestPiProtectedSignInAndHiddenScriptControls",
			"TestTheLaunchCheckUsesTheShippedFakeModelAndTheTrialsSettings",
		},
	},
	{
		reason: "process-lifecycle-harness",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/harness/") ||
				p == "internal/cli/run.go" ||
				p == "e2e/main_test.go" ||
				p == "e2e/temp_folder_test.go"
		},
		terms: []string{
			"TestACaseRunsOnClaudeCode",
			"TestClaudeDescendantCannotKeepTheTrialOpen",
			"TestCodexFileOnlyCheckProbesSiblingImage",
			"TestCodexGitWritableExceptHooksAndConfig",
			"TestInterruptedTrial",
			"TestPiModelCheckSurvivorPausesBatch",
			"TestPiRunsWithoutClaudeCode",
			"TestSetupGroupStopsWhenBashExitsOrTheOwnerIsInterrupted",
		},
	},
	{
		reason: "home-isolation",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/home/") ||
				p == "e2e/home_test.go"
		},
		terms: []string{
			"TestEvalspanHome",
			"TestFolderIsPrivateWhateverTheUmask",
			"TestHomeFollowsLinksBeforeParentComponents",
			"TestHomeOthersCanChangeIsRefused",
			"TestHomeOthersCanOnlyReadIsAccepted",
			"TestHomeReplacedByLinkBeforeCreation",
			"TestHomeWhoseLexicalPathPassesThroughAFile",
		},
	},
	{
		reason: "input-protection",
		match: func(p string) bool {
			return p == "internal/plan/input.go" || p == "e2e/input_fingerprints_test.go"
		},
		terms: []string{
			"Test.*Input",
			"TestIncompletePrivateInventoryBlocksPreview",
			"TestSameSizeSameMtimePostPreviewEditFailsLaunchAsSetupError",
			"TestSetupExecutesVerifiedSnapshot",
			"TestCodexGitWritableExceptHooksAndConfig",
		},
	},
	{
		reason: "filesystem-isolation",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/fileio/") ||
				matchPathGlob(p, "e2e/changed_files*.go") ||
				matchPathGlob(p, "e2e/created_paths*.go") ||
				matchPathGlob(p, "e2e/archive_alias*.go")
		},
		terms: []string{
			"TestArchiveCopies",
			"TestChangeListsAreNullWhenTheWorkspaceCantBeListed",
			"TestCodexGitWritableExceptHooksAndConfig",
			"TestDeletedFilesAreRecorded",
			"TestFailedChangedFileCopyIsRemoved",
			"TestOversizedChangedFilesAreNotSaved",
			"TestRegexCreatedPaths",
		},
	},
	{
		reason: "trial-workspace-fakes-setup",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/trial/") ||
				strings.HasPrefix(p, "internal/shellarg/")
		},
		terms: []string{
			"TestACaseRunsOnClaudeCode",
			"TestAFailedSetupIsASetupErrorNotAFailedCheck",
			"TestClaudeFakesRealSandbox",
			"TestCodexDeclaredFakesRunSaveStateAndResistTampering",
			"TestCodexFileOnlyCheckProbesSiblingImage",
			"TestCodexGitWritableExceptHooksAndConfig",
			"TestFakeLaunchIntegrity",
			"TestPiRunsWithoutClaudeCode",
			"TestSetupGroupStopsWhenBashExitsOrTheOwnerIsInterrupted",
		},
	},
	{
		reason: "batch-harness-launch",
		match: func(p string) bool {
			return p == "internal/batch/attempt.go" || p == "internal/batch/files.go"
		},
		terms: defaultLinuxControlTerms,
	},
	{
		reason: "builtin-adapter-compat",
		match: func(p string) bool {
			return strings.HasPrefix(p, "internal/compat/") ||
				strings.HasPrefix(p, "internal/builtin/") ||
				strings.HasPrefix(p, "internal/fakemodel/") ||
				strings.HasPrefix(p, "cmd/fake-model/") ||
				p == "internal/cli/adapter_exec.go"
		},
		terms: []string{
			"TestACaseRunsOnClaudeCode",
			"TestAdapterCheck",
			"TestAdapterExec",
			"TestCodexAnswerRules",
			"TestPiRunsWithoutClaudeCode",
		},
	},
	{
		reason: "fakes-isolation",
		match: func(p string) bool {
			return p == "internal/plan/fake.go" || p == "e2e/fakes_test.go" || matchPathGlob(p, "e2e/fake_*.go")
		},
		terms: []string{
			"TestClaudeFakesRealSandbox",
			"TestCodexDeclaredFakesRunSaveStateAndResistTampering",
			"Test.*Fake",
		},
	},
	{
		reason: "setup-process",
		match: func(p string) bool {
			return matchPathGlob(p, "e2e/setup_*.go")
		},
		terms: []string{
			"TestAFailedSetupIsASetupErrorNotAFailedCheck",
			"TestASetupScriptSwappedForALinkAfterThePreviewNeverRuns",
			"TestSetupGroupStopsWhenBashExitsOrTheOwnerIsInterrupted",
		},
	},
	{
		reason: "workspace-isolation",
		match: func(p string) bool {
			return matchPathGlob(p, "e2e/workspace*.go")
		},
		terms: []string{
			"TestAReplacedTrialRootIsNotCleanedThroughALink",
			"TestAnUnreadableInitialWorkspaceNeverLaunchesTheAdapter",
			"TestFileExistsCountsOnlyFilesCreatedDuringTheTrial",
			"TestInputCopyFailureBeforeSetup",
		},
	},
	{
		reason: "terminal-lifecycle",
		match: func(p string) bool {
			return matchPathGlob(p, "e2e/terminal*.go")
		},
		terms: []string{"TestTerminal"},
	},
	{
		reason: "shell-launch",
		match: func(p string) bool {
			return p == "e2e/zshenv_test.go"
		},
		terms: []string{
			"TestNoisyZshenv",
			"TestZshenvBackgroundProcessHoldingFD3DoesNotHangChecks",
		},
	},
	{
		reason: "adapter-compat",
		match: func(p string) bool {
			return matchPathGlob(p, "e2e/adapter_check*.go") || matchPathGlob(p, "e2e/compat_*.go")
		},
		terms: []string{"TestAdapterCheck", "TestCompat"},
	},
	{
		reason: "adapter-describe",
		match: func(p string) bool {
			return p == "internal/adapter/describe.go" || p == "e2e/adapter_test.go"
		},
		terms: []string{
			"Test.*Describe",
			"TestAdapterNeverReceivesEvalSpanHome",
			"TestListDoesNotLaunchAnAdapterRemovedWhileDescribingAnother",
			"TestACaseRunsOnClaudeCode",
		},
	},
	{
		reason: "adapter-exec",
		match: func(p string) bool {
			return p == "e2e/adapter_exec_test.go"
		},
		terms: []string{"TestAdapterExec"},
	},
	{
		reason: "skill-staging",
		match: func(p string) bool {
			return p == "internal/plan/skill.go" || p == "e2e/skill_staging_test.go"
		},
		terms: []string{
			"Test.*Skill",
			"TestPluginEvalsPluginsPreviewBlockingAndNeverLoaded",
		},
	},
	{
		reason: "linux-plugin-import",
		match: func(p string) bool {
			return p == "e2e/plugin_import_linux_test.go"
		},
		terms: []string{"TestPluginEvals"},
	},
	{
		reason: "linux-runner-infra",
		match: func(p string) bool {
			return p == "tools/ci/linux-sandbox.sh" ||
				p == "tools/ci/harnesses.sh" ||
				p == "tools/ci/harness-versions.env" ||
				strings.HasPrefix(p, "tools/ci/pi/") ||
				p == "tools/ci/lima-ubuntu-24.04.yaml" ||
				p == "tools/ci/setup-linux.sh" ||
				p == "tools/ci/test-linux.sh" ||
				p == "tools/ci/linux-run-inner.sh" ||
				p == "tools/ci/linux-provision-inner.sh" ||
				p == "tools/ci/linux-lib.sh" ||
				p == "tools/ci/mise-lib.sh" ||
				strings.HasPrefix(p, "tools/ci/diffmap/") ||
				p == "tools/ci/linux-controls.sh" ||
				p == "tools/ci/check-before-push.sh" ||
				strings.HasPrefix(p, "tools/ci/testcheck/") ||
				p == "tools/ci/test-lib.sh" ||
				p == "tools/ci/test.sh"
		},
		terms: defaultLinuxControlTerms,
	},
	{
		reason: "os-specific-code",
		match: func(p string) bool {
			return strings.HasSuffix(p, "_linux.go") ||
				strings.HasSuffix(p, "_darwin.go") ||
				strings.HasSuffix(p, "_linux_test.go") ||
				strings.HasSuffix(p, "_darwin_test.go")
		},
		terms: defaultLinuxControlTerms,
	},
}

func matchPathGlob(p, pattern string) bool {
	ok, err := path.Match(pattern, p)
	return err == nil && ok
}

func main() {
	pathsFile := flag.String("paths-file", "", "file containing changed paths (defaults to stdin)")
	selectorOverride := flag.String("selector", "", "explicit Go -run selector override")
	requireLinux := flag.Bool("require-linux", false, "force Linux verification even on unrelated diffs")
	format := flag.String("format", "json", "output format: json or kv")
	flag.Parse()

	if flag.NArg() != 0 {
		fail(errors.New("usage: diffmap [--paths-file FILE] [--selector PATTERN] [--require-linux] [--format json|kv]"))
	}

	var reader io.Reader = os.Stdin
	if *pathsFile != "" {
		f, err := os.Open(*pathsFile)
		if err != nil {
			fail(err)
		}
		defer func() { _ = f.Close() }()
		reader = f
	}

	paths, err := readPaths(reader)
	if err != nil {
		fail(err)
	}
	res, err := mapDiff(paths, *selectorOverride, *requireLinux)
	if err != nil {
		fail(err)
	}
	out, err := formatOutput(res, *format)
	if err != nil {
		fail(err)
	}
	if _, err := io.WriteString(os.Stdout, out); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func readPaths(r io.Reader) ([]string, error) {
	var paths []string
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			paths = append(paths, line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return paths, nil
}

func mapDiff(rawPaths []string, selectorOverride string, forceLinux bool) (diffResult, error) {
	if strings.ContainsAny(selectorOverride, "\r\n") {
		return diffResult{}, errors.New("selector must be a single line")
	}
	if selectorOverride != "" {
		if _, err := regexp.Compile(selectorOverride); err != nil {
			return diffResult{}, fmt.Errorf("invalid selector regexp %q: %w", selectorOverride, err)
		}
	}

	seenPaths := map[string]bool{}
	var paths []string
	for _, raw := range rawPaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		p = strings.TrimPrefix(path.Clean(strings.ReplaceAll(p, "\\", "/")), "./")
		if p == "." || seenPaths[p] {
			continue
		}
		seenPaths[p] = true
		paths = append(paths, p)
	}
	slices.Sort(paths)

	reasonSet := map[string]bool{}
	termSet := map[string]bool{}
	var matchedPaths []string

	for _, p := range paths {
		matched := false
		for _, rule := range pathRules {
			if rule.match(p) {
				matched = true
				reasonSet[rule.reason] = true
				for _, term := range rule.terms {
					termSet[term] = true
				}
			}
		}
		if matched {
			matchedPaths = append(matchedPaths, p)
		}
	}

	requireLinux := len(matchedPaths) > 0
	if forceLinux {
		requireLinux = true
		reasonSet["explicit-require-linux"] = true
	}

	reasons := make([]string, 0, len(reasonSet))
	for r := range reasonSet {
		reasons = append(reasons, r)
	}
	slices.Sort(reasons)

	selector := selectorOverride
	if selector == "" {
		if len(termSet) > 0 {
			terms := make([]string, 0, len(termSet))
			for term := range termSet {
				terms = append(terms, term)
			}
			slices.Sort(terms)
			selector = strings.Join(terms, "|")
		} else if requireLinux {
			selector = defaultLinuxControlSelector
		}
	}

	if matchedPaths == nil {
		matchedPaths = []string{}
	}

	return diffResult{
		ChangedPaths: len(paths),
		RequireLinux: requireLinux,
		Selector:     selector,
		Reasons:      reasons,
		MatchedPaths: matchedPaths,
	}, nil
}

func formatOutput(res diffResult, format string) (string, error) {
	switch format {
	case "json":
		b, err := json.Marshal(res)
		if err != nil {
			return "", err
		}
		return string(b) + "\n", nil
	case "kv":
		req := "0"
		if res.RequireLinux {
			req = "1"
		}
		return fmt.Sprintf(
			"changed_paths=%d\nrequire_linux=%s\nselector=%s\nreasons=%s\nmatched_paths=%s\n",
			res.ChangedPaths,
			req,
			res.Selector,
			strings.Join(res.Reasons, ","),
			strings.Join(res.MatchedPaths, ","),
		), nil
	default:
		return "", fmt.Errorf("unknown format: %q (expected json or kv)", format)
	}
}
