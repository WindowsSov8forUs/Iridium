package cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	irjoin "github.com/kumoSleeping/iridium/internal/computer/join"
)

// A person's ir at a terminal, logged in to another Iridium (docs/web.md "命令行"; kumo,
// 2026-12-04): ir login <address> asks that Iridium for a device's login as 添加设备 does
// (internal/webapp/applogin.go): a short code is shown here, a device of the person's already
// logged in there opens the address said, checks the code and allows it. The login is this
// terminal's own device there (listed and removed with the person's other devices), bound to a
// key made here and kept in a file only this user reads; its cookie lives ten minutes and the
// next is had by signing with the key. That Iridium lets such a login to what the chat uses alone.
//
// It replaces the computer's own TOKEN speaking as its owner (2026-12-03), which nobody allowed.

// keptLogin is a login of this terminal's at an Iridium, as kept.
type keptLogin struct {
	URL    string `json:"url"`    // its origin: https://host[:port]
	Device string `json:"device"` // the device's login there
	Key    string `json:"key"`    // the device's key: PKCS#8, base64
	Name   string `json:"name"`   // who it is there
}

// key is the name its file goes by: its host (and port), as a join's.
func (k keptLogin) key() string { return irjoin.KeyOf(k.URL) }

// loginsDir is where the logins are kept.
func loginsDir() (string, error) {
	base, err := irjoin.BaseDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "logins"), nil
}

// keptLogins are this terminal's logins, by key.
func keptLogins() []keptLogin {
	dir, err := loginsDir()
	if err != nil {
		return nil
	}
	es, _ := os.ReadDir(dir)
	var out []keptLogin
	for _, e := range es {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var k keptLogin
		if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && json.Unmarshal(b, &k) == nil && k.URL != "" && k.Device != "" && k.Key != "" {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b keptLogin) int { return strings.Compare(a.key(), b.key()) })
	return out
}

func (k keptLogin) save() error {
	dir, err := loginsDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(k)
	tmp := filepath.Join(dir, k.key()+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, k.key()+".json"))
}

func (k keptLogin) drop() {
	if dir, err := loginsDir(); err == nil {
		_ = os.Remove(filepath.Join(dir, k.key()+".json"))
	}
}

// loginHTTP is the client the login's own requests go by; a var for the tests.
var loginHTTP = &http.Client{
	Timeout: 30 * time.Second,
	// What is sent is that Iridium's: no redirect takes it elsewhere.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// loginPoll is how often an asked login is looked at.
var loginPoll = 2 * time.Second

// gatePost posts v to path at origin as the page's own request would be (its Origin), with
// cookie if any: the status, the answer read into out, the cookie set.
func gatePost(ctx context.Context, origin, path, cookie string, v, out any) (int, string, error) {
	b, _ := json.Marshal(v)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+path, bytes.NewReader(b))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: loginCookie, Value: cookie})
	}
	resp, err := loginHTTP.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if out != nil {
		_ = json.Unmarshal(body, out)
	}
	set := ""
	for _, c := range resp.Cookies() {
		if c.Name == loginCookie && c.MaxAge >= 0 {
			set = c.Value
		}
	}
	return resp.StatusCode, set, nil
}

// loginCookie is the cookie of a device's login (webapp.CookieName).
const loginCookie = "__Host-ir"

// errLoginGone: the login is no longer one there (removed, expired).
var errLoginGone = errors.New("登录已失效")

// loginCmd is ir login <address>: this terminal logged in to that Iridium, allowed on a device
// logged in there. For a person at a terminal: an agent's ir does not log in for anyone.
func loginCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "link" {
		e, err := detect()
		if err != nil {
			return failed(stderr, "login", err)
		}
		return loginLink(e, args[1:], stdout, stderr)
	}
	as := ""
	if len(args) >= 2 && args[len(args)-2] == "--as" {
		as, args = args[len(args)-1], args[:len(args)-2]
	} else if len(args) >= 1 && strings.HasPrefix(args[len(args)-1], "--as=") {
		as, args = strings.TrimPrefix(args[len(args)-1], "--as="), args[:len(args)-1]
	}
	if len(args) > 1 || len(args) == 1 && strings.HasPrefix(args[0], "-") {
		fmt.Fprint(stderr, "usage: ir login [<address>] [--as <name>]\n")
		return 2
	}
	if runByAgent() {
		fmt.Fprint(stderr, "ir login 要人在终端里运行\n")
		return 1
	}
	if len(args) == 0 || ownAddress(args[0]) {
		return localLoginCmd(as, stdout, stderr)
	}
	if as != "" {
		fmt.Fprint(stderr, "ir login: --as 只用于本机\n")
		return 2
	}
	address, err := irjoin.Address(args[0])
	if err != nil {
		return failed(stderr, "login", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 11*time.Minute)
	defer cancel()
	k, err := askLogin(ctx, address, func(at, number string) {
		fmt.Fprintf(stdout, "在已登录的设备上打开 %s\n选择 %s\n", at, number)
	})
	if err != nil {
		return failed(stderr, "login", err)
	}
	if err := k.save(); err != nil {
		return failed(stderr, "login", err)
	}
	fmt.Fprintf(stdout, "已登录 %s：%s\n", k.key(), k.Name)
	return 0
}

// askLogin asks the Iridium at address for a login of this terminal's and waits for a device
// there to allow it; said is told where and the number to pick there (an Iridium from before: its
// code to check).
func askLogin(ctx context.Context, address string, said func(at, number string)) (keptLogin, error) {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	sec := base64.RawURLEncoding.EncodeToString(secret)
	sum := sha256.Sum256([]byte(sec))
	var asked struct {
		ID, Code, URL string
		Number        int
	}
	start := map[string]any{"name": irjoin.MachineName(), "cli": true, "verifier": base64.RawURLEncoding.EncodeToString(sum[:])}
	status, _, err := gatePost(ctx, address, "/_ir/api/app/start", "", start, &asked)
	if err != nil {
		return keptLogin{}, err
	}
	if status != http.StatusOK || asked.ID == "" || asked.Code == "" {
		return keptLogin{}, fmt.Errorf("%s 不接受登录（HTTP %d）", address, status)
	}
	// Its own origin, as it says it (the address typed may be another name of it).
	origin := address
	if u, err := url.Parse(asked.URL); err == nil && u.Host != "" && u.Scheme != "" {
		origin = u.Scheme + "://" + u.Host
	}
	if origin != address {
		return keptLogin{}, fmt.Errorf("%s 的地址是 %s：ir login %s", address, origin, origin)
	}
	if asked.Number > 0 {
		said(asked.URL, strconv.Itoa(asked.Number))
	} else {
		said(asked.URL, asked.Code)
	}
	ticket, name := "", ""
	for ticket == "" {
		select {
		case <-ctx.Done():
			return keptLogin{}, errors.New("已过期")
		case <-time.After(loginPoll):
		}
		var st struct{ Status, Ticket, Name string }
		status, _, err := gatePost(ctx, origin, "/_ir/api/app/poll", "", map[string]string{"id": asked.ID, "secret": sec}, &st)
		switch {
		case err != nil:
		case status == http.StatusNotFound:
			return keptLogin{}, errors.New("已过期")
		case st.Status == "denied":
			return keptLogin{}, errors.New("已拒绝")
		case st.Status == "allowed":
			ticket, name = st.Ticket, st.Name
		}
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return keptLogin{}, err
	}
	pub, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return keptLogin{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return keptLogin{}, err
	}
	var done struct {
		OK           bool
		Name, Device string
	}
	status, _, err = gatePost(ctx, origin, "/_ir/api/app/finish", "", map[string]string{"ticket": ticket, "key": base64.RawURLEncoding.EncodeToString(pub)}, &done)
	if err != nil {
		return keptLogin{}, err
	}
	if status != http.StatusOK || done.Device == "" {
		return keptLogin{}, fmt.Errorf("登录未完成（HTTP %d）", status)
	}
	if done.Name != "" {
		name = done.Name
	}
	return keptLogin{URL: origin, Device: done.Device, Key: base64.StdEncoding.EncodeToString(der), Name: name}, nil
}

// logoutCmd is ir logout <address>: this terminal's login there ended, its file gone.
func logoutCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) > 1 || len(args) == 1 && strings.HasPrefix(args[0], "-") {
		fmt.Fprint(stderr, "usage: ir logout [<address>]\n")
		return 2
	}
	if len(args) == 0 || ownAddress(args[0]) {
		return localLogoutCmd(stdout, stderr)
	}
	for _, k := range keptLogins() {
		if !loginNamed(k, args[0]) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		t := &loginTransport{k: k}
		if c, err := t.cookieNow(ctx); err == nil {
			_, _, _ = gatePost(ctx, k.URL, "/_ir/api/logout", c, map[string]string{}, nil)
		}
		cancel()
		k.drop()
		fmt.Fprintf(stdout, "已退出 %s\n", k.key())
		return 0
	}
	fmt.Fprintf(stderr, "ir logout: 未登录 %s\n", args[0])
	return 1
}

// loginNamed: arg names k's Iridium, by its key or address.
func loginNamed(k keptLogin, arg string) bool {
	if strings.EqualFold(k.key(), arg) || strings.EqualFold(k.URL, strings.TrimRight(arg, "/")) {
		return true
	}
	u, err := irjoin.Address(arg)
	return err == nil && irjoin.KeyOf(u) == k.key()
}

// loginTransport sends ir's requests (to http://ir/…, the socket's) to the Iridium of k as its
// page would: the device's cookie, the next one had by the key before this one ends, the Origin
// on what changes something and on the event stream (ws://ir/v1/events, dialled through the same
// client). The cookie and the key go to that Iridium only.
type loginTransport struct {
	k  keptLogin
	rt http.RoundTripper

	mu     sync.Mutex
	cookie string
	until  time.Time
}

// cookieNow is a cookie good for a while yet: the one had, or the next, signed for.
func (t *loginTransport) cookieNow(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cookie != "" && time.Until(t.until) > 30*time.Second {
		return t.cookie, nil
	}
	return t.renewLocked(ctx)
}

// renewLocked proves the key and takes the next cookie.
func (t *loginTransport) renewLocked(ctx context.Context) (string, error) {
	der, err := base64.StdEncoding.DecodeString(t.k.Key)
	if err != nil {
		return "", errLoginGone
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	priv, ok := key.(*ecdsa.PrivateKey)
	if err != nil || !ok {
		return "", errLoginGone
	}
	var ch struct{ Nonce string }
	status, _, err := gatePost(ctx, t.k.URL, "/_ir/api/device/challenge", "", map[string]string{"device": t.k.Device}, &ch)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK || ch.Nonce == "" {
		return "", fmt.Errorf("%s: HTTP %d", t.k.key(), status)
	}
	h := sha256.Sum256([]byte("iridium-device-proof\n" + t.k.URL + "\n" + t.k.Device + "\n" + ch.Nonce))
	r, s, err := ecdsa.Sign(rand.Reader, priv, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64) // r‖s, as WebCrypto gives it
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	var got struct {
		OK    bool
		Until int64
	}
	status, cookie, err := gatePost(ctx, t.k.URL, "/_ir/api/device/renew", "",
		map[string]string{"device": t.k.Device, "nonce": ch.Nonce, "signature": base64.RawURLEncoding.EncodeToString(sig)}, &got)
	if err != nil {
		return "", err
	}
	if status == http.StatusForbidden {
		return "", fmt.Errorf("%w：ir login %s", errLoginGone, t.k.URL)
	}
	if status != http.StatusOK || cookie == "" {
		return "", fmt.Errorf("%s: HTTP %d", t.k.key(), status)
	}
	t.cookie, t.until = cookie, time.UnixMilli(got.Until)
	if got.Until == 0 {
		t.until = time.Now().Add(5 * time.Minute)
	}
	return cookie, nil
}

func (t *loginTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "ir" {
		return nil, errors.New("ir: a request to " + r.URL.Host + " is not this Iridium's")
	}
	base, err := url.Parse(t.k.URL)
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("not an address: %q", t.k.URL)
	}
	rt := t.rt
	if rt == nil {
		rt = http.DefaultTransport
	}
	send := func() (*http.Response, error) {
		cookie, err := t.cookieNow(r.Context())
		if err != nil {
			return nil, err
		}
		q := r.Clone(r.Context())
		q.URL.Scheme, q.URL.Host, q.Host = base.Scheme, base.Host, ""
		q.Header.Del("Authorization")
		q.Header.Set("Cookie", loginCookie+"="+cookie)
		if q.Method != http.MethodGet && q.Method != http.MethodHead || q.Header.Get("Upgrade") != "" {
			q.Header.Set("Origin", t.k.URL)
		}
		if r.GetBody != nil {
			if q.Body, err = r.GetBody(); err != nil {
				return nil, err
			}
		}
		return rt.RoundTrip(q)
	}
	resp, err := send()
	if err == nil && resp.StatusCode == http.StatusUnauthorized && (r.Body == nil || r.GetBody != nil) {
		// The cookie ended sooner than said (removed and logged in again, a clock apart): the next.
		resp.Body.Close()
		t.mu.Lock()
		t.cookie = ""
		t.mu.Unlock()
		return send()
	}
	return resp, err
}

// loginLink is ir login link <login>: a one-time link (10 minutes) that logs one more device in
// as login (POST internal/invites {login}; docs/web.md "签发"). It needs the public address; a
// person at this machine's own terminal, not this Iridium's web terminal (the daemon says).
func loginLink(e adminEnv, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(stderr, "usage: ir login link <login>\n")
		return 2
	}
	if !e.tty || e.agent {
		fmt.Fprint(stderr, "ir login link 要人在本机终端里运行\n")
		return 1
	}
	var me api.Me
	if _, err := e.call("GET", "/v1/internal/me", nil, &me); err != nil {
		return failed(stderr, "login", err)
	}
	if !me.Public {
		fmt.Fprint(stderr, "ir login link: 没有公网地址，链接用不了（先 ir public 开启）\n")
		return 1
	}
	var inv api.Invite
	if _, err := e.call("POST", "/v1/internal/invites", api.NewInvite{Login: args[0]}, &inv); err != nil {
		return failed(stderr, "login", err)
	}
	fmt.Fprintf(stdout, "登录  %s\n链接  %s（%s 前有效，用一次）\n", inv.Name, inv.URL, time.UnixMilli(inv.ExpiresAt).Format("15:04"))
	return 0
}
