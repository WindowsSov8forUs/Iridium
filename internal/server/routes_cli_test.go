package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cli"
	"github.com/kumoSleeping/iridium/internal/config"
)

// ir at another machine (docs/exec.md "远端的 ir"): its session's TOKEN makes it that machine's
// Bot, for that session; the session commands run, the Iridium's own machine's are refused.
func TestCLIAtMachine(t *testing.T) {
	t.Parallel()
	const tok = "irs_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	var botID string
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.tokenFor = func(got string) (string, string, bool) { return botID, "remote-session", got == tok && botID != "" }
		s.CLI = func(args []string, stdout, stderr io.Writer, hc *http.Client, machine, session, cwd string) int {
			return cli.RunAt(args, stdout, stderr, hc, cli.At{Machine: machine, Session: session, Cwd: cwd})
		}
	})
	var b api.Token
	b = l.newApp("pc")
	botID = b.App.ID
	own := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "hello"})
	l.waitReply("socket", own, "ok: hello")

	run := func(token string, args ...string) (int, string, string, int) {
		t.Helper()
		body, _ := json.Marshal(api.CLIRun{Args: args, Cwd: "/x"})
		req, _ := http.NewRequest("POST", l.base+"/v1/internal/cli", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := l.web.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out, errs strings.Builder
		exit := -1
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			var o api.CLIOutput
			json.Unmarshal(sc.Bytes(), &o)
			out.WriteString(o.Out)
			errs.WriteString(o.Err)
			if o.Exit != nil {
				exit = *o.Exit
			}
		}
		return resp.StatusCode, out.String(), errs.String(), exit
	}

	if code, out, errs, exit := run(tok, "api", "channel.list"); code != 200 || exit != 0 || !strings.Contains(out, own[:8]) {
		t.Fatalf("channel.list: %d %d %q %q", code, exit, out, errs)
	}
	// As an agent at the host (kumo, 2026-11-18): the apps, and a command line at the host.
	if _, out, errs, exit := run(tok, "api", "GET", "internal/apps", "--pick", "apps.id,apps.online"); exit != 0 || !strings.Contains(out, botID) || !strings.Contains(out, "false") {
		t.Errorf("apps from there: %d %q %q", exit, out, errs)
	}
	if _, out, errs, exit := run(tok, "api", "POST", "internal/machines/host/shell", "line=echo from-$((40+2))", "cwd="+l.work, "--wait"); exit != 0 || !strings.Contains(out, "from-42") {
		t.Errorf("a command line at the host from there: %d %q %q", exit, out, errs)
	}
	if _, _, errs, exit := run(tok, "run", "--", "id"); exit != 1 || !strings.Contains(errs, "runs on the host") {
		t.Errorf("run from there: %d %q", exit, errs)
	}
	if _, _, errs, exit := run(tok, "api", "POST", "internal/files/copy", "from=a", "to=b"); exit != 1 || errs == "" {
		t.Errorf("copy from there: %d %q", exit, errs)
	}
	if _, out, errs, exit := run(tok, "--help"); exit != 0 || !strings.Contains(out, "ir api") || strings.Contains(out, "ir run [") {
		t.Errorf("help there: %d %q %q", exit, out, errs)
	}
	// Not with a channel's own TOKEN, nor a session TOKEN no session has.
	if code, _, _, _ := run(b.Token, "api", "channel.list"); code != http.StatusForbidden {
		t.Errorf("/v1/internal/cli with the Bot's TOKEN: %d", code)
	}
	if code, _, _, _ := run("irs_BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB", "api", "channel.list"); code != http.StatusUnauthorized {
		t.Errorf("an unknown session TOKEN: %d", code)
	}
	// A computer (its executor has connected): its own TOKEN connects its executor and nothing
	// more; its sessions' TOKENs (an agent's ir there, a shell its agent runs) work as before.
	if err := l.s.st.SetMachine(botID, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if code, out, errs, exit := run(tok, "api", "channel.list"); code != 200 || exit != 0 || !strings.Contains(out, own[:8]) {
		t.Fatalf("an agent's ir at the computer: %d %d %q %q", code, exit, out, errs)
	}
	for _, path := range []string{"/v1/internal/exec", "/api/exec"} {
		// The dsh plugin asks whether its TOKEN is refused (401 only) by a plain GET (422 here: not
		// a WebSocket); an older one at /api/exec.
		if code := l.do(b.Token, "GET", path, nil, nil); code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusNotFound {
			t.Errorf("GET %s with the computer's TOKEN: %d", path, code)

		}
	}
	for _, path := range []string{"/v1/internal/me", "/v1/internal/apps"} {
		if code := l.do(b.Token, "GET", path, nil, nil); code != http.StatusForbidden {
			t.Errorf("GET %s with the computer's TOKEN: %d", path, code)
		}
	}
	if code := l.do(b.Token, "POST", "/v1/channel.list", map[string]any{}, nil); code != http.StatusForbidden {
		t.Errorf("Satori with the computer's TOKEN: %d", code)
	}
	// Its Bot revoked: its sessions' TOKENs go with it.
	l.want(200, "socket", "DELETE", "/v1/internal/apps/"+botID, nil, nil)
	if code, _, _, _ := run(tok, "api", "channel.list"); code != http.StatusUnauthorized {
		t.Errorf("after the Bot is revoked: %d", code)
	}
}
