package batch

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const FormatVersion = 1

const batchesDir = "batches"

var idPattern = regexp.MustCompile(`^b-[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) }

func NewID(now time.Time) (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "b-" + now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:]), nil
}

type Owner struct {
	ID     string
	folder *home.Folder
	unlock func()
	reg    *home.Folder
	getenv func(string) string
	next   int
}

func Begin(h *home.Folder, p *plan.Plan, getenv func(string) string) (*Owner, error) {
	id, err := NewID(time.Now())
	if err != nil {
		return nil, err
	}
	if err := h.MakePrivate(); err != nil {
		return nil, err
	}
	batches, err := h.Sub(batchesDir, home.CreateOrOpen)
	if err != nil {
		return nil, err
	}
	defer func() { _ = batches.Close() }()
	folder, err := batches.Sub(id, home.CreateNew)
	if err != nil {
		return nil, err
	}
	o := &Owner{ID: id, folder: folder, reg: h, getenv: getenv}
	if o.unlock, err = folder.Lock(); err != nil {
		_ = folder.Close()
		return nil, err
	}
	resolved, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		o.Close()
		return nil, err
	}
	format, _ := json.Marshal(map[string]int{"format": FormatVersion})
	writes := []struct {
		name string
		data []byte
	}{
		{"format.json", append(format, '\n')},
		{"plan.json", append(resolved, '\n')},
		{"plan-source.json", p.Source},
	}
	for _, w := range writes {
		if err := folder.WriteFile(w.name, w.data); err != nil {
			o.Close()
			return nil, err
		}
	}
	cases, err := folder.Sub("cases", home.CreateNew)
	if err != nil {
		o.Close()
		return nil, err
	}
	defer func() { _ = cases.Close() }()
	for _, s := range p.Suites {
		if err := cases.WriteFile(s.Alias+".json", s.Source); err != nil {
			o.Close()
			return nil, err
		}
	}
	if err := folder.AppendFile("launches.jsonl", nil); err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

func (o *Owner) Close() {
	if o.unlock != nil {
		o.unlock()
		o.unlock = nil
	}
	_ = o.folder.Close()
}

func (o *Owner) log(r launchRecord) error {
	r.Time = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return o.folder.AppendFile("launches.jsonl", append(line, '\n'))
}

func (o *Owner) Finish(evals []Evaluation, evalPlanned [][]SuitePlan) (Result, error) {
	if len(evals) == 0 {
		return Result{}, errors.New("at least one evaluation is required")
	}
	if len(evalPlanned) != len(evals) {
		return Result{}, fmt.Errorf("planned counts (%d) do not match evaluations (%d)", len(evalPlanned), len(evals))
	}
	evalTotals := make([]int, len(evals))
	planned := 0
	for i, suites := range evalPlanned {
		if len(suites) == 0 {
			return Result{}, fmt.Errorf("evaluation %d has no planned suites", i)
		}
		recBySuite := make(map[string]int, len(suites))
		for _, t := range evals[i].Trials {
			suite, ok := trialSuite(t.Case)
			if !ok {
				return Result{}, fmt.Errorf("evaluation %d has trial with invalid case %q", i, t.Case)
			}
			recBySuite[suite]++
		}
		seenSuites := make(map[string]bool, len(suites))
		seenFolded := make(map[string]bool, len(suites))
		prevSuite := ""
		for _, sp := range suites {
			if !plan.ValidName(sp.Suite) || sp.PlannedTrials < 1 {
				return Result{}, fmt.Errorf("evaluation %d has invalid planned suite %q", i, sp.Suite)
			}
			folded := strings.ToLower(sp.Suite)
			if seenSuites[sp.Suite] || seenFolded[folded] {
				return Result{}, fmt.Errorf("evaluation %d has duplicate planned suite %q", i, sp.Suite)
			}
			if prevSuite != "" && sp.Suite < prevSuite {
				return Result{}, fmt.Errorf("evaluation %d planned suites must be in alphabetical order (%q before %q)", i, sp.Suite, prevSuite)
			}
			if sp.PlannedTrials < recBySuite[sp.Suite] {
				return Result{}, fmt.Errorf("evaluation %d suite %q planned trials (%d) cannot be fewer than recorded trials (%d)", i, sp.Suite, sp.PlannedTrials, recBySuite[sp.Suite])
			}
			if sp.PlannedTrials > math.MaxInt-evalTotals[i] || sp.PlannedTrials > math.MaxInt-planned {
				return Result{}, fmt.Errorf("evaluation %d suite %q planned trial count overflows", i, sp.Suite)
			}
			seenSuites[sp.Suite] = true
			seenFolded[folded] = true
			prevSuite = sp.Suite
			evalTotals[i] += sp.PlannedTrials
			planned += sp.PlannedTrials
		}
		for suite := range recBySuite {
			if !seenSuites[suite] {
				return Result{}, fmt.Errorf("evaluation %d has trial from unlisted suite %q", i, suite)
			}
		}
	}
	r := Result{Batch: o.ID, Folder: o.folder.Dir, Format: FormatVersion, Status: "finished", Evaluations: evals}
	r.summarize(evalPlanned)
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	return r, o.folder.WriteFile("result.json", append(data, '\n'))
}

var ErrNotFound = errors.New("no such batch")

func Load(h *home.Folder, id string) (Result, error) {
	if h == nil || !ValidID(id) {
		return Result{}, ErrNotFound
	}
	batches, err := h.Sub(batchesDir, home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = batches.Close() }()
	folder, err := batches.Sub(id, home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = folder.Close() }()
	data, err := folder.ReadFile("result.json")
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, ErrUnfinished
	}
	if err != nil {
		return Result{}, err
	}
	var r Result
	if err := strictjson.DecodeRecord(data, &r); err != nil {
		return Result{}, fmt.Errorf("the result of batch %s can't be read: %w", id, err)
	}
	if r.Format != FormatVersion {
		return Result{}, fmt.Errorf("batch %s has format %d, which this EvalSpan can't read", id, r.Format)
	}
	if err := r.validate(id, folder); err != nil {
		return Result{}, fmt.Errorf("invalid result of batch %s: %w", id, err)
	}
	return r, nil
}

var ErrUnfinished = errors.New("the batch has no result yet")
