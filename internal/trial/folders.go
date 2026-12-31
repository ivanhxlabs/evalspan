package trial

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

type Folders struct {
	Root, Home, Workspace string
	root, work, home      *os.Root
}

func tempBase(getenv func(string) string) (string, error) {
	base := getenv("TMPDIR")
	if !filepath.IsAbs(base) || mentionsEvaluation(base) {
		base = "/tmp"
	}
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	if mentionsEvaluation(base) {
		base, err = filepath.EvalSymlinks("/tmp")
		if err != nil {
			return "", err
		}
		if mentionsEvaluation(base) {
			return "", errors.New("no neutral temporary folder for the trial")
		}
	}
	return base, nil
}

type TempError struct{ Err error }

func (e *TempError) Error() string { return "the temporary folder can't be used: " + e.Err.Error() }

func (e *TempError) Unwrap() error { return e.Err }

func CheckDestinations(c plan.Case, getenv func(string) string) (err error) {
	hasMultiOverlay := false
	for _, overlays := range c.CommandOverlays {
		if len(overlays) >= 2 {
			hasMultiOverlay = true
			break
		}
	}
	if len(c.Inputs) < 2 && len(c.AddDirInputs) < 2 && !hasMultiOverlay {
		return nil
	}
	base, err := tempBase(getenv)
	if err != nil {
		return &TempError{Err: err}
	}
	path, err := os.MkdirTemp(base, "")
	if err != nil {
		return &TempError{Err: err}
	}
	defer func() {
		if cleanupErr := os.RemoveAll(path); cleanupErr != nil {
			err = errors.Join(err, &TempError{Err: cleanupErr})
		}
	}()
	root, err := os.OpenRoot(path)
	if err != nil {
		return &TempError{Err: err}
	}
	defer func() {
		if closeErr := root.Close(); closeErr != nil {
			err = errors.Join(err, &TempError{Err: closeErr})
		}
	}()
	checkGroup := func(prefix, label string, items []plan.Input) error {
		if len(items) < 2 {
			return nil
		}
		if err := root.Mkdir(prefix, 0o700); err != nil {
			return &TempError{Err: err}
		}
		sub, err := root.OpenRoot(prefix)
		if err != nil {
			return &TempError{Err: err}
		}
		defer func() { _ = sub.Close() }()
		for _, in := range items {
			if err := sub.MkdirAll(filepath.Dir(in.To), 0o700); err != nil {
				return fmt.Errorf("case %s: %s %q: %w", c.Ref(), label, in.To, err)
			}
			file, err := sub.OpenFile(in.To, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
			if err != nil {
				return fmt.Errorf("case %s: %s %q: %w", c.Ref(), label, in.To, err)
			}
			if err := file.Close(); err != nil {
				return &TempError{Err: err}
			}
		}
		return nil
	}
	if err := checkGroup("inputs", "destination", c.Inputs); err != nil {
		return err
	}
	if err := checkGroup("add_dirs", "add_dirs", c.AddDirInputs); err != nil {
		return err
	}
	for i, name := range slices.Sorted(maps.Keys(c.CommandOverlays)) {
		if err := checkGroup("overlay-"+strconv.Itoa(i), "command "+name+" overlay", c.CommandOverlays[name]); err != nil {
			return err
		}
	}
	return nil
}

func Build(c plan.Case, getenv func(string) string) (_ *Folders, err error) {
	base, err := tempBase(getenv)
	if err != nil {
		return nil, err
	}
	path, err := os.MkdirTemp(base, "")
	if err != nil {
		return nil, fmt.Errorf("can't create the trial's folders: %w", err)
	}
	f := &Folders{Root: path, Home: filepath.Join(path, "home"), Workspace: filepath.Join(path, "work")}
	f.root, err = os.OpenRoot(path)
	if err != nil {
		return nil, errors.Join(err, os.Remove(path))
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, f.Remove())
		}
	}()
	for _, dir := range []string{"home", "work"} {
		if err := f.root.Mkdir(dir, 0o700); err != nil {
			return nil, err
		}
	}
	f.home, err = f.root.OpenRoot("home")
	if err != nil {
		return nil, err
	}
	f.work, err = f.root.OpenRoot("work")
	if err != nil {
		return nil, err
	}
	for _, in := range c.Inputs {
		if err := copyInput(in, f.work); err != nil {
			return nil, fmt.Errorf("can't copy input %q into the workspace: %w", in.Entry, err)
		}
	}
	return f, nil
}

func mentionsEvaluation(p string) bool {
	lower := strings.ToLower(p)
	return strings.Contains(lower, "trial") || strings.Contains(lower, "eval")
}

func (f *Folders) verify() error {
	if err := fileio.VerifyDirectory(f.Root, f.root); err != nil {
		return err
	}
	if err := fileio.VerifyDirectory(f.Home, f.home); err != nil {
		return err
	}
	return fileio.VerifyDirectory(f.Workspace, f.work)
}

func chmodDirsOwnerRWX(root *os.Root) error {
	return fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil || info.Mode().Perm()&0o700 == 0o700 {
			return err
		}
		return root.Chmod(p, 0o700)
	})
}

func (f *Folders) Remove() (err error) {
	defer func() {
		for _, dir := range []*os.Root{f.work, f.home, f.root} {
			if dir != nil {
				err = errors.Join(err, dir.Close())
			}
		}
		if err != nil {
			err = fmt.Errorf("can't clean up trial folder %s: %w", f.Root, err)
		}
	}()
	if err := fileio.VerifyDirectory(f.Root, f.root); err != nil {
		return err
	}
	if err := chmodDirsOwnerRWX(f.root); err != nil {
		return err
	}
	entries, err := fs.ReadDir(f.root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := f.root.RemoveAll(entry.Name()); err != nil {
			return err
		}
	}
	if err := fileio.VerifyDirectory(f.Root, f.root); err != nil {
		return err
	}
	return os.Remove(f.Root)
}

func (f *Folders) VerifiedHome() (*os.Root, error) {
	if err := f.verify(); err != nil {
		return nil, err
	}
	return f.home, nil
}

func (f *Folders) Work() *os.Root { return f.work }

func (f *Folders) MakeTemp() (string, error) {
	if err := f.verify(); err != nil {
		return "", err
	}
	if err := f.root.Mkdir("tmp", 0o700); err != nil {
		return "", err
	}
	return filepath.Join(f.Root, "tmp"), nil
}

func (f *Folders) MakeExtras() (string, *os.Root, error) {
	if err := f.verify(); err != nil {
		return "", nil, err
	}
	if err := f.root.Mkdir("extras", 0o700); err != nil {
		return "", nil, err
	}
	root, err := f.root.OpenRoot("extras")
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(f.Root, "extras"), root, nil
}
