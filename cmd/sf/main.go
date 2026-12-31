// Command sf is a command-line client for Sketchfab.
package main

import (
	"os"

	"github.com/haturatu/sketchfab-cli/internal/cli"
)

func main() { os.Exit(cli.Main()) }
