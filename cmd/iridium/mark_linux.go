package main

import (
	"log"

	"github.com/kumoSleeping/iridium/internal/platform"
)

func markStarted(l platform.Launcher) bool {
	if _, ok := l.(*platform.Detached); !ok {
		return false
	}
	if err := platform.MarkStarted(); err != nil {
		log.Printf("server: a process no one is known for cannot act in person here: %v", err)
		return false
	}
	return true
}
