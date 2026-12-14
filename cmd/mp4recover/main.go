package main

import (
	"os"

	"github.com/deepch/mp4-recovery-tools/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
