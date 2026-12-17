package e2e

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

func TestHomeFollowsLinksBeforeParentComponents(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	s.writeFile("project/.git", "gitdir: elsewhere\n", 0o600)
	if err := os.Mkdir(filepath.Join(s.dir, "project/sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(s.dir, "project/data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("project/sub", filepath.Join(s.dir, "inner")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inner/../data", filepath.Join(s.dir, "outer")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"outer", "inner/../data"} {
		s.env["EVALSPAN_HOME"] = s.dir + "/" + path
		env, res := s.runJSON(replay.registerArgs("replay")...)
		expectError(t, env, res, 2, "home_in_repository")
	}
	if replay.launches() != 0 {
		t.Fatal("an unsafe home allowed describe to run")
	}
	// Control: the lexically cleaned path is outside the repository.
	s.env["EVALSPAN_HOME"] = filepath.Join(s.dir, "data")
	s.register("replay", replay)
}

// The lexical form of a linked home can pass through a file. That rules out a
// repository there, so the real home is still usable.
func TestHomeWhoseLexicalPathPassesThroughAFile(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	if err := os.MkdirAll(filepath.Join(s.dir, "actual/sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("actual/sub", filepath.Join(s.dir, "link")); err != nil {
		t.Fatal(err)
	}
	// Lexically, link/../plain/evalspan is plain/evalspan, inside this file.
	s.writeFile("plain", "not a folder\n", 0o600)
	s.env["EVALSPAN_HOME"] = s.dir + "/link/../plain/evalspan"
	s.register("replay", replay)
	if _, err := os.Stat(filepath.Join(s.dir, "actual/plain/evalspan/adapters.json")); err != nil {
		t.Errorf("the registration isn't in the real home: %v", err)
	}

	// Control: a repository on the lexical path is still refused.
	if err := os.Remove(filepath.Join(s.dir, "plain")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.dir, "plain/.git"), 0o700); err != nil {
		t.Fatal(err)
	}
	env, res := s.runJSON("adapter", "list")
	expectError(t, env, res, 2, "home_in_repository")
}

func TestProjectCannotSupplyRegistrationsThroughALink(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	s.register("replay", replay)
	s.writeFile("project/.git", "gitdir: elsewhere\n", 0o600)
	registry := filepath.Join(s.env["EVALSPAN_HOME"], "adapters.json")
	projectFile := filepath.Join(s.dir, "project/adapters.json")
	if err := os.Rename(registry, projectFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(projectFile, registry); err != nil {
		t.Fatal(err)
	}
	env, res := s.runJSON("adapter", "list")
	expectError(t, env, res, 6, "registrations_unreadable")
	if replay.launches() != 1 {
		t.Fatal("list ran an adapter supplied by the project")
	}
	if err := os.Rename(projectFile, registry); err != nil {
		t.Fatal(err)
	}
	if s.list()["replay"].Describe == nil || replay.launches() != 2 {
		t.Fatal("list didn't run the adapter from the regular file")
	}
}

func TestUnverifiableHomeIsRefusedBeforeExecution(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	link := filepath.Join(s.dir, "loop")
	if err := os.Symlink("loop", link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{link, link + "/../data"} {
		s.env["EVALSPAN_HOME"] = dir
		env, res := s.runJSON(replay.registerArgs("replay")...)
		expectError(t, env, res, 6, "home_unavailable")
	}
	if replay.launches() != 0 {
		t.Fatal("an unverifiable home allowed describe to run")
	}
	s.env["EVALSPAN_HOME"] = filepath.Join(s.dir, "data")
	s.register("replay", replay)
}

func TestCorruptRegistrationsRefuseTheWholeList(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.env["PATH"] = s.dir
	program := s.writeFile("probe", "#!/bin/sh\necho started >> \"$HOME/log\"\necho '"+validDescribe+"'\n", 0o700)
	for _, data := range []string{
		`{"version":1}`,
		`{"version":1,"adapters":null}`,
		`{"version":1,"adapters":[{"name":"bad","program":"probe","args":[]}]}`,
		`{"version":1,"adapters":[{"name":"bad","program":"./probe","args":[]}]}`,
		fmt.Sprintf(`{"version":1,"adapters":[{"name":"bad","program":%q}]}`, program),
		fmt.Sprintf(`{"version":1,"adapters":[{"name":"bad","program":%q,"args":null}]}`, program),
		fmt.Sprintf(`{"version":1,"adapters":[{"name":"bad","program":%q,"args":[null]}]}`, program),
	} {
		s.writeFile("evalspan-home/adapters.json", data, 0o600)
		env, res := s.runJSON("adapter", "list")
		expectError(t, env, res, 6, "registrations_unreadable")
	}
	log := filepath.Join(s.env["HOME"], "log")
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("unexpected probe log: %v", err)
	}
	s.writeFile("evalspan-home/adapters.json", fmt.Sprintf(`{"version":1,"adapters":[{"name":"probe","program":%q,"args":[]}]}`, program), 0o600)
	if s.list()["probe"].Describe == nil {
		t.Fatal("an absolute program with an empty argument list didn't run")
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
	checkPrivateFolder(t, s.env["EVALSPAN_HOME"])
	if res := openUmask(evalspanBin, "adapter", "remove", "replay"); res.exit != 0 {
		t.Fatalf("remove: exit %d %s", res.exit, res.stderr)
	}
	checkPrivateFolder(t, s.env["EVALSPAN_HOME"])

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
}

// The home is absent at the first check. A link planted during describe
// must not redirect either the permission change or the registration.
func TestHomeReplacedByLinkBeforeCreation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	dir := s.env["EVALSPAN_HOME"]
	target := filepath.Join(s.dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	chmod(t, target, 0o755)
	program := s.writeFile("substitute", `#!/bin/sh
set -eu
ln -s "$1" "$2"
echo '`+validDescribe+`'
`, 0o700)
	env, res := s.runJSON("adapter", "register", "replay", program, target, dir)
	expectError(t, env, res, 6, "home_unavailable")
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("substituted folder changed: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(target, "adapters.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected registry in substituted folder: %v", err)
	}

	// Control: the same path without a substitution is created and used.
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	s.register("replay", s.newScriptedAdapter("replay", validDescribe))
	checkPrivateFolder(t, dir)
}

// Even a umask that removes all owner permissions must leave a usable home.
func TestNewFolderIsUsableUnderAnyUmask(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	for _, mask := range []string{"0477", "0777"} {
		dir := filepath.Join(s.dir, mask, "evalspan-home")
		s.env["EVALSPAN_HOME"] = dir
		res := s.runProgram("/bin/sh", append([]string{"-c", `umask "$0"; exec "$@"`, mask, evalspanBin}, replay.registerArgs("replay")...)...)
		if res.exit != 0 {
			t.Fatalf("register under umask %s: exit %d %s", mask, res.exit, res.stderr)
		}
		checkPrivateFolder(t, dir)
	}

	// Control: under the same umask, a folder made by mkdir can't be read.
	other := filepath.Join(s.dir, "other")
	if res := s.runProgram("/bin/sh", "-c", `umask 0477; exec /bin/mkdir "$1"`, "sh", other); res.exit != 0 {
		t.Fatal(res.stderr)
	}
	if info, err := os.Stat(other); err != nil || info.Mode().Perm()&0o400 != 0 {
		t.Fatalf("control folder: %v %v", info, err)
	}
}

func TestRegisterInWriteAndSearchOnlyFolder(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	dir := s.env["EVALSPAN_HOME"]
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	chmod(t, dir, 0o300)
	t.Cleanup(func() { chmod(t, dir, 0o700) })
	replay := s.newScriptedAdapter("replay", validDescribe)
	s.register("replay", replay)
	checkPrivateFolder(t, dir)
	if s.list()["replay"].Describe == nil || replay.launches() != 2 {
		t.Fatal("the saved registration didn't list and run")
	}
}

func checkPrivateFolder(t *testing.T, dir string) {
	t.Helper()
	var files, dirs int
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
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

// Another account that can change EvalSpan's folder or its registry could
// choose the program EvalSpan runs, so every adapter command refuses both.
func TestHomeOthersCanChangeIsRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		dirMode, regMode fs.FileMode
		item             string // what the repair command targets
	}{
		{"registry writable by the group", 0o700, 0o620, "adapters.json"},
		{"folder writable by others", 0o702, 0o600, "evalspan-home"},
		{"folder without owner search permission", 0o602, 0o600, "evalspan-home"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			replay := s.newScriptedAdapter("replay", validDescribe)
			other := s.newScriptedAdapter("other", validDescribe)
			s.register("replay", replay)
			dir := s.env["EVALSPAN_HOME"]
			registry := filepath.Join(dir, "adapters.json")
			chmod(t, registry, tc.regMode)
			before := readBytes(t, registry)
			chmod(t, dir, tc.dirMode)
			launched := replay.launches()

			for _, args := range [][]string{
				{"adapter", "list"},
				other.registerArgs("other"),
				{"adapter", "remove", "replay"},
			} {
				env, res := s.runJSON(args...)
				expectError(t, env, res, 2, "home_writable_by_others")
				repair, _, _ := strings.Cut(env.Error.NextAction, "\n")
				if !strings.Contains(repair, "chmod go-w ") || !strings.HasSuffix(strings.TrimSuffix(repair, "'"), "/"+tc.item) {
					t.Errorf("%v: expected a repair for %s, got %q", args, tc.item, repair)
				}
			}
			if n := replay.launches(); n != launched {
				t.Errorf("the registered adapter was launched %d more times", n-launched)
			}
			if n := other.launches(); n != 0 {
				t.Errorf("the adapter being registered was launched %d times", n)
			}
			// The plain refusal says how to fix it.
			res := s.run("adapter", "list")
			if res.exit != 2 {
				t.Errorf("plain refusal: exit %d, want 2", res.exit)
			}
			for _, guidance := range []string{"chmod go-w ", "EVALSPAN_HOME", "inspect adapters.json", "trusted source"} {
				if !strings.Contains(res.stderr, guidance) {
					t.Errorf("plain refusal lacks %q: %s", guidance, res.stderr)
				}
			}
			if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != tc.dirMode {
				t.Errorf("the refused folder's mode changed: %v %v", info, err)
			}

			// Control: the same registry at 0600 in a 0700 folder lists, runs,
			// registers and removes.
			chmod(t, dir, 0o700)
			if got := readBytes(t, registry); string(got) != string(before) {
				t.Errorf("refused commands changed adapters.json:\n%s", got)
			}
			chmod(t, registry, 0o600)
			if s.list()["replay"].Describe == nil || replay.launches() != launched+1 {
				t.Errorf("the private registry didn't list and run: %d launches", replay.launches())
			}
			s.register("other", other)
			if env, res := s.runJSON("adapter", "remove", "replay"); res.exit != 0 || !env.OK {
				t.Errorf("remove: exit %d %s", res.exit, res.stdout)
			}
			if got := s.list(); len(got) != 1 || got["other"].Name == "" {
				t.Errorf("after register and remove the list is %v, want only other", got)
			}
		})
	}
}

// A registry EvalSpan can't even open is still refused for who can change
// it, not reported as unreadable.
func TestUnopenableRegistryOthersCanChangeIsRefused(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can open a file whatever its mode")
	}
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	s.register("replay", replay)
	registry := filepath.Join(s.env["EVALSPAN_HOME"], "adapters.json")
	chmod(t, registry, 0o020)
	env, res := s.runJSON("adapter", "list")
	expectError(t, env, res, 2, "home_writable_by_others")

	// Control: unopenable but writable by no one else is a plain read failure.
	chmod(t, registry, 0o000)
	env, res = s.runJSON("adapter", "list")
	expectError(t, env, res, 6, "registrations_unreadable")
	if replay.launches() != 1 {
		t.Errorf("the adapter was launched %d times, want only by register", replay.launches())
	}
}

// A folder or registry others can only read is harmless. Writing tightens
// the folder.
func TestHomeOthersCanOnlyReadIsAccepted(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	s.register("replay", replay)
	dir := s.env["EVALSPAN_HOME"]
	chmod(t, filepath.Join(dir, "adapters.json"), 0o644)
	chmod(t, dir, 0o755)
	if s.list()["replay"].Describe == nil || replay.launches() != 2 {
		t.Fatalf("a readable registry didn't list and run: %d launches", replay.launches())
	}
	// Control: list, which writes nothing, leaves the folder as it was.
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("list changed the folder: %v %v", info, err)
	}
	s.register("second", replay)
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("register didn't tighten the folder: %v %v", info, err)
	}
}

// Root is another account too, unless EvalSpan runs as root, so this needs
// root to hand a file to someone else.
func TestHomeOwnedByAnotherUserIsRefused(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 {
		t.Skip("only root can give a file to another user")
	}
	const nobody = 65534
	for _, item := range []string{"adapters.json", "folder"} {
		t.Run(item, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			replay := s.newScriptedAdapter("replay", validDescribe)
			s.register("replay", replay)
			dir := s.env["EVALSPAN_HOME"]
			target := dir
			if item == "adapters.json" {
				target = filepath.Join(dir, "adapters.json")
			}
			if err := os.Chown(target, nobody, nobody); err != nil {
				t.Fatal(err)
			}
			env, res := s.runJSON("adapter", "list")
			expectError(t, env, res, 2, "home_writable_by_others")
			if replay.launches() != 1 {
				t.Error("an adapter registered in a file another user owns was launched")
			}
			// Control: given back, it lists and runs.
			if err := os.Chown(target, 0, 0); err != nil {
				t.Fatal(err)
			}
			if s.list()["replay"].Describe == nil || replay.launches() != 2 {
				t.Error("the registry didn't list once it was root's again")
			}
		})
	}
}

func chmod(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
