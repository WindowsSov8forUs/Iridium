package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	irjoin "github.com/kumoSleeping/iridium/internal/computer/join"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/server"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

// The test binary is also the holder and, through a link named claude, a fake Claude.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "claude" {
		os.Exit(testagent.Claude(markReplyDone))
	}
	if code, ok := testagent.Main(); ok {
		os.Exit(code)
	}
	poll, replyLag = 50*time.Millisecond, 500*time.Millisecond
	os.Exit(m.Run())
}

// The CLI rig uses the real relay. Mark a numbered reply once the relay has
// seen it, so --wait gets the answer before a reminder can start another turn.
// Match the number alone because the list renders mentions as display names.
func markReplyDone(ch, reply string) {
	text, ok := strings.CutPrefix(reply, "ok: #")
	number, _, numbered := strings.Cut(text, ": ")
	if !ok || !numbered {
		return
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(poll) {
		r := ir("api", "message.list", "channel_id="+ch)
		if strings.Contains(r.out, "\tok: #"+number+":") {
			break
		}
		if r.code != 0 || time.Now().After(deadline) {
			panic("reply not delivered: " + r.err)
		}
	}
	if r := ir("api", "PATCH", "internal/channels/"+ch, "need="); r.code != 0 {
		panic(r.err)
	}
}

// ir api's arguments: a path or a Satori method, the method, the body, the query.
func TestParseAPI(t *testing.T) {
	c, err := parseAPI([]string{"internal/sessions/ab/model", "model=haiku", "n:=2", "a.b=c", "--pick", "id,x"})
	if err != nil || c.method != "POST" || c.path != "/v1/internal/sessions/ab/model" || !reflect.DeepEqual(c.body, map[string]any{"model": "haiku", "n": 2.0, "a": map[string]any{"b": "c"}}) || !reflect.DeepEqual(c.pick, []string{"id", "x"}) {
		t.Errorf("parse: %+v %v", c, err)
	}
	if c, err = parseAPI([]string{"PUT", "/v1/internal/x", "k=v"}); err != nil || c.method != "PUT" || c.path != "/v1/internal/x" {
		t.Errorf("PUT: %+v %v", c, err)
	}
	if c, err = parseAPI([]string{"internal/usage", "days==3"}); err != nil || c.method != "GET" || c.path != "/v1/internal/usage?days=3" {
		t.Errorf("query: %+v %v", c, err)
	}
	if c, err = parseAPI([]string{"channel.list", "--all"}); err != nil || !c.satori || c.method != "POST" || c.path != "/v1/channel.list" {
		t.Errorf("satori: %+v %v", c, err)
	}
	if c, err = parseAPI([]string{"upload.create", "channel_id=node/ch1"}); err != nil || !c.satori || c.path != "/v1/upload.create?channel_id=node%2Fch1" {
		t.Errorf("upload.create query: %+v %v", c, err)
	}
	for _, tc := range []struct {
		args         []string
		method, path string
	}{
		{[]string{"POST", "internal/channels/n1/c1/members", "session=s1"}, "POST", "/v1/internal/channels/n1%2Fc1/members"},
		{[]string{"POST", "internal/channels/n1%2Fc1/members", "session=s1"}, "POST", "/v1/internal/channels/n1%2Fc1/members"},
		{[]string{"GET", "internal/sessions/abc/first"}, "GET", "/v1/internal/sessions/abc/first"},
		{[]string{"GET", "internal/sessions/n1/s1"}, "GET", "/v1/internal/sessions/n1%2Fs1"},
		{[]string{"GET", "internal/sessions/n1/s1/first?record=1"}, "GET", "/v1/internal/sessions/n1%2Fs1/first?record=1"},
		{[]string{"DELETE", "internal/channels/n1/c1/members/n2/agent:s1"}, "DELETE", "/v1/internal/channels/n1%2Fc1/members/n2%2Fagent:s1"},
		{[]string{"DELETE", "internal/channels/n1%2Fc1/members/n2/agent:s1"}, "DELETE", "/v1/internal/channels/n1%2Fc1/members/n2%2Fagent:s1"},
		{[]string{"GET", "internal/sessions/n1/c1/files/n1/r1/thumb"}, "GET", "/v1/internal/sessions/n1%2Fc1/files/n1%2Fr1/thumb"},
		{[]string{"GET", "internal/members/n2/alice"}, "GET", "/v1/internal/members/n2%2Falice"},
		{[]string{"POST", "internal/channels/云-2/c1/members", "session=s1"}, "POST", "/v1/internal/channels/%E4%BA%91-2%2Fc1/members"},
		{[]string{"PUT", "internal/secrets/a/b", "value=x"}, "PUT", "/v1/internal/secrets/a/b"},
		{[]string{"GET", "internal/channels/a/b/c/members"}, "GET", "/v1/internal/channels/a/b/c/members"},
	} {
		if c, err = parseAPI(tc.args); err != nil || c.method != tc.method || c.path != tc.path {
			t.Errorf("parseAPI(%v): got (%s, %s, %v), want (%s, %s)", tc.args, c.method, c.path, err, tc.method, tc.path)
		}
	}
	// A file's words as a string (k@=file), the JSON it holds (k:=@file); k=v reads none: a name
	// after an @ is said as it is, and httpie's k=@/a/path is refused, not said in the file's place.
	dir := t.TempDir()
	words, obj := filepath.Join(dir, "report.md"), filepath.Join(dir, "on.json")
	os.WriteFile(words, []byte("line one\nline two\n"), 0o600)
	os.WriteFile(obj, []byte(`[{"event":["join"]}]`), 0o600)
	c, err = parseAPI([]string{"message.create", "channel_id=ch", "content@=" + words, "_data.on:=@" + obj, "_data.text=@Iori look"})
	if err != nil || c.body["content"] != "line one\nline two" || c.body["_data"].(map[string]any)["text"] != "@Iori look" ||
		!reflect.DeepEqual(c.body["_data"].(map[string]any)["on"], []any{map[string]any{"event": []any{"join"}}}) {
		t.Errorf("files: %+v %v", c, err)
	}
	if c, err = parseAPI([]string{"message.create", "channel_id=ch", `content:="@/tmp/x"`}); err != nil || c.body["content"] != "@/tmp/x" {
		t.Errorf("the words themselves: %+v %v", c, err)
	}
	for _, v := range []string{"content=@" + words, "content=@-", "content=@./x", "content=@../x", "content=@~/x"} {
		if _, err := parseAPI([]string{"message.create", "channel_id=ch", v}); err == nil || !strings.Contains(err.Error(), "@=") {
			t.Errorf("%s: %v, want it refused, naming k@=file", v, err)
		}
	}
	for _, bad := range [][]string{{"x/y", "k@=" + filepath.Join(dir, "none")}, {"x/y", "k:=@" + words}, {"x/y", "@=" + words}} {
		if _, err := parseAPI(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	for _, bad := range [][]string{{"GET", "internal/x", "k=v"}, {"PUT", "channel.list"}, {"internal/x", "--all"}, {"x/y", "nokey"}, {}} {
		if _, err := parseAPI(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

// rig runs a daemon with the fake Claude on a socket in a temp dir.
func rig(t *testing.T) (config.Config, string) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o700)
	cfg := config.Default()
	cfg.Listen = "127.0.0.1:0"
	cfg.StateDir = filepath.Join(root, "state")
	cfg.Socket = filepath.Join(root, "run", "ir.sock")
	cfg.ClaudeHome = filepath.Join(root, "claude")
	cfg.Programs = testagent.Programs(t, bin)
	os.MkdirAll(cfg.StateDir, 0o700)
	st, err := store.Open(storetest.Seeded(t, filepath.Join(cfg.StateDir, "iridium.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := hub.New()
	l := &platform.Direct{}
	var s *server.Server
	// Discovery too: what lies over a session (ir archive) is its routes'.
	empty := t.TempDir()
	d := discover.New(discover.Options{ClaudeDir: cfg.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: st, Hub: h, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf, Settle: 10 * time.Millisecond})
	m, err := session.New(session.Options{Config: cfg, Store: st, Hub: h, Launcher: l, Exe: os.Args[0], UnitPrefix: "iridium-test-", Logf: t.Logf, Poll: 10 * time.Millisecond, ReadEvery: 20 * time.Millisecond, Discovery: d, Tag: func(id string) string { return s.Tag(id) }})
	if err != nil {
		t.Fatal(err)
	}
	d.SetOnChange(m.Refresh)
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	s = server.New(cfg, m, h, t.Logf)
	s.Discover, s.FolderRoots = d, []string{root}
	t.Cleanup(s.Close)
	tcp, unix, err := s.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Serve(ctx, tcp, unix); close(done) }()
	t.Cleanup(func() {
		cancel()
		<-done
		m.Close()
		testagent.KillAll(l, "iridium-test-")
	})
	t.Setenv("IRIDIUM_SOCKET", cfg.SocketPath())
	logInHere(t)
	t.Setenv("IRIDIUM_SESSION", "caller-session")
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	return cfg, work
}

// logInHere logs this terminal's ir in at the rig's Iridium (ir login, as a person there), kept
// in a temp dir: the socket's ir speaks as no one else (docs/node.md "本机").
func logInHere(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", os.Getenv("XDG_STATE_HOME"))
	var out, errs bytes.Buffer
	if code := localLoginCmd("", &out, &errs); code != 0 {
		t.Fatalf("ir login: %d %s", code, errs.String())
	}
}

type result struct {
	code     int
	out, err string
}

func ir(args ...string) result {
	var out, errs bytes.Buffer
	code := run(args, &out, &errs)
	return result{code, out.String(), errs.String()}
}

// agentOf is the session of channel ch's agent (its first), as ir shows the channel's members:
// what channel.create with an agent prints is the channel's id, and a session's routes
// (internal/sessions/…) take the agent's.
func agentOf(t *testing.T, ch string) string {
	t.Helper()
	r := ir("api", "GET", "internal/channels/"+ch+"/members", "--json")
	var got api.ChannelMembers
	if err := json.Unmarshal([]byte(r.out), &got); err != nil {
		t.Fatalf("members of %s: %v %+v", ch, err, r)
	}
	for _, m := range got.Members {
		if m.Session != "" {
			return m.Session
		}
	}
	t.Fatalf("no agent in %s: %+v", ch, r)
	return ""
}

// nodeOf is the node ID of the Iridium ir speaks to (internal/me): its people "<node>/<login>",
// its agents "<node>/agent:<session>".
func nodeOf(t *testing.T) string {
	t.Helper()
	r := ir("api", "internal/me", "--json")
	var me api.Me
	if err := json.Unmarshal([]byte(r.out), &me); err != nil || me.Node == "" {
		t.Fatalf("me: %v %+v", err, r)
	}
	return me.Node
}

// person runs ir as a person does, from no session: the rig's ir runs in caller-session, and the
// tests may themselves be run from inside an agent's.
func person(t *testing.T, args ...string) result {
	t.Helper()
	for _, k := range agents.SessionVars() {
		if v := os.Getenv(k); v != "" {
			t.Setenv(k, "")
			defer t.Setenv(k, v)
		}
	}
	return ir(args...)
}

// answered waits until the agent's answer to the message of channel ch that begins with words
// (the last such) is said there, and is how that answer begins: the fake agent answers a
// channel's turn with what it was given, "ok: #<the message's number>: <its words>".
func answered(t *testing.T, ch, words string) string {
	t.Helper()
	var r result
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		r = ir("api", "message.list", "channel_id="+ch)
		n := ""
		for _, l := range strings.Split(r.out, "\n") {
			if c := strings.SplitN(l, "\t", 3); len(c) == 3 && strings.HasPrefix(c[2], words) {
				n = c[0]
			}
		}
		if want := "ok: #" + n + ": " + words; n != "" && strings.Contains(r.out, "\t"+want) {
			return want
		}
	}
	t.Fatalf("no answer to %q in %s: %+v", words, ch, r)
	return ""
}

// The agent commands against the fake Claude in a channel made with it (channel.create's id is
// the channel's, the session routes take its agent's), and wait's exit codes: 0 done, 2 needs
// you, 1 the agent ended badly.
func TestAgentCommands(t *testing.T) {
	cfg, work := rig(t)

	r := ir("api", "channel.create", "_data.agent=claude", "_data.cwd="+atHost(work), "_data.text=hello", "--wait")
	lines := strings.Split(strings.TrimSpace(r.out), "\n")
	if r.code != 0 || len(lines) < 2 || len(lines[0]) != 36 || lines[1] != "ok: #1: hello" {
		t.Fatalf("channel.create --wait: %+v", r)
	}
	// The channel, and its agent's session: a prefix of either id will do.
	ch, full := lines[0], agentOf(t, lines[0])
	cid, sid := ch[:8], full[:8]
	if full == ch {
		t.Fatalf("the agent's session is the channel %s", ch)
	}
	prompt, err := os.ReadFile(filepath.Join(cfg.StatePath(), "hold", full, "system-prompt.md"))
	if err != nil || !strings.HasPrefix(string(prompt), `<self id="`+nodeOf(t)+`/agent:`+full+`"`) || !strings.Contains(string(prompt), "ir api [METHOD]") {
		t.Errorf("system prompt %q %v", prompt, err)
	}

	// Named: the channel's name; channel.delete takes it.
	r = ir("api", "channel.create", "data.name=helper", "_data.agent=claude", "_data.cwd="+atHost(work), "_data.text=hi", "--wait")
	if lines := strings.Split(strings.TrimSpace(r.out), "\n"); r.code != 0 || len(lines) < 2 || len(lines[0]) != 36 || lines[1] != "ok: #1: hi" {
		t.Fatalf("channel.create --wait: %+v", r)
	} else if g := ir("api", "channel.get", "channel_id="+lines[0], "--pick", "name"); !strings.Contains(g.out, "helper") {
		t.Errorf("channel.create name: %+v", g)
	} else if d := person(t, "api", "channel.delete", "channel_id="+lines[0]); d.code != 0 {
		t.Errorf("channel.delete: %+v", d)
	}

	// An agent speaks where its session is a member: ir runs in caller-session here, which is not
	// in the channel, and a session is no channel to speak in.
	if r := ir("api", "message.create", "channel_id="+cid, "_data.text=from outside"); r.code != 1 || !strings.Contains(r.err, "no member of it") {
		t.Errorf("message.create from a session not in the channel: %+v", r)
	}
	if r := ir("api", "message.create", "channel_id="+sid, "_data.text=from outside"); r.code != 1 || !strings.Contains(r.err, "a session is no channel") {
		t.Errorf("message.create at a session's id from a session: %+v", r)
	}
	// A person's words are said in the channel and wake its agent, whose answer is said there;
	// internal/sessions/{id} --wait, at the agent's session, prints it.
	say := func(text string, more ...string) {
		t.Helper()
		if r := person(t, append([]string{"api", "message.create", "channel_id=" + cid, "_data.text=" + text}, more...)...); r.code != 0 || r.out != "" {
			t.Errorf("message.create %q: %+v", text, r)
		}
	}
	say("again")
	if want, r := answered(t, ch, "again"), ir("api", "internal/sessions/"+sid, "--wait"); r.code != 0 || !strings.HasPrefix(r.out, want+"\n") {
		t.Errorf("wait: %+v, not %q", r, want)
	}
	// _data.text is plain words: what looks like markup goes as it is.
	say("a <b> & c")
	if want, r := answered(t, ch, "a <b> & c"), ir("api", "internal/sessions/"+sid, "--wait"); r.code != 0 || !strings.HasPrefix(r.out, want+"\n") {
		t.Errorf("_data.text escaped: %+v, not %q", r, want)
	}

	// An ask: 2, and what it asks.
	say("please ASK")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if r = ir("api", "internal/sessions/"+sid, "--wait"); r.code == 2 || time.Now().After(deadline) {
			break
		}
	}
	if r.code != 2 || !strings.Contains(r.out, "需要你：审批 Bash") || !strings.Contains(r.out, `"command":"ls"`) {
		t.Fatalf("ask: %+v", r)
	}
	if r := ir("api", "internal/sessions/"+sid, "--wait"); r.code != 2 {
		t.Errorf("wait with the ask open: %+v", r)
	}
	// An agent not in approvers cannot approve a permission ask; a person at the host terminal can.
	if r := ir("api", "POST", "internal/button", "id=ask:"+full+":ask-1", "option=allow"); r.code == 0 {
		t.Fatalf("undesignated agent approved ask: %+v", r)
	}
	func() {
		for _, k := range agents.SessionVars() {
			if v := os.Getenv(k); v != "" {
				t.Setenv(k, "")
				defer t.Setenv(k, v)
			}
		}
		if code, out, errs := apiAs(adminEnv{cfg: cfg, tty: true, client: socketClient(cfg.SocketPath())}, "POST", "internal/button", "id=ask:"+full+":ask-1", "option=allow"); code != 0 {
			t.Fatalf("answer: %d %q %q", code, out, errs)
		}
	}()
	if r := ir("api", "internal/sessions/"+sid, "--wait"); r.code != 0 || !strings.HasPrefix(r.out, answered(t, ch, "please ASK")+"\n") {
		t.Errorf("wait after the answer: %+v", r)
	}

	// An attachment: its path in the message.
	att := filepath.Join(work, "notes.txt")
	os.WriteFile(att, []byte("notes"), 0o600)
	say("see", `_data.paths:=["`+att+`"]`)
	if want, r := answered(t, ch, "see"), ir("api", "internal/sessions/"+sid, "--wait"); r.code != 0 || !strings.HasPrefix(r.out, want+"\n\n[附件] `"+att+"`\n") {
		t.Errorf("message.create _data.paths: %+v, not %q", r, want)
	}

	ls := func(more ...string) result { return ir(append([]string{"api", "channel.list"}, more...)...) }
	// A table of the view's fields: the channel, under its folder's name while it has none; its
	// agent's session is no line of the list.
	if r := ls(); r.code != 0 || !strings.HasPrefix(r.out, "id\tname\t_data.updatedAt\t_data.agents.nick\t_data.cwd\n") || !strings.Contains(r.out, "\n"+ch+"\t"+filepath.Base(work)+"\t") || !strings.Contains(r.out, "\t"+work+"\n") || strings.Contains(r.out, sid) {
		t.Errorf("channel.list: %+v", r)
	}
	// Its folder first (a category channel), then the channel.
	if r := ir("api", "channel.list", "--json"); r.code != 0 || !strings.HasPrefix(r.out, `{"data":[{"id":"folder:`+work+`","type":2`) || !strings.Contains(r.out, `"_data":{"id":"`+ch+`"`) {
		t.Errorf("channel.list --json: %+v", r)
	}
	// The agent's session is no channel: not listed with _data.all either.
	if r := ls("_data.all:=true"); r.code != 0 || strings.Contains(r.out, full) || !strings.Contains(r.out, "\n"+ch+"\t") {
		t.Errorf("channel.list _data.all: %+v", r)
	}
	// message.list: a message a line, its number, who said it and the words. The first was sent by
	// ir in caller-session, a letter from there; a prefix of the id will do.
	if r := ir("api", "message.list", "channel_id="+ch[:6]); r.code != 0 || !strings.Contains(r.out, "\tir:caller-session\thello\n") || !strings.Contains(r.out, "\t"+answered(t, ch, "again")) {
		t.Errorf("message.list: %+v", r)
	}
	if r := ir("api", "message.list", "channel_id="+cid, "--grep", "AGAIN"); r.code != 0 || strings.Contains(r.out, "hello") || strings.Count(r.out, "again") != 2 {
		t.Errorf("message.list --grep: %+v", r)
	}
	// --grep: by its words, case aside, in every field; nothing found, nothing shown.
	if r := ls("--grep", "OK: SEE"); r.code != 0 || !strings.Contains(r.out, "\n"+ch+"\t") {
		t.Errorf("channel.list --grep: %+v", r)
	}
	if r := ls("--grep", "no-such-words"); r.code != 0 || r.out != "" {
		t.Errorf("--grep nothing: %+v", r)
	}
	// Archived and back, as the sidebar's menu: out of the list, still there with _data.all.
	if r := person(t, "api", "channel.delete", "channel_id="+cid); r.code != 0 {
		t.Errorf("channel.delete: %+v", r)
	}
	if r := ls(); strings.Contains(r.out, cid) {
		t.Errorf("channel.list after channel.delete: %+v", r)
	}
	if r := ls("_data.all:=true", "--grep", "OK: SEE", "--pick", "id,_data.archived"); r.code != 0 || !strings.Contains(r.out, ch+"\ttrue\n") {
		t.Errorf("archived, found: %+v", r)
	}
	if r := person(t, "api", "channel.update", "channel_id="+cid, "_data.archived:=false"); r.code != 0 {
		t.Errorf("_data.archived false: %+v", r)
	}
	// Archiving the channel also archived its sole agent; restore it back into the channel as a person.
	wasAgent := runByAgent
	runByAgent = func() bool { return false }
	archLines := strings.Split(strings.TrimSpace(person(t, "api", "GET", "internal/channels/"+cid+"/members", "--pick", "archived.member").out), "\n")
	if m := strings.TrimSpace(archLines[len(archLines)-1]); !strings.Contains(m, "/agent:") {
		t.Errorf("no archived member to restore: %q", archLines)
	} else if r := person(t, "api", "POST", "internal/channels/"+cid+"/archived/"+m); r.code != 0 {
		t.Errorf("restore archived agent %s: %+v", m, r)
	}
	runByAgent = wasAgent
	if r := ls(); !strings.Contains(r.out, cid) {
		t.Errorf("channel.list after it came back: %+v", r)
	}
	// A name, run in a session that is a member of it: the agent's, cleaned.
	t.Setenv("IRIDIUM_SESSION", full)
	if r := ir("api", "channel.update", "channel_id="+cid, "data.name=「会话命名」。"); r.code != 0 {
		t.Errorf("data.name: %+v", r)
	}
	if r := ls(); !strings.Contains(r.out, ch+"\t会话命名\t") {
		t.Errorf("channel.list after the name: %+v", r)
	}
	// The user's own ir, in no session: a person's name.
	for _, k := range agents.SessionVars() {
		t.Setenv(k, "")
	}
	if _, err := (&env{}).client(cfg).satori("channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "mine"}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IRIDIUM_SESSION", full)
	// An agent may rename a channel a person named; the channel keeps who named it.
	if r := ir("api", "channel.update", "channel_id="+cid, "data.name=agent's"); r.code != 0 {
		t.Errorf("a name over the user's: %+v", r)
	}
	if r := ls(); !strings.Contains(r.out, ch+"\tagent's\t") {
		t.Errorf("channel.list after a name over the user's: %+v", r)
	}
	if r := ir("api", "internal/sessions/ffffffff", "--wait"); r.code != 1 || !strings.Contains(r.err, "no such session") {
		t.Errorf("unknown id: %+v", r)
	}
	// What ir api takes: a path or a method; k=v, k:=json or k==v. Alone, its help.
	if r := ir("api"); r.code != 0 || !strings.Contains(r.out, "a layer at a time") {
		t.Errorf("ir api: %+v", r)
	}
	for _, bad := range [][]string{{"api", "channel.list", "nokey"}, {"api", "channel.list", "a:=nope"}, {"api", "channel.list", "--text", "x"}} {
		if r := ir(bad...); r.code != 1 || !strings.Contains(r.err, "usage: ir api") {
			t.Errorf("%v: %+v", bad, r)
		}
	}
	if r := ir("api", "no.such"); r.code != 1 || !strings.Contains(r.err, "no API no.such") {
		t.Errorf("no such method: %+v", r)
	}
	if r := ir("api", "login.get"); r.code != 0 || !strings.Contains(r.out, "platform: iridium\n") {
		t.Errorf("login.get: %+v", r)
	}

	// The agent crashes on this one: 1.
	say("now crash")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if r = ir("api", "internal/sessions/"+sid, "--wait"); r.code == 1 || time.Now().After(deadline) {
			break
		}
	}
	if r.code != 1 || !strings.Contains(r.err, "ended badly") {
		t.Errorf("crash: %+v", r)
	}
	if r := person(t, "api", "POST", "internal/sessions/"+sid+"/stop"); r.code != 0 || r.out != "ok: true\n" {
		t.Errorf("stop: %+v", r)
	}
	if r := ir("api", "internal/sessions/mac/"+sid, "--wait"); r.code != 1 || r.err == "" {
		t.Errorf("machine/id: %+v", r)
	}
	// A place at an app not there; the host's by its name.
	if r := ir("api", "channel.create", "_data.agent=claude", "_data.cwd="+atComputer("mac", "~/dir"), "_data.text=x"); r.code != 1 || !strings.Contains(r.err, "no such computer: mac@") {
		t.Errorf("place at mac: %+v", r)
	}
	if r := ir("api", "channel.create", "_data.agent=claude", "_data.cwd="+atHost(work)); r.code != 0 {
		t.Errorf("place at the host: %+v", r)
	} else if ls := ls(); strings.Count(ls.out, "\t"+work+"\n") != 2 {
		t.Errorf("a folder at the host, as it is: %q", ls.out)
	}
}

func TestFileCommands(t *testing.T) {
	_, work := rig(t)
	data := bytes.Repeat([]byte("x"), 100000)
	src := filepath.Join(work, "a.bin")
	os.WriteFile(src, data, 0o600)
	dst := filepath.Join(work, "out")
	os.Mkdir(dst, 0o700)
	sum := sha256.Sum256(data)
	want := filepath.Join(dst, "a.bin") + "\t100000\t" + hex.EncodeToString(sum[:]) + "\n"
	cp := func(from, to string) result { return ir("api", "POST", "internal/files/copy", "from="+from, "to="+to) }
	if r := cp(atHost(src), atHost(dst)); r.code != 0 || r.out != want {
		t.Errorf("cp: %+v", r)
	}
	if r := cp(atHost(src), atHost(dst)); r.code != 1 || !strings.Contains(r.err, "never overwritten") {
		t.Errorf("cp over: %+v", r)
	}
	// name:path goes to that computer (none here by that name).
	if r := cp(atComputer("mac", "~/a"), atHost(dst)); r.code != 1 || !strings.Contains(r.err, "no such computer: mac@") {
		t.Errorf("cp from another machine: %+v", r)
	}
	r := ir("api", "internal/files", "path=="+atHost(work))
	if r.code != 0 || !strings.Contains(r.out, "entries:\nname\tsize\ttype\na.bin\t100000\tfile\n") || !strings.Contains(r.out, "out\t") {
		t.Errorf("files: %+v", r)
	}
	home, _ := os.UserHomeDir()
	if r := ir("api", "internal/files", "path=="+atHost(filepath.Join(home, ".ssh"))); r.code != 1 || !strings.Contains(r.err, "denied") {
		t.Errorf("files ~/.ssh: %+v", r)
	}
}

func (*env) client(cfg config.Config) *env {
	sock := cfg.SocketPath()
	return &env{sock: sock, hc: &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}}
}

// ir on this machine's socket, logged in nowhere, runs the machine but speaks as no one; ir
// login with no address makes it the person there is (a device's login of theirs), and ir logout
// ends that (kumo, 2026-12-07: no owner).
func TestLocalLogin(t *testing.T) {
	cfg, _ := rig(t)
	for _, k := range agents.SessionVars() {
		t.Setenv(k, "")
	}
	was := runByAgent
	runByAgent = func() bool { return false } // a person at a terminal
	t.Cleanup(func() { runByAgent = was })
	l, ok := keptLocal(cfg.SocketPath())
	if !ok {
		t.Fatal("no local login kept")
	}
	var out, errs bytes.Buffer
	if code := logoutCmd(nil, &out, &errs); code != 0 || !strings.Contains(out.String(), l.Name) {
		t.Fatalf("ir logout: %d %q %q", code, out.String(), errs.String())
	}
	if _, ok := keptLocal(cfg.SocketPath()); ok {
		t.Fatal("ir logout kept the login")
	}
	if r := ir("api", "internal/me", "--json"); r.code != 0 || !strings.Contains(r.out, `"local":true`) || strings.Contains(r.out, `"login"`) {
		t.Errorf("me, as no one: %+v", r)
	}
	if r := ir("api", "PUT", "internal/settings", "idleReap=2h"); r.code != 0 {
		t.Errorf("a machine's setting, as no one: %+v", r)
	}
	if r := ir("api", "channel.create", "data.name=room", "_data.text=hello"); r.code == 0 || !strings.Contains(r.err, "ir login") {
		t.Errorf("speaking as no one: %+v", r)
	}
	out.Reset()
	if code := loginCmd([]string{"local", "--as", l.Name}, &out, &errs); code != 0 || !strings.Contains(out.String(), "已登录 本机："+l.Name) {
		t.Fatalf("ir login local: %d %q %q", code, out.String(), errs.String())
	}
	again, ok := keptLocal(cfg.SocketPath())
	if !ok || again.Login != l.Login || again.Device == l.Device {
		t.Fatalf("logged in again: %+v (before %+v)", again, l)
	}
	r := ir("api", "internal/me", "--json")
	if r.code != 0 || !strings.Contains(r.out, `"login":"`+l.Login+`"`) || !strings.Contains(r.out, `"local":true`) {
		t.Errorf("me, logged in: %+v", r)
	}
	r = ir("api", "channel.create", "data.name=room", "_data.text=hello")
	ch := strings.TrimSpace(r.out)
	if r.code != 0 || len(ch) != 36 {
		t.Fatalf("speaking as %s: %+v", l.Name, r)
	}
	if r := ir("api", "message.list", "channel_id="+ch, "--json"); !strings.Contains(r.out, `"user":{"id":"`+nodeOf(t)+"/"+l.Login+`"`) {
		t.Errorf("hello's author: %+v", r)
	}
	// Its device among the person's, as any other.
	if r := ir("api", "internal/apps/"+nodeOf(t)+"/logins/"+l.Login+"/devices", "--json"); !strings.Contains(r.out, again.Device) || strings.Contains(r.out, l.Device) {
		t.Errorf("devices: %+v", r)
	}
}

func TestRenderTimestamp(t *testing.T) {
	const ms int64 = 1797478291436
	want := time.UnixMilli(ms).Format("2006-01-02 15:04 -07:00")
	raw := []byte(fmt.Sprintf(`{"data":[{"id":"c1","at":%d,"created_at":%d,"_data":{"updatedAt":%d,"count":42},"small":{"at":3}}]}`, ms, ms, ms))
	var out bytes.Buffer
	e := &env{out: &out}
	e.render(&apiCall{clip: clipLen, pick: []string{"id", "at", "created_at", "_data.updatedAt", "_data.count", "small.at"}}, raw)
	wantOut := fmt.Sprintf("id\tat\tcreated_at\t_data.updatedAt\t_data.count\tsmall.at\nc1\t%s\t%s\t%s\t42\t3\n", want, want, want)
	if out.String() != wantOut {
		t.Fatalf("render timestamps:\ngot:  %q\nwant: %q", out.String(), wantOut)
	}
}

// atHost is path p at the test's Iridium's host, written whole (host@<node>:p): its node is
// named after this machine, as every new one is.
func atHost(p string) string { return atComputer("", p) }

// atComputer is path p at computer name of the test's Iridium, written whole.
func atComputer(name, p string) string {
	return place.Join(place.At(name, irjoin.MachineName()), p)
}
