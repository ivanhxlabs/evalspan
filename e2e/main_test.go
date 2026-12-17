// Package e2e drives the built evalspan executable the way a maintainer does.
// Tests look only at what a user can see: versioned JSON, exit codes, stderr
// and effects recorded by fakes. They never import EvalSpan's packages.
package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

var (
	// evalspanBin is the executable under test.
	evalspanBin string
	// scriptedAdapterBin is the scripted adapter that replays a fixture.
	scriptedAdapterBin string
)

// TestMain uses the executables named by EVALSPAN_BIN and
// EVALSPAN_SCRIPTED_ADAPTER when CI has built them, and otherwise builds both.
func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	evalspanBin = os.Getenv("EVALSPAN_BIN")
	scriptedAdapterBin = os.Getenv("EVALSPAN_SCRIPTED_ADAPTER")
	if evalspanBin == "" || scriptedAdapterBin == "" {
		dir, err := os.MkdirTemp("", "evalspan-e2e-bin-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer func() { _ = os.RemoveAll(dir) }()
		if evalspanBin == "" {
			evalspanBin = filepath.Join(dir, "evalspan")
			if err := build(evalspanBin, "../cmd/evalspan"); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		if scriptedAdapterBin == "" {
			scriptedAdapterBin = filepath.Join(dir, "scripted-adapter")
			if err := build(scriptedAdapterBin, "../cmd/scripted-adapter"); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
	}
	for _, p := range []*string{&evalspanBin, &scriptedAdapterBin} {
		abs, err := filepath.Abs(*p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		*p = abs
	}
	return m.Run()
}

func build(out, pkg string) error {
	cmd := exec.Command("go", "build", "-o", out, pkg)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build %s: %w", pkg, err)
	}
	return nil
}
