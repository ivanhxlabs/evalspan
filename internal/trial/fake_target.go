package trial

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

func (f StagedFake) ValidatePaths(home string) error {
	rel, err := filepath.Rel(home, f.ProgramDir)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || filepath.Clean(home) != home || strings.ContainsAny(f.ProgramDir, ":\r\n") {
		return errors.New("program folder must be inside the trial home")
	}
	if f.Expected != filepath.Join(f.ProgramDir, f.Command) {
		return errors.New("expected must name the command in programDir")
	}
	state := filepath.Dir(f.ProgramDir)
	if state == home {
		state = ""
	}
	if f.StateDir != state {
		return errors.New("stateDir must name the program folder's parent unless it is the trial home")
	}
	if f.Source == plan.FakeSourceEvalSpan {
		if rel != filepath.Join(plan.FakeStageDir, f.Command, "bin") {
			return errors.New("programDir doesn't match the staged fake folder")
		}
		return nil
	}
	return plan.ValidateFakePath(filepath.Join(rel, f.Command), f.Command)
}

type FakeTarget struct {
	Program     *os.Root
	Interpreter string
	EnvCommand  string
	CheckID     string
}

func (f StagedFake) Inspect(home *os.Root) (FakeTarget, error) {
	return f.inspect(home, false)
}

func (f StagedFake) PrepareReadOnly(home *os.Root) (FakeTarget, error) {
	return f.inspect(home, true)
}

func (f StagedFake) inspect(home *os.Root, readOnly bool) (_ FakeTarget, err error) {
	if err := f.ValidatePaths(home.Name()); err != nil {
		return FakeTarget{}, err
	}
	rel, err := filepath.Rel(home.Name(), f.ProgramDir)
	if err != nil {
		return FakeTarget{}, err
	}
	identity := sha256.New()
	record := func(info os.FileInfo) {
		st := info.Sys().(*syscall.Stat_t)
		identity.Write(fmt.Appendf(nil, "%d:%d:%o:%d:%d;", st.Dev, st.Ino, info.Mode(), st.Uid, st.Gid))
	}
	var programInfo os.FileInfo
	dir := "."
	for _, part := range append([]string{"."}, strings.Split(rel, "/")...) {
		dir = filepath.Join(dir, part)
		info, err := home.Lstat(dir)
		if err != nil {
			return FakeTarget{}, err
		}
		if !info.IsDir() {
			return FakeTarget{}, fmt.Errorf("program folder %s uses a symbolic link or leaves the trial home", f.ProgramDir)
		}
		if filepath.Join(home.Name(), dir) == f.StateDir && info.Mode().Perm()&0o300 != 0o300 {
			return FakeTarget{}, errors.New("fake state folder isn't writable")
		}
		if dir != rel {
			record(info)
		}
		programInfo = info
	}
	root, err := home.OpenRoot(rel)
	if err != nil {
		return FakeTarget{}, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, root.Close())
		}
	}()
	opened, err := root.Stat(".")
	if err != nil {
		return FakeTarget{}, err
	}
	if !os.SameFile(opened, programInfo) {
		return FakeTarget{}, errors.New("program folder changed while opening it")
	}
	if err := fileio.VerifyDirectory(f.ProgramDir, root); err != nil {
		return FakeTarget{}, err
	}
	file, err := fileio.OpenRegular(root, f.Command)
	if err != nil {
		return FakeTarget{}, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return FakeTarget{}, err
	}
	if info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return FakeTarget{}, errors.New("program must have exactly one hard link")
	}
	if err := unix.Access(f.Expected, unix.X_OK); err != nil {
		return FakeTarget{}, fmt.Errorf("program isn't executable: %w", err)
	}
	if readOnly && (info.Mode()|opened.Mode()).Perm()&0o222 != 0 {
		dir, err := root.Open(".")
		if err != nil {
			return FakeTarget{}, err
		}
		if err := errors.Join(file.Chmod(info.Mode().Perm()&^0o222), dir.Chmod(opened.Mode().Perm()&^0o222), dir.Close()); err != nil {
			return FakeTarget{}, err
		}
		if opened, err = root.Stat("."); err != nil {
			return FakeTarget{}, err
		}
		if info, err = file.Stat(); err != nil {
			return FakeTarget{}, err
		}
	}
	record(opened)
	record(info)
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(file, fileio.MaxWorkspaceFileSize+1))
	if err != nil {
		return FakeTarget{}, err
	}
	if n > fileio.MaxWorkspaceFileSize {
		return FakeTarget{}, errors.New("fake program exceeds size limit")
	}
	if f.Source == plan.FakeSourceEvalSpan && hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return FakeTarget{}, errors.New("staged fake fingerprint doesn't match preview")
	}
	identity.Write(h.Sum(nil))
	interpreter, envCommand, err := executableInterpreter(file)
	if err != nil {
		return FakeTarget{}, err
	}
	if interpreter != "" {
		if !filepath.IsAbs(interpreter) {
			return FakeTarget{}, errors.New("fake interpreter must be an absolute path")
		}
		st, err := os.Stat(interpreter)
		if err != nil {
			return FakeTarget{}, fmt.Errorf("fake interpreter: %w", err)
		}
		if !st.Mode().IsRegular() || os.SameFile(info, st) {
			return FakeTarget{}, errors.New("invalid fake interpreter")
		}
		if err := unix.Access(interpreter, unix.X_OK); err != nil {
			return FakeTarget{}, fmt.Errorf("fake interpreter isn't executable: %w", err)
		}
		record(st)
	}
	id := hex.EncodeToString(identity.Sum(nil))
	if f.CheckID != "" && f.CheckID != id {
		return FakeTarget{}, errors.New("fake program or its folders changed after preparation")
	}
	return FakeTarget{Program: root, Interpreter: interpreter, EnvCommand: envCommand, CheckID: id}, nil
}

func VerifyFakeTargets(path string, fakes []StagedFake) (err error) {
	home, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, home.Close()) }()
	if err := fileio.VerifyDirectory(path, home); err != nil {
		return err
	}
	for _, fk := range fakes {
		target, err := fk.Inspect(home)
		if err != nil {
			return fmt.Errorf("declared fake for %q: %w", fk.Command, err)
		}
		if err := target.Program.Close(); err != nil {
			return err
		}
	}
	return nil
}

func executableInterpreter(file *os.File) (path, envCommand string, err error) {
	var header [256]byte
	n, err := file.ReadAt(header[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", "", err
	}
	if !bytes.HasPrefix(header[:n], []byte("#!")) {
		loader, err := nativeLoader(file, header[:n])
		return loader, "", err
	}
	line, _, ok := strings.Cut(string(header[2:n]), "\n")
	if !ok || strings.ContainsAny(line, "\r\x00") {
		return "", "", errors.New("invalid fake interpreter line")
	}
	path = strings.TrimLeft(line, " \t")
	if path == "" {
		return "", "", errors.New("empty fake interpreter")
	}
	var args string
	if end := strings.IndexAny(path, " \t"); end >= 0 {
		args = strings.Trim(path[end:], " \t")
		path = path[:end]
	}
	if filepath.Base(path) == "env" {
		if !plan.ValidFakeCommand(args) {
			return "", "", errors.New("fake env interpreter requires one command name")
		}
		envCommand = args
	}
	return path, envCommand, nil
}

func nativeLoader(file *os.File, header []byte) (string, error) {
	invalid := errors.New("unrecognized or incompatible fake executable")
	if runtime.GOOS == "darwin" {
		cpu := macho.CpuAmd64
		if runtime.GOARCH == "arm64" {
			cpu = macho.CpuArm64
		}
		if bytes.HasPrefix(header, []byte{0xca, 0xfe, 0xba, 0xbe}) {
			fat, err := macho.NewFatFile(file)
			if err != nil {
				return "", err
			}
			for _, arch := range fat.Arches {
				if arch.Cpu == cpu && arch.Type == macho.TypeExec && len(arch.Loads) > 0 {
					return "", nil
				}
			}
			return "", invalid
		}
		bin, err := macho.NewFile(file)
		if err != nil || bin.Cpu != cpu || bin.Type != macho.TypeExec || len(bin.Loads) == 0 {
			return "", invalid
		}
		return "", nil
	}
	machine := elf.EM_X86_64
	if runtime.GOARCH == "arm64" {
		machine = elf.EM_AARCH64
	}
	bin, err := elf.NewFile(file)
	if err != nil || bin.Machine != machine || (bin.Type != elf.ET_EXEC && bin.Type != elf.ET_DYN) || bin.Entry == 0 {
		return "", invalid
	}
	loaded := false
	var loader string
	for _, prog := range bin.Progs {
		switch prog.Type {
		case elf.PT_LOAD:
			loaded = loaded || prog.Flags&elf.PF_X != 0
		case elf.PT_INTERP:
			data, err := io.ReadAll(io.LimitReader(prog.Open(), 4097))
			if err != nil {
				return "", err
			}
			if len(data) < 2 || len(data) > 4096 || data[len(data)-1] != 0 || loader != "" {
				return "", invalid
			}
			loader = string(data[:len(data)-1])
		}
	}
	if !loaded {
		return "", invalid
	}
	return loader, nil
}
