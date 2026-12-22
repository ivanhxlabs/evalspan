package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
)

const e2ePackage = "github.com/ivanhxlabs/evalspan/e2e"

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

var skipLine = regexp.MustCompile(`^[^[:space:]:]+\.go:[0-9]+: (.+)$`)

type testEvent struct {
	Package    string `json:"Package"`
	Test       string `json:"Test"`
	Action     string `json:"Action"`
	Output     string `json:"Output"`
	OutputType string `json:"OutputType"`
}

func main() {
	focusPath := flag.String("focus", "", "path to file listing required race tests")
	allowAbsent := flag.String("allow-absent", "", "comma-separated absent local harnesses (claude,codex,pi)")
	dumpOutput := flag.Bool("dump-output", false, "print test Output fields from a go test -json file")
	flag.Parse()

	if flag.NArg() != 1 {
		fail(errors.New("usage: racecheck [--dump-output | --focus FILE [--allow-absent LIST]] EVENTS"))
	}
	eventsPath := flag.Arg(0)

	if *dumpOutput {
		if err := dump(eventsPath); err != nil {
			fail(err)
		}
		return
	}
	if err := verify(*focusPath, *allowAbsent, eventsPath); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func forEachEvent(path string, fn func(testEvent) error) error {
	f, err := os.Open(path) //nolint:gosec // G304: path is a local test log path passed by tools/ci/check.sh.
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
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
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

func verify(focusPath, allowAbsentArg, eventsPath string) error {
	if focusPath == "" {
		return errors.New("missing --focus path")
	}
	allowed, err := parseAllowAbsent(allowAbsentArg)
	if err != nil {
		return err
	}
	required, err := readFocus(focusPath)
	if err != nil {
		return err
	}

	terminal := map[string]string{}
	skippedParents := map[string]bool{}
	usedHarnesses := map[string]bool{}
	outputs := map[string][]string{}
	eventCount := 0

	err = forEachEvent(eventsPath, func(ev testEvent) error {
		eventCount++
		if strings.Contains(ev.Output, "WARNING: DATA RACE") {
			return fmt.Errorf("detected WARNING: DATA RACE in %s %s", ev.Package, ev.Test)
		}
		if ev.Action == "fail" || ev.Action == "build-fail" {
			return fmt.Errorf("test failed: %s %s", ev.Package, ev.Test)
		}
		if ev.Package != e2ePackage || ev.Test == "" {
			return nil
		}
		switch ev.Action {
		case "output":
			if ev.OutputType != "frame" {
				outputs[ev.Test] = append(outputs[ev.Test], ev.Output)
			}
		case "pass", "skip":
			if prev := terminal[ev.Test]; prev != "" {
				return fmt.Errorf("duplicate terminal event for %s: %s then %s", ev.Test, prev, ev.Action)
			}
			terminal[ev.Test] = ev.Action
			if ev.Action == "skip" {
				parent, _, _ := strings.Cut(ev.Test, "/")
				harness := requiredHarness[parent]
				output := strings.TrimSpace(strings.Join(outputs[ev.Test], ""))
				match := skipLine.FindStringSubmatch(output)
				if !slices.Contains(allowed, harness) || match == nil || match[1] != absentSkipReasons[harness] {
					return fmt.Errorf("unexpected skip: %s (%q)", ev.Test, output)
				}
				skippedParents[parent] = true
				usedHarnesses[harness] = true
			}
			delete(outputs, ev.Test)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if eventCount == 0 {
		return errors.New("empty test event stream")
	}

	var missing, passed, skipped []string
	for _, req := range required {
		if terminal[req] == "" {
			missing = append(missing, req)
		} else if skippedParents[req] {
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
	harnesses := make([]string, 0, len(usedHarnesses))
	for h := range usedHarnesses {
		harnesses = append(harnesses, h)
	}
	slices.Sort(harnesses)
	fmt.Printf("focused race tests: %d passed, %d skipped (absent local harnesses: %s)\n", len(passed), len(skipped), strings.Join(harnesses, ", "))
	for _, name := range skipped {
		fmt.Printf("skipped: %s\n", name)
	}
	return nil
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
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is the race-tests selection file passed by tools/ci/check.sh.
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
