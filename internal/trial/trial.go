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
	src, entry, err := in.Open()
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	if err := dst.MkdirAll(filepath.Dir(in.To), 0o700); err != nil {
		return err
	}
	count := 0
	err = fs.WalkDir(src.FS(), entry, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(entry, p)
		if err != nil {
			return err
		}
		count++
		target := filepath.Join(in.To, rel)
		if d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			if err := in.Verify(rel, info); err != nil {
				return err
			}
			return dst.Mkdir(target, 0o700)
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
		if err := in.Verify(rel, info); err != nil {
			return err
		}
		out, err := dst.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()&0o700|0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, file)
		return errors.Join(err, out.Close())
	})
	if err == nil && count != in.EntryCount() {
		return fmt.Errorf("%q lost files after preview", in.Entry)
	}
	return err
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

func (o *Snapshot) Changes(keep func(path string, contents io.Reader) error) (created []string, err error) {
	files, err := o.f.list()
	if err != nil {
		return nil, &WorkspaceError{Err: err}
	}
	created = []string{}
	var changed []string
	for _, p := range files {
		if before, exists := o.before[p]; exists {
			after, err := o.f.digest(p)
			if err != nil {
				return nil, &WorkspaceError{Err: err}
			}
			if before == after {
				continue
			}
		} else {
			created = append(created, p)
		}
		changed = append(changed, p)
	}
	for _, p := range changed {
		file, err := fileio.OpenRegular(o.f.work, p)
		if err != nil {
			return nil, &WorkspaceError{Err: err}
		}
		if err := errors.Join(keep(p, file), file.Close()); err != nil {
			return nil, fmt.Errorf("changed file %q: %w", p, err)
		}
	}
	return created, nil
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
