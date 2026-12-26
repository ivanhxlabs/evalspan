package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestPiModelCheckSurvivorPausesBatch(t *testing.T) {
	if plan := os.Getenv("EVALSPAN_TEST_RESTRICT_KILL"); plan != "" {
		runtime.LockOSThread()
		filter := [...]unix.SockFilter{
			{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
			{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_KILL, Jf: 1},
			{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ESRCH)},
			{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
		}
		prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&prog))); errno != 0 { //nolint:gosec // G103: the kernel copies the fixed filter during this syscall in the disposable CLI wrapper.
			t.Fatal(errno)
		}
		t.Fatal(unix.Exec(evalspanBin, []string{evalspanBin, "--json", "1", "run", plan}, os.Environ()))
	}
	t.Parallel()
	for _, name := range []string{"surviving helper", "ordinary failure continues"} {
		t.Run(name, func(t *testing.T) {
			s, bin, plan := offlinePi(t, piOfflineAuth, `if [ ! -e "$log/previewed" ]; then
  touch "$log/previewed"
elif [ ! -e "$log/failed" ]; then
  echo "$HOME/.pi/agent/auth.json" > "$log/failed"
  rm "$HOME/.pi/agent/auth.json"
  mkdir "$HOME/.pi/agent/auth.json"
  sleep 2 >/dev/null &
  exit 1
fi
`+piOfflineModels, piOfflineStream)
			s.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "runs": 2,`, 1))
			wantAuth, wantPrompts := 3, 1
			if name == "surviving helper" {
				wrapper, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				s.env["EVALSPAN_BIN"] = evalspanBin
				s.env["EVALSPAN_SCRIPTED_ADAPTER"] = scriptedAdapterBin
				s.env["EVALSPAN_FAKE_MODEL"] = fakeModelBin
				s.env["EVALSPAN_TEST_RESTRICT_KILL"] = plan
				res := s.answerProgram("y\n", nil, wrapper, "-test.run=^TestPiModelCheckSurvivorPausesBatch$")
				env := parseEnvelope(t, res.commandOutput)
				expectError(t, env, res.commandOutput, 3, "batch_paused")
				if !strings.Contains(env.Error.Message, readTrimmed(t, filepath.Join(bin, "failed"))) {
					t.Errorf("missing cleanup location in paused batch: %s", env.Error.Message)
				}
				wantAuth, wantPrompts = 2, 0
			} else {
				res := s.runAnswering("y\n", "--json", "1", "run", plan)
				trials := decodeResult(t, res.stdout).Evaluations[0].Trials
				if res.exit != 3 || len(trials) != 2 || trials[0].Status != "setup error" || trials[1].Status != "completed" {
					t.Fatalf("exit %d, trials %+v", res.exit, trials)
				}
			}
			calls, err := os.ReadFile(filepath.Join(bin, "calls"))
			if err != nil || strings.Count(string(calls), "auth env=") != wantAuth || strings.Count(string(calls), "list env=") != wantAuth || strings.Count(string(calls), "prompt env=") != wantPrompts {
				t.Fatalf("unexpected Pi launches: %q, %v", calls, err)
			}
		})
	}
}
