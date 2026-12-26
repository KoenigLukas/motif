// Command motif-node is the motif speaker node agent.
package main

import (
	"os"

	"github.com/KoenigLukas/motif/node-agent/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
