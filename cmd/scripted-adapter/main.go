// Command scripted-adapter is an adapter that replays a fixture instead of
// running a harness. It is registered with `evalspan adapter register` like
// any external adapter, and stands in for a harness in EvalSpan's tests.
//
// Usage:
//
//	scripted-adapter --fixture FILE [--log FILE] describe
//
// The fixture is a JSON object. Its "describe" value is printed unchanged by
// `describe`. With --log, every launch appends its command to that file, so a
// test can see how often the adapter was started.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
)

// fixture is what the adapter replays.
type fixture struct {
	// Describe is printed unchanged, so a fixture can hold a malformed reply.
	Describe json.RawMessage `json:"describe"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("scripted-adapter", flag.ContinueOnError)
	flags.SetOutput(stderr)
	fixturePath := flags.String("fixture", "", "JSON fixture to replay")
	logPath := flags.String("log", "", "file that records each launch")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "scripted-adapter: expected one command: describe")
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
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var fx fixture
	if err := dec.Decode(&fx); err != nil {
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
