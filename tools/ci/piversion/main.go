package main

import (
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
)

const piPackage = "@earendil-works/pi-coding-agent"

type piManifest struct {
	Name         string            `json:"name"`
	Private      bool              `json:"private"`
	Dependencies map[string]string `json:"dependencies"`
}

type piLockfile struct {
	LockfileVersion int                      `json:"lockfileVersion"`
	Packages        map[string]piLockPackage `json:"packages"`
}

type piLockPackage struct {
	Version      string            `json:"version"`
	Resolved     string            `json:"resolved"`
	Integrity    string            `json:"integrity"`
	Dependencies map[string]string `json:"dependencies"`
}

func main() {
	envPath := flag.String("env", "tools/ci/harness-versions.env", "path to harness-versions.env")
	manifestPath := flag.String("manifest", "tools/ci/pi/package.json", "path to Pi package.json")
	lockfilePath := flag.String("lockfile", "tools/ci/pi/package-lock.json", "path to Pi package-lock.json")
	flag.Parse()

	if flag.NArg() != 0 {
		fail(errors.New("usage: piversion [--env FILE] [--manifest FILE] [--lockfile FILE]"))
	}
	if err := check(*envPath, *manifestPath, *lockfilePath); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func check(envPath, manifestPath, lockfilePath string) error {
	want, err := readPiVersion(envPath)
	if err != nil {
		return err
	}
	if err := checkManifest(manifestPath, want); err != nil {
		return err
	}
	return checkLockfile(lockfilePath, want)
}

func readPiVersion(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is a local CI config file passed by tools/ci/versions.sh.
	if err != nil {
		return "", err
	}
	pin := regexp.MustCompile(`^(CLAUDE_CODE_VERSION|PI_VERSION|CODEX_VERSION)=([0-9]+\.[0-9]+\.[0-9]+)$`)
	versions := make(map[string]string)
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		match := pin.FindStringSubmatch(line)
		if match == nil {
			return "", fmt.Errorf("%s:%d: invalid_harness_pin: expected NAME=x.y.z", path, i+1)
		}
		if versions[match[1]] != "" {
			return "", fmt.Errorf("%s:%d: duplicate %s", path, i+1, match[1])
		}
		versions[match[1]] = match[2]
	}
	if versions["PI_VERSION"] == "" {
		return "", fmt.Errorf("%s: missing PI_VERSION", path)
	}
	return versions["PI_VERSION"], nil
}

func checkManifest(path, want string) error {
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is a local CI manifest passed by tools/ci/versions.sh.
	if err != nil {
		return err
	}
	var m piManifest
	if err := json.Unmarshal(data, &m, json.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if !m.Private {
		return fmt.Errorf("%s: must set private=true", path)
	}
	if len(m.Dependencies) != 1 {
		return fmt.Errorf("%s: expected 1 dependency (%s), got %d", path, piPackage, len(m.Dependencies))
	}
	got, ok := m.Dependencies[piPackage]
	if !ok {
		return fmt.Errorf("%s: missing dependency %s", path, piPackage)
	}
	if got != want {
		return fmt.Errorf("%s: %s (%s) differs from PI_VERSION (%s)", path, piPackage, got, want)
	}
	return nil
}

func checkLockfile(path, want string) error {
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is a local CI lockfile passed by tools/ci/versions.sh.
	if err != nil {
		return err
	}
	var lock piLockfile
	if err := json.Unmarshal(data, &lock); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if lock.LockfileVersion < 2 {
		return fmt.Errorf("%s: unsupported lockfileVersion %d", path, lock.LockfileVersion)
	}
	root, ok := lock.Packages[""]
	if !ok {
		return fmt.Errorf("%s: missing root package entry", path)
	}
	if len(root.Dependencies) != 1 {
		return fmt.Errorf("%s: root package expected 1 dependency (%s), got %d", path, piPackage, len(root.Dependencies))
	}
	if got := root.Dependencies[piPackage]; got != want {
		return fmt.Errorf("%s: root dependency %s (%s) differs from PI_VERSION (%s)", path, piPackage, got, want)
	}
	pkgKey := "node_modules/" + piPackage
	pkg, ok := lock.Packages[pkgKey]
	if !ok {
		return fmt.Errorf("%s: missing %s entry", path, pkgKey)
	}
	if pkg.Version != want {
		return fmt.Errorf("%s: %s version (%s) differs from PI_VERSION (%s)", path, pkgKey, pkg.Version, want)
	}
	if pkg.Resolved == "" || pkg.Integrity == "" {
		return fmt.Errorf("%s: %s must have non-empty resolved and integrity", path, pkgKey)
	}
	return nil
}
