package main

import (
	"os"

	"github.com/anforsm/bat.dev/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
