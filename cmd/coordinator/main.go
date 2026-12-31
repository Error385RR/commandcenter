package main

import (
	"commandcenter/internal/coordinatorapp"
	"os"
)

func main() { coordinatorapp.Run(os.Args[1:]) }
