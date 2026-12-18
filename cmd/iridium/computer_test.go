package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/desktop"
	"github.com/kumoSleeping/iridium/internal/install"
)

// asPerson runs the test as a person at a terminal would (not an agent's session), with the app's
// settings, its record and the joins' state in directories of its own; no runtime is started.
func asPerson(t *testing.T) (runDir string) {
	t.Helper()
	for _, k := range append(agents.SessionVars(), "CLAUDECODE") {
		t.Setenv(k, "")
	}
	d := t.TempDir()
	t.Setenv("IR_APP_CONFIG", filepath.Join(d, "app.json"))
	for _, k := range []string{"XDG_STATE_HOME", "HOME", "LOCALAPPDATA"} {
		t.Setenv(k, filepath.Join(d, "state"))
	}
	was, settle, poll, limit := ensureRuntimeFn, joinSettle, joinPoll, joinLimit
	t.Cleanup(func() { ensureRuntimeFn, joinSettle, joinPoll, joinLimit = was, settle, poll, limit })
	ensureRuntimeFn = func(string) error { return nil }
	joinSettle, joinPoll, joinLimit = 0, 10*time.Millisecond, 2*time.Second
	return filepath.Join(d, "run")
}

// runtimeSays writes the runtime's record (this process's, so taken as running): what each join
// said last, and which are up.
func runtimeSays(t *testing.T, dir string, joins map[string]string, up map[string]desktop.Link) {
	t.Helper()
	b, _ := json.Marshal(desktop.Record{Kind: "runtime", PID: os.Getpid(), Since: time.Now(), Joins: joins, Links: up})
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(os.Getpid())+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// iridium computer join puts the join in the settings under the terms given and says how it
// went, as the runtime's record has it: a name taken there (exit 1, --name told), then connected;
// ls lists it with its name, state and terms; leave takes it out.
func TestComputerJoinLsLeave(t *testing.T) {
	run := asPerson(t)
	const a = "https://ir.example.com"
	var out, errs bytes.Buffer
	if code := computerJoin([]string{"ir.example.com", "--name", "主机"}, &out, &errs); code != 2 || len(desktop.Joined()) != 0 {
		t.Fatalf("a reserved name: %d %s", code, errs.String())
	}
	runtimeSays(t, run, map[string]string{a: "名字已被占用"}, nil)
	if code := computerJoin([]string{"ir.example.com", "--name", "box", "--roots", "/x,/y", "--no-shell"}, &out, &errs); code != 1 || !strings.Contains(errs.String(), "--name") || !strings.Contains(errs.String(), "box") {
		t.Fatalf("name taken: %d %q %q", code, out.String(), errs.String())
	}
	st, _, ok := desktop.JoinStatus(a)
	if !ok || st.Name != "box" || st.Shell || !slices.Equal(st.Roots, []string{"/x", "/y"}) {
		t.Fatalf("the settings: %+v %v", st, ok)
	}
	// Asked again with another name, a person there allows it: connected, by that name.
	out.Reset()
	runtimeSays(t, run, map[string]string{a: "配对码 1234：在 https://ir.example.com 的网页上核对后允许"}, nil)
	done := make(chan int)
	go func() { done <- waitJoin(context.Background(), a, &out, &errs) }()
	time.Sleep(100 * time.Millisecond)
	if err := desktop.Join(desktop.Terms{Addrs: []string{a}, Name: "box2", Card: true}); err != nil {
		t.Fatal(err)
	}
	runtimeSays(t, run, map[string]string{a: "已配对"}, map[string]desktop.Link{a: {Up: true, RTT: 12, Since: time.Now()}})
	if code := <-done; code != 0 || !strings.Contains(out.String(), "配对码 1234") || !strings.Contains(out.String(), "已连接 "+a+"，名字 box2") {
		t.Fatalf("connected: %d %q", code, out.String())
	}
	out.Reset()
	if computerLs(&out); !strings.Contains(out.String(), a) || !strings.Contains(out.String(), "box2") || !strings.Contains(out.String(), "已连接 12 ms") {
		t.Fatalf("ls: %s", out.String())
	}
	out.Reset()
	if code := computerLeave([]string{"ir.example.com"}, &out, &errs); code != 0 || len(desktop.Joined()) != 0 {
		t.Fatalf("leave: %d %s", code, errs.String())
	}
	out.Reset()
	if computerLs(&out); !strings.Contains(out.String(), "未接入") {
		t.Fatalf("ls after leave: %s", out.String())
	}
	if code := computerLeave([]string{"ir.example.com"}, &out, &errs); code != 1 {
		t.Fatalf("left twice: %d", code)
	}
}

// A service about to be the runtime's keeps this computer's Iridium on when it ran it (serve),
// with its config file; when its command cannot be read too; not with --no-server, not the
// runtime's own, not with no service at all.
func TestKeepServer(t *testing.T) {
	for _, c := range []struct {
		s    install.Service
		on   bool
		conf string
	}{
		{install.Service{}, false, "/def"},
		{install.Service{File: "f"}, true, "/def"},
		{install.Service{File: "f", Argv: []string{"/x/iridium", "serve", "-config", "/c.json"}}, true, "/c.json"},
		{install.Service{File: "f", Argv: []string{"/x/iridium", "serve", "--config=/c.json", "--no-server", "--join", "https://a"}}, false, "/c.json"},
		{install.Service{File: "f", Argv: []string{"/x/iridium", "run", "-config", "/c.json"}}, false, "/c.json"},
	} {
		if on, conf := keepServer(c.s, "/def"); on != c.on || conf != c.conf {
			t.Errorf("%q: %v %s, want %v %s", c.s.Argv, on, conf, c.on, c.conf)
		}
	}
}

// Paired already, a name given is changed at the Iridium first: refused there, nothing changes
// here (exit 1); taken there, the settings have it.
func TestComputerJoinRenamesPaired(t *testing.T) {
	run := asPerson(t)
	const a = "https://ir.example.com"
	base, err := join.BaseDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "tokens"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "tokens", join.Key(a)), []byte("ir_tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	was := renameAt
	t.Cleanup(func() { renameAt = was })
	var asked []string
	renameAt = func(_ context.Context, address, name string) error {
		asked = append(asked, name)
		if name == "taken" {
			return join.ErrNameTaken
		}
		return nil
	}
	var out, errs bytes.Buffer
	if code := computerJoin([]string{a, "--name", "taken"}, &out, &errs); code != 1 || len(desktop.Joined()) != 0 {
		t.Fatalf("taken: %d %q, joined %v", code, errs.String(), desktop.Joined())
	}
	runtimeSays(t, run, map[string]string{}, map[string]desktop.Link{a: {Up: true, Since: time.Now()}})
	if code := computerJoin([]string{a, "--name", "box"}, &out, &errs); code != 0 || !slices.Equal(asked, []string{"taken", "box"}) {
		t.Fatalf("renamed: %d %q %v", code, errs.String(), asked)
	}
	if st, _, _ := desktop.JoinStatus(a); st.Name != "box" {
		t.Fatalf("its name: %+v", st)
	}
	if c, _ := os.ReadFile(os.Getenv("IR_APP_CONFIG")); strings.Contains(string(c), `"card": true`) {
		t.Fatalf("paired, asked by a card: %s", c)
	}
}
