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
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

func copyInput(in plan.Input, dst *os.Root) error {
	if err := dst.MkdirAll(filepath.Dir(in.To), 0o700); err != nil {
		return err
	}
	return in.Walk(func(rel string, content io.Reader, mode fs.FileMode) error {
		target := filepath.Join(in.To, filepath.FromSlash(rel))
		if content == nil {
			return dst.Mkdir(target, 0o700)
		}
		out, err := dst.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm()&0o700|0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, content)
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

type fileState struct {
	digest [sha256.Size]byte
	mode   fs.FileMode
}

type Snapshot struct {
	f        *Folders
	before   map[string]fileState
	Empty    bool
	Complete bool
}

func (f *Folders) Snapshot(observe func(string, []byte)) (*Snapshot, error) {
	files, nonRegular, err := f.list()
	if err != nil {
		return nil, &WorkspaceError{Before: true, Err: err}
	}
	o := &Snapshot{f: f, before: make(map[string]fileState, len(files)), Empty: len(files) == 0, Complete: !nonRegular && len(files) <= 4096}
	if !o.Complete {
		observe = nil
	}
	for _, p := range files {
		if o.before[p], err = f.fileState(p, observe); err != nil {
			return nil, &WorkspaceError{Before: true, Err: err}
		}
	}
	return o, nil
}

func (f *Folders) fileState(path string, observe func(string, []byte)) (fileState, error) {
	file, err := fileio.OpenRegular(f.work, path)
	if err != nil {
		return fileState{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return fileState{}, errors.Join(err, file.Close())
	}
	h := sha256.New()
	if observe != nil {
		const limit = 8 << 20
		data, err := io.ReadAll(io.LimitReader(io.TeeReader(file, h), limit+1))
		if err != nil {
			return fileState{}, errors.Join(err, file.Close())
		}
		if len(data) > limit {
			data = nil
		}
		observe(path, data)
	}
	_, err = io.Copy(h, file)
	return fileState{digest: [sha256.Size]byte(h.Sum(nil)), mode: info.Mode().Perm()}, errors.Join(err, file.Close())
}

type Changes struct {
	Created  []string
	Touched  []string
	Deleted  []string
	NotSaved []string
}

func (o *Snapshot) Changes(keep func(path string, contents io.Reader) (tooLarge bool, err error)) (Changes, error) {
	files, _, err := o.f.list()
	if err != nil {
		return Changes{}, &WorkspaceError{Err: err}
	}
	c := Changes{Created: []string{}, Touched: []string{}, Deleted: []string{}, NotSaved: []string{}}
	var changed []string
	for _, p := range files {
		if before, exists := o.before[p]; exists {
			after, err := o.f.fileState(p, nil)
			if err != nil {
				return Changes{}, &WorkspaceError{Err: err}
			}
			if before != after {
				c.Touched = append(c.Touched, p)
			}
			if before.digest == after.digest {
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
		tooLarge, err := keep(p, file)
		if err := errors.Join(err, file.Close()); err != nil {
			return Changes{}, fmt.Errorf("changed file %q: %w", p, err)
		}
		if tooLarge {
			c.NotSaved = append(c.NotSaved, p)
		}
	}
	return c, nil
}

func (f *Folders) list() ([]string, bool, error) {
	if err := f.verify(); err != nil {
		return nil, false, err
	}
	var files []string
	var nonRegular bool
	err := fs.WalkDir(f.work.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if !utf8.ValidString(p) {
				return fmt.Errorf("path %q isn't valid UTF-8", p)
			}
			files = append(files, p)
		} else if !d.IsDir() {
			nonRegular = true
		}
		return nil
	})
	slices.Sort(files)
	return files, nonRegular, err
}
