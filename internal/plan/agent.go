package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
)

type agentEntry struct {
	Definition *string   `json:"definition"`
	Allow      *[]string `json:"allow"`
	SHA256     *string   `json:"sha256"`
}

type Agent struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Definition      string   `json:"definition"`
	RealPath        string   `json:"realPath"`
	Allow           []string `json:"allow"`
	SHA256          string   `json:"sha256"`
	PinnedSHA256    string   `json:"pinnedSha256,omitempty"`

	planDir string
	info    os.FileInfo
	data    []byte
}

type PluginAgent struct {
	Name     string `json:"name"`
	RelPath  string `json:"path"`
	fileInfo os.FileInfo
}

func ComputeAgentFingerprint(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func ValidateAgentAllow(allow []string) error {
	if allow == nil {
		return errors.New(`needs an "allow" list`)
	}
	seen := make(map[string]bool, len(allow))
	for _, tool := range allow {
		if strings.TrimSpace(tool) == "" {
			return errors.New(`"allow" can't contain a blank tool name`)
		}
		if strings.ContainsRune(tool, 0) {
			return fmt.Errorf(`"allow" tool %q contains a NUL byte`, tool)
		}
		if seen[tool] {
			return fmt.Errorf(`"allow" lists tool %q twice`, tool)
		}
		seen[tool] = true
	}
	return nil
}

func resolveAgentsMap(planPath, planDir, where string, raw *map[string]agentEntry, protected []os.FileInfo, privatePaths []string, privateFiles [][]privateFile) ([]Agent, error) {
	if raw == nil {
		return nil, nil
	}
	fail := func(format string, args ...any) ([]Agent, error) {
		return nil, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: %s: ", planPath, where) + fmt.Sprintf(format, args...)}
	}
	folded := map[string]string{}
	out := make([]Agent, 0, len(*raw))
	for _, name := range slices.Sorted(maps.Keys(*raw)) {
		if !ValidName(name) {
			return fail("agent name %q must be letters, digits, hyphens and underscores", name)
		}
		low := strings.ToLower(name)
		if low == events.Caller {
			return fail("agent name %q is reserved for the caller", name)
		}
		if other, ok := folded[low]; ok {
			return fail("agent names %q and %q differ only in case", other, name)
		}
		folded[low] = name
		ag, err := resolveAgent(planPath, planDir, where, name, (*raw)[name], protected, privatePaths, privateFiles)
		if err != nil {
			return nil, err
		}
		out = append(out, ag)
	}
	return out, nil
}

func resolveAgent(planPath, planDir, where, name string, entry agentEntry, protected []os.FileInfo, privatePaths []string, privateFiles [][]privateFile) (Agent, error) {
	fail := func(format string, args ...any) (Agent, error) {
		return Agent{}, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: %s: agent %q: ", planPath, where, name) + fmt.Sprintf(format, args...)}
	}
	if entry.Definition == nil || strings.TrimSpace(*entry.Definition) == "" {
		return fail(`needs a nonblank "definition"`)
	}
	if strings.ContainsRune(*entry.Definition, 0) {
		return fail(`"definition" contains a NUL character`)
	}
	if filepath.IsAbs(*entry.Definition) {
		return fail("definition %q must be relative to the plan", *entry.Definition)
	}
	if entry.Allow == nil {
		return fail(`needs an "allow" list`)
	}
	if err := ValidateAgentAllow(*entry.Allow); err != nil {
		return fail("%v", err)
	}
	pinned := ""
	if entry.SHA256 != nil {
		if !IsValidSHA256(*entry.SHA256) {
			return fail(`"sha256" must be 64 lowercase hexadecimal characters, not %q`, *entry.SHA256)
		}
		pinned = *entry.SHA256
	}
	rawPath := planDir + "/" + *entry.Definition
	realPath, err := home.RealPath(rawPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fail("definition %q doesn't exist", *entry.Definition)
		}
		return fail("definition %q can't be read: %v", *entry.Definition, err)
	}
	linfo, err := os.Lstat(realPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fail("definition %q doesn't exist", *entry.Definition)
		}
		return fail("definition %q can't be read: %v", *entry.Definition, err)
	}
	if linfo.IsDir() {
		return fail("definition %q must be a file, not a folder", *entry.Definition)
	}
	if !linfo.Mode().IsRegular() {
		return fail("definition %q isn't a regular file", *entry.Definition)
	}
	for _, prot := range protected {
		if os.SameFile(linfo, prot) {
			return fail("definition %q holds %s, which a trial must never see", *entry.Definition, prot.Name())
		}
	}
	if priv := touchesPrivate(realPath, []os.FileInfo{linfo}, privatePaths, privateFiles); priv != "" {
		return Agent{}, &Error{
			Code:  "agent_needs_private_file",
			Field: "privateFiles",
			Message: fmt.Sprintf("plan %s: %s: agent %q uses %q, which holds or sits in %s, a file the plan marks private. A trial is never given a private file",
				planPath, where, name, *entry.Definition, priv),
		}
	}
	root, err := os.OpenRoot(filepath.Dir(realPath))
	if err != nil {
		return fail("definition %q can't be opened: %v", *entry.Definition, err)
	}
	defer func() { _ = root.Close() }()
	f, err := fileio.OpenRegular(root, filepath.Base(realPath))
	if err != nil {
		return fail("definition %q: %v", *entry.Definition, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fail("definition %q: %v", *entry.Definition, err)
	}
	if !unchanged(linfo, info) {
		return fail("definition %q changed while opening it", *entry.Definition)
	}
	data, err := io.ReadAll(io.LimitReader(f, fileio.MaxWorkspaceFileSize+1))
	if err != nil {
		return fail("definition %q: %v", *entry.Definition, err)
	}
	if len(data) > fileio.MaxWorkspaceFileSize {
		return fail("definition %q exceeds %d bytes", *entry.Definition, fileio.MaxWorkspaceFileSize)
	}
	fingerprint := ComputeAgentFingerprint(data)
	if pinned != "" && pinned != fingerprint {
		return Agent{}, &Error{
			Code:  "agent_pin_mismatch",
			Field: "sha256",
			Message: fmt.Sprintf("plan %s: %s: agent %q fingerprint is %s, not pinned sha256 %s",
				planPath, where, name, fingerprint, pinned),
		}
	}
	fmName, err := extractSkillFrontmatterName(data)
	if err != nil {
		return fail("definition %q: %v", *entry.Definition, err)
	}
	return Agent{
		Name:            name,
		FrontmatterName: fmName,
		Definition:      *entry.Definition,
		RealPath:        realPath,
		Allow:           slices.Clone(*entry.Allow),
		SHA256:          fingerprint,
		PinnedSHA256:    pinned,
		planDir:         planDir,
		info:            info,
		data:            data,
	}, nil
}

func (a Agent) Open() (*os.File, error) {
	realPath, err := home.RealPath(a.planDir + "/" + a.Definition)
	if err != nil {
		return nil, fmt.Errorf("agent %q definition %q can't be resolved: %w", a.Name, a.Definition, err)
	}
	if realPath != a.RealPath {
		return nil, fmt.Errorf("agent %q definition %q now resolves to %s, not %s as previewed", a.Name, a.Definition, realPath, a.RealPath)
	}
	root, err := os.OpenRoot(filepath.Dir(realPath))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := fileio.OpenRegular(root, filepath.Base(realPath))
	if err != nil {
		return nil, fmt.Errorf("agent %q definition %q: %w", a.Name, a.Definition, err)
	}
	info, statErr := file.Stat()
	if statErr == nil && !unchanged(a.info, info) {
		statErr = fmt.Errorf("agent %q definition %q changed after preview", a.Name, a.Definition)
	}
	if statErr != nil {
		return nil, errors.Join(statErr, file.Close())
	}
	return file, nil
}

func (a Agent) ArchiveData() []byte {
	return slices.Clone(a.data)
}

func checkAgentInputs(cases []Case, agentPaths []string) error {
	if len(agentPaths) == 0 {
		return nil
	}
	type inputFile struct {
		ref, entry string
		info       os.FileInfo
	}
	byInode := map[uint64][]inputFile{}
	for _, c := range cases {
		for _, in := range c.Inputs {
			for _, info := range in.previewed {
				ino := info.Sys().(*syscall.Stat_t).Ino
				byInode[ino] = append(byInode[ino], inputFile{c.Ref(), in.Entry, info})
			}
		}
	}
	if len(byInode) == 0 {
		return nil
	}
	for _, p := range agentPaths {
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		for _, in := range byInode[info.Sys().(*syscall.Stat_t).Ino] {
			if os.SameFile(info, in.info) {
				return fmt.Errorf("case %s: input %q overlaps agent definition %q; agent definitions must only be supplied through agents", in.ref, in.entry, p)
			}
		}
	}
	return nil
}
