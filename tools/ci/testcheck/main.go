package main

import (
	"bufio"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	e2ePackage        = "github.com/ivanhxlabs/evalspan/e2e"
	claudeOfflineTest = "TestACaseRunsOnClaudeCode"
	setupTimeoutTest  = "TestASetupScriptThatRunsPastTwoMinutesIsASetupError"
	homeOwnerTest     = "TestHomeOwnedByAnotherUserIsRefused"
	setupSkipReason   = "waits for the 120-second setup limit"
	homeSkipReason    = "only root can give a file to another user"
)

var absentSkipReasons = map[string]string{
	"claude": "Claude Code isn't installed; tools/ci/harnesses.sh installs the pinned version",
	"codex":  "Codex CLI isn't installed; tools/ci/harnesses.sh installs the pinned version",
	"pi":     "Pi tests require Pi and Node",
}

var requiredHarness = map[string]string{
	"TestASetupScriptThatLeavesAProcessRunningStillLaunches":   "claude",
	"TestASimultaneousRefreshLeavesBothSignedIn":               "claude",
	"TestClaudeDescendantCannotKeepTheTrialOpen":               "claude",
	"TestInterruptedTrialCleansUpBeforeExiting":                "claude",
	"TestInterruptedTrialReportsLinkCleanupFailure":            "claude",
	"TestRawOutputStorageFailureStopsTheBatch":                 "claude",
	"TestASimultaneousCodexRefreshLeavesTheMaintainerSignedIn": "codex",
	"TestPiSimultaneousRefresh":                                "pi",
}

type modePolicy struct {
	local        bool
	selected     bool
	needsFocus   bool
	allowedSkips map[string]string
	requireSetup string
}

var modes = map[string]modePolicy{
	"local-focused": {
		local:      true,
		needsFocus: true,
	},
	"selected": {
		selected: true,
	},
	"focused": {
		needsFocus: true,
	},
	"short": {
		allowedSkips: map[string]string{
			homeOwnerTest:    homeSkipReason,
			setupTimeoutTest: setupSkipReason,
		},
		requireSetup: "skip",
	},
	"full": {
		allowedSkips: map[string]string{
			homeOwnerTest: homeSkipReason,
		},
		requireSetup: "pass",
	},
	"race": {
		allowedSkips: map[string]string{
			homeOwnerTest: homeSkipReason,
		},
		requireSetup: "pass",
	},
}

var (
	skipLine        = regexp.MustCompile(`^[^[:space:]:]+\.go:[0-9]+: (.+)$`)
	testNamePattern = regexp.MustCompile(`^Test[\p{L}\p{N}_]*$`)
)

type testEvent struct {
	Time        string   `json:"Time"`
	ImportPath  string   `json:"ImportPath"`
	FailedBuild string   `json:"FailedBuild"`
	Package     string   `json:"Package"`
	Test        string   `json:"Test"`
	Action      string   `json:"Action"`
	Elapsed     *float64 `json:"Elapsed"`
	Output      string   `json:"Output"`
	OutputType  string   `json:"OutputType"`
}

type testKey struct {
	pkg  string
	test string
}

type expectedList struct {
	ordered []testKey
	set     map[testKey]bool
	pkgs    map[string]bool
}

type localTracker struct {
	allowed        []string
	skippedParents map[string]bool
	usedHarnesses  map[string]bool
}

func (l *localTracker) checkSkip(ev testEvent, output string, match []string) error {
	parent, _, _ := strings.Cut(ev.Test, "/")
	harness := requiredHarness[parent]
	if !slices.Contains(l.allowed, harness) || match == nil || match[1] != absentSkipReasons[harness] {
		return unexpectedSkipError(ev.Package, ev.Test, output)
	}
	l.skippedParents[parent] = true
	l.usedHarnesses[harness] = true
	return nil
}

func (l *localTracker) finish(required []string, terminal map[testKey]string) error {
	var missing, passed, skipped []string
	for _, req := range required {
		if terminal[testKey{pkg: e2ePackage, test: req}] == "" {
			missing = append(missing, req)
		} else if l.skippedParents[req] {
			skipped = append(skipped, req)
		} else {
			passed = append(passed, req)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing race tests: %s", strings.Join(missing, ", "))
	}
	if len(passed) == 0 {
		return errors.New("no focused race tests passed")
	}

	if len(skipped) == 0 {
		fmt.Printf("focused race tests: %d passed, 0 skipped\n", len(passed))
		return nil
	}
	harnesses := make([]string, 0, len(l.usedHarnesses))
	for h := range l.usedHarnesses {
		harnesses = append(harnesses, h)
	}
	slices.Sort(harnesses)
	fmt.Printf("focused race tests: %d passed, %d skipped (absent local harnesses: %s)\n", len(passed), len(skipped), strings.Join(harnesses, ", "))
	for _, name := range skipped {
		fmt.Printf("skipped: %s\n", name)
	}
	return nil
}

func main() {
	mode := flag.String("mode", "", "check mode: local-focused, selected, focused, short, full or race")
	focusPath := flag.String("focus", "", "path to file listing required tests")
	selector := flag.String("selector", "", "Go -run expression used in selected mode")
	allowAbsent := flag.String("allow-absent", "", "comma-separated absent local harnesses (claude,codex,pi)")
	count := flag.Int("count", 1, "expected repetition count per test in selected mode")
	dumpOutput := flag.Bool("dump-output", false, "print test Output fields from a go test -json file")
	doPartition := flag.Bool("partition", false, "partition a go test -json -list '^Test' ./... stream into shard i/N")
	shardSpec := flag.String("shard", "", "shard specification i/N (1 <= i <= N, N >= 2)")
	expectedListPath := flag.String("expected-list", "", "path to <package>\\t<test> file listing tests assigned to a sharded short run")
	flag.Parse()

	if flag.NArg() != 1 {
		fail(errors.New("usage: testcheck [--dump-output | --partition --shard i/N | --mode MODE [--focus FILE] [--allow-absent LIST] [--count N] [--selector PATTERN] [--shard i/N] [--expected-list FILE]] EVENTS"))
	}
	eventsPath := flag.Arg(0)

	if *dumpOutput {
		if *doPartition || *mode != "" || *focusPath != "" || *allowAbsent != "" || *count != 1 || *selector != "" || *shardSpec != "" || *expectedListPath != "" {
			fail(errors.New("--dump-output cannot be combined with --partition, --mode, --focus, --allow-absent, --selector, --count, --shard or --expected-list"))
		}
		if err := dump(eventsPath); err != nil {
			fail(err)
		}
		return
	}
	if *doPartition {
		if *mode != "" || *focusPath != "" || *allowAbsent != "" || *count != 1 || *selector != "" || *expectedListPath != "" {
			fail(errors.New("--partition cannot be combined with --mode, --focus, --allow-absent, --selector, --count or --expected-list"))
		}
		if *shardSpec == "" {
			fail(errors.New("--partition requires --shard i/N"))
		}
		if err := partition(*shardSpec, eventsPath); err != nil {
			fail(err)
		}
		return
	}
	if err := verify(*mode, *focusPath, *allowAbsent, *count, *selector, *shardSpec, *expectedListPath, eventsPath); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func forEachEvent(path string, fn func(testEvent) error) error {
	f, err := os.Open(path) //nolint:gosec // G304: path is a local test log path passed by tools/ci drivers.
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	r := bufio.NewReader(f)
	for lineNo := 1; ; lineNo++ {
		line, readErr := r.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		if line != "" {
			var ev testEvent
			if err := json.Unmarshal([]byte(line), &ev, json.RejectUnknownMembers(true)); err != nil {
				return fmt.Errorf("invalid test event on line %d: %w", lineNo, err)
			}
			if ev.Action == "" {
				return fmt.Errorf("invalid test event on line %d: missing Action", lineNo)
			}
			if err := fn(ev); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
}

func dump(eventsPath string) error {
	return forEachEvent(eventsPath, func(ev testEvent) error {
		if ev.Output != "" {
			_, werr := io.WriteString(os.Stdout, ev.Output)
			return werr
		}
		return nil
	})
}

func parseShardSpec(raw string) (int, int, error) {
	left, right, ok := strings.Cut(raw, "/")
	if !ok {
		return 0, 0, fmt.Errorf("invalid --shard %q: expected i/N", raw)
	}
	idx, err1 := strconv.Atoi(left)
	total, err2 := strconv.Atoi(right)
	if err1 != nil || err2 != nil || total < 2 || idx < 1 || idx > total || fmt.Sprintf("%d/%d", idx, total) != raw {
		return 0, 0, fmt.Errorf("invalid --shard %q: expected canonical i/N with 1 <= i <= N and N >= 2", raw)
	}
	return idx, total, nil
}

func partition(shardSpec, listEventsPath string) error {
	shardIdx, shardTotal, err := parseShardSpec(shardSpec)
	if err != nil {
		return err
	}

	pkgStarted := map[string]bool{}
	pkgTerminal := map[string]string{}
	pkgOutput := map[string]*strings.Builder{}
	eventCount := 0

	err = forEachEvent(listEventsPath, func(ev testEvent) error {
		eventCount++
		if strings.Contains(ev.Output, "WARNING: DATA RACE") {
			return fmt.Errorf("detected WARNING: DATA RACE in %s", ev.Package)
		}
		if ev.Action == "fail" || ev.Action == "build-fail" {
			return fmt.Errorf("test listing failed: %s %s", ev.Package, ev.ImportPath)
		}
		if ev.Test != "" {
			return fmt.Errorf("unexpected test execution event in list stream: %s %s", ev.Package, ev.Test)
		}
		switch ev.Action {
		case "start":
			if ev.Package == "" {
				return errors.New("invalid list event: missing Package for start")
			}
			if pkgStarted[ev.Package] {
				return fmt.Errorf("duplicate start event for package %s", ev.Package)
			}
			pkgStarted[ev.Package] = true
		case "output":
			if ev.Package == "" {
				return errors.New("invalid list event: missing Package for output")
			}
			if pkgTerminal[ev.Package] != "" {
				return fmt.Errorf("output after package completion for %s", ev.Package)
			}
			buf := pkgOutput[ev.Package]
			if buf == nil {
				buf = &strings.Builder{}
				pkgOutput[ev.Package] = buf
			}
			buf.WriteString(ev.Output)
		case "pass", "skip":
			if ev.Package == "" {
				return fmt.Errorf("invalid list event: missing Package for %s", ev.Action)
			}
			if pkgTerminal[ev.Package] != "" {
				return fmt.Errorf("duplicate terminal event for package %s", ev.Package)
			}
			pkgTerminal[ev.Package] = ev.Action
		}
		return nil
	})
	if err != nil {
		return err
	}
	if eventCount == 0 {
		return errors.New("empty test event stream")
	}

	pkgs := make([]string, 0, len(pkgStarted))
	for pkg := range pkgStarted {
		if pkgTerminal[pkg] == "" {
			return fmt.Errorf("unfinished package in list stream: %s", pkg)
		}
		pkgs = append(pkgs, pkg)
	}
	for pkg := range pkgOutput {
		if pkgTerminal[pkg] == "" {
			return fmt.Errorf("unfinished package in list stream: %s", pkg)
		}
		if !pkgStarted[pkg] {
			pkgs = append(pkgs, pkg)
		}
	}
	slices.Sort(pkgs)

	seen := map[testKey]bool{}
	var inventory []testKey
	for _, pkg := range pkgs {
		buf := pkgOutput[pkg]
		if buf == nil {
			continue
		}
		for _, rawLine := range strings.Split(buf.String(), "\n") {
			line := strings.TrimSuffix(rawLine, "\r")
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "ok  \t") || strings.HasPrefix(line, "?   \t") || line == "testing: warning: no tests to run" {
				continue
			}
			if !testNamePattern.MatchString(line) {
				return fmt.Errorf("unexpected list output for %s: %q", pkg, line)
			}
			if pkgTerminal[pkg] != "pass" {
				return fmt.Errorf("package %s listed test %s without pass status (%q)", pkg, line, pkgTerminal[pkg])
			}
			key := testKey{pkg: pkg, test: line}
			if seen[key] {
				return fmt.Errorf("duplicate test in list stream: %s", formatTestRef(pkg, line))
			}
			seen[key] = true
			inventory = append(inventory, key)
		}
	}
	if len(inventory) == 0 {
		return errors.New("no tests found in list stream")
	}

	slices.SortFunc(inventory, func(a, b testKey) int {
		if c := cmp.Compare(a.pkg, b.pkg); c != 0 {
			return c
		}
		return cmp.Compare(a.test, b.test)
	})

	selected := make([]testKey, 0, len(inventory)/shardTotal+1)
	for idx, key := range inventory {
		if idx%shardTotal == shardIdx-1 {
			selected = append(selected, key)
		}
	}
	if len(selected) == 0 {
		return fmt.Errorf("shard %s has no assigned tests (inventory size %d)", shardSpec, len(inventory))
	}

	for _, key := range selected {
		if _, err := fmt.Printf("%s\t%s\n", key.pkg, key.test); err != nil {
			return err
		}
	}
	return nil
}

func verify(mode, focusPath, allowAbsentArg string, count int, selector, shardSpec, expectedListPath, eventsPath string) error {
	policy, ok := modes[mode]
	if !ok {
		return fmt.Errorf("unknown test mode: %q", mode)
	}
	if count < 1 {
		return fmt.Errorf("--count must be >= 1, got %d", count)
	}
	if count > 1 && !policy.selected {
		return fmt.Errorf("--count > 1 is only valid in selected mode, not %s", mode)
	}

	if expectedListPath != "" && mode != "short" {
		return fmt.Errorf("--expected-list is only valid in short mode, not %s", mode)
	}
	if shardSpec != "" {
		if mode != "short" {
			return fmt.Errorf("--shard is only valid in short mode, not %s", mode)
		}
		if expectedListPath == "" {
			return errors.New("--shard requires --expected-list")
		}
		if _, _, err := parseShardSpec(shardSpec); err != nil {
			return err
		}
	}

	var expected *expectedList
	if expectedListPath != "" {
		var err error
		expected, err = readExpectedList(expectedListPath)
		if err != nil {
			return err
		}
	}

	var local *localTracker
	if policy.local {
		allowed, err := parseAllowAbsent(allowAbsentArg)
		if err != nil {
			return err
		}
		local = &localTracker{
			allowed:        allowed,
			skippedParents: map[string]bool{},
			usedHarnesses:  map[string]bool{},
		}
	} else if strings.TrimSpace(allowAbsentArg) != "" {
		return fmt.Errorf("--allow-absent is only valid in local-focused mode, not %s", mode)
	}

	if selector != "" && !policy.selected {
		return fmt.Errorf("--selector is only valid in selected mode, not %s", mode)
	}
	var required []string
	if policy.needsFocus || (policy.selected && focusPath != "") {
		if focusPath == "" {
			return errors.New("missing --focus path")
		}
		var err error
		required, err = readFocus(focusPath)
		if err != nil {
			return err
		}
	} else if focusPath != "" {
		return fmt.Errorf("--focus is not valid in %s mode", mode)
	}

	started := map[testKey]int{}
	terminal := map[testKey]string{}
	terminalCount := map[testKey]int{}
	pkgTerminal := map[string]string{}
	outputs := map[testKey][]string{}
	var results []testEvent
	eventCount := 0

	err := forEachEvent(eventsPath, func(ev testEvent) error {
		eventCount++
		if strings.Contains(ev.Output, "WARNING: DATA RACE") {
			return fmt.Errorf("detected WARNING: DATA RACE in %s %s", ev.Package, ev.Test)
		}
		if ev.Action == "fail" || ev.Action == "build-fail" {
			return fmt.Errorf("test failed: %s %s", ev.Package, ev.Test)
		}
		if ev.Test == "" {
			if ev.Action == "pass" || ev.Action == "skip" {
				if ev.Package == "" {
					return fmt.Errorf("invalid test event: missing Package for %s", ev.Action)
				}
				if prev := pkgTerminal[ev.Package]; prev != "" {
					return fmt.Errorf("duplicate terminal event for package %s: %s then %s", ev.Package, prev, ev.Action)
				}
				pkgTerminal[ev.Package] = ev.Action
				results = append(results, ev)
			}
			return nil
		}

		key := testKey{pkg: ev.Package, test: ev.Test}
		if (policy.selected || expected != nil) && pkgTerminal[ev.Package] != "" {
			return fmt.Errorf("test event after package completion: %s", ev.Test)
		}
		switch ev.Action {
		case "run":
			if ev.Package == "" {
				return fmt.Errorf("invalid test event: missing Package for %s %s", ev.Action, ev.Test)
			}
			if expected != nil && terminal[key] != "" {
				return fmt.Errorf("run after terminal event: %s", formatTestRef(ev.Package, ev.Test))
			}
			if (policy.selected || expected != nil) && started[key] != terminalCount[key] {
				return fmt.Errorf("test already running: %s", ev.Test)
			}
			started[key]++
		case "output":
			if ev.OutputType != "frame" {
				outputs[key] = append(outputs[key], ev.Output)
			}
		case "pass", "skip":
			if ev.Package == "" {
				return fmt.Errorf("invalid test event: missing Package for %s %s", ev.Action, ev.Test)
			}
			if prev := terminal[key]; prev != "" {
				if !policy.selected || count == 1 || prev != "pass" || ev.Action != "pass" || terminalCount[key] >= count {
					return fmt.Errorf("duplicate terminal event for %s: %s then %s", formatTestRef(ev.Package, ev.Test), prev, ev.Action)
				}
			}
			if policy.selected && started[key] != terminalCount[key]+1 {
				return fmt.Errorf("terminal event without run: %s", ev.Test)
			}
			terminal[key] = ev.Action
			terminalCount[key]++
			if ev.Action == "skip" {
				output := strings.TrimSpace(strings.Join(outputs[key], ""))
				if err := checkSkip(policy, local, ev, output); err != nil {
					return err
				}
			}
			delete(outputs, key)
			results = append(results, ev)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if eventCount == 0 {
		return errors.New("empty test event stream")
	}

	if local != nil {
		return local.finish(required, terminal)
	}
	if policy.selected {
		return finishSelected(started, terminalCount, pkgTerminal, count, selector, required)
	}
	if expected != nil {
		return finishSharded(policy, expected, started, terminal, terminalCount, pkgTerminal, results)
	}
	return finishHosted(policy, required, terminal, results)
}

func selectedPatterns(selector string) ([][]*regexp.Regexp, error) {
	var alternatives [][]*regexp.Regexp
	var parts []*regexp.Regexp
	start, brackets, parens := 0, 0, 0
	for i := 0; i <= len(selector); i++ {
		if i < len(selector) {
			switch selector[i] {
			case '\\':
				i++
				continue
			case '[':
				brackets++
			case ']':
				brackets = max(0, brackets-1)
			case '(':
				if brackets == 0 {
					parens++
				}
			case ')':
				if brackets == 0 {
					parens--
				}
			}
			if brackets != 0 || parens != 0 || (selector[i] != '/' && selector[i] != '|') {
				continue
			}
		}
		part, err := regexp.Compile(strings.ReplaceAll(selector[start:i], " ", "_"))
		if err != nil {
			return nil, fmt.Errorf("invalid selector: %w", err)
		}
		parts = append(parts, part)
		if i == len(selector) || selector[i] == '|' {
			alternatives = append(alternatives, parts)
			parts = nil
		}
		start = i + 1
	}
	return alternatives, nil
}

func matchesSelection(test string, alternatives [][]*regexp.Regexp) bool {
	parts := strings.Split(test, "/")
next:
	for _, pattern := range alternatives {
		if len(parts) != len(pattern) {
			continue
		}
		for i, re := range pattern {
			if !re.MatchString(parts[i]) {
				continue next
			}
		}
		return true
	}
	return false
}

func checkUnfinished(started, terminalCount map[testKey]int) error {
	var unfinished []string
	for key, runs := range started {
		if runs > 0 && terminalCount[key] != runs {
			unfinished = append(unfinished, formatTestRef(key.pkg, key.test))
		}
	}
	if len(unfinished) > 0 {
		slices.Sort(unfinished)
		return fmt.Errorf("unfinished tests in stream: %s", strings.Join(unfinished, ", "))
	}
	return nil
}

func finishSelected(started, terminalCount map[testKey]int, pkgTerminal map[string]string, count int, selector string, required []string) error {
	if pkgTerminal[e2ePackage] != "pass" {
		return fmt.Errorf("package %s did not finish cleanly (status: %q)", e2ePackage, pkgTerminal[e2ePackage])
	}
	if err := checkUnfinished(started, terminalCount); err != nil {
		return err
	}
	for _, name := range required {
		if terminalCount[testKey{pkg: e2ePackage, test: name}] != count {
			return fmt.Errorf("missing selected test: %s", name)
		}
	}
	patterns, err := selectedPatterns(selector)
	if err != nil {
		return err
	}
	passed := map[string]bool{}
	for key, n := range terminalCount {
		if key.pkg != e2ePackage {
			continue
		}
		if n != count {
			return fmt.Errorf("expected %d passes for %s, got %d", count, key.test, n)
		}
		parent, _, child := strings.Cut(key.test, "/")
		if child && terminalCount[testKey{pkg: e2ePackage, test: parent}] == 0 {
			return fmt.Errorf("missing parent test: %s", parent)
		}
		if matchesSelection(key.test, patterns) {
			passed[parent] = true
		}
	}
	if len(passed) == 0 {
		return errors.New("no selected tests passed")
	}
	fmt.Printf("selected tests: %d passed, 0 skipped\n", len(passed))
	return nil
}

func checkSkip(policy modePolicy, local *localTracker, ev testEvent, output string) error {
	if ev.Package != e2ePackage {
		return unexpectedSkipError(ev.Package, ev.Test, output)
	}
	if policy.selected {
		return fmt.Errorf("SELECTED_SKIP: %w", unexpectedSkipError(ev.Package, ev.Test, output))
	}
	match := skipLine.FindStringSubmatch(output)
	if local != nil {
		return local.checkSkip(ev, output, match)
	}
	wantReason, ok := policy.allowedSkips[ev.Test]
	if !ok || match == nil || match[1] != wantReason {
		return unexpectedSkipError(ev.Package, ev.Test, output)
	}
	return nil
}

func finishHosted(policy modePolicy, required []string, terminal map[testKey]string, results []testEvent) error {
	if policy.needsFocus {
		var missing []string
		for _, req := range required {
			if terminal[testKey{pkg: e2ePackage, test: req}] != "pass" {
				missing = append(missing, req)
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("missing race tests: %s", strings.Join(missing, ", "))
		}
	} else {
		if terminal[testKey{pkg: e2ePackage, test: claudeOfflineTest}] != "pass" {
			return errors.New("offline Claude check did not pass")
		}
		if terminal[testKey{pkg: e2ePackage, test: setupTimeoutTest}] != policy.requireSetup {
			if policy.requireSetup == "skip" {
				return errors.New("expected setup skip")
			}
			return errors.New("setup timeout did not pass")
		}
	}

	return emitHostedResults(results)
}

func finishSharded(policy modePolicy, expected *expectedList, started map[testKey]int, terminal map[testKey]string, terminalCount map[testKey]int, pkgTerminal map[string]string, results []testEvent) error {
	if err := checkUnfinished(started, terminalCount); err != nil {
		return err
	}

	var unexpectedPkgs []string
	for pkg := range pkgTerminal {
		if !expected.pkgs[pkg] {
			unexpectedPkgs = append(unexpectedPkgs, pkg)
		}
	}
	if len(unexpectedPkgs) > 0 {
		slices.Sort(unexpectedPkgs)
		return fmt.Errorf("unexpected packages in shard: %s", strings.Join(unexpectedPkgs, ", "))
	}

	pkgs := make([]string, 0, len(expected.pkgs))
	for pkg := range expected.pkgs {
		pkgs = append(pkgs, pkg)
	}
	slices.Sort(pkgs)
	for _, pkg := range pkgs {
		if pkgTerminal[pkg] != "pass" {
			return fmt.Errorf("package %s did not finish cleanly (status: %q)", pkg, pkgTerminal[pkg])
		}
	}

	var unexpected []string
	for key := range terminal {
		parent, _, _ := strings.Cut(key.test, "/")
		if !expected.set[testKey{pkg: key.pkg, test: parent}] {
			unexpected = append(unexpected, formatTestRef(key.pkg, key.test))
		}
	}
	if len(unexpected) > 0 {
		slices.Sort(unexpected)
		return fmt.Errorf("unexpected test in shard: %s", strings.Join(unexpected, ", "))
	}

	var missing []string
	for _, key := range expected.ordered {
		status := terminal[key]
		if status == "" {
			missing = append(missing, formatTestRef(key.pkg, key.test))
			continue
		}
		if key.pkg == e2ePackage && key.test == setupTimeoutTest {
			if status != policy.requireSetup {
				return errors.New("expected setup skip")
			}
			continue
		}
		if key.pkg == e2ePackage && key.test == homeOwnerTest {
			if status != "pass" && status != "skip" {
				return fmt.Errorf("unexpected status %q for %s", status, formatTestRef(key.pkg, key.test))
			}
			continue
		}
		if status != "pass" {
			return fmt.Errorf("expected pass for %s, got %q", formatTestRef(key.pkg, key.test), status)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing expected tests: %s", strings.Join(missing, ", "))
	}

	return emitHostedResults(results)
}

func emitHostedResults(results []testEvent) error {
	testCount := 0
	for _, ev := range results {
		if ev.Test != "" {
			line, err := json.Marshal([]any{ev.Package, ev.Test, ev.Action, ev.Elapsed}, jsontext.EscapeForJS(true))
			if err != nil {
				return err
			}
			if _, err := fmt.Printf("CI_TEST %s\n", line); err != nil {
				return err
			}
			testCount++
		} else if _, err := fmt.Printf("%s %s %ss\n", ev.Action, ev.Package, formatElapsed(ev.Elapsed)); err != nil {
			return err
		}
	}
	_, err := fmt.Printf("CI_COUNT %d\n", testCount)
	return err
}

func readExpectedList(path string) (*expectedList, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is the shard expected-list file passed by tools/ci drivers.
	if err != nil {
		return nil, err
	}
	seen := map[testKey]bool{}
	pkgs := map[string]bool{}
	var ordered []testKey
	for lineNo, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		pkg, test, ok := strings.Cut(line, "\t")
		if !ok || pkg == "" || strings.ContainsAny(pkg, " \t\r") || !testNamePattern.MatchString(test) {
			return nil, fmt.Errorf("invalid expected test entry on line %d of %s: %q", lineNo+1, path, line)
		}
		key := testKey{pkg: pkg, test: test}
		if seen[key] {
			return nil, fmt.Errorf("duplicate expected test in %s: %s", path, formatTestRef(pkg, test))
		}
		seen[key] = true
		pkgs[pkg] = true
		ordered = append(ordered, key)
	}
	if len(ordered) == 0 {
		return nil, errors.New("empty expected test list")
	}
	return &expectedList{ordered: ordered, set: seen, pkgs: pkgs}, nil
}

func formatElapsed(elapsed *float64) string {
	if elapsed == nil {
		return "null"
	}
	return strconv.FormatFloat(*elapsed, 'f', -1, 64)
}

func formatTestRef(pkg, test string) string {
	if pkg == e2ePackage || pkg == "" {
		return test
	}
	return pkg + " " + test
}

func unexpectedSkipError(pkg, test, output string) error {
	return fmt.Errorf("unexpected skip: %s (%q)", formatTestRef(pkg, test), output)
}

func parseAllowAbsent(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var allowed []string
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		if _, ok := absentSkipReasons[name]; !ok {
			return nil, fmt.Errorf("unknown harness in --allow-absent: %q", name)
		}
		if !slices.Contains(allowed, name) {
			allowed = append(allowed, name)
		}
	}
	return allowed, nil
}

func readFocus(path string) ([]string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is the race-tests selection file passed by tools/ci drivers.
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var required []string
	for _, line := range strings.Split(string(data), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate race test in %s: %s", path, name)
		}
		seen[name] = true
		required = append(required, name)
	}
	if len(required) == 0 {
		return nil, errors.New("empty race selection")
	}
	return required, nil
}
