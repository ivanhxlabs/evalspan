package trial

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

func copyInput(in plan.Input, dst *os.Root) error {
	if err := dst.MkdirAll(filepath.Dir(in.To), 0o700); err != nil {
		return err
	}
	return in.Walk(func(rel string, file *os.File, mode fs.FileMode) error {
		target := filepath.Join(in.To, filepath.FromSlash(rel))
		if file == nil {
			return dst.Mkdir(target, 0o700)
		}
		out, err := dst.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm()&0o700|0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, file)
		return errors.Join(err, out.Close())
	})
}

type WorkspaceError struct {
	Before bool
	Err    error
}

func (e *WorkspaceError) Error() string {
	if e.Before {
		return "the workspace couldn't be listed before the trial: " + e.Err.Error()
	}
	return "the workspace couldn't be compared after the trial: " + e.Err.Error()
}

func (e *WorkspaceError) Unwrap() error { return e.Err }

type Snapshot struct {
	f      *Folders
	before map[string][sha256.Size]byte
}

func (f *Folders) RunWithSnapshot(harness func() error) (*Snapshot, error) {
	files, err := f.list()
	if err != nil {
		return nil, &WorkspaceError{Before: true, Err: err}
	}
	o := &Snapshot{f: f, before: make(map[string][sha256.Size]byte, len(files))}
	for _, p := range files {
		if o.before[p], err = f.digest(p); err != nil {
			return nil, &WorkspaceError{Before: true, Err: err}
		}
	}
	return o, harness()
}

func (f *Folders) digest(path string) ([sha256.Size]byte, error) {
	file, err := fileio.OpenRegular(f.work, path)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	h := sha256.New()
	_, err = io.Copy(h, file)
	return [sha256.Size]byte(h.Sum(nil)), errors.Join(err, file.Close())
}

const MaxChangedFile = 64 << 20

var ErrTooLarge = fmt.Errorf("over %d MiB", MaxChangedFile>>20)

type Changes struct {
	Created  []string
	Deleted  []string
	NotSaved []string
}

func (o *Snapshot) Changes(keep func(path string, contents io.Reader) error) (Changes, error) {
	files, err := o.f.list()
	if err != nil {
		return Changes{}, &WorkspaceError{Err: err}
	}
	c := Changes{Created: []string{}, Deleted: []string{}, NotSaved: []string{}}
	var changed []string
	for _, p := range files {
		if before, exists := o.before[p]; exists {
			after, err := o.f.digest(p)
			if err != nil {
				return Changes{}, &WorkspaceError{Err: err}
			}
			if before == after {
				continue
			}
		} else {
			c.Created = append(c.Created, p)
		}
		changed = append(changed, p)
	}
	for p := range o.before {
		if _, found := slices.BinarySearch(files, p); !found {
			c.Deleted = append(c.Deleted, p)
		}
	}
	slices.Sort(c.Deleted)
	for _, p := range changed {
		file, err := fileio.OpenRegular(o.f.work, p)
		if err != nil {
			return Changes{}, &WorkspaceError{Err: err}
		}
		err = errors.Join(keep(p, file), file.Close())
		switch {
		case errors.Is(err, ErrTooLarge):
			c.NotSaved = append(c.NotSaved, p)
		case err != nil:
			return Changes{}, fmt.Errorf("changed file %q: %w", p, err)
		}
	}
	return c, nil
}

func (f *Folders) list() ([]string, error) {
	if err := f.verify(); err != nil {
		return nil, err
	}
	var files []string
	err := fs.WalkDir(f.work.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files = append(files, p)
		}
		return err
	})
	slices.Sort(files)
	return files, err
}
