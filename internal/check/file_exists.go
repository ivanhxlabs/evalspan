package check

import (
	"fmt"
	"path"
	"strings"
)

type FileExists struct {
	Base
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

func NewFileExists(name, category, pattern string, exists bool) (FileExists, error) {
	if err := CheckRelative(pattern, true); err != nil {
		return FileExists{}, fmt.Errorf("path %w", err)
	}
	f := FileExists{Base: Base{Name: name, Type: "file_exists", Category: category}, Path: pattern, Exists: exists}
	f.Expected = "a file matching " + pattern + " is created during the trial"
	if !exists {
		f.Expected = "no file matching " + pattern + " is created during the trial"
	}
	return f, nil
}

func (f FileExists) Reads() Capability { return Files }

func (f FileExists) Decide(ev Evidence) Decision {
	if ev.Workspace == nil {
		return Decision{Outcome: Inconclusive, Seen: "no workspace", Reason: "the workspace couldn't be compared, so created files are unknown"}
	}
	var matched []string
	for _, p := range ev.Workspace.Created {
		if MatchGlob(f.Path, p) {
			matched = append(matched, p)
		}
	}
	seen := "files created during the trial: none"
	if len(ev.Workspace.Created) > 0 {
		seen = "files created during the trial: " + strings.Join(ev.Workspace.Created, ", ")
	}
	d := Decision{Seen: seen}
	switch {
	case len(matched) > 0 && f.Exists:
		d.Outcome, d.Reason = Passed, "the trial created "+strings.Join(matched, ", ")
	case len(matched) > 0:
		d.Outcome, d.Reason = Failed, "the trial created "+strings.Join(matched, ", ")+", and no match was allowed"
	case f.Exists:
		d.Outcome, d.Reason = Failed, "the trial created no file matching "+f.Path
	default:
		d.Outcome, d.Reason = Passed, "the trial created no file matching "+f.Path+", as required"
	}
	return d
}

func MatchGlob(pattern, name string) bool {
	segments := strings.Split(name, "/")
	// matched[i] records whether the pattern so far matches i segments.
	// A ** can extend its own matches; other segments use the previous row.
	matched := make([]bool, len(segments)+1)
	matched[0] = true
	for part := range strings.SplitSeq(pattern, "/") {
		if part == "**" {
			for i := range segments {
				matched[i+1] = matched[i+1] || matched[i]
			}
			continue
		}
		for i := len(segments) - 1; i >= 0; i-- {
			ok, err := path.Match(part, segments[i])
			matched[i+1] = matched[i] && err == nil && ok
		}
		matched[0] = false
	}
	return matched[len(segments)]
}
