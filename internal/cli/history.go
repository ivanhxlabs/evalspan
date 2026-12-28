package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/home"
)

type historyData struct {
	Batches []batch.HistoryEntry `json:"batches"`
}

func historyCommand(c commandContext) int {
	if len(c.args) != 0 || len(c.passthrough) != 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan history"))
	}
	_, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	entries, err := batch.List(folder)
	if err != nil {
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return c.fail(unsafeHome(unsafe))
		}
		return c.fail(internal("history_unreadable", "can't read saved batches: %v", err))
	}
	data := historyData{Batches: entries}
	var text string
	if !c.out.json {
		text = formatHistory(entries)
	}
	return c.out.success(c.action, data, text)
}

func formatHistory(entries []batch.HistoryEntry) string {
	if len(entries) == 0 {
		return "No saved batches.\n"
	}
	var b strings.Builder
	for _, e := range entries {
		line := fmt.Sprintf("%s  %s", e.ID, e.Status)
		if e.Outcome != "" {
			line += " (" + e.Outcome + ")"
		}
		if len(e.Targets) > 0 {
			line += "  targets: " + terminalText(strings.Join(e.Targets, ", "))
		}
		if e.Counts != nil {
			line += fmt.Sprintf("  trials: %d/%d  checks: %d passed, %d failed",
				e.Counts.CompletedTrials, e.Counts.PlannedTrials, e.Counts.Passed, e.Counts.Failed)
		}
		if e.Problem != "" {
			line += "  problem: " + terminalText(e.Problem)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}
