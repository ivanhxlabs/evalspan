package e2e

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestEvalspanHomeMovesRegistrations(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	defaultHome := filepath.Join(s.env["HOME"], ".evalspan")
	moved := filepath.Join(s.dir, "elsewhere", "evalspan")
	other := filepath.Join(s.dir, "other", "evalspan")

	s.env["EVALSPAN_HOME"] = moved
	s.register("moved", replay)
	if _, ok := s.list()["moved"]; !ok {
		t.Fatal("the registration isn't listed from the folder it was made in")
	}
	if _, err := os.Stat(defaultHome); !os.IsNotExist(err) {
		t.Errorf("~/.evalspan was created although EVALSPAN_HOME was set: %v", err)
	}
	if _, err := os.Stat(moved); err != nil {
		t.Errorf("EVALSPAN_HOME wasn't created: %v", err)
	}

	s.env["EVALSPAN_HOME"] = other
	if got := s.list(); len(got) != 0 {
		t.Errorf("another EVALSPAN_HOME lists %v", got)
	}

	// Control: without EVALSPAN_HOME, registrations go to ~/.evalspan and
	// stay apart from the moved folder.
	delete(s.env, "EVALSPAN_HOME")
	s.register("default", replay)
	if got := s.list(); len(got) != 1 || got["default"].Name == "" {
		t.Errorf("~/.evalspan lists %v, want only default", got)
	}
	if _, err := os.Stat(defaultHome); err != nil {
		t.Errorf("~/.evalspan wasn't created: %v", err)
	}
	s.env["EVALSPAN_HOME"] = moved
	if got := s.list(); len(got) != 1 || got["moved"].Name == "" {
		t.Errorf("the moved folder lists %v, want only moved", got)
	}
}

func TestEvalspanHomeMustBeAbsolute(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	s.env["EVALSPAN_HOME"] = "relative/evalspan"
	env, res := s.runJSON(replay.registerArgs("replay")...)
	expectError(t, env, res, 2, "invalid_home")
	// Nothing was created under the working folder, and nothing ran.
	if _, err := os.Stat(filepath.Join(s.dir, "relative")); !os.IsNotExist(err) {
		t.Errorf("a relative EVALSPAN_HOME was created under the working folder: %v", err)
	}
	if n := replay.launches(); n != 0 {
		t.Errorf("the adapter was launched %d times", n)
	}

	// Control: an absolute path works and is created.
	s.env["EVALSPAN_HOME"] = filepath.Join(s.dir, "absolute")
	s.register("replay", replay)
	if _, err := os.Stat(s.env["EVALSPAN_HOME"]); err != nil {
		t.Errorf("absolute EVALSPAN_HOME wasn't created: %v", err)
	}
}

func TestFolderInsideGitRepositoryIsRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		mark func(repo string) error
	}{
		{"repository", func(repo string) error { return os.MkdirAll(filepath.Join(repo, ".git"), 0o700) }},
		{"worktree or submodule", func(repo string) error {
			return os.WriteFile(filepath.Join(repo, ".git"), []byte("gitdir: /elsewhere/.git/worktrees/w\n"), 0o600)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			replay := s.newScriptedAdapter("replay", validDescribe)
			repo := filepath.Join(s.dir, "project")
			inside := filepath.Join(repo, "tools", "evalspan")
			outside := filepath.Join(s.dir, "outside", "evalspan")
			if err := os.MkdirAll(repo, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := tc.mark(repo); err != nil {
				t.Fatal(err)
			}
			args := replay.registerArgs("replay")

			s.env["EVALSPAN_HOME"] = inside
			env, res := s.runJSON(args...)
			expectError(t, env, res, 2, "home_in_repository")
			env, res = s.runJSON("adapter", "list")
			expectError(t, env, res, 2, "home_in_repository")
			if _, err := os.Stat(inside); !os.IsNotExist(err) {
				t.Errorf("the folder was created inside the repository: %v", err)
			}
			if n := replay.launches(); n != 0 {
				t.Errorf("the adapter was launched %d times", n)
			}

			// A link from outside into the repository is refused too.
			link := filepath.Join(s.dir, "link")
			if err := os.Symlink(filepath.Join(repo, "tools"), link); err != nil {
				t.Fatal(err)
			}
			s.env["EVALSPAN_HOME"] = filepath.Join(link, "evalspan")
			env, res = s.runJSON(args...)
			expectError(t, env, res, 2, "home_in_repository")

			// Control: a folder outside the repository works.
			s.env["EVALSPAN_HOME"] = outside
			s.register("replay", replay)
		})
	}
}

func TestDefaultFolderInHomeThatIsARepositoryIsRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	delete(s.env, "EVALSPAN_HOME")
	if err := os.MkdirAll(filepath.Join(s.env["HOME"], ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	env, res := s.runJSON("adapter", "list")
	expectError(t, env, res, 2, "home_in_repository")
	if env.Error.NextAction == "" {
		t.Error("the refusal doesn't say how to move the folder")
	}

	// Control: EVALSPAN_HOME outside the repository works.
	s.env["EVALSPAN_HOME"] = filepath.Join(s.dir, "evalspan")
	if _, res := s.runJSON("adapter", "list"); res.exit != 0 {
		t.Errorf("exit %d: %s", res.exit, res.stdout)
	}
}

func TestFolderIsPrivateWhateverTheUmask(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	// The folder exists already, readable by everyone.
	if err := os.MkdirAll(s.env["EVALSPAN_HOME"], 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.env["EVALSPAN_HOME"], 0o755); err != nil {
		t.Fatal(err)
	}

	// A permissive umask would leave new files readable by everyone.
	openUmask := func(program string, args ...string) commandOutput {
		return s.runProgram("/bin/sh", append([]string{"-c", `umask 000; exec "$@"`, "sh", program}, args...)...)
	}
	if res := openUmask(evalspanBin, replay.registerArgs("replay")...); res.exit != 0 {
		t.Fatalf("register: exit %d %s", res.exit, res.stderr)
	}
	if res := openUmask(evalspanBin, "adapter", "remove", "replay"); res.exit != 0 {
		t.Fatalf("remove: exit %d %s", res.exit, res.stderr)
	}
	s.register("replay", replay)

	// Control: under the same umask, a folder and file that EvalSpan didn't
	// make are open to everyone.
	other := filepath.Join(s.dir, "other")
	if res := openUmask("/bin/mkdir", other); res.exit != 0 {
		t.Fatal(res.stderr)
	}
	if res := openUmask("/usr/bin/touch", filepath.Join(other, "file")); res.exit != 0 {
		t.Fatal(res.stderr)
	}
	for path, want := range map[string]fs.FileMode{other: 0o777, filepath.Join(other, "file"): 0o666} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("control %s has mode %o, want %o", path, info.Mode().Perm(), want)
		}
	}

	var files, dirs int
	err := filepath.WalkDir(s.env["EVALSPAN_HOME"], func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		want := fs.FileMode(0o600)
		if d.IsDir() {
			want = 0o700
			dirs++
		} else {
			files++
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has mode %o, want %o", path, info.Mode().Perm(), want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Control: the walk saw the folder and at least one file in it.
	if dirs == 0 || files == 0 {
		t.Errorf("found %d folders and %d files, want at least one of each", dirs, files)
	}
}
