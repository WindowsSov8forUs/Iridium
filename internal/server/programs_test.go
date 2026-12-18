package server

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/installer"
)

func TestProgramJobs(t *testing.T) {
	t.Parallel()
	l := start(t)
	e := installer.New(t.TempDir(), []string{"PATH="})
	e.Run = func(context.Context, string, ...string) (string, error) { return "1.2.3", nil }
	release := make(chan struct{})
	defer close(release)
	e.Fetch = func(ctx context.Context, _ string) (io.ReadCloser, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return io.NopCloser(strings.NewReader(`{"version":"2.0.0"}`)), nil
		}
	}
	l.s.programs.engine = e
	path := "/v1/internal/harness"
	req := programRequest{Agent: api.AgentClaude, Action: "check"}
	l.want(400, "web", "POST", path, programRequest{Agent: req.Agent, Action: "exec"}, nil)
	for _, bad := range []programRequest{
		{Agent: api.AgentClaude, Action: "addon-install", Addon: "usage"},
		{Agent: api.AgentPi, Action: "addon-install", Addon: "other"},
		{Agent: api.AgentDsh, Action: "addon-remove"},
		{Agent: api.AgentPi, Action: "uninstall", Addon: "usage"},
	} {
		l.want(400, "web", "POST", path, bad, nil)
	}
	l.want(202, "web", "POST", path, req, nil)
	l.want(409, "web", "POST", path, req, nil)
	// A foreground request must not wait on the registry.
	var rows []programState
	l.want(200, "web", "GET", path, nil, &rows)
	if len(rows) == 0 {
		t.Fatal("no program rows")
	}
	l.s.programs.mu.Lock()
	running := l.s.programs.rows[req.Agent].Running
	l.s.programs.mu.Unlock()
	if running != "check" {
		t.Fatal(running)
	}
	select {
	case release <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("check did not reach fake registry")
	}
}
