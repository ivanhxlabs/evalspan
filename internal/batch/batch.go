package batch

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/denied"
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
	ID           string
	folder       *home.Folder
	unlock       func()
	reg          *home.Folder
	getenv       func(string) string
	nextSetup    int
	nextAttempt  int
	plan         *savedPlan
	planDigest   [sha256.Size]byte
	instructions instructionIndex
}

func Begin(h *home.Folder, p *plan.Plan, catalog denied.Catalog, getenv func(string) string) (*Owner, error) {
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
	o := &Owner{ID: id, folder: folder, reg: h, getenv: getenv, instructions: planInstructions(p)}
	if o.unlock, err = folder.Lock(); err != nil {
		_ = folder.Close()
		return nil, err
	}
	resolved, err := json.MarshalIndent(struct {
		*plan.Plan
		SkillRepositories map[string][]string `json:"skillRepositories,omitempty"`
	}{p, skillRepositories(catalog)}, "", "  ")
	if err != nil {
		o.Close()
		return nil, err
	}
	resolved = append(resolved, '\n')
	o.plan, err = parseSavedPlan(resolved)
	if err != nil {
		o.Close()
		return nil, err
	}
	o.planDigest = sha256.Sum256(resolved)
	format, _ := json.Marshal(map[string]int{"format": FormatVersion})
	writes := []struct {
		name string
		data []byte
	}{
		{"format.json", append(format, '\n')},
		{"plan.json", resolved},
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
		if s.Format == "plugin-evals" {
			if err := writeArchiveSources(cases, "suite", s.Alias, s.SourceFiles); err != nil {
				o.Close()
				return nil, err
			}
			continue
		}
		if err := cases.WriteFile(s.Alias+".json", s.Source); err != nil {
			o.Close()
			return nil, err
		}
	}
	if err := writeTargetSkills(folder, p.Targets); err != nil {
		o.Close()
		return nil, err
	}
	if err := writeTargetAgents(folder, p.Targets); err != nil {
		o.Close()
		return nil, err
	}
	if err := folder.AppendFile("setups.jsonl", nil); err != nil {
		o.Close()
		return nil, err
	}
	if err := folder.AppendFile("launches.jsonl", nil); err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

func writeTargetSkills(folder *home.Folder, targets []plan.Target) error {
	var skillsRoot *home.Folder
	defer func() {
		if skillsRoot != nil {
			_ = skillsRoot.Close()
		}
	}()
	for _, t := range targets {
		if len(t.Skills) == 0 {
			continue
		}
		if skillsRoot == nil {
			var err error
			if skillsRoot, err = folder.Sub("skills", home.CreateNew); err != nil {
				return err
			}
		}
		targetDir, err := skillsRoot.Sub(t.Name, home.CreateNew)
		if err != nil {
			return err
		}
		for _, skill := range t.Skills {
			if err := writeArchiveSources(targetDir, "skill", skill.Name, skill.ArchiveSources()); err != nil {
				_ = targetDir.Close()
				return err
			}
		}
		if err := targetDir.Close(); err != nil {
			return err
		}
	}
	return nil
}

func writeTargetAgents(folder *home.Folder, targets []plan.Target) error {
	var agentsRoot *home.Folder
	defer func() {
		if agentsRoot != nil {
			_ = agentsRoot.Close()
		}
	}()
	for _, t := range targets {
		if len(t.Agents) == 0 {
			continue
		}
		if agentsRoot == nil {
			var err error
			if agentsRoot, err = folder.Sub("agents", home.CreateNew); err != nil {
				return err
			}
		}
		targetDir, err := agentsRoot.Sub(t.Name, home.CreateNew)
		if err != nil {
			return err
		}
		for _, ag := range t.Agents {
			if err := writeNewSource(targetDir, ag.Name, ag.ArchiveData()); err != nil {
				_ = targetDir.Close()
				return fmt.Errorf("archiving agent %q: %w", ag.Name, err)
			}
		}
		if err := targetDir.Close(); err != nil {
			return err
		}
	}
	return nil
}

func writeArchiveSources(parent *home.Folder, kind, name string, sources []plan.SuiteSource) error {
	root, err := parent.Sub(name, home.CreateNew)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	created := map[string]bool{}
	for _, src := range sources {
		parts := strings.Split(src.Path, "/")
		cur := root
		var opened []*home.Folder
		for _, dir := range parts[:len(parts)-1] {
			mode := home.CreateNew
			if created[cur.Path(dir)] {
				mode = home.OpenExisting
			}
			sub, err := cur.Sub(dir, mode)
			if err != nil {
				closeFolders(opened)
				return fmt.Errorf("archiving %s %q source %q: %w", kind, name, src.Path, err)
			}
			created[cur.Path(dir)] = true
			opened = append(opened, sub)
			cur = sub
		}
		err := writeNewSource(cur, parts[len(parts)-1], src.Data)
		closeFolders(opened)
		if err != nil {
			return fmt.Errorf("archiving %s %q source %q: %w", kind, name, src.Path, err)
		}
	}
	return nil
}

func writeNewSource(dir *home.Folder, name string, data []byte) error {
	file, err := dir.CreateFile(name)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func closeFolders(folders []*home.Folder) {
	for i := len(folders) - 1; i >= 0; i-- {
		_ = folders[i].Close()
	}
}

func (o *Owner) Close() {
	if o.unlock != nil {
		o.unlock()
		o.unlock = nil
	}
	_ = o.folder.Close()
}

func (o *Owner) appendJSONL(name string, record any) error {
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return o.folder.AppendFile(name, append(line, '\n'))
}

func (o *Owner) logSetup(r setupRecord) error {
	r.Time = time.Now().UTC().Format(time.RFC3339Nano)
	return o.appendJSONL("setups.jsonl", r)
}

func (o *Owner) logLaunch(r launchRecord) error {
	r.Time = time.Now().UTC().Format(time.RFC3339Nano)
	return o.appendJSONL("launches.jsonl", r)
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
		total, err := checkSuitePlans(suites, recBySuite)
		if err != nil {
			return Result{}, fmt.Errorf("evaluation %d: %w", i, err)
		}
		if total > math.MaxInt-planned {
			return Result{}, fmt.Errorf("evaluation %d planned trial count overflows", i)
		}
		evalTotals[i] = total
		planned += total
	}
	r := Result{Batch: o.ID, Folder: o.folder.Dir, Format: FormatVersion, Status: "finished", Evaluations: evals}
	resolved, err := o.folder.ReadFile("plan.json")
	if err != nil {
		return r, err
	}
	if sha256.Sum256(resolved) != o.planDigest {
		return r, errors.New("saved plan.json changed during the batch")
	}
	sp := o.plan
	r.summarize(evalPlanned, sp)
	if len(sp.comparisons) > 0 {
		grades, _, _, err := readGrades(o.folder, r)
		if err != nil {
			return r, err
		}
		_, summaries, err := computeBatchComparisons(o.folder, r, sp, grades)
		if err != nil {
			return r, err
		}
		r.Comparisons = summaries
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	return r, o.folder.WriteFile("result.json", append(data, '\n'))
}

func checkSuitePlans(suites []SuitePlan, recorded map[string]int) (int, error) {
	seen := make(map[string]bool, len(suites))
	seenFolded := make(map[string]bool, len(suites))
	prev := ""
	total := 0
	for _, sp := range suites {
		if !plan.ValidName(sp.Suite) {
			return 0, fmt.Errorf("invalid suite alias %q", sp.Suite)
		}
		folded := strings.ToLower(sp.Suite)
		if seen[sp.Suite] || seenFolded[folded] {
			return 0, fmt.Errorf("duplicate suite %q", sp.Suite)
		}
		if prev != "" && sp.Suite < prev {
			return 0, fmt.Errorf("suites must be in alphabetical order (%q before %q)", sp.Suite, prev)
		}
		switch {
		case sp.PlannedTrials < 1:
			return 0, fmt.Errorf("suite %q planned trials must be at least 1", sp.Suite)
		case sp.PlannedTrials < recorded[sp.Suite]:
			return 0, fmt.Errorf("suite %q planned trials (%d) cannot be fewer than recorded trials (%d)", sp.Suite, sp.PlannedTrials, recorded[sp.Suite])
		case sp.PlannedTrials > math.MaxInt-total:
			return 0, fmt.Errorf("suite %q planned trial count overflows", sp.Suite)
		}
		seen[sp.Suite] = true
		seenFolded[folded] = true
		prev = sp.Suite
		total += sp.PlannedTrials
	}
	for suite := range recorded {
		if !seen[suite] {
			return 0, fmt.Errorf("trial from unlisted suite %q", suite)
		}
	}
	return total, nil
}

var ErrNotFound = errors.New("no such batch")

func readFormatFile(folder *home.Folder, id string) (*int, []byte, error) {
	data, err := folder.ReadFile("format.json")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var meta struct {
		Format int `json:"format"`
	}
	if err := strictjson.DecodeRecord(data, &meta); err != nil {
		return nil, data, fmt.Errorf("invalid format.json: %w", err)
	}
	v := meta.Format
	if v != FormatVersion {
		return &v, data, fmt.Errorf("batch %s has format %d, which this EvalSpan can't read", id, v)
	}
	return &v, data, nil
}

func decodeAndValidateResult(id string, folder *home.Folder, data []byte) (Result, error) {
	var cachedPlan *savedPlan
	var planErr error
	planLoaded := false
	loadPlan := func() (*savedPlan, error) {
		if !planLoaded {
			cachedPlan, planErr = readSavedPlan(folder)
			planLoaded = true
		}
		return cachedPlan, planErr
	}
	r, err := decodeAndValidateResultWithPlan(id, data, loadPlan)
	if err != nil {
		return Result{}, err
	}
	sp, spErr := loadPlan()
	if spErr != nil && !errors.Is(spErr, os.ErrNotExist) {
		return Result{}, fmt.Errorf("invalid result of batch %s: %w", id, spErr)
	}
	if err := validateResultComparisonsSummary(id, r, sp); err != nil {
		return Result{}, err
	}
	return r, nil
}

func decodeAndValidateResultWithPlan(id string, data []byte, loadPlan func() (*savedPlan, error)) (Result, error) {
	var r Result
	if err := strictjson.DecodeRecord(data, &r); err != nil {
		return Result{}, fmt.Errorf("the result of batch %s can't be read: %w", id, err)
	}
	if r.Format != FormatVersion {
		return Result{}, fmt.Errorf("batch %s has format %d, which this EvalSpan can't read", id, r.Format)
	}
	if err := validateNullFileInventory(data); err != nil {
		return Result{}, fmt.Errorf("invalid result of batch %s: %w", id, err)
	}
	if err := r.validate(id, loadPlan); err != nil {
		return Result{}, fmt.Errorf("invalid result of batch %s: %w", id, err)
	}
	return r, nil
}

var ErrUnfinished = errors.New("the batch has no result yet")
