package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

const e2ePackage = "github.com/ivanhxlabs/evalspan/e2e"

var absentSkipReasons = map[string]string{
	"claude": "Claude Code isn't installed; tools/ci/harnesses.sh installs the pinned version",
	"codex":  "Codex CLI isn't installed; tools/ci/harnesses.sh installs the pinned version",
	"pi":     "Pi tests require Pi and Node",
}

type testEvent struct {
	Package string `json:"Package"`
	Test    string `json:"Test"`
	Action  string `json:"Action"`
	Output  string `json:"Output"`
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

func dump(eventsPath string) error {
	f, err := os.Open(eventsPath) //nolint:gosec // G304: eventsPath is a local test log path passed by tools/ci/check.sh.
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	r := bufio.NewReader(f)
	for {
		line, readErr := r.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			var ev testEvent
			if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
				if _, werr := io.WriteString(os.Stdout, line); werr != nil {
					return werr
				}
			} else if ev.Output != "" {
				if _, werr := io.WriteString(os.Stdout, ev.Output); werr != nil {
					return werr
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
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

	f, err := os.Open(eventsPath) //nolint:gosec // G304: eventsPath is a local test log path passed by tools/ci/check.sh.
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	passedTests := map[string]bool{}
	skippedTests := map[string]bool{}
	outputs := map[string]*strings.Builder{}
	eventCount := 0

	r := bufio.NewReader(f)
	for lineNo := 1; ; lineNo++ {
		line, readErr := r.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			var ev testEvent
			if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
				return fmt.Errorf("invalid test event on line %d: %w", lineNo, err)
			}
			eventCount++
			if strings.Contains(ev.Output, "WARNING: DATA RACE") {
				return fmt.Errorf("detected WARNING: DATA RACE in %s %s", ev.Package, ev.Test)
			}
			if ev.Action == "fail" || ev.Action == "build-fail" {
				return fmt.Errorf("test failed: %s %s", ev.Package, ev.Test)
			}
			if ev.Package == e2ePackage && ev.Test != "" {
				switch ev.Action {
				case "output":
					b := outputs[ev.Test]
					if b == nil {
						b = &strings.Builder{}
						outputs[ev.Test] = b
					}
					b.WriteString(ev.Output)
				case "pass":
					passedTests[ev.Test] = true
				case "skip":
					skippedTests[ev.Test] = true
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	if eventCount == 0 {
		return errors.New("empty test event stream")
	}

	allSkipped := make([]string, 0, len(skippedTests))
	for name := range skippedTests {
		allSkipped = append(allSkipped, name)
	}
	slices.Sort(allSkipped)

	usedHarnesses := map[string]bool{}
	for _, name := range allSkipped {
		out := ""
		if b := outputs[name]; b != nil {
			out = b.String()
		}
		matched := matchAllowedSkip(allowed, out)
		if matched == "" {
			return fmt.Errorf("unexpected skip: %s (%s)", name, summarizeOutput(out))
		}
		usedHarnesses[matched] = true
	}

	var missing, passed, skipped []string
	for _, req := range required {
		if skippedTests[req] || hasSkippedSubtest(skippedTests, req) {
			skipped = append(skipped, req)
		} else if passedTests[req] {
			passed = append(passed, req)
		} else {
			missing = append(missing, req)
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

func matchAllowedSkip(allowed []string, output string) string {
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		_, msg, ok := strings.Cut(trimmed, ": ")
		if !ok {
			continue
		}
		for _, harness := range allowed {
			if msg == absentSkipReasons[harness] {
				return harness
			}
		}
	}
	return ""
}

func hasSkippedSubtest(skipped map[string]bool, parent string) bool {
	prefix := parent + "/"
	for name := range skipped {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func summarizeOutput(output string) string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "===") && !strings.HasPrefix(trimmed, "---") {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) == 0 {
		return "no skip reason recorded"
	}
	return strings.Join(lines, "; ")
}
