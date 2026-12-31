package harness

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/trial"
)

type ObservedTool struct {
	ID          string
	Name        string
	Input       json.RawMessage
	RawInput    string
	Output      string
	Refused     bool
	NotExecuted bool
	Failed      bool
	Succeeded   bool
}

type ToolSpec struct {
	Raw    string
	Name   string
	Scoped bool
}

func ParseToolSpec(raw string) ToolSpec {
	if i := strings.IndexByte(raw, '('); i > 0 && strings.HasSuffix(raw, ")") {
		return ToolSpec{Raw: raw, Name: raw[:i], Scoped: true}
	}
	return ToolSpec{Raw: raw, Name: raw}
}

func FormatAddDirsNote(dirs []trial.StagedDir) string {
	if len(dirs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Additional read-only directories copied for this task:")
	for _, d := range dirs {
		fmt.Fprintf(&b, "\n- %s: %s", d.Entry, d.Path)
	}
	return b.String()
}

func JoinWords(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	default:
		return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
	}
}
