package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
	if _, err := l.s.gate().SetType(botID, api.TypeComputer); err != nil {
		t.Fatal(err)
	}
	own := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hello"})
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
	// An agent sees the host, but not an unclaimed Computer.
	if _, out, errs, exit := run(tok, "api", "GET", "internal/apps", "--pick", "apps.id,apps.online"); exit != 0 || strings.Contains(out, botID) || !strings.Contains(out, api.HostID) {
		t.Errorf("apps from there: %d %q %q", exit, out, errs)
	}
	if _, _, errs, exit := run(tok, "run", "--", "id"); exit != 1 || !strings.Contains(errs, "runs on the host") {
		t.Errorf("run from there: %d %q", exit, errs)
	}
	// ir sh and ir cp from there (kumo, 2026-12-03): ir api's shell and files/copy, short.
	if _, out, errs, exit := run(tok, "sh", atHost(l.work), "--", "echo", "sh-$((40+2))", "&&", "pwd"); exit != 0 || !strings.Contains(out, "sh-42") || !strings.Contains(out, l.work) {
		t.Errorf("ir sh host from there: %d %q %q", exit, out, errs)
	}
	if _, _, errs, exit := run(tok, "sh", atRef(""), "--", "exit", "3"); exit != 3 {
		t.Errorf("ir sh's exit code: %d %q", exit, errs)
	}
	if err := os.WriteFile(filepath.Join(l.work, "a.txt"), []byte("copied"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A path with no place: not whole, said as at its own computer.
	if _, _, errs, exit := run(tok, "cp", filepath.Join(l.work, "a.txt"), filepath.Join(l.work, "b.txt")); exit == 0 || !strings.Contains(errs, "as /@ir/"+atRef("pc")+"/<path>") {
		t.Errorf("ir cp from there, no prefix: at its own computer, not here: %d %q", exit, errs)
	}
	if _, out, errs, exit := run(tok, "cp", atHost(filepath.Join(l.work, "a.txt")), atHost(filepath.Join(l.work, "b.txt"))); exit != 0 {
		t.Errorf("ir cp from there: %d %q %q", exit, out, errs)
	} else if b, _ := os.ReadFile(filepath.Join(l.work, "b.txt")); string(b) != "copied" {
		t.Errorf("ir cp from there wrote %q", b)
	}
	// files/copy on HTTP is an agent's at another computer alone: not a Bot's own TOKEN.
	if code := l.do(b.Token, "POST", "/v1/internal/files/copy", map[string]any{"from": "a", "to": "b"}, nil); code != http.StatusForbidden {
		t.Errorf("files/copy with the Bot's TOKEN: %d", code)
	}
	if _, out, errs, exit := run(tok, "--help"); exit != 0 || !strings.Contains(out, "ir api") || !strings.Contains(out, "ir sh ") || !strings.Contains(out, "ir cp ") || strings.Contains(out, "ir run [") {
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
	if _, err := l.s.gate().SetType(botID, api.TypeComputer); err != nil {
		t.Fatal(err)
	}
	if code, out, errs, exit := run(tok, "api", "channel.list"); code != 200 || exit != 0 || !strings.Contains(out, own[:8]) {
		t.Fatalf("an agent's ir at the computer: %d %d %q %q", code, exit, out, errs)
	}
	for _, path := range []string{"/v1/internal/exec"} {
		// The dsh plugin asks whether its TOKEN is refused (401 only) by a plain GET (422 here: not
		// a WebSocket).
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
