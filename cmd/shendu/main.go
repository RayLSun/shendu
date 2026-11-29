package main

import (
	"os"

	"github.com/RayLSun/shendu/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
