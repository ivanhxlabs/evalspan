// Command evalspan runs a maintainer's cases for skills and agents through
// the harnesses they already use, then shows what happened and what the
// evidence supports.
package main

import (
	"os"

	"github.com/ivanhxlabs/evalspan/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], cli.OSEnv()))
}
