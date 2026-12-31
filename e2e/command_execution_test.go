package e2e

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandCheckOutputDrain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, held string
		live       bool
	}{
		{"both streams close", "", false},
		{"stdout stays open", "stdout", false},
		{"stderr stays open", "stderr", false},
		{"drain failure and live process group", "stdout", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, plan := workspaceSetup(t)
			var script string
			if tc.live {
				release := filepath.Join(s.dir, "release")
				releaseSurvivor(t, release)
				script = survivorScript(filepath.Join(s.dir, "ready"), release)
			}
			s.writeFile("evals/verify.sh", script+`printf 'verified'
printf 'diagnostic' >&2
python3 - "$1" <<'PY'
import subprocess, sys
if sys.argv[1]:
    subprocess.Popen([sys.executable, '-c', '''
import os, signal, time
signal.alarm(20)
while os.path.isdir(os.environ['HOME']):
    time.sleep(0.02)
'''], start_new_session=True,
        stdout=None if sys.argv[1] == 'stdout' else subprocess.DEVNULL,
        stderr=None if sys.argv[1] == 'stderr' else subprocess.DEVNULL)
PY
`, 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"runs":2,`, `{"name":"verify","type":"command","overlay":["verify.sh"],"argv":["/bin/bash","verify.sh","`+tc.held+`"]}`))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			res := s.runAnswering("y\n", "--json", "1", "run", plan)
			if tc.held == "" {
				r := decodeResult(t, res.stdout)
				if res.exit != 0 || replay.runs() != 2 {
					t.Fatalf("clean drain: exit %d, runs %d: %s", res.exit, replay.runs(), res.stdout)
				}
				for _, trial := range r.Evaluations[0].Trials {
					f := findingByName(t, trial, "verify")
					if f.Outcome != "passed" || !strings.Contains(f.Seen, "stdout: verified") || !strings.Contains(f.Seen, "stderr: diagnostic") {
						t.Errorf("complete output: %+v", f)
					}
				}
				return
			}
			env := parseEnvelope(t, res.commandOutput)
			if tc.live {
				expectError(t, env, res.commandOutput, 3, "batch_paused")
			} else {
				expectError(t, env, res.commandOutput, 6, "batch_unwritable")
			}
			if !strings.Contains(env.Error.Message, tc.held) || !strings.Contains(env.Error.Message, "timeout") || replay.runs() != 1 {
				t.Errorf("drain failure: %s, runs %d", env.Error.Message, replay.runs())
			}
		})
	}
}

func TestCommandCheckSignalIsNotAnExitCode(t *testing.T) {
	t.Parallel()
	s, _, plan := workspaceSetup(t)
	s.writeSuite("evals/geo.json", suiteWith("", `
		{"name":"signal","type":"command","argv":["/bin/sh","-c","echo started; kill -TERM $$"]},
		{"name":"exit","type":"command","argv":["/bin/sh","-c","echo started; exit 143"]}`))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	res := s.runAnswering("y\n", "--json", "1", "run", plan)
	var data struct {
		Evaluations []struct {
			Trials []struct {
				Findings []commandRunFinding `json:"findings"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, parseEnvelope(t, res.commandOutput), &data)
	if res.exit != 4 || len(data.Evaluations) != 1 || len(data.Evaluations[0].Trials) != 1 {
		t.Fatalf("want one failed and incomplete trial, got exit %d: %s", res.exit, res.stdout)
	}
	byName := map[string]commandRunFinding{}
	for _, f := range data.Evaluations[0].Trials[0].Findings {
		if f.Command == nil || f.Command.TimedOut || f.Command.LaunchError != "" || !strings.Contains(f.Seen, "stdout: started") {
			t.Fatalf("missing evidence from started command: %+v", f)
		}
		byName[f.Check] = f
	}
	if f := byName["signal"]; f.Outcome != "grader error" || f.Command.ExitCode != nil || !strings.Contains(f.Reason, "signal") {
		t.Errorf("signal should be a grader error without an exit code: %+v", f)
	}
	if f := byName["exit"]; f.Outcome != "failed" || f.Command.ExitCode == nil || *f.Command.ExitCode != 143 {
		t.Errorf("explicit exit 143 should fail the check: %+v", f)
	}
}

func TestCommandCheckPreservesWorkspacePermissions(t *testing.T) {
	t.Parallel()
	s, replay, plan := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("done"), nil)
	s.writeFile("evals/setup.sh", `set -e
mkdir bin
printf '#!/bin/sh\nchmod 000 bin && echo ran\n' > bin/tool
cp bin/tool bin/source
chmod 0555 bin/tool
chmod 0640 bin/source
chmod 0500 bin
`, 0o600)
	s.writeFile("evals/verify.py", `import os, stat, sys
for path in ['..', '.', 'bin/tool', 'bin/source']:
    print('%s:%o' % (path, stat.S_IMODE(os.stat(path).st_mode)))
mode = os.stat(sys.argv[1]).st_mode
if mode & stat.S_IWUSR or not mode & stat.S_IXUSR:
    sys.exit(1)
sys.stdout.flush()
os.execl(sys.argv[1], sys.argv[1])
`, 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"setup":"setup.sh",`, `
		{"name":"tool","type":"command","overlay":["verify.py"],"argv":["python3","verify.py","bin/tool"]},
		{"name":"source","type":"command","overlay":["verify.py"],"argv":["python3","verify.py","bin/source"]}`))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	r, res := runConfirmed(t, s, plan)
	trial := r.onlyTrial(t)
	expectAbsent(t, readWorkspaceRecord(t, record).Workspace)
	tool := findingByName(t, trial, "tool")
	source := findingByName(t, trial, "source")
	if res.exit != 1 || tool.Outcome != "passed" || !strings.Contains(tool.Seen, "..:700\n.:700\nbin/tool:555\nbin/source:640\nran") {
		t.Errorf("private scratch with read-only executable: exit %d, %+v", res.exit, tool)
	}
	if source.Outcome != "failed" || !strings.Contains(source.Seen, "bin/source:640") || strings.Contains(source.Seen, "ran") {
		t.Errorf("writable, non-executable control: %+v", source)
	}
}
