package main

import (
	"os"

	"github.com/ivanhxlabs/evalspan/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], cli.OSEnv()))
}
