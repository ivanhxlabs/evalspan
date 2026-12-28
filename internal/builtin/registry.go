package builtin

import (
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/pi"
)

func All() []harness.Spec {
	return []harness.Spec{claudecode.Spec, pi.Spec, codexcli.Spec}
}

func Lookup(name string) (harness.Spec, bool) {
	for _, spec := range All() {
		if spec.Name == name {
			return spec, true
		}
	}
	return harness.Spec{}, false
}
