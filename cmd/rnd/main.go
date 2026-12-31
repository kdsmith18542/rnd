// Command rnd is the R&D workbench: research CLI + MCP server for coding
// agents, plus a local GUI where cloud models act as R&D analysts.
package main

import (
	"os"

	"github.com/kdsmith18542/rnd/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
