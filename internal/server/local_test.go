package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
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
		if me.App != gate.HostID || me.Login != "" || !me.Local || me.Web || me.Guest {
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
