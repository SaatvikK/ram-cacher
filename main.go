package main

import (
	"os"

	"github.com/SaatvikK/ram-cacher/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
