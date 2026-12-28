package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

var (
	evalspanBin        string
	scriptedAdapterBin string
	fakeModelBin       string
	claudeBin          string
	codexBin           string
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	evalspanBin = os.Getenv("EVALSPAN_BIN")
	scriptedAdapterBin = os.Getenv("EVALSPAN_SCRIPTED_ADAPTER")
	fakeModelBin = os.Getenv("EVALSPAN_FAKE_MODEL")
	claudeBin = os.Getenv("EVALSPAN_CLAUDE_BIN")
	if claudeBin == "" {
		claudeBin, _ = exec.LookPath("claude")
	}
	codexBin = os.Getenv("EVALSPAN_CODEX_BIN")
	if codexBin == "" {
		codexBin, _ = exec.LookPath("codex")
	}
	if evalspanBin == "" || scriptedAdapterBin == "" || fakeModelBin == "" {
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
		if fakeModelBin == "" {
			fakeModelBin = filepath.Join(dir, "fake-model")
			if err := build(fakeModelBin, "../cmd/fake-model"); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
	}
	for _, p := range []*string{&evalspanBin, &scriptedAdapterBin, &fakeModelBin} {
		abs, err := filepath.Abs(*p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		*p = abs
	}
	if raceEnabled {
		wrapDir, err := os.MkdirTemp("", "evalspan-e2e-race-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer func() { _ = os.RemoveAll(wrapDir) }()
		for _, target := range []struct {
			name string
			bin  *string
		}{
			{"scripted-adapter", &scriptedAdapterBin},
			{"fake-model", &fakeModelBin},
		} {
			wrapper := filepath.Join(wrapDir, target.name)
			body := "#!/bin/sh\nexport GORACE=atexit_sleep_ms=0\nexec " + shellQuote(*target.bin) + " \"$@\"\n"
			if err := os.WriteFile(wrapper, []byte(body), 0o700); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			real, err := filepath.EvalSymlinks(wrapper)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			abs, err := filepath.Abs(real)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			*target.bin = abs
		}
	}
	for _, bin := range []*string{&claudeBin, &codexBin} {
		if *bin == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(*bin)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		abs, err := filepath.Abs(real)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		*bin = abs
	}
	return m.Run()
}

func build(out, pkg string) error {
	cmd := exec.Command("go", "build", "-o", out, pkg) //nolint:gosec // G204: TestMain builds a package of this module into its own temporary folder.
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build %s: %w", pkg, err)
	}
	return nil
}
