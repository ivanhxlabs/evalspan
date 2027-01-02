package codexcli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
)

type fsMode string

const (
	fsWrite fsMode = "write"
	fsRead  fsMode = "read"
	fsDeny  fsMode = "deny"
)

func (m fsMode) rank() int {
	switch m {
	case fsWrite:
		return 1
	case fsRead:
		return 2
	case fsDeny:
		return 3
	default:
		return 0
	}
}

func DeniedReads(req harness.Request) []string {
	if len(req.Denied) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(req.Denied))
	for _, p := range req.Denied {
		nested := false
		for _, other := range req.Denied {
			if other == p {
				continue
			}
			if strings.HasPrefix(p, strings.TrimSuffix(other, "/")+"/") {
				nested = true
				break
			}
		}
		if !nested && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

type codexPolicy struct {
	disableShell  bool
	readOnly      bool
	hasScopedRule bool
	unmappedTools []string
}

func toolPolicy(req harness.Request) codexPolicy {
	disallowed := map[string]bool{}
	hasScoped := false
	for _, raw := range req.DisallowedTools {
		ds := harness.ParseToolSpec(raw)
		if ds.Scoped {
			hasScoped = true
			continue
		}
		disallowed[ds.Name] = true
	}
	bashDenied := disallowed["Bash"]
	writesDenied := disallowed["Write"] || disallowed["Edit"] || disallowed["MultiEdit"]
	if !req.ToolsRestricted {
		return codexPolicy{
			disableShell:  bashDenied,
			readOnly:      writesDenied,
			hasScopedRule: hasScoped,
		}
	}
	needsShell := false
	allowsWrite := false
	var unmapped []string
	for _, raw := range req.Tools {
		ts := harness.ParseToolSpec(raw)
		if ts.Scoped {
			hasScoped = true
		}
		if disallowed[ts.Name] {
			continue
		}
		switch ts.Name {
		case "Bash":
			needsShell = true
			allowsWrite = true
		case "Read", "Grep", "Glob", "LS", "Skill", "Agent", "Task":
			needsShell = true
		case "Write", "Edit", "MultiEdit":
			allowsWrite = true
		default:
			if !slices.Contains(unmapped, ts.Name) {
				unmapped = append(unmapped, ts.Name)
			}
		}
	}
	return codexPolicy{
		disableShell:  bashDenied || !needsShell,
		readOnly:      writesDenied || !allowsWrite,
		hasScopedRule: hasScoped,
		unmappedTools: unmapped,
	}
}

func ShellEnabled(req harness.Request) bool {
	return !toolPolicy(req).disableShell
}

func profileConfig(req harness.Request) string {
	policy := toolPolicy(req)
	modes := map[string]fsMode{
		":tmpdir":    fsWrite,
		":slash_tmp": fsRead,
	}
	setMode := func(path string, mode fsMode) {
		prev, exists := modes[path]
		if !exists || mode.rank() > prev.rank() {
			modes[path] = mode
		}
	}
	for _, d := range req.AddDirs {
		if d.Path != "" {
			setMode(d.Path, fsRead)
		}
	}
	for _, fk := range req.Fakes {
		if fk.StateDir != "" {
			setMode(fk.StateDir, fsWrite)
		}
		if fk.ProgramDir != "" {
			setMode(fk.ProgramDir, fsRead)
		}
	}
	for _, d := range DeniedReads(req) {
		setMode(d, fsDeny)
	}
	entries := make([]string, 0, len(modes)+1)
	for _, k := range slices.Sorted(maps.Keys(modes)) {
		entries = append(entries, tomlString(k)+"="+tomlString(string(modes[k])))
	}
	extends := ":workspace"
	workspaceRoots := `{"."="write"}`
	if policy.readOnly {
		extends = ":read-only"
		workspaceRoots = `{"."="read"}`
	} else if hasGitRepoLayout(req) {
		workspaceRoots = `{` +
			`"."="write",` +
			`".git"="write",` +
			`".git/hooks"="read",` +
			`".git/config"="read"` +
			`}`
	}
	entries = append(entries, `":workspace_roots"=`+workspaceRoots)
	return `permissions.trial={extends=` + tomlString(extends) + `,network={enabled=false},filesystem={` + strings.Join(entries, ",") + `}}`
}

func hasGitRepoLayout(req harness.Request) bool {
	var root *os.Root
	switch {
	case req.Folders != nil && req.Folders.Work() != nil:
		root = req.Folders.Work()
	case req.Workspace != "":
		opened, err := os.OpenRoot(req.Workspace)
		if err != nil {
			return false
		}
		defer func() { _ = opened.Close() }()
		root = opened
	default:
		return false
	}
	valid, err := hasGitMetadata(root)
	if err != nil || !valid {
		return false
	}
	hooks, err := root.Lstat(".git/hooks")
	return err == nil && hooks.IsDir()
}

func hasGitMetadata(root *os.Root) (bool, error) {
	for _, entry := range []struct {
		path string
		kind os.FileMode
	}{
		{".git", os.ModeDir}, {".git/objects", os.ModeDir}, {".git/refs", os.ModeDir},
		{".git/config", 0}, {".git/HEAD", 0},
	} {
		info, err := root.Lstat(entry.path)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if info.Mode().Type() != entry.kind {
			return false, nil
		}
	}
	return true, nil
}

func prepareGitHooks(work *os.Root) error {
	valid, err := hasGitMetadata(work)
	if err != nil || !valid {
		return err
	}
	if _, err := work.Lstat(".git/hooks"); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return work.Mkdir(".git/hooks", 0o700)
}

func tomlString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
