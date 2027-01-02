package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/pty"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/term"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// This machine's own ways in, logged in as no one (kumo, 2026-12-07: no owner): ir and the page
// run the machine (settings, reading) and speak nowhere; what would is refused, telling to log in.
func TestNoOneHere(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("socket", ch, "ok: first")
	for _, as := range []string{"bare", "bare-web"} {
		var me api.Me
		l.want(200, as, "GET", "/v1/internal/me", nil, &me)
		if me.App != gate.HostID || me.Login != "" || !me.Local || me.Web || !me.Bash {
			t.Errorf("me as %s: %+v", as, me)
		}
		// A machine's command and a read: as before.
		reap := "2h"
		l.want(200, as, "PUT", "/v1/internal/settings", api.SettingsPatch{IdleReap: &reap}, nil)
		var st api.SessionState
		l.want(200, as, "GET", "/v1/internal/sessions/"+ch, nil, &st)
		// Speaking, reacting, a channel made with words: refused, telling to log in.
		var raw string
		if code := l.sat(as, "message.create", map[string]any{"channel_id": ch, "content": "hi"}, &raw); code != 403 || !strings.Contains(raw, "login_needed") || !strings.Contains(raw, "ir login") {
			t.Errorf("message.create as %s: %d %s", as, code, raw)
		}
		if code := l.sat(as, "reaction.create", map[string]any{"channel_id": ch, "message_id": "1", "emoji_id": "👍"}, &raw); code != 403 || !strings.Contains(raw, "login_needed") {
			t.Errorf("reaction.create as %s: %d %s", as, code, raw)
		}
		if code := l.sat(as, "channel.create", createBody(api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hello"}), &raw); code/100 == 2 {
			t.Errorf("channel.create with words as %s: %d %s", as, code, raw)
		}
	}
	if n := l.s.ch.End(ch); n != 2 {
		t.Errorf("said in the channel as no one: %d messages", n)
	}
}

// ir login at this machine itself (POST internal/local/login): a device's login of a person,
// listed among theirs; ir naming it speaks as that person, the host's rights kept; removed, it is
// no one again.
func TestLocalLoginSpeaks(t *testing.T) {
	t.Parallel()
	l := start(t)
	me := l.s.meID()
	// No one named, the one person not a guest there is.
	var got api.LocalLoginReply
	l.want(200, "bare", "POST", "/v1/internal/local/login", api.LocalLogin{}, &got)
	if got.Login != me || got.Name != meName || got.Token == "" || got.Device == "" {
		t.Fatalf("logged in: %+v", got)
	}
	as := http.Header{HeaderLocalLogin: {got.Token}, "X-Test-Bare": {"1"}}
	var who api.Me
	l.doWith("bare", "GET", "/v1/internal/me", nil, &who, as)
	if who.Login != me || who.App != l.s.self || !who.Local {
		t.Errorf("me by its login: %+v", who)
	}
	var now api.LocalLoginReply
	if code := l.doWith("bare", "GET", "/v1/internal/local/login", nil, &now, as); code != 200 || now.Device != got.Device {
		t.Errorf("the login now: %d %+v", code, now)
	}
	if ds := l.s.web().Devices(me, ""); !slices.ContainsFunc(ds, func(d webapp.DeviceInfo) bool { return d.ID == got.Device && d.Via == webapp.ViaLocal }) {
		t.Errorf("not among the person's devices: %+v", ds)
	}
	ch := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("socket", ch, "ok: first")
	if code := l.doWith("bare", "POST", "/v1/message.create", map[string]any{"channel_id": ch, "content": "from the terminal"},
		nil, http.Header{HeaderLocalLogin: {got.Token}, "X-Test-Bare": {"1"}, "Satori-Platform": {l.s.self}, "Satori-User-ID": {me}}); code != 200 {
		t.Fatalf("speaking by its login: %d", code)
	}
	l.waitReply("socket", ch, "ok: from the terminal")
	ms, _ := l.s.ch.Between(ch, 0, 1<<40, 100)
	if !slices.ContainsFunc(ms, func(m channel.Message) bool { return m.Text == "from the terminal" && m.Author == l.s.personID(me) }) {
		t.Errorf("not the person's words: %+v", ms)
	}
	// A name: the login so named, else a new one; several and none named: told which.
	var kumo api.LocalLoginReply
	l.want(200, "bare", "POST", "/v1/internal/local/login", api.LocalLogin{Name: "kumo"}, &kumo)
	if kumo.Login == me || kumo.Name != "kumo" || l.s.guestLogin(kumo.Login) {
		t.Errorf("a new person: %+v", kumo)
	}
	var raw string
	if code := l.do("bare", "POST", "/v1/internal/local/login", api.LocalLogin{}, &raw); code != 409 || !strings.Contains(raw, "kumo") {
		t.Errorf("several: %d %s", code, raw)
	}
	l.want(403, "agent", "POST", "/v1/internal/local/login", api.LocalLogin{}, nil)
	// Removed (ir logout): no one again.
	l.doWith("bare", "DELETE", "/v1/internal/local/login", nil, nil, as)
	who = api.Me{}
	l.doWith("bare", "GET", "/v1/internal/me", nil, &who, as)
	if who.Login != "" || who.App != gate.HostID {
		t.Errorf("after its removal: %+v", who)
	}
}

// The page logs in here too: its cookie is set, and it is the person from then on.
func TestLocalLoginPage(t *testing.T) {
	t.Parallel()
	l := start(t)
	req, _ := http.NewRequest("POST", l.base+"/v1/internal/local/login", strings.NewReader(`{}`))
	req.Header.Set("X-Test-Bare", "1")
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.web.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == webapp.LocalLoginCookie {
			cookie = c
		}
	}
	if resp.StatusCode != 200 || cookie == nil || !cookie.HttpOnly || cookie.Value == "" {
		t.Fatalf("the page's login: %d %+v", resp.StatusCode, cookie)
	}
	req, _ = http.NewRequest("GET", l.base+"/v1/internal/me", nil)
	req.Header.Set("X-Test-Bare", "1")
	req.AddCookie(cookie)
	var me api.Me
	resp, err = l.web.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(&me)
	if me.Login != l.s.meID() || !me.Local {
		t.Errorf("the page by its cookie: %+v", me)
	}
}

// On a gated instance with existing logins, POST /v1/internal/local/login over the socket
// refuses unapproved logins (including naming a login or creating a new one) and issues a local
// login token only after a signed-in device approves the request by picking its number.
func TestLocalLoginGatedRequiresApproval(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)

	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo", Admin: true}, &inv)
	kumoBrowser := enter(l, inv.URL)
	var kumoMe api.Me
	if code := kumoBrowser.do("GET", "/v1/internal/me", nil, &kumoMe); code != 200 || kumoMe.Login == "" {
		t.Fatalf("kumo me: %d %+v", code, kumoMe)
	}

	// Unapproved socket calls are refused.
	for _, body := range []api.LocalLogin{
		{},
		{Login: "kumo"},
		{Login: kumoMe.Login},
		{Name: "intruder"},
	} {
		if code := l.do("bare", "POST", "/v1/internal/local/login", body, nil); code != http.StatusForbidden {
			t.Fatalf("unapproved local/login %+v: got %d, want 403", body, code)
		}
	}

	// Asked for, its code typed and allowed in kumo's signed-in browser.
	const sec = "local-cli-secret-for-test-approval"
	sum := sha256.Sum256([]byte(sec))
	verifier := base64.RawURLEncoding.EncodeToString(sum[:])

	var asked api.LocalLoginReply
	if code := l.do("bare", "POST", "/v1/internal/local/login", api.LocalLogin{Verifier: verifier}, &asked); code != http.StatusAccepted {
		t.Fatalf("start gated local login: %d %+v", code, asked)
	}
	if !asked.Pending || asked.ID == "" || asked.Code == "" || asked.URL != "https://ir.example.com/_ir/app" {
		t.Fatalf("unexpected pending reply: %+v", asked)
	}

	var still api.LocalLoginReply
	if code := l.do("bare", "POST", "/v1/internal/local/login", api.LocalLogin{ID: asked.ID, Secret: sec}, &still); code != http.StatusAccepted || !still.Pending {
		t.Fatalf("poll before approval: %d %+v", code, still)
	}

	if code := kumoBrowser.do("POST", "/_ir/api/app/code", map[string]any{"code": asked.Code}, nil); code != http.StatusOK {
		t.Fatalf("type its code: %d", code)
	}
	if code := kumoBrowser.do("POST", "/_ir/api/app/answer", map[string]any{"id": asked.ID, "allow": true}, nil); code != http.StatusOK {
		t.Fatalf("approve local login: %d", code)
	}

	var got api.LocalLoginReply
	if code := l.do("bare", "POST", "/v1/internal/local/login", api.LocalLogin{ID: asked.ID, Secret: sec}, &got); code != http.StatusOK {
		t.Fatalf("poll after approval: %d %+v", code, got)
	}
	if got.Pending || got.Login != kumoMe.Login || got.Token == "" || got.Device == "" {
		t.Fatalf("approved local login: %+v", got)
	}

	var who api.Me
	as := http.Header{HeaderLocalLogin: {got.Token}, "X-Test-Bare": {"1"}}
	if code := l.doWith("bare", "GET", "/v1/internal/me", nil, &who, as); code != http.StatusOK || who.Login != kumoMe.Login || !who.Local {
		t.Fatalf("speaking with approved local login: %d %+v", code, who)
	}
}

// Kernel socket peer-PID verification prevents processes spawned inside managed terminals or
// hosted sessions from stripping X-Iridium-* headers (e.g. curl --unix-socket) to impersonate
// the bare host in person.
func TestSocketPeerBlocksHeaderStrippedEscape(t *testing.T) {
	for i, arg := range os.Args {
		if arg == "--" && i+4 < len(os.Args) && os.Args[i+1] == "socket-peer-probe" {
			runSocketPeerProbe(os.Args[i+2], os.Args[i+3], os.Args[i+4])
			return
		}
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("kernel unix socket peer PID supported on linux and darwin")
	}
	t.Parallel()
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	me := l.s.meID()
	l.want(200, "socket", "PUT", "/v1/internal/machines/host/master", api.SetMaster{Who: l.s.personID(me)}, nil)

	probeCmd := func(mode string) string {
		return fmt.Sprintf("unset IRIDIUM_SESSION IRIDIUM_TURN IRIDIUM_TERM IRIDIUM_SCRIPT; %q -test.run=^TestSocketPeerBlocksHeaderStrippedEscape$ -- socket-peer-probe %q %q %q",
			os.Args[0], mode, l.cfg.SocketPath(), me)
	}

	// 1. A Link-bound command terminal (Michie's exact curl --unix-socket vector): headerless
	// requests over ir.sock are bound to the Link terminal by kernel peer PID and refused.
	linkLine := probeCmd("term")
	linkTerm := l.s.terms.Add(term.Info{
		ID:   l.s.terms.NewID(),
		Line: linkLine,
		Turn: "turn-1",
		LinkCommand: &term.LinkCommand{
			App:     "peer-node",
			Agent:   "agent:remote-sess",
			Session: "remote-sess",
		},
	}, 80, 24)
	if err := term.Local(linkTerm, term.Argv(nil, linkLine), nil, l.work); err != nil {
		if err == pty.ErrUnsupported {
			t.Skip("no pty")
		}
		t.Fatal(err)
	}
	linkTerm.Settle(context.Background(), 0)
	lines, _, _, _ := linkTerm.Screen("", 0)
	scr := strings.Join(lines, "\n")
	if !strings.Contains(scr, "PROBE_ALL_403") {
		t.Fatalf("Link command terminal escaped bare host check:\n%s", scr)
	}

	// 2. An interactive web terminal of this Iridium (no Turn, env cleared): still recognized as
	// ownTerm by kernel peer PID, so host-only in-person escalations and forged terminal IDs are refused.
	webLine := probeCmd("term")
	webTerm := l.s.terms.Add(term.Info{
		ID:   l.s.terms.NewID(),
		Line: webLine,
	}, 80, 24)
	if err := term.Local(webTerm, term.Argv(nil, webLine), nil, l.work); err != nil {
		t.Fatal(err)
	}
	webTerm.Settle(context.Background(), 0)
	lines, _, _, _ = webTerm.Screen("", 0)
	scr = strings.Join(lines, "\n")
	if !strings.Contains(scr, "PROBE_ALL_403") {
		t.Fatalf("web terminal escaped ownTerm check:\n%s", scr)
	}

	// 3. A channel script stripping IRIDIUM_SCRIPT: recognized by kernel peer PID as that script
	// (an agent), never the bare host.
	other := l.addGuest("other")
	if err := l.s.st.ChangeAccess(store.Host, l.s.personID(other), l.s.personID(me), &store.Access{Bash: true, All: true}); err != nil {
		t.Fatal(err)
	}
	ch := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work)})
	var sc api.Script
	l.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/scripts", api.NewScript{
		Name: "probe",
		Run:  probeCmd("script"),
		On:   []api.Trigger{{Command: "probe"}},
	}, &sc)
	var run api.ScriptRun
	l.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/scripts/probe/run", api.ScriptTry{}, &run)
	if !strings.Contains(run.Out, "PROBE_ALL_403") {
		t.Fatalf("channel script escaped bare host check: out=%q err=%q", run.Out, run.Err)
	}
}

func runSocketPeerProbe(mode, sockPath, targetLogin string) {
	hc := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sockPath)
		},
	}}
	send := func(method, path string, body any, extra map[string]string) int {
		var r *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		} else {
			r = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, "http://localhost"+path, r)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		resp, err := hc.Do(req)
		if err != nil {
			fmt.Printf("ERR %s %s: %v\n", method, path, err)
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	checks := []struct {
		name string
		code int
	}{
		{"local/login", send("POST", "/v1/internal/local/login", map[string]any{"login": targetLogin}, nil)},
		{"invites", send("POST", "/v1/internal/invites", map[string]any{"login": targetLogin}, nil)},
		{"master", send("PUT", "/v1/internal/machines/host/master", map[string]any{"who": targetLogin}, nil)},
		{"public/local", send("POST", "/v1/internal/public/local", nil, nil)},
	}
	if mode == "term" {
		checks = append(checks, struct {
			name string
			code int
		}{"forge-term", send("GET", "/v1/internal/me", nil, map[string]string{HeaderTerm: "t-dead"})})
	} else if mode == "script" {
		checks = append(checks, struct {
			name string
			code int
		}{"forge-script", send("GET", "/v1/internal/me", nil, map[string]string{HeaderScript: "other/script"})})
	}
	for _, c := range checks {
		if c.code != http.StatusForbidden {
			fmt.Printf("FAIL %s: got %d\n", c.name, c.code)
			return
		}
	}
	fmt.Println("PROBE_ALL_403")
}
