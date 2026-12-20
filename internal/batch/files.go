package batch

import (
	"errors"
	"io"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

func saveChangedFile(attempt *home.Folder, src io.Reader, path string) (err error) {
	dir, err := attempt.Sub("changed-files", home.CreateOrOpen)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	for {
		part, rest, nested := strings.Cut(path, "/")
		if !nested {
			break
		}
		child, err := dir.Sub(part, home.CreateOrOpen)
		if err != nil {
			return err
		}
		parent := dir
		dir, path = child, rest
		if err := parent.Close(); err != nil {
			return err
		}
	}
	out, err := dir.CreateFile(path)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(src, trial.MaxChangedFile+1))
	err = errors.Join(err, out.Close())
	if err != nil || n <= trial.MaxChangedFile {
		return err
	}
	if err := dir.RemoveFile(path); err != nil {
		return err
	}
	return trial.ErrTooLarge
}
