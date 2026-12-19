package batch

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/home"
)

func saveChangedFile(attempt *home.Folder, src *os.File, path string) (err error) {
	defer func() { err = errors.Join(err, src.Close()) }()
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
	_, err = io.Copy(out, src)
	return errors.Join(err, out.Close())
}
