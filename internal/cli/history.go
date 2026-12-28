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
		return c.fail(usageError("invalid_arguments", "usage: evalspan history [--limit N] [--cursor TOKEN]"))
	}
	_, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	entries, snapshot, err := batch.List(folder)
	if err != nil {
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return c.fail(unsafeHome(unsafe))
		}
		return c.fail(internal("history_unreadable", "can't read saved batches: %v", err))
	}
	view, offset, limit, pageErr := resolvePage("history", "", "history", "", snapshot, len(entries), c.limit, c.cursor)
	if pageErr != nil {
		return c.fail(pageErr)
	}
	end := min(offset+limit, len(entries))
	sliced := entries[offset:end]
	if sliced == nil {
		sliced = []batch.HistoryEntry{}
	}
	page, err2 := buildPageInfo("history", "", view, "", snapshot, offset, limit, len(sliced), len(entries))
	if err2 != nil {
		return c.fail(err2)
	}
	data := historyData{Batches: sliced}
	var text string
	if !c.out.json {
		text = formatHistory(sliced, page)
	}
	return c.out.successWith(c.action, data, page, nil, text)
}

func formatHistory(entries []batch.HistoryEntry, page *PageInfo) string {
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
	formatPageFooter(&b, page)
	return b.String()
}
