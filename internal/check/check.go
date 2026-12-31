package check

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
)

type Check interface {
	Info() Base
	Reads() Capability
	Decide(Evidence) Decision
}

type Capability string

const (
	Answer     Capability = "answer"
	Files      Capability = "files"
	Trace      Capability = "trace"
	Requests   Capability = "requests"
	Results    Capability = "results"
	Delegation Capability = "delegation"
	Agents     Capability = "agents"
)

const (
	MinWeight = 1e-6
	MaxWeight = 1e9
)

var Categories = []string{"correctness", "activation", "adherence", "authorization", "efficiency"}

func ValidCategory(c string) bool { return slices.Contains(Categories, c) }

var Arms = []string{"with-only", "both"}

func ValidArm(a string) bool { return slices.Contains(Arms, a) }

func ValidWeight(w float64) bool {
	return !math.IsNaN(w) && !math.IsInf(w, 0) && w >= MinWeight && w <= MaxWeight
}

type ActivationPolarity string

const (
	ActivationPositive ActivationPolarity = "positive"
	ActivationNegative ActivationPolarity = "negative"
)

type Base struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Category string  `json:"category"`
	Actor    string  `json:"actor,omitempty"`
	Weight   float64 `json:"weight"`
	Arm      string  `json:"arm,omitempty"`
	Expected string  `json:"expected"`
}

func (b Base) Info() Base { return b }

type Outcome string

const (
	Passed       Outcome = "passed"
	Failed       Outcome = "failed"
	Inconclusive Outcome = "inconclusive"
	GraderError  Outcome = "grader error"
	Ungraded     Outcome = "ungraded"
)

type Decision struct {
	Outcome  Outcome
	Matches  *int
	Seen     string
	Reason   string
	Requests []MatchedRequest
	Command  *CommandEvidence
}

type CoverageCheck struct {
	Trace   func() (bool, string)
	ForTool func(tool string) (bool, string)
}

type Evidence struct {
	Capabilities            map[Capability]bool
	TaskAliasesAgent        bool
	Coverage                CoverageCheck
	AttemptComplete         bool
	AttemptIncompleteReason string
	Answer                  *string
	Messages                []events.Message
	Agents                  AgentIndex
	Trace                   *string
	TraceErr                error
	Workspace               *Workspace
	Commands                map[string]CommandResult
	Requests                []events.Request
	Results                 ResultIndex
}

func (e Evidence) HasCapability(c Capability) bool {
	return e.Capabilities[c]
}

func (e Evidence) traceCoverage() (bool, string) {
	if e.Coverage.Trace == nil {
		return false, "coverage was not established"
	}
	return e.Coverage.Trace()
}

func (e Evidence) delegationTool(tool string) bool {
	return tool == "Agent" || (tool == "Task" && e.TaskAliasesAgent)
}

func (e Evidence) toolCoverage(tool string) (bool, string) {
	if e.delegationTool(tool) {
		tool = "Agent"
	}
	if e.Coverage.ForTool == nil {
		return false, "coverage was not established"
	}
	return e.Coverage.ForTool(tool)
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
