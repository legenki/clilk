package main

import (
	"os"

	"github.com/legenki/clilk/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
