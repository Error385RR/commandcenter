// Command agent runs on a managed device.
//
//	agent -join <string> -id laptop   # once
//	agent                             # afterwards
package main

import (
	"commandcenter/internal/agentapp"
	"log"
	"os"
)

func main() {
	if err := agentapp.Run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
