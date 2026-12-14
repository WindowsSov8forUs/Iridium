package cli

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// A terminal's login (docs/web.md "命令行"): ir login asks as 添加设备 does, with a key made
// here; the chat, with no Iridium answering on this computer's socket, talks to the one logged
// in to, its REST and its event stream, by the device's cookie, the next one signed for; several:
// named by --server, else a list to pick from. ir logout ends it.
func TestChatServer(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the state directory as on Linux (XDG_STATE_HOME)")
	}
	var mu sync.Mutex
	var pub []byte
	var asked map[string]any
	polls, cookies, out := 0, 0, false
	seen := map[string][2]string{} // path: its cookie and Origin
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		cookie := ""
		if c, err := r.Cookie(loginCookie); err == nil {
			cookie = c.Value
		}
		seen[r.URL.Path] = [2]string{cookie, r.Header.Get("Origin")}
		var body map[string]any
		if r.Method == http.MethodPost {
			json.NewDecoder(r.Body).Decode(&body)
		}
		str := func(k string) string { s, _ := body[k].(string); return s }
		reply := func(v any) { json.NewEncoder(w).Encode(v) }
		in := cookie != "" && cookie == "c"+string(rune('0'+cookies)) && !out
		switch r.URL.Path {
		case "/_ir/api/app/start":
			asked = body
			reply(map[string]any{"id": "req1", "code": "ABC-DEF", "number": 47, "url": ts.URL + "/_ir/app?id=req1"})
		case "/_ir/api/app/poll":
			if sum := sha256.Sum256([]byte(str("secret"))); str("id") != "req1" || base64.RawURLEncoding.EncodeToString(sum[:]) != asked["verifier"] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if polls++; polls < 2 {
				reply(map[string]string{"status": "pending"})
				return
			}
			reply(map[string]string{"status": "allowed", "ticket": "t1", "name": "kumo"})
		case "/_ir/api/app/finish":
			if str("ticket") != "t1" || r.Header.Get("Origin") != ts.URL {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			pub, _ = base64.RawURLEncoding.DecodeString(str("key"))
			reply(map[string]any{"ok": true, "name": "kumo", "device": "dev1"})
		case "/_ir/api/device/challenge":
			reply(map[string]string{"nonce": "n1"})
		case "/_ir/api/device/renew":
			k, err := x509.ParsePKIXPublicKey(pub)
			sig, _ := base64.RawURLEncoding.DecodeString(str("signature"))
			h := sha256.Sum256([]byte("iridium-device-proof\n" + ts.URL + "\ndev1\n" + str("nonce")))
			if err != nil || out || len(sig) != 64 || str("device") != "dev1" ||
				!ecdsa.Verify(k.(*ecdsa.PublicKey), h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			cookies++
			http.SetCookie(w, &http.Cookie{Name: loginCookie, Value: "c" + string(rune('0'+cookies)), Path: "/", MaxAge: 600})
			reply(map[string]any{"ok": true, "until": time.Now().Add(10 * time.Minute).UnixMilli()})
		case "/_ir/api/logout":
			out = in
		case "/v1/meta":
			if !in {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			reply(satori.Meta{Logins: []satori.Login{{Platform: "ir_web", User: &satori.User{ID: "kumo"}}}})
		case "/v1/events":
			if !in || r.Header.Get("Origin") != ts.URL {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			c.Write(r.Context(), websocket.MessageText, []byte(`{"op":4}`))
			c.Close(websocket.StatusNormalClosure, "")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	tmp := t.TempDir()
	t.Setenv("IRIDIUM_SOCKET", filepath.Join(tmp, "none.sock"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	was := loginPoll
	loginPoll = 10 * time.Millisecond
	t.Cleanup(func() { loginPoll = was })

	// None logged in to, and no Iridium here.
	if err := chatEnv("", newEnv(io.Discard, io.Discard)); err == nil || !strings.Contains(err.Error(), "ir login") {
		t.Fatalf("none: %v", err)
	}
	// An agent's ir logs in for nobody.
	var said strings.Builder
	if code := loginCmd([]string{ts.URL}, io.Discard, &said); code == 0 || polls != 0 {
		t.Fatalf("ir login by an agent: %d %s", code, said.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	at, code := "", ""
	k, err := askLogin(ctx, ts.URL, func(a, c string) { at, code = a, c })
	if err != nil || k.Device != "dev1" || k.Name != "kumo" || k.URL != ts.URL || code != "47" || at != ts.URL+"/_ir/app?id=req1" {
		t.Fatalf("login: %v %+v (%s %s)", err, k, at, code)
	}
	if asked["cli"] != true || asked["name"] == "" {
		t.Fatalf("asked as %v", asked)
	}
	if err := k.save(); err != nil {
		t.Fatal(err)
	}
	dir, _ := loginsDir()
	if st, err := os.Stat(filepath.Join(dir, k.key()+".json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("its file: %v %v", err, st)
	}

	e := newEnv(io.Discard, io.Discard)
	if err := chatEnv("", e); err != nil || e.server != ts.URL {
		t.Fatalf("the one logged in to: %v %q", err, e.server)
	}
	if lg, err := e.login(); err != nil || lg.User.ID != "kumo" {
		t.Fatalf("meta: %v %+v", err, lg)
	}
	ws, _, err := websocket.Dial(ctx, "ws://ir/v1/events", &websocket.DialOptions{HTTPClient: e.hc})
	if err != nil {
		t.Fatal(err)
	}
	if _, b, err := ws.Read(ctx); err != nil || string(b) != `{"op":4}` {
		t.Fatalf("the stream: %v %s", err, b)
	}
	ws.CloseNow()
	mu.Lock()
	if seen["/v1/meta"] != [2]string{"c1", ts.URL} || seen["/v1/events"] != [2]string{"c1", ts.URL} || cookies != 1 {
		t.Errorf("the cookie and Origin: %v (%d cookies)", seen, cookies)
	}
	// Its cookie ended there sooner than said: the next, and the request again.
	cookies++
	mu.Unlock()
	if _, err := e.login(); err != nil {
		t.Fatalf("meta after its cookie ended: %v", err)
	}
	e.as = nil
	if lg, err := e.login(); err != nil || lg.User.ID != "kumo" || cookies != 3 {
		t.Fatalf("meta by the next cookie: %v %+v (%d cookies)", err, lg, cookies)
	}
	// The cookie goes to its Iridium only.
	if _, err := e.hc.Get("http://elsewhere/v1/meta"); err == nil {
		t.Error("a request to another host went")
	}

	// Two: one named (by its name or address), or a list to pick from.
	other := keptLogin{URL: "https://ir.example.com", Device: "d", Key: k.Key, Name: "kumo"}
	if err := other.save(); err != nil {
		t.Fatal(err)
	}
	var many *errServers
	if err := chatEnv("", newEnv(io.Discard, io.Discard)); !errors.As(err, &many) || len(many.List) != 2 || many.List[1].Name != "ir.example.com" {
		t.Fatalf("two: %v", err)
	}
	for _, arg := range []string{"ir.example.com", "https://ir.example.com/", "IR.example.com"} {
		e := newEnv(io.Discard, io.Discard)
		if err := chatEnv(arg, e); err != nil || e.server != "https://ir.example.com" {
			t.Errorf("--server %s: %v %q", arg, err, e.server)
		}
	}
	if err := chatEnv("nowhere.example.com", newEnv(io.Discard, io.Discard)); err == nil {
		t.Error("--server not logged in to")
	}

	// ir logout: ended there, its file gone; the key signs for nothing more.
	if code := logoutCmd([]string{ts.URL}, io.Discard, io.Discard); code != 0 || !out {
		t.Fatalf("logout: %d, ended there %v", code, out)
	}
	if got := keptLogins(); len(got) != 1 || got[0].URL != "https://ir.example.com" {
		t.Fatalf("kept after logout: %+v", got)
	}
	if _, err := (&loginTransport{k: k}).cookieNow(ctx); !errors.Is(err, errLoginGone) {
		t.Fatalf("its key after logout: %v", err)
	}
}

// WATCH only snapshots new keys. A chat switching channels must keep
// the state of a shared agent and forget one that stayed in the old channel.
func TestChatSwitchSharedAgent(t *testing.T) {
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body := "{}"
		if r.URL.Path == "/v1/internal/channels/b/members" {
			body = `{"channel":"b","members":[{"session":"shared"},{"session":"new"}]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	c := newChat(&env{hc: hc, server: "test", as: &satori.Login{User: &satori.User{ID: "me"}}}, nil, io.Discard, 80, 24)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c.ctx, c.ch = ctx, "a"
	c.members.Members = []api.ChannelMember{{Session: "shared"}, {Session: "left"}}
	c.watch()
	c.state("session:shared", json.RawMessage(`{"id":"shared","model":"original","status":"idle"}`))
	old := json.RawMessage(`{"id":"left","status":"running"}`)
	c.state("session:left", old)
	c.open("b")
	for c.members.Channel != "b" || c.loading {
		select {
		case f := <-c.do:
			f()
		case <-ctx.Done():
			t.Fatal("channel did not open")
		}
	}
	if c.states["shared"].Model != "original" {
		t.Error("lost the shared agent's state")
	}
	if c.busy() {
		t.Error("a departed agent still marks the channel busy")
	}
	// A final update may still be in flight when the new WATCH is sent.
	c.state("session:left", old)
	if c.busy() {
		t.Error("an old update brought the departed agent back")
	}
	c.state("session:new", json.RawMessage(`{"id":"new","status":"running"}`))
	if !c.busy() {
		t.Error("missing the new agent's state")
	}
	c.state("session:new", json.RawMessage("null"))
	if c.busy() {
		t.Error("a cleared session still marks the channel busy")
	}
}
