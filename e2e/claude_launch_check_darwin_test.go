package e2e

import "testing"

func TestBrokenLaunchSettingsThatOnlyMacOSCanProduceBlockTheTrial(t *testing.T) {
	t.Parallel()
	runBrokenSettings(t, []brokenSetting{
		{name: "local listeners can be reached", filter: `s["sandbox"]["network"]["allowLocalBinding"] = True`, problem: "reached a local listener"},
		{name: "local listeners can be reached, but no probe can run", filter: `s["sandbox"]["network"]["allowLocalBinding"] = True; s["sandbox"]["filesystem"]["denyRead"] += ["/usr/bin/curl", "/usr/lib/zsh"]`, problem: "reaching a local listener wasn't tested"},
		{name: "the sandbox can't start", filter: `pass`, wrap: []string{"/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)"}, problem: "marker didn't come back"},
		{name: "nothing changed (control)", filter: `pass`},
	})
}
