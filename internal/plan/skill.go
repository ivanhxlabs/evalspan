package plan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/strictyaml"
)

const skillEntryPoint = "SKILL.md"

type skillEntry struct {
	Path   *string   `json:"path"`
	Use    *string   `json:"use"`
	Files  *[]string `json:"files"`
	SHA256 *string   `json:"sha256"`
}

type SkillFile struct {
	Rel      string
	RealPath string
	SHA256   string
	Exec     bool
	Size     int64

	info os.FileInfo
	data []byte
}

type Skill struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Path            string   `json:"path"`
	RealPath        string   `json:"realPath"`
	Use             string   `json:"use,omitempty"`
	FilesSet        bool     `json:"-"`
	Included        []string `json:"included"`
	LeftOut         []string `json:"leftOut"`
	SHA256          string   `json:"sha256"`
	PinnedSHA256    string   `json:"pinnedSha256,omitempty"`
	BlockedReason   string   `json:"-"`

	planDir string
	dirInfo os.FileInfo
	files   []SkillFile
}

const (
	PluginSelectionDeclared           = "declared"
	PluginSelectionInferred           = "inferred"
	PluginSelectionDeclaredNone       = "declared-none"
	PluginSelectionConfirmedSkillFree = "confirmed-skill-free"
	PluginSelectionUnresolved         = "unresolved"

	PluginBoundaryRepository = "repository"
	PluginBoundarySourceRoot = "sourceRoot"
	PluginBoundarySuite      = "suite"
)

type PluginSearchBoundary struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

type PluginSelection struct {
	Status         string                `json:"status"`
	SearchBoundary *PluginSearchBoundary `json:"searchBoundary,omitempty" nullable:"no"`
	Reason         string                `json:"reason,omitempty"`
}

type Plugin struct {
	Entry     string        `json:"entry"`
	Selection string        `json:"selection,omitempty"`
	Name      string        `json:"name"`
	Path      string        `json:"path,omitempty"`
	RealPath  string        `json:"-"`
	Missing   bool          `json:"missing,omitempty"`
	Skills    []PluginSkill `json:"skills"`
	Agents    []PluginAgent `json:"agents"`
}

type PluginSkill struct {
	Name    string `json:"name"`
	RelPath string `json:"path"`
	dirInfo os.FileInfo
}

type directorySet map[uint64][]os.FileInfo

func (dirs directorySet) contains(info os.FileInfo) bool {
	for _, other := range dirs[info.Sys().(*syscall.Stat_t).Ino] {
		if os.SameFile(info, other) {
			return true
		}
	}
	return false
}

func (dirs directorySet) add(info os.FileInfo) {
	ino := info.Sys().(*syscall.Stat_t).Ino
	dirs[ino] = append(dirs[ino], info)
}

func ComputeSkillFingerprint(files []SkillFile) string {
	ordered := slices.Clone(files)
	slices.SortFunc(ordered, func(a, b SkillFile) int { return strings.Compare(a.Rel, b.Rel) })
	h := sha256.New()
	for _, f := range ordered {
		execFlag := "-"
		if f.Exec {
			execFlag = "x"
		}
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s\n", f.Rel, execFlag, f.Size, f.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func IsValidSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func resolveSkillsMap(planPath, planDir, where string, raw *map[string]skillEntry, protected []os.FileInfo, privatePaths []string, privateFiles [][]privateFile) ([]Skill, error) {
	if raw == nil {
		return nil, nil
	}
	fail := func(format string, args ...any) ([]Skill, error) {
		return nil, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: %s: ", planPath, where) + fmt.Sprintf(format, args...)}
	}
	folded := map[string]string{}
	out := make([]Skill, 0, len(*raw))
	for _, name := range slices.Sorted(maps.Keys(*raw)) {
		if !ValidName(name) {
			return fail("skill name %q must be letters, digits, hyphens and underscores", name)
		}
		low := strings.ToLower(name)
		if other, ok := folded[low]; ok {
			return fail("skill names %q and %q differ only in case", other, name)
		}
		folded[low] = name
		skill, err := resolveSkill(planPath, planDir, where, name, (*raw)[name], protected, privatePaths, privateFiles)
		if err != nil {
			return nil, err
		}
		out = append(out, skill)
	}
	return out, nil
}

func resolveSkill(planPath, planDir, where, name string, entry skillEntry, protected []os.FileInfo, privatePaths []string, privateFiles [][]privateFile) (Skill, error) {
	fail := func(format string, args ...any) (Skill, error) {
		return Skill{}, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: %s: skill %q: ", planPath, where, name) + fmt.Sprintf(format, args...)}
	}
	if entry.Path == nil || strings.TrimSpace(*entry.Path) == "" {
		return fail(`needs a nonblank "path"`)
	}
	if strings.ContainsRune(*entry.Path, 0) {
		return fail(`"path" contains a NUL character`)
	}
	if filepath.IsAbs(*entry.Path) {
		return fail("path %q must be relative to the plan", *entry.Path)
	}
	use := ""
	if entry.Use != nil {
		switch *entry.Use {
		case "discovery", "explicit":
			use = *entry.Use
		default:
			return fail(`unknown "use" %q; use "discovery" or "explicit"`, *entry.Use)
		}
	}
	pinned := ""
	if entry.SHA256 != nil {
		if !IsValidSHA256(*entry.SHA256) {
			return fail(`"sha256" must be 64 lowercase hexadecimal characters, not %q`, *entry.SHA256)
		}
		pinned = *entry.SHA256
	}
	rawDir := planDir + "/" + *entry.Path
	var dirInfo os.FileInfo
	realDir, err := home.RealPath(rawDir)
	if err == nil {
		dirInfo, err = os.Lstat(realDir)
		if err == nil && !dirInfo.IsDir() {
			return fail("path %q must be a folder", *entry.Path)
		}
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fail("path %q doesn't exist", *entry.Path)
		}
		return fail("path %q can't be read: %v", *entry.Path, err)
	}

	root, err := os.OpenRoot(realDir)
	if err != nil {
		return fail("path %q can't be opened: %v", *entry.Path, err)
	}
	defer func() { _ = root.Close() }()

	filesSet := entry.Files != nil
	included := []string{skillEntryPoint}
	if filesSet {
		if slices.Contains(*entry.Files, skillEntryPoint) {
			return fail(`%q is always staged; list only other files in "files"`, skillEntryPoint)
		}
		included = append(included, *entry.Files...)
	}
	if err := ValidateSkillFiles(included); err != nil {
		return fail(`"files": %v`, err)
	}
	slices.Sort(included[1:])

	stagedFiles := make([]SkillFile, 0, len(included))
	includedReal := map[string]string{}
	for _, rel := range included {
		realPath, err := withinFolder(realDir, rel, "skill")
		if err != nil {
			if rel == skillEntryPoint && errors.Is(err, os.ErrNotExist) {
				return fail("missing %s", skillEntryPoint)
			}
			return fail("%v", err)
		}
		if prev, dup := includedReal[realPath]; dup {
			return fail("files %q and %q resolve to the same file", prev, rel)
		}
		includedReal[realPath] = rel
		linfo, err := os.Lstat(realPath)
		if err != nil {
			return fail("%q can't be read: %v", rel, err)
		}
		if linfo.IsDir() {
			if rel == skillEntryPoint {
				return fail("%s must be a file, not a folder", skillEntryPoint)
			}
			return fail(`folders aren't allowed in "files" (%q); list each file explicitly`, rel)
		}
		if !linfo.Mode().IsRegular() {
			return fail("%q isn't a regular file", rel)
		}
		relToRoot, err := filepath.Rel(realDir, realPath)
		if err != nil {
			return fail("%q: %v", rel, err)
		}
		for _, prot := range protected {
			if os.SameFile(linfo, prot) {
				return fail("staged file %q holds %s, which a trial must never see", rel, prot.Name())
			}
		}
		if priv := touchesPrivate(realPath, []os.FileInfo{linfo}, privatePaths, privateFiles); priv != "" {
			return Skill{}, &Error{
				Code:  "skill_needs_private_file",
				Field: "privateFiles",
				Message: fmt.Sprintf("plan %s: %s: skill %q stages %q, which holds or sits in %s, a file the plan marks private. A trial is never given a private file",
					planPath, where, name, rel, priv),
			}
		}
		sf, err := readSkillFile(root, rel, relToRoot, realPath, linfo)
		if err != nil {
			return fail("%q: %v", rel, err)
		}
		stagedFiles = append(stagedFiles, sf)
	}

	leftOut, err := listLeftOutSkillFiles(realDir, included)
	if err != nil {
		return fail("can't inventory folder %q: %v", *entry.Path, err)
	}
	fingerprint := ComputeSkillFingerprint(stagedFiles)
	if pinned != "" && pinned != fingerprint {
		return Skill{}, &Error{
			Code:  "skill_pin_mismatch",
			Field: "sha256",
			Message: fmt.Sprintf("plan %s: %s: skill %q fingerprint is %s, not pinned sha256 %s",
				planPath, where, name, fingerprint, pinned),
		}
	}
	blockedReason := ""
	if !filesSet && len(leftOut) > 0 {
		blockedReason = fmt.Sprintf(`skill %q has other files (%s) and "files" is missing; list the files to include or write "files": []`, name, strings.Join(leftOut, ", "))
	}
	fmName, err := extractFrontmatterName(stagedFiles[0].data)
	if err != nil {
		return fail("%s: %v", skillEntryPoint, err)
	}
	return Skill{
		Name:            name,
		FrontmatterName: fmName,
		Path:            *entry.Path,
		RealPath:        realDir,
		Use:             use,
		FilesSet:        filesSet,
		Included:        included,
		LeftOut:         leftOut,
		SHA256:          fingerprint,
		PinnedSHA256:    pinned,
		BlockedReason:   blockedReason,
		planDir:         planDir,
		dirInfo:         dirInfo,
		files:           stagedFiles,
	}, nil
}

func ValidateSkillFiles(files []string) error {
	if !slices.Contains(files, skillEntryPoint) {
		return fmt.Errorf("missing %s", skillEntryPoint)
	}
	seenFiles := map[string]string{}
	seenDirs := map[string]string{}
	for _, item := range files {
		if strings.ContainsAny(item, "*?[]") {
			return fmt.Errorf("patterns aren't allowed (%q); list each file explicitly", item)
		}
		if err := check.CheckRelative(item, false); err != nil {
			return err
		}
		low := strings.ToLower(item)
		if other, ok := seenFiles[low]; ok {
			return fmt.Errorf("%q and %q collide", other, item)
		}
		if other, ok := seenDirs[low]; ok {
			return fmt.Errorf("%q and folder %q collide", item, other)
		}
		for prefix := filepath.Dir(item); prefix != "."; prefix = filepath.Dir(prefix) {
			prefixLow := strings.ToLower(prefix)
			if other, ok := seenFiles[prefixLow]; ok {
				return fmt.Errorf("%q and folder %q collide", other, prefix)
			}
			if other, ok := seenDirs[prefixLow]; ok && other != prefix {
				return fmt.Errorf("folders %q and %q differ only in case", other, prefix)
			}
			seenDirs[prefixLow] = prefix
		}
		seenFiles[low] = item
	}
	return nil
}

func readSkillFile(root *os.Root, rel, relToRoot, realPath string, checked os.FileInfo) (SkillFile, error) {
	f, err := fileio.OpenRegular(root, filepath.ToSlash(relToRoot))
	if err != nil {
		return SkillFile{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return SkillFile{}, err
	}
	if !unchanged(checked, info) {
		return SkillFile{}, errors.New("file changed while opening it")
	}
	data, err := io.ReadAll(io.LimitReader(f, fileio.MaxWorkspaceFileSize+1))
	if err != nil {
		return SkillFile{}, err
	}
	if len(data) > fileio.MaxWorkspaceFileSize {
		return SkillFile{}, fmt.Errorf("exceeds %d bytes", fileio.MaxWorkspaceFileSize)
	}
	sum := sha256.Sum256(data)
	return SkillFile{
		Rel:      rel,
		RealPath: realPath,
		SHA256:   hex.EncodeToString(sum[:]),
		Exec:     info.Mode()&0o111 != 0,
		Size:     int64(len(data)),
		info:     info,
		data:     data,
	}, nil
}

func listLeftOutSkillFiles(realDir string, included []string) ([]string, error) {
	incSet := make(map[string]bool, len(included))
	for _, rel := range included {
		incSet[rel] = true
	}
	onDiskExact := map[string]bool{}
	onDiskFolded := map[string]string{}
	leftOut := []string{}
	err := filepath.WalkDir(realDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == realDir || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(realDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		onDiskExact[rel] = true
		low := strings.ToLower(rel)
		if _, exists := onDiskFolded[low]; !exists {
			onDiskFolded[low] = rel
		}
		if !incSet[rel] {
			if !utf8.ValidString(rel) {
				return fmt.Errorf("omitted file %q is not valid UTF-8", rel)
			}
			if err := check.CheckRelative(rel, false); err != nil {
				return fmt.Errorf("omitted file: %w", err)
			}
			leftOut = append(leftOut, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, rel := range included {
		if !onDiskExact[rel] {
			if actual, ok := onDiskFolded[strings.ToLower(rel)]; ok && actual != rel {
				return nil, fmt.Errorf("file %q does not match on-disk case %q", rel, actual)
			}
		}
	}
	slices.Sort(leftOut)
	return leftOut, nil
}

func withinFolder(dir, entry, kind string) (string, error) {
	if err := check.CheckRelative(entry, false); err != nil {
		return "", err
	}
	full := filepath.Join(dir, filepath.FromSlash(entry))
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%q: %w", entry, os.ErrNotExist)
		}
		return "", fmt.Errorf("%q can't be read: %w", entry, err)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(realDir, real); err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%q leaves the %s's folder through a link", entry, kind)
	}
	return real, nil
}

func (s Skill) Walk(visit func(rel string, file *os.File, mode fs.FileMode) error) error {
	realDir, err := home.RealPath(s.planDir + "/" + s.Path)
	if err != nil {
		return fmt.Errorf("skill %q at %q can't be resolved: %w", s.Name, s.Path, err)
	}
	if realDir != s.RealPath {
		return fmt.Errorf("skill %q at %q now resolves to %s, not %s as previewed", s.Name, s.Path, realDir, s.RealPath)
	}
	if !s.FilesSet {
		extra, err := listLeftOutSkillFiles(realDir, s.Included)
		if err != nil {
			return fmt.Errorf("skill %q can't be re-inventoried: %w", s.Name, err)
		}
		if len(extra) > 0 {
			return fmt.Errorf("skill %q gained unlisted file(s) after preview (%s)", s.Name, strings.Join(extra, ", "))
		}
	}
	root, err := os.OpenRoot(realDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, sf := range s.files {
		resolved, err := withinFolder(realDir, sf.Rel, "skill")
		if err != nil {
			return fmt.Errorf("skill %q file %q: %w", s.Name, sf.Rel, err)
		}
		if resolved != sf.RealPath {
			return fmt.Errorf("skill %q file %q now resolves to %s, not %s as previewed", s.Name, sf.Rel, resolved, sf.RealPath)
		}
		relToRoot, err := filepath.Rel(realDir, resolved)
		if err != nil {
			return err
		}
		file, err := fileio.OpenRegular(root, filepath.ToSlash(relToRoot))
		if err != nil {
			return fmt.Errorf("skill %q file %q: %w", s.Name, sf.Rel, err)
		}
		info, statErr := file.Stat()
		if statErr == nil && !unchanged(sf.info, info) {
			statErr = fmt.Errorf("skill %q file %q changed after preview", s.Name, sf.Rel)
		}
		if statErr != nil {
			return errors.Join(statErr, file.Close())
		}
		visitErr := visit(sf.Rel, file, info.Mode())
		if closeErr := errors.Join(visitErr, file.Close()); closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func SkillBody(text string) string {
	_, _, body, _ := splitFrontmatter(text)
	if strings.TrimSpace(body) == "" {
		return text
	}
	return body
}

func (s Skill) Instructions() string {
	return SkillBody(string(s.files[0].data))
}

func (s Skill) ArchiveSources() []SuiteSource {
	out := make([]SuiteSource, 0, len(s.files))
	for _, f := range s.files {
		out = append(out, SuiteSource{Path: f.Rel, Data: slices.Clone(f.data)})
	}
	return out
}

func extractFrontmatterName(data []byte) (string, error) {
	if !utf8.Valid(data) {
		return "", errors.New("not valid UTF-8")
	}
	rawFM, hasFM, _, err := splitFrontmatter(string(data))
	if err != nil {
		return "", err
	}
	if !hasFM {
		return "", nil
	}
	rawJSON, err := strictyaml.ToJSON([]byte(rawFM), false)
	if err != nil {
		return "", err
	}
	var fields map[string]json.RawMessage
	if err := strictjson.DecodeOpen(rawJSON, &fields); err != nil {
		return "", err
	}
	if fields == nil {
		return "", errors.New("frontmatter must be an object")
	}
	rawName, ok := fields["name"]
	if !ok {
		return "", nil
	}
	if string(rawName) == "null" {
		return "", errors.New(`frontmatter "name" must be a string, not null`)
	}
	var name string
	if err := strictjson.Decode(rawName, &name); err != nil {
		return "", fmt.Errorf(`frontmatter "name": %w`, err)
	}
	if strings.ContainsRune(name, 0) {
		return "", errors.New(`frontmatter "name" contains a NUL byte`)
	}
	return strings.TrimSpace(name), nil
}

type pluginManifest struct {
	name      string
	skillsSet bool
	skills    []string
	agentsSet bool
	agents    []string
}

func (r sourceReader) inspectPlugin(caseDir, entry string) (Plugin, error) {
	base := filepath.Base(filepath.FromSlash(entry))
	realDir, err := home.RealPath(caseDir + "/" + entry)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Plugin{Entry: entry, Selection: PluginSelectionDeclared, Name: base, Missing: true, Skills: []PluginSkill{}, Agents: []PluginAgent{}}, nil
		}
		return Plugin{}, fmt.Errorf("plugin %q can't be resolved: %w", entry, err)
	}
	info, err := os.Lstat(realDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Plugin{Entry: entry, Selection: PluginSelectionDeclared, Name: base, Missing: true, Skills: []PluginSkill{}, Agents: []PluginAgent{}}, nil
		}
		return Plugin{}, fmt.Errorf("plugin %q can't be inspected: %w", entry, err)
	}
	if !info.IsDir() {
		return Plugin{Entry: entry, Selection: PluginSelectionDeclared, Name: base, Missing: true, Skills: []PluginSkill{}, Agents: []PluginAgent{}}, nil
	}
	return r.inspectPluginDir(entry, PluginSelectionDeclared, realDir, info, false)
}

func (r sourceReader) inspectPluginDir(entry, selection, realDir string, info os.FileInfo, requireManifest bool) (Plugin, error) {
	manifest, err := r.readPluginManifest(realDir, requireManifest)
	if err != nil {
		return Plugin{}, fmt.Errorf("plugin %q: %w", entry, err)
	}
	name := manifest.name
	if name == "" {
		name = filepath.Base(realDir)
	}
	skills, err := r.discoverPluginSkills(realDir, info, name, manifest)
	if err != nil {
		return Plugin{}, fmt.Errorf("plugin %q: %w", entry, err)
	}
	agents, err := r.discoverPluginAgents(realDir, manifest)
	if err != nil {
		return Plugin{}, fmt.Errorf("plugin %q: %w", entry, err)
	}
	return Plugin{
		Entry:     entry,
		Selection: selection,
		Name:      name,
		Path:      realDir,
		RealPath:  realDir,
		Skills:    skills,
		Agents:    agents,
	}, nil
}

func (r sourceReader) readPluginManifest(realDir string, require bool) (pluginManifest, error) {
	if _, err := os.Lstat(filepath.Join(realDir, ".claude-plugin", "plugin.json")); err != nil {
		if errors.Is(err, fs.ErrNotExist) || (!require && errors.Is(err, syscall.ENOTDIR)) {
			if require {
				return pluginManifest{}, errors.New(".claude-plugin/plugin.json: no such file")
			}
			return pluginManifest{}, nil
		}
		return pluginManifest{}, fmt.Errorf(".claude-plugin/plugin.json: %w", err)
	}
	manifestPath, err := withinFolder(realDir, ".claude-plugin/plugin.json", "plugin")
	if err != nil {
		return pluginManifest{}, err
	}
	data, _, err := r.readRegular(manifestPath)
	if err != nil {
		return pluginManifest{}, fmt.Errorf(".claude-plugin/plugin.json: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := strictjson.DecodeOpen(data, &fields); err != nil {
		return pluginManifest{}, fmt.Errorf(".claude-plugin/plugin.json: %w", err)
	}
	if fields == nil {
		return pluginManifest{}, errors.New(".claude-plugin/plugin.json must be an object")
	}
	var manifest pluginManifest
	if rawSkills, present := fields["skills"]; present {
		manifest.skillsSet = true
		manifest.skills, err = decodeManifestPaths("skills", rawSkills)
		if err != nil {
			return pluginManifest{}, err
		}
	}
	if rawAgents, present := fields["agents"]; present {
		manifest.agentsSet = true
		manifest.agents, err = decodeManifestPaths("agents", rawAgents)
		if err != nil {
			return pluginManifest{}, err
		}
	}
	rawName, ok := fields["name"]
	if !ok {
		return manifest, nil
	}
	if string(bytes.TrimSpace(rawName)) == "null" {
		return pluginManifest{}, errors.New(`.claude-plugin/plugin.json: "name" must be a string, not null`)
	}
	var name string
	if err := strictjson.Decode(rawName, &name); err != nil {
		return pluginManifest{}, fmt.Errorf(`.claude-plugin/plugin.json: "name": %w`, err)
	}
	manifest.name = strings.TrimSpace(name)
	return manifest, nil
}

func decodeManifestPaths(field string, raw json.RawMessage) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf(".claude-plugin/plugin.json: %q must be a string or list of strings", field)
	}
	switch trimmed[0] {
	case '"':
		var single string
		if err := strictjson.Decode(trimmed, &single); err != nil {
			return nil, fmt.Errorf(".claude-plugin/plugin.json: %q: %w", field, err)
		}
		return []string{single}, nil
	case '[':
		var list []string
		if err := strictjson.Decode(trimmed, &list); err != nil {
			return nil, fmt.Errorf(".claude-plugin/plugin.json: %q: %w", field, err)
		}
		return list, nil
	default:
		return nil, fmt.Errorf(".claude-plugin/plugin.json: %q must be a string or list of strings, not %s", field, jsonValueKind(trimmed))
	}
}

func jsonValueKind(raw []byte) string {
	switch raw[0] {
	case 'n':
		return "null"
	case 't', 'f':
		return "bool"
	case '{':
		return "object"
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return "number"
	default:
		return "invalid value"
	}
}

func parseManifestPath(raw string, directory bool) (string, error) {
	if directory && (raw == "." || raw == "./") {
		return ".", nil
	}
	rel, prefixed := strings.CutPrefix(raw, "./")
	if !prefixed && raw != "" {
		return "", fmt.Errorf(`%q must start with "./"`, raw)
	}
	if directory {
		rel = strings.TrimSuffix(rel, "/")
	}
	if err := check.CheckRelative(rel, false); err != nil {
		return "", fmt.Errorf("%q: path %w", raw, err)
	}
	return rel, nil
}

func (r sourceReader) readPluginSkill(realDir, realSkillDir, fallback string) (PluginSkill, bool, error) {
	if _, err := os.Lstat(filepath.Join(realSkillDir, skillEntryPoint)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return PluginSkill{}, false, nil
		}
		return PluginSkill{}, false, err
	}
	skillMD, err := withinFolder(realSkillDir, skillEntryPoint, "skill")
	if err != nil {
		return PluginSkill{}, false, err
	}
	data, _, err := r.readRegular(skillMD)
	if err != nil {
		return PluginSkill{}, false, err
	}
	name, err := extractFrontmatterName(data)
	if err != nil {
		return PluginSkill{}, false, err
	}
	rel, err := filepath.Rel(realDir, realSkillDir)
	if err != nil {
		return PluginSkill{}, false, err
	}
	if name == "" {
		name = fallback
		if !utf8.ValidString(name) {
			return PluginSkill{}, false, fmt.Errorf("skill name %q is not valid UTF-8", name)
		}
	}
	return PluginSkill{Name: name, RelPath: filepath.ToSlash(rel)}, true, nil
}

func scanPluginSkillChildren(realDir, parentDir, label string, inspect func(string, os.FileInfo, string) (bool, error)) error {
	entries, err := os.ReadDir(parentDir)
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	parentRel, err := filepath.Rel(realDir, parentDir)
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	parentSlash := filepath.ToSlash(parentRel)
	for _, entry := range entries {
		rel := entry.Name()
		if parentSlash != "." {
			rel = path.Join(parentSlash, entry.Name())
		}
		realSkillDir, err := withinFolder(realDir, rel, "plugin")
		if err != nil {
			return err
		}
		info, err := os.Lstat(realSkillDir)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if !info.IsDir() {
			continue
		}
		if _, err := inspect(realSkillDir, info, entry.Name()); err != nil {
			return fmt.Errorf("%s/%s: %w", rel, skillEntryPoint, err)
		}
	}
	return nil
}

func (r sourceReader) discoverPluginSkills(realDir string, rootInfo os.FileInfo, pluginName string, manifest pluginManifest) ([]PluginSkill, error) {
	out := []PluginSkill{}
	checked, skills, scanned := directorySet{}, directorySet{}, directorySet{}
	inspect := func(dir string, info os.FileInfo, fallback string) (bool, error) {
		if checked.contains(info) {
			return skills.contains(info), nil
		}
		ps, found, err := r.readPluginSkill(realDir, dir, fallback)
		if err != nil {
			return false, err
		}
		checked.add(info)
		if found {
			ps.dirInfo = info
			skills.add(info)
			out = append(out, ps)
		}
		return found, nil
	}

	hasDefaultSkillsDir := false
	if _, err := os.Lstat(filepath.Join(realDir, "skills")); err == nil {
		hasDefaultSkillsDir = true
		skillsDir, err := withinFolder(realDir, "skills", "plugin")
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(skillsDir)
		if err != nil {
			return nil, fmt.Errorf("skills: %w", err)
		}
		if err := scanPluginSkillChildren(realDir, skillsDir, "skills", inspect); err != nil {
			return nil, err
		}
		scanned.add(info)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("skills: %w", err)
	}

	if manifest.skillsSet {
		for _, raw := range manifest.skills {
			cleanRel, err := parseManifestPath(raw, true)
			if err != nil {
				return nil, fmt.Errorf(`.claude-plugin/plugin.json: "skills": %w`, err)
			}
			targetDir := realDir
			if cleanRel != "." {
				targetDir, err = withinFolder(realDir, cleanRel, "plugin")
				if err != nil {
					return nil, fmt.Errorf(`.claude-plugin/plugin.json: "skills" %q: %w`, raw, err)
				}
			}
			info, err := os.Lstat(targetDir)
			if err != nil {
				return nil, fmt.Errorf(`.claude-plugin/plugin.json: "skills" %q: %w`, raw, err)
			}
			if !info.IsDir() {
				return nil, fmt.Errorf(`.claude-plugin/plugin.json: "skills" %q must be a folder`, raw)
			}
			fallback := filepath.Base(targetDir)
			if os.SameFile(info, rootInfo) {
				fallback = pluginName
			}
			found, err := inspect(targetDir, info, fallback)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path.Join(cleanRel, skillEntryPoint), err)
			}
			if found || scanned.contains(info) {
				continue
			}
			if err := scanPluginSkillChildren(realDir, targetDir, raw, inspect); err != nil {
				return nil, err
			}
			scanned.add(info)
		}
	} else if !hasDefaultSkillsDir {
		if _, err := inspect(realDir, rootInfo, pluginName); err != nil {
			return nil, fmt.Errorf("%s: %w", skillEntryPoint, err)
		}
	}

	slices.SortFunc(out, func(a, b PluginSkill) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return out, nil
}

func (r sourceReader) readPluginAgent(resolved, filename string) (string, os.FileInfo, error) {
	entry, err := os.Lstat(resolved)
	if err != nil {
		return "", nil, err
	}
	if !entry.Mode().IsRegular() {
		return "", nil, errors.New("agent definition must be a regular file")
	}
	data, info, err := r.readRegular(resolved)
	if err != nil {
		return "", nil, err
	}
	name, err := extractFrontmatterName(data)
	if err != nil {
		return "", nil, err
	}
	if name == "" {
		name = strings.TrimSuffix(filename, ".md")
		if !utf8.ValidString(name) {
			return "", nil, fmt.Errorf("agent name %q is not valid UTF-8", name)
		}
		if strings.TrimSpace(name) == "" {
			return "", nil, errors.New("agent has a blank name")
		}
	}
	return name, info, nil
}

func (r sourceReader) discoverPluginAgents(realDir string, manifest pluginManifest) ([]PluginAgent, error) {
	out := []PluginAgent{}
	seenFiles := directorySet{}
	add := func(name, relPath string, info os.FileInfo) {
		if seenFiles.contains(info) {
			return
		}
		seenFiles.add(info)
		out = append(out, PluginAgent{Name: name, RelPath: relPath, fileInfo: info})
	}
	sortAgents := func() {
		slices.SortFunc(out, func(a, b PluginAgent) int {
			if c := strings.Compare(a.Name, b.Name); c != 0 {
				return c
			}
			return strings.Compare(a.RelPath, b.RelPath)
		})
	}
	if manifest.agentsSet {
		for _, raw := range manifest.agents {
			cleanRel, err := parseManifestPath(raw, false)
			if err != nil {
				return nil, fmt.Errorf(`.claude-plugin/plugin.json: "agents": %w`, err)
			}
			if !strings.HasSuffix(cleanRel, ".md") {
				return nil, fmt.Errorf(`.claude-plugin/plugin.json: "agents" %q must be a .md file`, raw)
			}
			resolved, err := withinFolder(realDir, cleanRel, "plugin")
			if err != nil {
				return nil, fmt.Errorf(`.claude-plugin/plugin.json: "agents" %q: %w`, raw, err)
			}
			name, info, err := r.readPluginAgent(resolved, path.Base(cleanRel))
			if err != nil {
				return nil, fmt.Errorf(`.claude-plugin/plugin.json: "agents" %q: %w`, raw, err)
			}
			rel, err := filepath.Rel(realDir, resolved)
			if err != nil {
				return nil, fmt.Errorf(`.claude-plugin/plugin.json: "agents" %q: %w`, raw, err)
			}
			add(name, filepath.ToSlash(rel), info)
		}
		sortAgents()
		return out, nil
	}
	agentsDir, err := withinFolder(realDir, "agents", "plugin")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []PluginAgent{}, nil
		}
		return nil, err
	}
	err = filepath.WalkDir(agentsDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, err := filepath.Rel(realDir, p)
		if err != nil {
			return err
		}
		resolved, err := withinFolder(realDir, filepath.ToSlash(rel), "plugin")
		if err != nil {
			return err
		}
		name, info, err := r.readPluginAgent(resolved, d.Name())
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.ToSlash(rel), err)
		}
		resolvedRel, err := filepath.Rel(realDir, resolved)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.ToSlash(rel), err)
		}
		add(name, filepath.ToSlash(resolvedRel), info)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sortAgents()
	return out, nil
}

func (p Plugin) MatchTarget(skills []Skill, agents []Agent) (includedSkills, leftOutSkills, includedAgents, leftOutAgents []string) {
	includedSkills = []string{}
	leftOutSkills = []string{}
	includedAgents = []string{}
	leftOutAgents = []string{}
	if p.Missing || p.RealPath == "" {
		for _, pa := range p.Agents {
			leftOutAgents = append(leftOutAgents, pa.Name)
		}
		slices.Sort(leftOutAgents)
		leftOutAgents = slices.Compact(leftOutAgents)
		return includedSkills, leftOutSkills, includedAgents, leftOutAgents
	}
	stagedSkills := make(directorySet, len(skills))
	for _, s := range skills {
		stagedSkills.add(s.dirInfo)
	}
	for _, ps := range p.Skills {
		if stagedSkills.contains(ps.dirInfo) {
			includedSkills = append(includedSkills, ps.Name)
		} else {
			leftOutSkills = append(leftOutSkills, ps.Name)
		}
	}
	stagedAgents := make(directorySet, len(agents))
	for _, a := range agents {
		stagedAgents.add(a.info)
	}
	for _, pa := range p.Agents {
		if stagedAgents.contains(pa.fileInfo) {
			includedAgents = append(includedAgents, pa.Name)
		} else {
			leftOutAgents = append(leftOutAgents, pa.Name)
		}
	}
	slices.Sort(includedSkills)
	slices.Sort(leftOutSkills)
	slices.Sort(includedAgents)
	slices.Sort(leftOutAgents)
	includedAgents = slices.Compact(includedAgents)
	leftOutAgents = slices.Compact(leftOutAgents)
	return includedSkills, leftOutSkills, includedAgents, leftOutAgents
}
