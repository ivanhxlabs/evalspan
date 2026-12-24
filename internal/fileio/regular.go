package fileio

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const MaxWorkspaceFileSize = 64 << 20

func VerifyDirectory(path string, pinned *os.Root) error {
	info, err := pinned.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !current.IsDir() || !os.SameFile(info, current) {
		return fmt.Errorf("trial folder %s was replaced", path)
	}
	return nil
}

func SplitRegularPath(path string) (string, string, error) {
	dir, name := filepath.Split(path)
	if name == "" || name == "." || name == ".." {
		return "", "", fmt.Errorf("%s isn't a regular file", path)
	}
	if dir == "" {
		dir = "."
	}
	return dir, name, nil
}

func OpenRegularPath(path string) (*os.File, error) {
	dir, name, err := SplitRegularPath(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	f, err := OpenRegular(root, name)
	if closeErr := root.Close(); closeErr != nil {
		if f != nil {
			err = f.Close()
		}
		return nil, errors.Join(err, closeErr)
	}
	return f, err
}

func OpenRegular(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a regular file", name)
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err == nil && (!opened.Mode().IsRegular() || !os.SameFile(info, opened)) {
		err = fmt.Errorf("%s changed while opening it", name)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}
