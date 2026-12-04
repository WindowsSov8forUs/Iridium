package agent

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
)

// Launching an agent: a driver asks SpawnOptions for its program and puts its launch files
// through it.

// Command is the program part of the agent's argv: o.Program, or name, looked up on env's PATH (a
// `#!/usr/bin/env node` script only with node there too).
func (o SpawnOptions) Command(name string, env []string) ([]string, error) {
	program, err := LookPath(cmp.Or(o.Program, name), env)
	if err != nil {
		return nil, err
	}
	if nodeScript(program) {
		if _, err := LookPath("node", env); err != nil {
			return nil, fmt.Errorf("%s: node not found: %w", name, err)
		}
	}
	return []string{program}, nil
}

// LaunchFile writes data as the session's launch file name (a patch, an extension), beside
// SystemPromptFile: whole or not at all, and only when it changed (an agent starting meanwhile
// may be reading it). Its path.
func (o SpawnOptions) LaunchFile(name string, data []byte) (string, error) {
	if o.SystemPromptFile == "" {
		return "", errors.New("no directory for the session's launch files")
	}
	path := filepath.Join(filepath.Dir(o.SystemPromptFile), name)
	if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, data) {
		return path, nil
	}
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

// WriteSystemPrompt writes SystemPromptFile path: what the assembly layer made for the agent's
// system prompt (assemble.System), nothing else.
func WriteSystemPrompt(path string, system assemble.Injection) error {
	if k := system.Kind(); k != assemble.KindSystem {
		return fmt.Errorf("the system prompt file takes a system injection, not %q", k)
	}
	return os.WriteFile(path, []byte(system.String()), 0o600)
}

// nodeScript: path is a `#!/usr/bin/env node` script.
func nodeScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 200)
	n, _ := f.Read(b)
	first, _, _ := bytes.Cut(b[:n], []byte("\n"))
	return bytes.HasPrefix(first, []byte("#!")) && bytes.Contains(first, []byte("env node"))
}
