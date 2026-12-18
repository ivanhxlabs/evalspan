// Command scripted-adapter is an adapter that replays a fixture instead of
// running a harness. It is registered with `evalspan adapter register` like
// any external adapter, and stands in for a harness in EvalSpan's tests.
//
// Usage:
//
//	scripted-adapter --fixture FILE [--log FILE] [--requests FILE] describe|run
//
// The fixture is a JSON object. Its "describe" value is printed unchanged by
// `describe`. `run` reads one JSON request on stdin, writes the fixture's
// "run.harnessOutput" to the path the request names, prints each of
// "run.events" on its own line and exits with "run.exit". An event that is a
// JSON string is printed verbatim, so a fixture can hold a line that isn't
// JSON. With --log, every launch appends its command to that file, so a test
// can see how often the adapter was started. With --requests, `run` appends
// the request it read, so a test can see what EvalSpan sent.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

// fixture is what the adapter replays.
type fixture struct {
	// Describe is printed unchanged, so a fixture can hold a malformed reply.
	Describe json.RawMessage `json:"describe"`
	Run      *runFixture     `json:"run"`
}

type runFixture struct {
	HarnessOutput string            `json:"harnessOutput"`
	Events        []json.RawMessage `json:"events"`
	Exit          int               `json:"exit"`
	Stderr        string            `json:"stderr"`
	// ReplaceOutputWithLinkTo replaces the harness output file with a link
	// to this path, as a misbehaving adapter could.
	ReplaceOutputWithLinkTo     string `json:"replaceOutputWithLinkTo"`
	ReplaceOutputWithHardLinkTo string `json:"replaceOutputWithHardLinkTo"`
	// HardLinkLaunchLogTo replaces the batch's launch log with a hard link
	// to this path. The batch folder is three levels above the harness
	// output, in attempts/N.
	HardLinkLaunchLogTo string `json:"hardLinkLaunchLogTo"`
}

// runRequest is the part of EvalSpan's request the adapter uses.
type runRequest struct {
	HarnessOutput string `json:"harnessOutput"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("scripted-adapter", flag.ContinueOnError)
	flags.SetOutput(stderr)
	fixturePath := flags.String("fixture", "", "JSON fixture to replay")
	logPath := flags.String("log", "", "file that records each launch")
	requestsPath := flags.String("requests", "", "file that records each run request")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "scripted-adapter: expected one command: describe or run")
		return 2
	}
	command := flags.Arg(0)

	if *logPath != "" {
		if err := appendLine(*logPath, command); err != nil {
			fmt.Fprintln(stderr, "scripted-adapter:", err)
			return 1
		}
	}
	if *fixturePath == "" {
		fmt.Fprintln(stderr, "scripted-adapter: --fixture is required")
		return 2
	}
	fx, err := readFixture(*fixturePath)
	if err != nil {
		fmt.Fprintln(stderr, "scripted-adapter:", err)
		return 2
	}

	switch command {
	case "describe":
		if fx.Describe == nil {
			fmt.Fprintln(stderr, "scripted-adapter: the fixture has no describe")
			return 1
		}
		if _, err := stdout.Write(append(fx.Describe, '\n')); err != nil {
			return 1
		}
		return 0
	case "run":
		return replay(fx, *requestsPath, stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "scripted-adapter: unknown command %q\n", command)
		return 2
	}
}

func readFixture(path string) (fixture, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return fixture{}, fmt.Errorf("read fixture: %w", err)
	}
	var fx fixture
	if err := strictjson.Decode(data, &fx); err != nil {
		return fixture{}, fmt.Errorf("fixture %s: %w", path, err)
	}
	return fx, nil
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, line); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func replay(fx fixture, requestsPath string, stdin io.Reader, stdout, stderr io.Writer) int {
	if fx.Run == nil {
		fmt.Fprintln(stderr, "scripted-adapter: the fixture has no run")
		return 1
	}
	data, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintln(stderr, "scripted-adapter: read request:", err)
		return 1
	}
	if requestsPath != "" {
		if err := appendLine(requestsPath, strings.TrimRight(string(data), "\n")); err != nil {
			fmt.Fprintln(stderr, "scripted-adapter:", err)
			return 1
		}
	}
	// Accept one JSON object and nothing else.
	var req runRequest
	if err := json.Unmarshal(data, &req); err != nil {
		fmt.Fprintln(stderr, "scripted-adapter: stdin isn't one JSON request:", err)
		return 1
	}
	if req.HarnessOutput == "" {
		fmt.Fprintln(stderr, "scripted-adapter: the request names no harness output path")
		return 1
	}
	if _, err := io.WriteString(stderr, fx.Run.Stderr); err != nil {
		return 1
	}
	if fx.Run.HardLinkLaunchLogTo != "" {
		launches := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(req.HarnessOutput))), "launches.jsonl")
		if err := os.Remove(launches); err != nil {
			fmt.Fprintln(stderr, "scripted-adapter:", err)
			return 1
		}
		if err := os.Link(fx.Run.HardLinkLaunchLogTo, launches); err != nil {
			fmt.Fprintln(stderr, "scripted-adapter:", err)
			return 1
		}
	}
	if fx.Run.ReplaceOutputWithLinkTo != "" || fx.Run.ReplaceOutputWithHardLinkTo != "" {
		// A misbehaving adapter: swap the output for a link elsewhere.
		if err := os.Remove(req.HarnessOutput); err != nil {
			fmt.Fprintln(stderr, "scripted-adapter:", err)
			return 1
		}
		link, target := os.Symlink, fx.Run.ReplaceOutputWithLinkTo
		if fx.Run.ReplaceOutputWithHardLinkTo != "" {
			link, target = os.Link, fx.Run.ReplaceOutputWithHardLinkTo
		}
		if err := link(target, req.HarnessOutput); err != nil {
			fmt.Fprintln(stderr, "scripted-adapter:", err)
			return 1
		}
	} else if err := os.WriteFile(req.HarnessOutput, []byte(fx.Run.HarnessOutput), 0o600); err != nil {
		fmt.Fprintln(stderr, "scripted-adapter: write harness output:", err)
		return 1
	}
	for _, ev := range fx.Run.Events {
		var line []byte
		if ev[0] == '"' {
			var verbatim string
			if err := json.Unmarshal(ev, &verbatim); err != nil {
				fmt.Fprintln(stderr, "scripted-adapter: decode event line:", err)
				return 1
			}
			line = []byte(verbatim)
		} else {
			var compact bytes.Buffer
			if err := json.Compact(&compact, ev); err != nil {
				fmt.Fprintln(stderr, "scripted-adapter:", err)
				return 1
			}
			line = compact.Bytes()
		}
		if _, err := stdout.Write(append(line, '\n')); err != nil {
			return 1
		}
	}
	return fx.Run.Exit
}
