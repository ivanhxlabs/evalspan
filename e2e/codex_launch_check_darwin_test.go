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
