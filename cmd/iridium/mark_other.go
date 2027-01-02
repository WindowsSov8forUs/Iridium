//go:build !linux

package main

import "github.com/kumoSleeping/iridium/internal/platform"

func markStarted(platform.Launcher) bool { return false }
