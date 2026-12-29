package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
)

const FakeStageDir = ".f"

type FakeSource string

const (
	FakeSourceEvalSpan FakeSource = "evalspan"
	FakeSourceSetup    FakeSource = "setup"
)

var fakeCommandPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]*$`)

var reservedFakeRoots = []string{".agents", ".claude", ".claude.json", ".codex", ".pi", "Library", ".zshenv", FakeStageDir}

type fakeEntry struct {
	Operation *string   `json:"operation"`
	Command   *string   `json:"command"`
	Program   *string   `json:"program"`
	Path      *string   `json:"path"`
	Cases     *[]string `json:"cases"`
}

type Fake struct {
	Operation string   `json:"operation"`
	Command   string   `json:"command"`
	Program   string   `json:"program,omitempty"`
	RealPath  string   `json:"realPath,omitempty"`
	SHA256    string   `json:"sha256,omitempty"`
	Path      string   `json:"path,omitempty"`
	Cases     []string `json:"cases,omitempty"`

	planDir string
	info    os.FileInfo
}

func ValidFakeCommand(name string) bool {
	return name != "." && name != ".." && fakeCommandPattern.MatchString(name)
}

func ValidateFakePath(p, command string) error {
	if strings.ContainsRune(p, 0) {
		return errors.New(`"path" contains a NUL character`)
	}
	if err := check.CheckRelative(p, false); err != nil {
		return fmt.Errorf("path %q %w", p, err)
	}
	dir := filepath.Dir(filepath.FromSlash(p))
	if dir == "." {
		return fmt.Errorf("path %q must be inside a folder in the trial home, not directly in the trial home", p)
	}
	if filepath.Base(filepath.FromSlash(p)) != command {
		return fmt.Errorf("path %q must end with command %q", p, command)
	}
	first, _, _ := strings.Cut(p, "/")
	for _, reserved := range reservedFakeRoots {
		if strings.EqualFold(first, reserved) {
			return fmt.Errorf("path %q uses reserved trial home folder %q", p, first)
		}
	}
	return nil
}

func (f Fake) Source() FakeSource {
	if f.Program != "" {
		return FakeSourceEvalSpan
	}
	return FakeSourceSetup
}

func (f Fake) AppliesTo(caseRef string) bool {
	return len(f.Cases) == 0 || slices.Contains(f.Cases, caseRef)
}

func (p *Plan) FakesFor(caseRef string) []Fake {
	var out []Fake
	for _, f := range p.Fakes {
		if f.AppliesTo(caseRef) {
			out = append(out, f)
		}
	}
	return out
}

func (r sourceReader) resolveFakes(planPath, planDir string, entries []fakeEntry, cases []Case, protected []os.FileInfo, privatePaths []string, privateFiles [][]privateFile) ([]Fake, error) {
	fail := func(i int, format string, args ...any) ([]Fake, error) {
		return nil, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: policy.fakes[%d]: ", planPath, i) + fmt.Sprintf(format, args...)}
	}
	knownCases := make(map[string]bool, len(cases))
	caseRefs := make([]string, 0, len(cases))
	for _, c := range cases {
		ref := c.Ref()
		knownCases[ref] = true
		caseRefs = append(caseRefs, ref)
	}
	out := make([]Fake, 0, len(entries))
	for i, entry := range entries {
		if entry.Operation == nil || strings.TrimSpace(*entry.Operation) == "" {
			return fail(i, `needs a nonblank "operation"`)
		}
		if strings.ContainsAny(*entry.Operation, "\x00\r\n") {
			return fail(i, `"operation" contains a control character`)
		}
		if entry.Command == nil || !ValidFakeCommand(*entry.Command) {
			return fail(i, `needs a valid "command" name without path separators`)
		}
		cmd := *entry.Command
		hasProgram := entry.Program != nil
		hasPath := entry.Path != nil
		if !hasProgram && !hasPath {
			return fail(i, `must set either "program" or "path"`)
		}
		if hasProgram && hasPath {
			return fail(i, `can't set both "program" and "path"`)
		}
		fake := Fake{
			Operation: *entry.Operation,
			Command:   cmd,
			planDir:   planDir,
		}
		if hasProgram {
			prog := *entry.Program
			if strings.TrimSpace(prog) == "" {
				return fail(i, `"program" can't be blank`)
			}
			if strings.ContainsRune(prog, 0) {
				return fail(i, `"program" contains a NUL character`)
			}
			if filepath.IsAbs(prog) {
				return fail(i, "program %q must be relative to the plan", prog)
			}
			realPath, err := home.RealPath(planDir + "/" + prog)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return fail(i, "program %q doesn't exist", prog)
				}
				return fail(i, "program %q can't be read: %v", prog, err)
			}
			linfo, err := os.Lstat(realPath)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return fail(i, "program %q doesn't exist", prog)
				}
				return fail(i, "program %q can't be read: %v", prog, err)
			}
			if linfo.IsDir() {
				return fail(i, "program %q must be a file, not a folder", prog)
			}
			if !linfo.Mode().IsRegular() {
				return fail(i, "program %q isn't a regular file", prog)
			}
			if r.isSignIn(linfo) {
				return fail(i, "program %q is a sign-in file", prog)
			}
			for _, prot := range protected {
				if os.SameFile(linfo, prot) {
					return fail(i, "program %q holds %s, which a trial must never see", prog, prot.Name())
				}
			}
			if priv := touchesPrivate(realPath, []os.FileInfo{linfo}, privatePaths, privateFiles); priv != "" {
				return nil, &Error{
					Code:  "fake_needs_private_file",
					Field: "privateFiles",
					Message: fmt.Sprintf("plan %s: policy.fakes[%d]: program %q holds or sits in %s, a file the plan marks private. A trial is never given a private file",
						planPath, i, prog, priv),
				}
			}
			root, err := os.OpenRoot(filepath.Dir(realPath))
			if err != nil {
				return fail(i, "program %q can't be opened: %v", prog, err)
			}
			f, openErr := fileio.OpenRegular(root, filepath.Base(realPath))
			if openErr != nil {
				_ = root.Close()
				return fail(i, "program %q: %v", prog, openErr)
			}
			info, statErr := f.Stat()
			if statErr == nil && !unchanged(linfo, info) {
				statErr = errors.New("file changed while opening it")
			}
			var data []byte
			if statErr == nil {
				data, statErr = io.ReadAll(io.LimitReader(f, fileio.MaxWorkspaceFileSize+1))
				if statErr == nil && len(data) > fileio.MaxWorkspaceFileSize {
					statErr = fmt.Errorf("exceeds %d bytes", fileio.MaxWorkspaceFileSize)
				}
			}
			closeErr := errors.Join(f.Close(), root.Close())
			if err := errors.Join(statErr, closeErr); err != nil {
				return fail(i, "program %q: %v", prog, err)
			}
			sum := sha256.Sum256(data)
			fake.Program = prog
			fake.RealPath = realPath
			fake.SHA256 = hex.EncodeToString(sum[:])
			fake.info = info
		} else {
			p := *entry.Path
			if err := ValidateFakePath(p, cmd); err != nil {
				return fail(i, "%v", err)
			}
			fake.Path = p
		}
		if entry.Cases != nil {
			if len(*entry.Cases) == 0 {
				return fail(i, `"cases" lists no case`)
			}
			seen := make(map[string]bool, len(*entry.Cases))
			for _, ref := range *entry.Cases {
				if !knownCases[ref] {
					return fail(i, `"cases" names unknown case %q`, ref)
				}
				if seen[ref] {
					return fail(i, `"cases" lists case %q more than once`, ref)
				}
				seen[ref] = true
			}
			fake.Cases = slices.Clone(*entry.Cases)
		}
		out = append(out, fake)
	}
	if err := ValidateFakeOverlaps(out, caseRefs); err != nil {
		return nil, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: policy.fakes: %v", planPath, err)}
	}
	return out, nil
}

func ValidateFakeOverlaps(fakes []Fake, caseRefs []string) error {
	for _, ref := range caseRefs {
		seen := map[string]string{}
		for _, f := range fakes {
			if !f.AppliesTo(ref) {
				continue
			}
			key := strings.ToLower(f.Command)
			if prev, dup := seen[key]; dup {
				if prev == f.Command {
					return fmt.Errorf("command %q is declared more than once for case %s", f.Command, ref)
				}
				return fmt.Errorf("commands %q and %q collide on case %s", prev, f.Command, ref)
			}
			seen[key] = f.Command
		}
	}
	return nil
}

func (f Fake) Open() (*os.File, error) {
	realPath, err := home.RealPath(f.planDir + "/" + f.Program)
	if err != nil {
		return nil, fmt.Errorf("fake %q program %q can't be resolved: %w", f.Command, f.Program, err)
	}
	if realPath != f.RealPath {
		return nil, fmt.Errorf("fake %q program %q now resolves to %s, not %s as previewed", f.Command, f.Program, realPath, f.RealPath)
	}
	root, err := os.OpenRoot(filepath.Dir(realPath))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := fileio.OpenRegular(root, filepath.Base(realPath))
	if err != nil {
		return nil, fmt.Errorf("fake %q program %q: %w", f.Command, f.Program, err)
	}
	info, statErr := file.Stat()
	if statErr == nil && !unchanged(f.info, info) {
		statErr = fmt.Errorf("fake %q program %q changed after preview", f.Command, f.Program)
	}
	if statErr != nil {
		return nil, errors.Join(statErr, file.Close())
	}
	return file, nil
}
