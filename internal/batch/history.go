package batch

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ivanhxlabs/evalspan/internal/home"
)

type HistoryEntry struct {
	ID       string   `json:"id"`
	Status   string   `json:"status"`
	Outcome  string   `json:"outcome,omitempty"`
	ExitCode *int     `json:"exitCode,omitempty"`
	Format   *int     `json:"format,omitempty"`
	Targets  []string `json:"targets,omitempty"`
	Counts   *Counts  `json:"counts,omitempty"`
	Problem  string   `json:"problem,omitempty"`
}

func isUnsafeHome(err error) bool {
	var unsafe *home.UnsafeError
	return errors.As(err, &unsafe)
}

func List(h *home.Folder) ([]HistoryEntry, error) {
	if h == nil {
		return []HistoryEntry{}, nil
	}
	batches, err := h.Sub(batchesDir, home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return []HistoryEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = batches.Close() }()
	names, err := batches.ReadDirNames()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, name := range names {
		if ValidID(name) {
			ids = append(ids, name)
		}
	}
	slices.Reverse(ids)
	entries := make([]HistoryEntry, 0, len(ids))
	for _, id := range ids {
		entry, err := inspectBatchSummary(batches, id)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func inspectBatchSummary(batches *home.Folder, id string) (HistoryEntry, error) {
	folder, err := batches.Sub(id, home.OpenExisting)
	if err != nil {
		if isUnsafeHome(err) {
			return HistoryEntry{}, err
		}
		return HistoryEntry{ID: id, Status: "unreadable", Problem: err.Error()}, nil
	}
	defer func() { _ = folder.Close() }()

	formatVer, _, formatErr := readFormatFile(folder, id)
	var formatProblem string
	if formatErr != nil {
		if isUnsafeHome(formatErr) {
			return HistoryEntry{}, formatErr
		}
		formatProblem = formatErr.Error()
	}

	resultData, err := folder.ReadFile("result.json")
	if errors.Is(err, os.ErrNotExist) {
		targets, targetErr := readPlanTargets(folder)
		if targetErr != nil && !errors.Is(targetErr, os.ErrNotExist) {
			if isUnsafeHome(targetErr) {
				return HistoryEntry{}, targetErr
			}
			problem := fmt.Sprintf("invalid plan.json: %v", targetErr)
			if formatProblem != "" {
				problem = formatProblem + "; " + problem
			}
			return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Problem: problem}, nil
		}
		if formatProblem != "" {
			return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Targets: targets, Problem: formatProblem}, nil
		}
		locked, lockErr := folder.IsLocked()
		if lockErr != nil {
			if isUnsafeHome(lockErr) {
				return HistoryEntry{}, lockErr
			}
			return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Targets: targets, Problem: lockErr.Error()}, nil
		}
		status := "unfinished"
		if locked {
			status = "running"
		}
		return HistoryEntry{ID: id, Status: status, Format: formatVer, Targets: targets}, nil
	}
	if err != nil {
		if isUnsafeHome(err) {
			return HistoryEntry{}, err
		}
		return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Problem: err.Error()}, nil
	}

	r, err := decodeAndValidateResult(id, folder, resultData)
	if err != nil {
		if isUnsafeHome(err) {
			return HistoryEntry{}, err
		}
		return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Problem: err.Error()}, nil
	}
	if formatProblem != "" {
		return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Problem: formatProblem}, nil
	}
	targets := make([]string, 0, len(r.Evaluations))
	for _, ev := range r.Evaluations {
		targets = append(targets, ev.Target)
	}
	ec := r.ExitCode
	fv := r.Format
	counts := r.Counts
	return HistoryEntry{
		ID:       id,
		Status:   r.Status,
		Outcome:  r.Outcome,
		ExitCode: &ec,
		Format:   &fv,
		Targets:  targets,
		Counts:   &counts,
	}, nil
}

func readPlanTargets(folder *home.Folder) ([]string, error) {
	sp, err := readSavedPlan(folder)
	if err != nil {
		return nil, err
	}
	return sp.targets, nil
}
