package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// ir cmd and ir ps: what they ask of terms/run (the shell, the place, the line, --wait), what they
// print of its answer, and their usage when misused.
func TestCmdPs(t *testing.T) {
	var got []api.TermRun
	status, body := 200, `{"text":"Volume in drive C","exit":3}`
	answer := func(st int, b string) { status, body = st, b }
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var req api.TermRun
		if r.URL.Path != "/v1/internal/terms/run" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Errorf("asked %s %s", r.Method, r.URL)
		}
		got = append(got, req)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	run := func(args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		code := RunAt(args, &out, &errs, hc, At{Machine: "m", Session: "s"})
		return code, out.String(), errs.String()
	}
	for _, c := range []struct {
		args []string
		want api.TermRun
	}{
		{[]string{"cmd", "win", "--", "dir", "/b"}, api.TermRun{Computer: "win", Line: "dir /b", With: "cmd"}},
		{[]string{"ps", "win:C:\\Users", "Get-ChildItem", "-Force"}, api.TermRun{Computer: "win", Cwd: `C:\Users`, Line: "Get-ChildItem -Force", With: "ps"}},
		{[]string{"ps", "--wait", "5", "win", "--", "Get-Date"}, api.TermRun{Computer: "win", Line: "Get-Date", With: "ps", Wait: 5}},
		{[]string{"cmd", "win", "--wait", "7", "--", "ver", "--wait"}, api.TermRun{Computer: "win", Line: "ver --wait", With: "cmd", Wait: 7}},
		{[]string{"cmd", `C:\work`, "--", "dir"}, api.TermRun{Cwd: `C:\work`, Line: "dir", With: "cmd"}},
	} {
		got = nil
		code, out, _ := run(c.args...)
		if len(got) != 1 || got[0] != c.want || code != 3 || out != "Volume in drive C\n" {
			t.Errorf("ir %q: asked %+v, %d %q", c.args, got, code, out)
		}
	}
	// Misused: its usage, nothing asked.
	got = nil
	for _, args := range [][]string{{"cmd"}, {"cmd", "win"}, {"ps", "win", "--"}, {"cmd", "win", "--full"}, {"ps", "--", "dir"}, {"cmd", "win", "--wait"}} {
		if code, _, errs := run(args...); code != 1 || !strings.Contains(errs, "usage: ir "+args[0]+" <computer>") {
			t.Errorf("ir %q: %d %q", args, code, errs)
		}
	}
	if code, _, errs := run("cmd", "--wait", "x", "win", "--", "dir"); code != 1 || !strings.Contains(errs, "--wait takes seconds") {
		t.Errorf("--wait x: %d %q", code, errs)
	}
	if len(got) != 0 {
		t.Errorf("misused, asked %+v", got)
	}
	if code, out, _ := run("ps", "--help"); code != 0 || !strings.Contains(out, "by PowerShell") || !strings.Contains(out, "ir cmd: by cmd.exe instead") {
		t.Errorf("ir ps --help: %d %q", code, out)
	}
	if code, out, _ := run("cmd", "-h"); code != 0 || !strings.Contains(out, "run by cmd.exe") || !strings.Contains(out, "ir ps: by PowerShell instead") {
		t.Errorf("ir cmd -h: %d %q", code, out)
	}
	// Refused there: what it says.
	answer(422, `{"code":"use_sh","message":"pc is not Windows (linux): ir cmd and ir ps are for Windows; ir sh pc -- <command line>"}`)
	if code, _, errs := run("cmd", "pc", "--", "ls"); code != 1 || errs != "ir: pc is not Windows (linux): ir cmd and ir ps are for Windows; ir sh pc -- <command line>\n" {
		t.Errorf("refused: %d %q", code, errs)
	}
}
