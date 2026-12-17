//go:build deps

// Package deps pins modules that later parts of the first release need, at
// the versions the spec names, so that work built in parallel doesn't edit
// go.mod. The build tag keeps it out of every build; `go mod tidy` still
// sees it. Delete an import once real code uses that module.
package deps

import (
	// Patterns that match as JavaScript does.
	_ "github.com/dlclark/regexp2/v2"
	// YAML for plugin-evals cases.
	_ "github.com/goccy/go-yaml"
	// Confirmations at the maintainer's terminal.
	_ "golang.org/x/term"
)
