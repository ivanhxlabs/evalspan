package batch

import (
	"errors"
	"io"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
)

func saveChangedFile(attempt *home.Folder, src io.Reader, path string) (tooLarge bool, err error) {
	dir, err := attempt.Sub("changed-files", home.CreateOrOpen)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	for {
		part, rest, nested := strings.Cut(path, "/")
		if !nested {
			break
		}
		child, err := dir.Sub(part, home.CreateOrOpen)
		if err != nil {
			return false, err
		}
		parent := dir
		dir, path = child, rest
		if err := parent.Close(); err != nil {
			return false, err
		}
	}
	out, err := dir.CreateFile(path)
	if err != nil {
		return false, err
	}
	n, err := io.Copy(out, io.LimitReader(src, fileio.MaxWorkspaceFileSize+1))
	err = errors.Join(err, out.Close())
	tooLarge = n > fileio.MaxWorkspaceFileSize
	if err != nil || tooLarge {
		err = errors.Join(err, dir.RemoveFile(path))
	}
	return tooLarge, err
}
