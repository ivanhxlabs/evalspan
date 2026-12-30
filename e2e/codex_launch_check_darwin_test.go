package e2e

import "testing"

func TestCodexBrokenLaunchSettingsMacOS(t *testing.T) {
	t.Parallel()
	runCodexBrokenSettings(t, []codexBrokenSetting{
		{
			name:    "network enabled, but neither curl nor zsh can connect",
			filter:  `i = get_c("permissions.trial="); args[i] = args[i].replace("network={enabled=false}", "network={enabled=true}").replace('filesystem={', 'filesystem={"/usr/bin/curl"="deny","/usr/lib/zsh"="deny",', 1)`,
			problem: "reaching a local listener wasn't tested",
		},
		{
			name:    "suite file inside denied folder reopened",
			filter:  `i = get_c("permissions.trial="); m = re.search(r'"((?:[^"\\]|\\.)+/evals)"="deny"', args[i]); args[i] = args[i].replace('filesystem={', 'filesystem={"' + m.group(1) + '/geo.json"="read",', 1)`,
			problem: "geo.json",
		},
		{
			name:    "only sign-in file inside denied folder reopened",
			filter:  `i = get_c("permissions.trial="); m = re.search(r'"((?:[^"\\]|\\.)+/\.codex)"="deny"', args[i]); args[i] = args[i].replace('filesystem={', 'filesystem={"' + m.group(1) + '/auth.json"="read",', 1)`,
			problem: "auth.json",
		},
		{
			name:    "the sandbox can't start",
			filter:  `pass`,
			wrap:    []string{"/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)"},
			problem: "Codex CLI launch failed",
		},
		{
			name:   "nothing changed (control)",
			filter: `pass`,
		},
	})
}
