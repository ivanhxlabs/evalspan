package batch

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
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

func List(h *home.Folder) ([]HistoryEntry, string, error) {
	sum := sha256.New()
	if h == nil {
		return []HistoryEntry{}, hex.EncodeToString(sum.Sum(nil)), nil
	}
	batches, err := h.Sub(batchesDir, home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return []HistoryEntry{}, hex.EncodeToString(sum.Sum(nil)), nil
	}
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = batches.Close() }()
	names, err := batches.ReadDirNames()
	if err != nil {
		return nil, "", err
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
		entry, fp, err := inspectBatchSummary(batches, id)
		if err != nil {
			return nil, "", err
		}
		entries = append(entries, entry)
		_, _ = fmt.Fprintf(sum, "%s\x00%s\x00%s\n", id, entry.Status, fp)
	}
	return entries, hex.EncodeToString(sum.Sum(nil)), nil
}

func inspectBatchSummary(batches *home.Folder, id string) (HistoryEntry, string, error) {
	h := sha256.New()
	folder, err := batches.Sub(id, home.OpenExisting)
	if err != nil {
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return HistoryEntry{}, "", err
		}
		_, _ = fmt.Fprintf(h, "open-err:%s\n", err.Error())
		return HistoryEntry{ID: id, Status: "unreadable", Problem: err.Error()}, hex.EncodeToString(h.Sum(nil)), nil
	}
	defer func() { _ = folder.Close() }()

	var formatVer *int
	var formatProblem string
	if formatData, err := folder.ReadFile("format.json"); err == nil {
		_, _ = fmt.Fprintf(h, "format:%d:", len(formatData))
		_, _ = h.Write(formatData)
		var meta struct {
			Format *int `json:"format"`
		}
		if decErr := strictjson.Decode(formatData, &meta); decErr != nil {
			formatProblem = fmt.Sprintf("invalid format.json: %v", decErr)
		} else if meta.Format == nil {
			formatProblem = `format.json is missing "format"`
		} else {
			v := *meta.Format
			formatVer = &v
			if v != FormatVersion {
				formatProblem = fmt.Sprintf("batch %s has format %d, which this EvalSpan can't read", id, v)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return HistoryEntry{}, "", err
		}
		formatProblem = err.Error()
	}

	if gradesData, err := folder.ReadFile("grades.jsonl"); err == nil {
		_, _ = fmt.Fprintf(h, "grades:%d:", len(gradesData))
		_, _ = h.Write(gradesData)
	} else if !errors.Is(err, os.ErrNotExist) {
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return HistoryEntry{}, "", err
		}
		_, _ = fmt.Fprintf(h, "grades-err:%s\n", err.Error())
	}

	resultData, err := folder.ReadFile("result.json")
	if errors.Is(err, os.ErrNotExist) {
		targets, targetErr := readPlanTargets(folder)
		if targetErr != nil {
			var unsafe *home.UnsafeError
			if errors.As(targetErr, &unsafe) {
				return HistoryEntry{}, "", targetErr
			}
		}
		if formatProblem != "" {
			_, _ = fmt.Fprintf(h, "unreadable:%s\n", formatProblem)
			return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Targets: targets, Problem: formatProblem}, hex.EncodeToString(h.Sum(nil)), nil
		}
		locked, lockErr := folder.IsLocked()
		if lockErr != nil {
			var unsafe *home.UnsafeError
			if errors.As(lockErr, &unsafe) {
				return HistoryEntry{}, "", lockErr
			}
			return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Targets: targets, Problem: lockErr.Error()}, hex.EncodeToString(h.Sum(nil)), nil
		}
		status := "unfinished"
		if locked {
			status = "running"
		}
		_, _ = fmt.Fprintf(h, "no-result:%s\n", status)
		return HistoryEntry{ID: id, Status: status, Format: formatVer, Targets: targets}, hex.EncodeToString(h.Sum(nil)), nil
	}
	if err != nil {
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return HistoryEntry{}, "", err
		}
		_, _ = fmt.Fprintf(h, "result-err:%s\n", err.Error())
		return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Problem: err.Error()}, hex.EncodeToString(h.Sum(nil)), nil
	}
	_, _ = fmt.Fprintf(h, "result:%d:", len(resultData))
	_, _ = h.Write(resultData)

	r, err := decodeAndValidateResult(id, folder, resultData)
	if err != nil {
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return HistoryEntry{}, "", err
		}
		return HistoryEntry{ID: id, Status: "unreadable", Format: formatVer, Problem: err.Error()}, hex.EncodeToString(h.Sum(nil)), nil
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
	}, hex.EncodeToString(h.Sum(nil)), nil
}

func readPlanTargets(folder *home.Folder) ([]string, error) {
	data, err := folder.ReadFile("plan.json")
	if err != nil {
		return nil, err
	}
	var saved savedPlanFile
	if err := strictjson.DecodeRecord(data, &saved); err != nil {
		return nil, err
	}
	targets := make([]string, 0, len(saved.Targets))
	for _, t := range saved.Targets {
		if t.Name != "" {
			targets = append(targets, t.Name)
		}
	}
	return targets, nil
}
