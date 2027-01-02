//go:build !linux

// Package webterm is Linux's alone (webterm_linux.go).
package webterm

import (
	"errors"
	"os"
)

const Arg = "--web-terminals"

func Open(string) error          { return errors.ErrUnsupported }
func Keep(env []string) []string { return env }
func Start([]string, []string, string, *os.File) (int, func() (int, int, error), error) {
	return 0, nil, errors.ErrUnsupported
}
func Main() int { return 1 }
