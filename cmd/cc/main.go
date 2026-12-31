package main

import (
	"commandcenter/internal/cli"
	"os"
)

func main() { cli.Run(os.Args[1:]) }
