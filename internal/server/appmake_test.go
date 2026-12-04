package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	pngenc "image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/secrets"
)

// An app made by hand (kumo, 2026-12-02: Koishi connects the standard Satori way): a non-guest
// person or the host makes it and its TOKEN, once, with its login bot approved; the TOKEN speaks
// Satori (its platform, as bot) and opens the event stream; a new one voids the old at once and
// closes the stream it had open. An app and a guest may do neither (an agent asks: TestAgentMakesApp);
// a bad name 422, a taken one 409; a computer's TOKEN is not renewed here.
func TestMakeApp(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	kumo := enter(l, inv.URL)

	var tok api.Token
	if code := kumo.do("POST", "/v1/internal/apps", api.NewApp{Name: "koishi"}, &tok); code != 200 || tok.Token == "" || tok.App.Name != "koishi" {
		t.Fatalf("made: %d %+v", code, tok)
	}
	bot := l.botOf(tok.App.ID)
	var e api.Error
	if code := kumo.do("POST", "/v1/internal/apps", api.NewApp{Name: "koishi"}, &e); code != 409 || e.Code != "name_taken" {
		t.Fatalf("a taken name: %d %+v", code, e)
	}
	if code := kumo.do("POST", "/v1/internal/apps", api.NewApp{Name: "主机"}, &e); code != 422 || e.Code != "bad_name" {
		t.Fatalf("a bad name: %d %+v", code, e)
	}
	l.want(403, tok.Token, "POST", "/v1/internal/apps", api.NewApp{Name: "apps"}, nil)

	// Satori: its platform, as bot, at once (no login to approve).
	if code, e := l.satoriCall(tok, bot, "channel.list", map[string]any{}, nil); code != 200 {
		t.Fatalf("channel.list as bot: %d %+v", code, e)
	}
	w := l.satoriDial(nil)
	w.send(satori.OpIdentify, satori.Identify{Token: tok.Token})
	var ready satori.Ready
	if op, err := w.read(&ready); op != satori.OpReady || err != nil || len(ready.Logins) != 1 || ready.Logins[0].User.ID != bot {
		t.Fatalf("ready: %d %v %+v", op, err, ready)
	}

	// A new TOKEN: the old one void, the stream closed now.
	var nt api.AppToken
	l.want(200, "socket", "POST", "/v1/internal/apps/koishi/token", nil, &nt)
	if nt.Token == "" || nt.Token == tok.Token {
		t.Fatalf("renewed: %+v", nt)
	}
	done := make(chan error, 1)
	go func() {
		for {
			if _, err := w.read(nil); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the old TOKEN's stream still open")
	}
	if code, _ := l.satoriCall(tok, bot, "channel.list", map[string]any{}, nil); code != 401 {
		t.Fatalf("the old TOKEN: %d", code)
	}
	if code, e := l.satoriCall(api.Token{App: tok.App, Token: nt.Token}, bot, "channel.list", map[string]any{}, nil); code != 200 {
		t.Fatalf("the new TOKEN: %d %+v", code, e)
	}

	// A guest: neither.
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true}, &inv)
	pad := enter(l, inv.URL)
	if code := pad.do("POST", "/v1/internal/apps", api.NewApp{Name: "padbot"}, nil); code != 403 {
		t.Fatalf("made by a guest: %d", code)
	}
	if code := pad.do("POST", "/v1/internal/apps/koishi/token", nil, nil); code != 403 {
		t.Fatalf("renewed by a guest: %d", code)
	}

	// A computer's TOKEN is its executor's: not here.
	pc := l.newApp("pc")
	if err := l.s.st.SetMachine(pc.App.ID, mustJSON(keptComputer{Computer: api.Computer{OS: "linux", Agents: []api.ExecAgent{}}, MachineID: "pc-hash"})); err != nil {
		t.Fatal(err)
	}
	l.want(422, "socket", "POST", "/v1/internal/apps/pc/token", nil, nil)
}

// An agent asks for an app as for a credential (kumo, 2026-12-02): a need (app_make) a person
// allows; allowed, the app is made and its TOKEN stored as the credential (the name given, else
// <NAME>_TOKEN), which speaks Satori; the agent hears the app, the credential and the address,
// never the TOKEN. Denied, nothing is made. A new TOKEN asked for (app_token) replaces the
// credential's value and voids the old.
func TestAgentMakesApp(t *testing.T) {
	t.Parallel()
	l := start(t)
	// ask is the agent's call to path with body: its need, the raw answers kept.
	var said strings.Builder
	ask := func(path string, body any) api.Need {
		t.Helper()
		var raw string
		if code := l.do("agent", "POST", path, body, &raw); code != 202 {
			t.Fatalf("%s: %d %s", path, code, raw)
		}
		said.WriteString(raw)
		var p api.Pending
		json.Unmarshal([]byte(raw), &p)
		return p.Need
	}
	state := func(id string) api.NeedState {
		t.Helper()
		var raw string
		l.do("agent", "GET", "/v1/internal/needs/"+id, nil, &raw)
		said.WriteString(raw)
		var st api.NeedState
		json.Unmarshal([]byte(raw), &st)
		return st
	}

	// Denied: nothing made.
	nd := ask("/v1/internal/apps", api.NewApp{Name: "denied-bot"})
	if nd.Kind != api.NeedAppMake || nd.Name != "denied-bot" || len(nd.Secrets) != 1 || nd.Secrets[0] != "DENIED_BOT_TOKEN" {
		t.Fatalf("the need: %+v", nd)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: false}, nil)
	if st := state(nd.ID); st.State != "denied" {
		t.Fatalf("denied: %+v", st)
	}
	if _, ok := l.s.gate().Find("denied-bot"); ok {
		t.Fatal("made though denied")
	}

	// Allowed: made, its TOKEN the credential KOISHI.
	nd = ask("/v1/internal/apps", api.NewApp{Name: "koishi", Secret: "KOISHI"})
	var e api.Error
	if code := l.do("agent", "POST", "/v1/internal/apps", api.NewApp{Name: "主机"}, &e); code != 422 || e.Code != "bad_name" {
		t.Fatalf("a bad name asked: %d %+v", code, e)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: true}, nil)
	st := state(nd.ID)
	info, ok := l.s.gate().Find("koishi")
	if st.State != "allowed" || !ok || st.App != info.ID || st.Secret != "KOISHI" || st.Endpoint == "" {
		t.Fatalf("allowed: %+v", st)
	}
	bot := l.botOf(info.ID)
	tok, err := l.s.st.SecretValue("KOISHI")
	if err != nil || !strings.HasPrefix(tok, "ir_") {
		t.Fatalf("the credential: %q %v", tok, err)
	}
	app := api.Token{App: api.App{ID: info.ID}, Token: tok}
	if code, e := l.satoriCall(app, bot, "channel.list", map[string]any{}, nil); code != 200 {
		t.Fatalf("the credential's TOKEN on Satori: %d %+v", code, e)
	}

	// A new TOKEN asked for: the credential's value replaced, the old TOKEN void.
	nd = ask("/v1/internal/apps/koishi/token", api.RenewAppToken{Secret: "KOISHI"})
	if nd.Kind != api.NeedAppToken || nd.App == nil || nd.App.ID != info.ID || !nd.Replace {
		t.Fatalf("the token need: %+v", nd)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: true}, nil)
	if st := state(nd.ID); st.State != "allowed" || st.Secret != "KOISHI" {
		t.Fatalf("renewed: %+v", st)
	}
	again, _ := l.s.st.SecretValue("KOISHI")
	if again == tok || !strings.HasPrefix(again, "ir_") {
		t.Fatalf("the credential after: %q", again)
	}
	if code, _ := l.satoriCall(app, bot, "channel.list", map[string]any{}, nil); code != 401 {
		t.Fatalf("the old TOKEN: %d", code)
	}
	// Nothing the agent heard has a TOKEN in it.
	if strings.Contains(said.String(), "ir_") {
		t.Fatalf("a TOKEN told to the agent: %s", said.String())
	}
}

func TestTokenSecretName(t *testing.T) {
	for in, want := range map[string]string{"koishi": "KOISHI_TOKEN", "my-bot 2": "MY_BOT_2_TOKEN", "群机器人": "APP_TOKEN", "3d": "APP_3D_TOKEN"} {
		if got := tokenSecretName(in); got != want || !secrets.ValidName(got) {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A bot's name and face are Iridium's to say (kumo, 2026-12-02): an app's one login is the app
// by name and face in READY and login.get (the face a data: URL), and login-updated tells it as
// the app's name or face changes; an event's login carries no face.
func TestBotIdentity(t *testing.T) {
	t.Parallel()
	l := start(t)
	var tok api.Token
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "koishi"}, &tok)
	bot := l.botOf(tok.App.ID)
	w := l.satoriDial(nil)
	w.send(satori.OpIdentify, satori.Identify{Token: tok.Token})
	var ready satori.Ready
	if op, err := w.read(&ready); op != satori.OpReady || err != nil || len(ready.Logins) != 1 {
		t.Fatalf("READY: %d %v %+v", op, err, ready)
	}
	if u := ready.Logins[0].User; u.ID != bot || u.Name != "koishi" || !u.IsBot || u.Avatar != "" {
		t.Fatalf("READY's user: %+v", u)
	}

	var png bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	if err := pngenc.Encode(&png, img); err != nil {
		t.Fatal(err)
	}
	var raw string
	if code := l.doWith("socket", "PUT", "/v1/internal/apps/koishi/profile", map[string]string{"name": "kbot", "avatar": base64.StdEncoding.EncodeToString(png.Bytes())}, &raw,
		http.Header{"Content-Type": {"application/json"}}); code != 200 {
		t.Fatalf("profile: %d %s", code, raw)
	}
	up := w.event(func(ev satori.Event) bool { return ev.Type == "login-updated" && ev.Login.User.Avatar != "" })
	if u := up.Login.User; u.ID != bot || u.Name != "kbot" || !strings.HasPrefix(u.Avatar, "data:image/") {
		t.Fatalf("login-updated: %+v", u)
	}
	var got satori.Login
	if code, e := l.satoriCall(tok, bot, "login.get", nil, &got); code != 200 || got.User.Name != "kbot" || !strings.HasPrefix(got.User.Avatar, "data:image/") {
		t.Fatalf("login.get: %d %+v %+v", code, e, got.User)
	}
}
