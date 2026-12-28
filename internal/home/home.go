package home

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

const EnvVar = "EVALSPAN_HOME"

var ErrHardLink = errors.New("must have exactly one hard link")

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600
)

type InRepositoryError struct {
	Dir        string
	Repository string
}

func (e *InRepositoryError) Error() string {
	return fmt.Sprintf("EvalSpan's folder %s is inside the Git repository at %s", e.Dir, e.Repository)
}

type RelativeError struct{ Value string }

func (e *RelativeError) Error() string {
	return fmt.Sprintf("%s must be an absolute path, not %q", EnvVar, e.Value)
}

type Home struct {
	Dir string
}

func Open(getenv func(string) string) (Home, *Folder, error) {
	dir := getenv(EnvVar)
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return Home{}, nil, &RelativeError{Value: dir}
		}
	} else {
		maintainerHome := getenv("HOME")
		if maintainerHome == "" || !filepath.IsAbs(maintainerHome) {
			return Home{}, nil, errors.New("HOME isn't set to an absolute path, so EvalSpan can't find its folder")
		}
		dir = maintainerHome + "/.evalspan"
	}
	real, err := RealPath(dir)
	if err != nil {
		return Home{}, nil, err
	}
	h := Home{Dir: real}
	folder, err := h.open()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Home{}, nil, err
	}
	if err := checkRepository(dir, real); err != nil {
		if folder != nil {
			_ = folder.Close()
		}
		return Home{}, nil, err
	}
	return h, folder, nil
}

func checkRepository(dir, real string) error {
	candidates := []string{real}
	if given := filepath.Clean(dir); given != real {
		candidates = append(candidates, given)
	}
	for _, start := range candidates {
		for p := start; ; p = filepath.Dir(p) {
			if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
				return &InRepositoryError{Dir: dir, Repository: p}
			} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, unix.ENOTDIR) {
				return err
			}
			if filepath.Dir(p) == p {
				break
			}
		}
	}
	return nil
}

func RealPath(path string) (string, error) {
	parts := strings.Split(path, "/")
	cur := "/"
	for hops := 0; len(parts) > 0; {
		part := parts[0]
		parts = parts[1:]
		if part == "" || part == "." {
			continue
		}
		next := cur + "/" + part
		info, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) && part != ".." {
			cur = filepath.Clean(next)
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			cur = filepath.Clean(next)
			continue
		}
		if hops++; hops > 40 {
			return "", &os.PathError{Op: "resolve", Path: path, Err: unix.ELOOP}
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(target) {
			cur = "/"
		}
		parts = append(strings.Split(target, "/"), parts...)
	}
	return cur, nil
}

type UnsafeError struct {
	Path   string
	Folder bool
	Reason string
}

func (e *UnsafeError) Error() string {
	item := "the file " + e.Path
	if e.Folder {
		item = "EvalSpan's folder " + e.Path
	}
	return fmt.Sprintf("%s %s, so another account could choose the programs EvalSpan runs", item, e.Reason)
}

type Folder struct {
	Dir string
	f   *os.File
}

func (h Home) Create() (*Folder, error) {
	mask := unix.Umask(0o077)
	err := os.MkdirAll(h.Dir, dirMode)
	unix.Umask(mask)
	if err != nil {
		return nil, err
	}
	return h.open()
}

func (h Home) open() (*Folder, error) {
	fd, err := unix.Open(h.Dir, directoryAccess|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOTDIR) {
			if info, statErr := os.Stat(h.Dir); statErr == nil && !info.IsDir() {
				return nil, fmt.Errorf("%s isn't a folder", h.Dir)
			}
		}
		if unsafe := refuseUnopenable(unix.AT_FDCWD, h.Dir, h.Dir, true, err); unsafe != nil {
			return nil, unsafe
		}
		return nil, &os.PathError{Op: "open", Path: h.Dir, Err: err}
	}
	folder := &Folder{Dir: h.Dir, f: os.NewFile(uintptr(fd), h.Dir)}
	if err := folder.check(); err != nil {
		_ = folder.Close()
		return nil, err
	}
	return folder, nil
}

func (f *Folder) Close() error {
	return f.f.Close()
}

func (f *Folder) fd() int { return int(f.f.Fd()) }

func (f *Folder) check() error {
	return checkOpened(f.fd(), f.Dir, true)
}

func checkOpened(fd int, path string, folder bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if err := checkOwnerAndMode(path, folder, &st); err != nil {
		return err
	}
	if !folder && st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink != 1 {
		return fmt.Errorf("%s %w", path, ErrHardLink)
	}
	return nil
}

func checkOwnerAndMode(path string, folder bool, st *unix.Stat_t) error {
	reason := ""
	switch mode := st.Mode & 0o777; {
	case int(st.Uid) != os.Geteuid():
		reason = fmt.Sprintf("is owned by user %d, not you", st.Uid)
	case mode&0o020 != 0 && mode&0o002 != 0:
		reason = "is writable by the group and others"
	case mode&0o020 != 0:
		reason = "is writable by the group"
	case mode&0o002 != 0:
		reason = "is writable by others"
	default:
		return nil
	}
	return &UnsafeError{Path: path, Folder: folder, Reason: reason}
}

func refuseUnopenable(dirfd int, name, path string, folder bool, openErr error) error {
	if !errors.Is(openErr, unix.EACCES) {
		return nil
	}
	var st unix.Stat_t
	if unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return nil
	}
	return checkOwnerAndMode(path, folder, &st)
}

func (f *Folder) Path(name string) string {
	return filepath.Join(f.Dir, name)
}

func (f *Folder) OpenFile(name string) (*os.File, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	path := f.Path(name)
	fd, err := unix.Openat(f.fd(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if unsafe := refuseUnopenable(f.fd(), name, path, false, err); unsafe != nil {
			return nil, unsafe
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(fd), path)
	if err := checkOpened(fd, path, false); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func (f *Folder) MakePrivate() error {
	if err := f.check(); err != nil {
		return err
	}
	if err := unix.Fchmodat(f.fd(), ".", uint32(dirMode), 0); err != nil {
		return &os.PathError{Op: "chmod", Path: f.Dir, Err: err}
	}
	return nil
}

func (f *Folder) WriteFile(name string, data []byte) (err error) {
	if err := f.MakePrivate(); err != nil {
		return err
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	tmpName := fmt.Sprintf(".%s.%x.tmp", name, random)
	fd, err := unix.Openat(f.fd(), tmpName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(fileMode))
	if err != nil {
		return &os.PathError{Op: "create", Path: f.Path(tmpName), Err: err}
	}
	tmp := os.NewFile(uintptr(fd), f.Path(tmpName))
	defer func() {
		if err != nil {
			_ = unix.Unlinkat(f.fd(), tmpName, 0)
		}
	}()
	if err := tmp.Chmod(fileMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := unix.Renameat(f.fd(), tmpName, f.fd(), name); err != nil {
		return &os.LinkError{Op: "rename", Old: f.Path(tmpName), New: f.Path(name), Err: err}
	}
	return nil
}

type SubMode int

const (
	OpenExisting SubMode = iota
	CreateOrOpen
	CreateNew
)

func (f *Folder) Sub(name string, mode SubMode) (*Folder, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	path := f.Path(name)
	create, exclusive := mode != OpenExisting, mode == CreateNew
	if create {
		mask := unix.Umask(0o077)
		err := unix.Mkdirat(f.fd(), name, uint32(dirMode))
		unix.Umask(mask)
		if err != nil && (exclusive || !errors.Is(err, unix.EEXIST)) {
			return nil, &os.PathError{Op: "mkdir", Path: path, Err: err}
		}
	}
	fd, err := unix.Openat(f.fd(), name, directoryAccess|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if unsafe := refuseUnopenable(f.fd(), name, path, true, err); unsafe != nil {
			return nil, unsafe
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	sub := &Folder{Dir: path, f: os.NewFile(uintptr(fd), path)}
	if err := sub.check(); err != nil {
		_ = sub.Close()
		return nil, err
	}
	if create {
		if err := sub.MakePrivate(); err != nil {
			_ = sub.Close()
			return nil, err
		}
	}
	return sub, nil
}

func (f *Folder) CreateFile(name string) (*os.File, error) {
	return f.openForWriting(name, unix.O_EXCL)
}

func (f *Folder) RemoveFile(name string) error {
	if err := f.check(); err != nil {
		return err
	}
	if err := unix.Unlinkat(f.fd(), name, 0); err != nil {
		return &os.PathError{Op: "remove", Path: f.Path(name), Err: err}
	}
	return nil
}

func (f *Folder) ReadFile(name string) ([]byte, error) {
	file, err := f.OpenFile(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a regular file", file.Name())
	}
	return io.ReadAll(file)
}

func (f *Folder) AppendFile(name string, data []byte) error {
	file, err := f.openForWriting(name, unix.O_APPEND)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func (f *Folder) MakeFilePrivate(name string) error {
	if err := f.check(); err != nil {
		return err
	}
	path := f.Path(name)
	fd, err := unix.Openat(f.fd(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { _ = file.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("%s isn't a regular file", path)
	}
	if err := checkOwnerAndMode(path, false, &st); err != nil {
		return err
	}
	if st.Nlink != 1 {
		return fmt.Errorf("%s must have exactly one hard link", path)
	}
	return file.Chmod(fileMode)
}

func (f *Folder) openForWriting(name string, flag int) (*os.File, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	path := f.Path(name)
	fd, err := unix.Openat(f.fd(), name, unix.O_WRONLY|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC|flag, uint32(fileMode))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = file.Close()
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = file.Close()
		return nil, fmt.Errorf("%s isn't a regular file", path)
	}
	if err := checkOwnerAndMode(path, false, &st); err != nil {
		_ = file.Close()
		return nil, err
	}
	if st.Nlink != 1 {
		_ = file.Close()
		return nil, fmt.Errorf("%s must have exactly one hard link", path)
	}
	if err := file.Chmod(fileMode); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func (f *Folder) Lock() (unlock func(), err error) {
	fd, err := unix.Openat(f.fd(), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: f.Dir, Err: err}
	}
	if err := unix.Flock(fd, unix.LOCK_EX); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("lock %s: %w", f.Dir, err)
	}
	return func() { _ = unix.Close(fd) }, nil
}

func (f *Folder) openDirSelf() (int, error) {
	if err := f.check(); err != nil {
		return -1, err
	}
	fd, err := unix.Openat(f.fd(), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: f.Dir, Err: err}
	}
	if err := checkOpened(fd, f.Dir, true); err != nil {
		_ = unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

func (f *Folder) IsLocked() (bool, error) {
	fd, err := f.openDirSelf()
	if err != nil {
		return false, err
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Flock(fd, unix.LOCK_SH|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return true, nil
		}
		return false, fmt.Errorf("check lock %s: %w", f.Dir, err)
	}
	return false, nil
}

func (f *Folder) ReadDirNames() ([]string, error) {
	fd, err := f.openDirSelf()
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(fd), f.Dir)
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}
