// Package fileio verifies directory identities and opens regular files beneath them.
package fileio

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// VerifyDirectory checks that the original name still identifies the pinned directory.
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

// OpenRegular rejects links and special files. A FIFO substituted after Lstat
// must not block the caller before it can verify the descriptor.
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
