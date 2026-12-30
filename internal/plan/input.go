package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
)

type Input struct {
	Entry           string `json:"entry"`
	Root            string `json:"root"`
	From            string `json:"from"`
	To              string `json:"to"`
	Dir             bool   `json:"dir"`
	SHA256          string `json:"sha256"`
	OwnerExecutable *bool  `json:"ownerExecutable,omitempty"`

	previewed map[string]os.FileInfo
	protected []os.FileInfo
}

type inputManifestEntry struct {
	rel    string
	dir    bool
	exec   bool
	size   int64
	sha256 string
}

type hashReader struct {
	r io.Reader
	h hash.Hash
	n int64
}

func (hr *hashReader) Read(p []byte) (int, error) {
	n, err := hr.r.Read(p)
	if n > 0 {
		hr.n += int64(n)
		_, _ = hr.h.Write(p[:n])
	}
	return n, err
}

func computeFolderFingerprint(entries []inputManifestEntry) string {
	ordered := slices.Clone(entries)
	slices.SortFunc(ordered, func(a, b inputManifestEntry) int {
		return strings.Compare(a.rel, b.rel)
	})
	h := sha256.New()
	for _, e := range ordered {
		if e.dir {
			_, _ = fmt.Fprintf(h, "dir\x00%s\x00", e.rel)
			continue
		}
		execFlag := "-"
		if e.exec {
			execFlag = "x"
		}
		_, _ = fmt.Fprintf(h, "file\x00%s\x00%s\x00%d\x00%s\x00", e.rel, execFlag, e.size, e.sha256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func readInput(dir, entry string) (Input, error) {
	real, err := within(dir, entry)
	if err != nil {
		return Input{}, err
	}
	info, err := os.Lstat(real)
	if err != nil {
		return Input{}, fmt.Errorf("%q can't be read: %w", entry, err)
	}
	in := Input{Entry: entry, Root: dir, From: real, To: entry, Dir: info.IsDir(), previewed: map[string]os.FileInfo{".": info}}
	if !in.Dir && !info.Mode().IsRegular() {
		return Input{}, fmt.Errorf("%q is neither a file nor a folder", entry)
	}
	if !in.Dir {
		in.OwnerExecutable = new(info.Mode().Perm()&0o100 != 0)
	}
	if in.Dir {
		err := filepath.WalkDir(real, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(real, p)
			if err != nil {
				return err
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				return fmt.Errorf("%q holds %q, which is neither a file nor a folder", entry, rel)
			}
			in.previewed[filepath.ToSlash(rel)], err = d.Info()
			return err
		})
		if err != nil {
			return Input{}, err
		}
	}
	return in, nil
}

func readAddDir(dir, entry string) (Input, error) {
	in, err := readInput(dir, entry)
	if err != nil {
		return Input{}, err
	}
	if !in.Dir {
		return Input{}, fmt.Errorf("%q must be a folder, not a file", entry)
	}
	return in, nil
}

func (in *Input) fingerprint() error {
	sum, err := in.walkAndHash(nil)
	if err != nil {
		return err
	}
	in.SHA256 = sum
	return nil
}

func (in Input) Walk(visit func(rel string, content io.Reader, mode fs.FileMode) error) error {
	sum, err := in.walkAndHash(visit)
	if err != nil {
		return err
	}
	if sum != in.SHA256 {
		return fmt.Errorf("%q changed after preview", in.Entry)
	}
	return nil
}

func (in Input) walkAndHash(visit func(rel string, content io.Reader, mode fs.FileMode) error) (string, error) {
	src, entry, err := openSource(in.Root, in.Entry, in.From)
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	seen := make(map[string]bool, len(in.previewed))
	var entries []inputManifestEntry
	var singleHash string
	err = fs.WalkDir(src.FS(), filepath.ToSlash(entry), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(entry, filepath.FromSlash(p))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		before, ok := in.previewed[rel]
		if !ok {
			return fmt.Errorf("%q appeared after preview", in.suitePath(rel))
		}
		seen[rel] = true
		if d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			if err := in.checkProtected(info); err != nil {
				return err
			}
			if !unchanged(before, info) {
				return fmt.Errorf("%q changed after preview", in.suitePath(rel))
			}
			if in.Dir {
				entries = append(entries, inputManifestEntry{rel: rel, dir: true})
			}
			if visit != nil {
				return visit(rel, nil, info.Mode())
			}
			return nil
		}
		file, err := fileio.OpenRegular(src, p)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if err := in.checkProtected(info); err != nil {
			return err
		}
		if !unchanged(before, info) {
			return fmt.Errorf("%q changed after preview", in.suitePath(rel))
		}
		hr := &hashReader{r: file, h: sha256.New()}
		if visit != nil {
			if err := visit(rel, hr, info.Mode()); err != nil {
				return err
			}
		}
		if _, err := io.Copy(io.Discard, hr); err != nil {
			return err
		}
		sum := hex.EncodeToString(hr.h.Sum(nil))
		if in.Dir {
			entries = append(entries, inputManifestEntry{
				rel:    rel,
				exec:   info.Mode().Perm()&0o100 != 0,
				size:   hr.n,
				sha256: sum,
			})
		} else {
			singleHash = sum
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(seen) != len(in.previewed) {
		for _, rel := range slices.Sorted(maps.Keys(in.previewed)) {
			if !seen[rel] {
				return "", fmt.Errorf("%q is missing since the preview", in.suitePath(rel))
			}
		}
	}
	if in.Dir {
		return computeFolderFingerprint(entries), nil
	}
	return singleHash, nil
}

func (in *Input) protect(protected []os.FileInfo) error {
	in.protected = protected
	for _, info := range in.previewed {
		if err := in.checkProtected(info); err != nil {
			return err
		}
	}
	return nil
}

func (in Input) suitePath(rel string) string { return path.Join(in.Entry, rel) }

func (in Input) checkProtected(info os.FileInfo) error {
	return checkProtectedFile("input", in.Entry, info, in.protected)
}

func checkProtectedFile(kind, entry string, info os.FileInfo, protected []os.FileInfo) error {
	for _, private := range protected {
		if os.SameFile(info, private) {
			return fmt.Errorf("%s %q holds %s, which a trial must never see", kind, entry, private.Name())
		}
	}
	return nil
}

type inputFile struct {
	ref, entry string
	info       os.FileInfo
}

type inputIndex map[uint64][]inputFile

func indexInputs(cases []Case) inputIndex {
	byInode := inputIndex{}
	add := func(ref string, inputs []Input) {
		for _, in := range inputs {
			for _, info := range in.previewed {
				ino := info.Sys().(*syscall.Stat_t).Ino
				byInode[ino] = append(byInode[ino], inputFile{ref, in.Entry, info})
			}
		}
	}
	for _, c := range cases {
		add(c.Ref(), c.Inputs)
		add(c.Ref(), c.AddDirInputs)
	}
	return byInode
}

func (idx inputIndex) lookup(info os.FileInfo) (inputFile, bool) {
	for _, in := range idx[info.Sys().(*syscall.Stat_t).Ino] {
		if os.SameFile(info, in.info) {
			return in, true
		}
	}
	return inputFile{}, false
}

func (idx inputIndex) checkSkillInputs(skillPaths []string) error {
	for _, dir := range skillPaths {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if in, ok := idx.lookup(info); ok {
				return fmt.Errorf("case %s: input %q overlaps skill source %q; skill files must only be supplied through skills", in.ref, in.entry, path)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func readPrivate(dir, entry string) (string, error) {
	if entry == "" || strings.ContainsRune(entry, 0) {
		return "", fmt.Errorf("%q isn't a path", entry)
	}
	full := entry
	if !filepath.IsAbs(full) {
		full = dir + "/" + entry
	}
	real, err := home.RealPath(full)
	if err == nil {
		_, err = os.Lstat(real)
	}
	if err != nil {
		return "", fmt.Errorf("%q can't be found: %w", entry, err)
	}
	return real, nil
}

type privateFile struct {
	path string
	info os.FileInfo
}

func privateInfos(private []string) ([][]privateFile, error) {
	files := make([][]privateFile, len(private))
	for i, p := range private {
		err := filepath.WalkDir(p, func(name string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := os.Stat(name)
			if err != nil {
				return err
			}
			if !info.IsDir() {
				files[i] = append(files[i], privateFile{path: name, info: info})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func (in Input) touches(private []string, files [][]privateFile) string {
	seen := make([]os.FileInfo, 0, len(in.previewed))
	for _, info := range in.previewed {
		seen = append(seen, info)
	}
	return touchesPrivate(in.From, seen, private, files)
}

func touchesPrivate(realPath string, infos []os.FileInfo, private []string, files [][]privateFile) string {
	for i, p := range private {
		if overlaps(realPath, p) {
			return p
		}
		for _, f := range files[i] {
			for _, seen := range infos {
				if os.SameFile(seen, f.info) {
					return f.path
				}
			}
		}
	}
	return ""
}
