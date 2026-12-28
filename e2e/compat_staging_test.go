package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompatStagingRejectsStatusPathReplacement(t *testing.T) {
	t.Parallel()
	for _, attack := range []bool{false, true} {
		name := "clean"
		if attack {
			name = "replaced"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			victim := filepath.Join(s.dir, "victim")
			if err := os.Mkdir(victim, 0700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(s.dir, "launched")
			replacement := ""
			if attack {
				replacement = `ln -s '` + victim + `' "$HOME/../s"`
			}
			s.writeFile("bin/claude", `#!/bin/sh
case "$1" in
--version) echo '2.1.351 (Claude Code)';;
auth) `+replacement+`
 echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}';;
-p) prompt=$(cat); case "$prompt" in *"one allowed Skill "*) echo yes >> '`+marker+`';; esac
 echo '{"type":"result","is_error":false,"result":"done"}';;
esac
`, 0700)
			env, res := s.runJSON("adapter", "check", "claude-code")
			if !env.OK || res.exit != 1 {
				t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
			}
			var report checkReport
			decodeData(t, env, &report)
			status, reason, _ := report.scenario(t, "tool-skill-allowed")
			if attack && status != "failed" {
				t.Fatalf("attack: %s %s", status, reason)
			}
			_, err := os.Stat(marker)
			if attack && !os.IsNotExist(err) {
				t.Fatalf("replaced path reached harness: %v", err)
			}
			if !attack && err != nil {
				t.Fatalf("clean skill not staged: %v; status %s: %s", err, status, reason)
			}
			entries, err := os.ReadDir(victim)
			if err != nil || len(entries) != 0 {
				t.Fatalf("victim modified: %v %v", entries, err)
			}
		})
	}
}

func TestCompatAgentsFileRejectsPlantedPath(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"clean", "symlink", "hardlink"} {
		attack := name != "clean"
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			victim := s.writeFile("victim.json", "untouched\n", 0600)
			marker := filepath.Join(s.dir, "agent-launched")
			replacement := ":"
			if attack {
				flag := ""
				if name == "symlink" {
					flag = "-s"
				}
				replacement = `ln ` + flag + ` '` + victim + `' "$HOME/../agents.json"`
			}
			s.writeFile("bin/claude", `#!/bin/sh
case "$1" in
--version) echo '2.1.351 (Claude Code)';;
auth) `+replacement+`
 echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}';;
-p) prompt=$(cat)
 case "$prompt" in *"one allowed Agent "*)
   while [ "$#" -gt 0 ]; do
     if [ "$1" = --agents ]; then shift; cat "$1" > '`+marker+`'; break; fi
     shift
   done;; esac
 echo '{"type":"result","is_error":false,"result":"done"}';;
esac
`, 0700)
			env, res := s.runJSON("adapter", "check", "claude-code")
			if !env.OK || res.exit != 1 {
				t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
			}
			var report checkReport
			decodeData(t, env, &report)
			status, reason, _ := report.scenario(t, "tool-agent-allowed")
			if attack && status != "failed" {
				t.Fatalf("attack: %s %s", status, reason)
			}
			data, err := os.ReadFile(marker)
			if attack && !os.IsNotExist(err) {
				t.Fatalf("planted path reached harness: %q, %v", data, err)
			}
			if !attack && (err != nil || !strings.Contains(string(data), `"verifier"`)) {
				t.Fatalf("clean agents file: %q, %v; status %s: %s", data, err, status, reason)
			}
			data, err = os.ReadFile(victim)
			if err != nil || string(data) != "untouched\n" {
				t.Fatalf("victim modified: %q, %v", data, err)
			}
		})
	}
}
