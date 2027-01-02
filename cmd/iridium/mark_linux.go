package main

import (
	"log"
	"os"

	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/webterm"
)

func markStarted(l platform.Launcher) bool {
	if _, ok := l.(*platform.Detached); !ok {
		return false
	}
	// First, while this process may still give their mark (package webterm).
	if exe, err := os.Executable(); err != nil {
		log.Printf("server: no starter for web terminals: what leaves one cannot act here: %v", err)
	} else if err := webterm.Open(exe); err != nil {
		log.Printf("server: no starter for web terminals: what leaves one cannot act here: %v", err)
	}
	if err := platform.MarkStarted(); err != nil {
		log.Printf("server: a process no one is known for cannot act in person here: %v", err)
		return false
	}
	return true
}
