package trial

import (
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

type StagedDir struct {
	Entry string `json:"entry"`
	Path  string `json:"path"`
}

func (f *Folders) StageAddDirs(dirs []plan.Input) ([]StagedDir, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	if err := f.verify(); err != nil {
		return nil, err
	}
	if err := f.root.Mkdir("d", 0o700); err != nil {
		return nil, fmt.Errorf("create staged add_dirs folder: %w", err)
	}
	baseRoot, err := f.root.OpenRoot("d")
	if err != nil {
		return nil, fmt.Errorf("open staged add_dirs folder: %w", err)
	}
	defer func() { _ = baseRoot.Close() }()
	basePath := filepath.Join(f.Root, "d")
	if err := fileio.VerifyDirectory(basePath, baseRoot); err != nil {
		return nil, err
	}

	staged := make([]StagedDir, 0, len(dirs))
	var createdDirs []string
	for _, in := range dirs {
		if parent := filepath.Dir(in.To); parent != "." {
			if err := baseRoot.MkdirAll(parent, 0o700); err != nil {
				return nil, fmt.Errorf("stage add_dirs %q: %w", in.Entry, err)
			}
			for cur := parent; cur != "." && cur != "/"; cur = filepath.Dir(cur) {
				if !slices.Contains(createdDirs, cur) {
					createdDirs = append(createdDirs, cur)
				}
			}
		}
		err := in.Walk(func(rel string, content io.Reader, _ fs.FileMode) error {
			target := filepath.Join(in.To, filepath.FromSlash(rel))
			if content == nil {
				if err := baseRoot.Mkdir(target, 0o700); err != nil {
					return err
				}
				createdDirs = append(createdDirs, target)
				return nil
			}
			out, err := baseRoot.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(out, io.LimitReader(content, fileio.MaxWorkspaceFileSize+1))
			if copyErr == nil && n > fileio.MaxWorkspaceFileSize {
				copyErr = fmt.Errorf("file %q exceeds %d bytes", rel, fileio.MaxWorkspaceFileSize)
			}
			return errors.Join(copyErr, out.Close())
		})
		if err != nil {
			return nil, fmt.Errorf("stage add_dirs %q: %w", in.Entry, err)
		}
		staged = append(staged, StagedDir{
			Entry: in.Entry,
			Path:  filepath.Join(basePath, filepath.FromSlash(in.To)),
		})
	}
	slices.SortFunc(createdDirs, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		if a > b {
			return -1
		}
		if a < b {
			return 1
		}
		return 0
	})
	for _, dir := range createdDirs {
		if err := baseRoot.Chmod(dir, 0o500); err != nil {
			return nil, fmt.Errorf("lock staged add_dirs folder %q read-only: %w", dir, err)
		}
	}
	if err := f.root.Chmod("d", 0o500); err != nil {
		return nil, fmt.Errorf("lock staged add_dirs root read-only: %w", err)
	}
	return staged, nil
}
