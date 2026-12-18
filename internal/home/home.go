// Package home finds EvalSpan's own folder and keeps what EvalSpan writes
// there private: folders 0700 and files 0600, whatever the umask.
//
// The folder is ~/.evalspan, or the folder EVALSPAN_HOME names. It holds
// everything EvalSpan saves, adapter registrations included, and is never
// inside a Git repository.
package home

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// EnvVar is the variable that moves EvalSpan's folder.
const EnvVar = "EVALSPAN_HOME"

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600
)

// InRepositoryError means the folder is inside a Git repository.
type InRepositoryError struct {
	Dir        string // EvalSpan's folder
	Repository string // the folder that holds .git
}

func (e *InRepositoryError) Error() string {
	return fmt.Sprintf("EvalSpan's folder %s is inside the Git repository at %s", e.Dir, e.Repository)
}

// RelativeError means EVALSPAN_HOME isn't an absolute path.
type RelativeError struct{ Value string }

func (e *RelativeError) Error() string {
	return fmt.Sprintf("%s must be an absolute path, not %q", EnvVar, e.Value)
}

// Home is EvalSpan's folder.
type Home struct {
	Dir string
}

// Open finds and checks EvalSpan's home without creating it. The folder
// is nil if it doesn't exist yet.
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
	real, err := realPath(dir)
	if err != nil {
		return Home{}, nil, err
	}
	// Check the folder before probing .git: a missing search bit could
	// otherwise hide an unsafe owner or mode behind a permission error.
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

// Refuse both a project-controlled link and a destination in a project.
func checkRepository(dir, real string) error {
	candidates := []string{real}
	if given := filepath.Clean(dir); given != real {
		candidates = append(candidates, given)
	}
	for _, start := range candidates {
		for p := start; ; p = filepath.Dir(p) {
			// A .git folder, or a .git file in a worktree or submodule. When
			// p is a file, it holds no repository.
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

// realPath resolves every link in path, one component at a time, so that a
// link is followed even when its target doesn't exist yet.
func realPath(path string) (string, error) {
	parts := strings.Split(path, "/")
	cur := "/"
	for hops := 0; len(parts) > 0; {
		part := parts[0]
		parts = parts[1:]
		if part == "" || part == "." {
			continue
		}
		// Resolve links before processing any following .., including in
		// the link target. A missing directory can't be traversed with .. .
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

// UnsafeError means another account can change EvalSpan's folder or a file
// in it, and so could choose the program EvalSpan runs.
type UnsafeError struct {
	Path   string
	Folder bool   // the folder itself rather than a file in it
	Reason string // who else can change it
}

func (e *UnsafeError) Error() string {
	item := "the file " + e.Path
	if e.Folder {
		item = "EvalSpan's folder " + e.Path
	}
	return fmt.Sprintf("%s %s, so another account could choose the programs EvalSpan runs", item, e.Reason)
}

// Folder is EvalSpan's folder, opened once and checked. Everything EvalSpan
// reads or writes there goes through this handle, so a folder swapped in
// after the check is never used.
type Folder struct {
	Dir string
	f   *os.File
}

// Create opens the folder, creating it first if needed, and checks it.
func (h Home) Create() (*Folder, error) {
	// Create each missing directory with owner access, even under umask
	// 0777. Never chmod a path that could have been replaced after mkdir.
	// The mask is process-wide: the CLI creates the home synchronously,
	// after describe has exited and before starting any other work.
	mask := unix.Umask(0o077)
	err := os.MkdirAll(h.Dir, dirMode)
	unix.Umask(mask)
	if err != nil {
		return nil, err
	}
	return h.open()
}

func (h Home) open() (*Folder, error) {
	// Dir has no links left, so a link here was swapped in.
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

// Close releases the folder.
func (f *Folder) Close() error {
	return f.f.Close()
}

func (f *Folder) fd() int { return int(f.f.Fd()) }

func (f *Folder) check() error {
	return checkOpened(f.fd(), f.Dir, true)
}

// checkOpened checks an open descriptor's owner and mode.
func checkOpened(fd int, path string, folder bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return &os.PathError{Op: "stat", Path: path, Err: err}
	}
	return checkOwnerAndMode(path, folder, &st)
}

// checkOwnerAndMode refuses an item that isn't this account's or that the group or
// others can write. Root is another account unless EvalSpan runs as root.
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

// refuseUnopenable reports who else can change an item this account isn't
// allowed to open, so it is refused for that rather than called unreadable.
// It only ever adds a refusal, so checking by name here is safe.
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

// Path returns a path inside the folder, for messages.
func (f *Folder) Path(name string) string {
	return filepath.Join(f.Dir, name)
}

// OpenFile opens a file in the folder for reading, without following a link
// or blocking on a FIFO, and checks the folder and the opened file. A file
// that doesn't exist returns an error matching fs.ErrNotExist.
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

// MakePrivate restores owner access and removes all other access. On Linux
// an O_PATH descriptor supports operations relative to it, but not fchmod.
func (f *Folder) MakePrivate() error {
	if err := f.check(); err != nil {
		return err
	}
	if err := unix.Fchmodat(f.fd(), ".", uint32(dirMode), 0); err != nil {
		return &os.PathError{Op: "chmod", Path: f.Dir, Err: err}
	}
	return nil
}

// WriteFile replaces a file in the folder in one step, readable only by the
// maintainer, and makes the folder private. A crash leaves either the old
// file or the new one.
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

// Sub opens the folder name inside f. With create, a missing folder is
// created first and the folder is made private; with exclusive too, a folder
// that already exists is refused. A link is never followed.
func (f *Folder) Sub(name string, create, exclusive bool) (*Folder, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	path := f.Path(name)
	if create {
		// As in Create: never chmod by name, so start from owner access.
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

// CreateFile creates a new file readable only by the maintainer and opens it
// for writing. It refuses a name that already exists.
func (f *Folder) CreateFile(name string) (*os.File, error) {
	return f.openForWriting(name, unix.O_EXCL)
}

// ReadFile reads a regular file in the folder, refusing a link and a file
// another account can change.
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

// AppendFile adds data to the end of a file, creating it private if needed,
// and waits until it is on disk.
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

// MakeFilePrivate makes an existing file in the folder readable only by the
// maintainer, such as one another program wrote to. It refuses a link, a
// file that isn't regular, and one that another account owns or that the
// group or others can write.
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
	// O_NONBLOCK: a FIFO planted under this name fails instead of blocking.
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
	// Another name for the same file may be outside the folder.
	if st.Nlink != 1 {
		_ = file.Close()
		return nil, fmt.Errorf("%s must have exactly one hard link", path)
	}
	// The umask may have removed owner access; never leave group or other.
	if err := file.Chmod(fileMode); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// Lock holds an exclusive lock on the folder until unlock is called. The
// operating system releases it if the process dies.
func (f *Folder) Lock() (unlock func(), err error) {
	// flock needs a readable descriptor on Linux. Reopen the checked
	// directory itself, never the path by which we found it.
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
