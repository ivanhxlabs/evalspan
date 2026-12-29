package codexcli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
)

func DeniedReads(req harness.Request) []string {
	if req.Denied == nil {
		return []string{}
	}
	return slices.Clone(req.Denied)
}

func profileConfig(req harness.Request) string {
	modes := map[string]string{
		":tmpdir":    "read",
		":slash_tmp": "read",
	}
	setMode := func(path, mode string) {
		prev, exists := modes[path]
		if !exists || modeRank(mode) > modeRank(prev) {
			modes[path] = mode
		}
	}
	for _, fk := range req.Fakes {
		if fk.StateDir != "" {
			setMode(fk.StateDir, "write")
		}
		if fk.ProgramDir != "" {
			setMode(fk.ProgramDir, "read")
		}
	}
	for _, d := range req.Denied {
		setMode(d, "deny")
	}
	entries := make([]string, 0, len(modes)+1)
	for _, k := range slices.Sorted(maps.Keys(modes)) {
		entries = append(entries, tomlString(k)+"="+tomlString(modes[k]))
	}
	workspaceRoots := `{` +
		`"."="write",` +
		`".git"="write",` +
		`".git/hooks"="read",` +
		`".git/config"="read"` +
		`}`
	entries = append(entries, `":workspace_roots"=`+workspaceRoots)
	return `permissions.trial={extends=":workspace",network={enabled=false},filesystem={` + strings.Join(entries, ",") + `}}`
}

func modeRank(mode string) int {
	switch mode {
	case "write":
		return 1
	case "read":
		return 2
	case "deny":
		return 3
	default:
		return 0
	}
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
