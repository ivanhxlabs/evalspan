package check

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
)

type Check interface {
	Info() Base
	Reads() Capability
	Decide(Evidence) Decision
}

type Capability string

const (
	Answer Capability = "answer"
	Files  Capability = "files"
)

type Base struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Category string `json:"category"`
	Expected string `json:"expected"`
}

func (b Base) Info() Base { return b }

type Outcome string

const (
	Passed       Outcome = "passed"
	Failed       Outcome = "failed"
	Inconclusive Outcome = "inconclusive"
	GraderError  Outcome = "grader error"
)

type Decision struct {
	Outcome Outcome
	Matches *int
	Seen    string
	Reason  string
}

type Evidence struct {
	Answer    *string
	Workspace *Workspace
}

type Workspace struct {
	Root    *os.Root
	Created []string
}

func (w *Workspace) read(rel string) (text string, found bool, err error) {
	f, err := fileio.OpenRegular(w.Root, rel)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, fileio.MaxWorkspaceFileSize+1))
	if err != nil {
		return "", true, err
	}
	if len(data) > fileio.MaxWorkspaceFileSize {
		return "", true, fmt.Errorf("%s is larger than %d bytes", rel, fileio.MaxWorkspaceFileSize)
	}
	return string(data), true, nil
}

func CheckRelative(p string, glob bool) error {
	switch {
	case p == "":
		return errors.New("is empty")
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("%q is absolute; it must be relative", p)
	case strings.ContainsRune(p, '\\'):
		return fmt.Errorf("%q contains a backslash", p)
	case strings.ContainsRune(p, 0):
		return fmt.Errorf("%q contains a NUL character", p)
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == ".." {
			return fmt.Errorf("%q leaves its folder through a .. segment", p)
		}
	}
	if path.Clean(p) != p || p == "." {
		return fmt.Errorf("%q isn't a clean relative path", p)
	}
	if glob {
		for seg := range strings.SplitSeq(p, "/") {
			if seg == "**" {
				continue
			}
			if _, err := path.Match(seg, ""); err != nil {
				return fmt.Errorf("%q isn't a valid pattern", p)
			}
		}
	}
	return nil
}

const maxSeen = 4 << 10

func excerpt(text string) string {
	if len(text) <= maxSeen {
		return text
	}
	cut := maxSeen
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return fmt.Sprintf("%s… (%d more bytes)", text[:cut], len(text)-cut)
}
