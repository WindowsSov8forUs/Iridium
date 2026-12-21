package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The app's login (docs/app.md "登录", internal/webapp/applogin.go): its web view has no passkey,
// so the person allows it from the system's browser, where theirs is. The app holds a secret the
// browser never sees; only with it does the Iridium hand over the ticket that logs the web view in.
// An issued link needs no passkey: the app's own window opens it (joinInApp), no browser.

var httpc = &http.Client{Timeout: 15 * time.Second}

// pollEvery: how often the app asks whether its login is allowed.
var pollEvery = 2 * time.Second

type loginStart struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	// Number: the one to pick in the browser (number matching, 2026-12-08); 0 from an Iridium
	// from before, which shows its code instead.
	Number int    `json:"number"`
	URL    string `json:"url"`
	// Join: an issued link the app's own window opens logs in by this request too (joinInApp);
	// an Iridium from before 2026-12-07 says nothing: the browser's way.
	Join bool `json:"join"`
	// OneKey: allowed by one key in a browser on this network (kumo, 2026-12-08): no number shown
	// till the poll says seen (the page offers numbers: a browser elsewhere), then Number.
	OneKey bool `json:"oneKey"`
}

// logins: one at a time; a new one, to any Iridium, ends the one before. The picker shows one
// wait, and a new address pressed while an old one waited did nothing (StarFreedomX, 2026-11-23).
var logins = struct {
	mu   sync.Mutex
	at   string
	stop context.CancelFunc
}{}

// stopLogins ends the wait for any login (one at a time: another is begun).
func stopLogins() {
	logins.mu.Lock()
	defer logins.mu.Unlock()
	if logins.stop != nil {
		logins.stop()
		logins.at, logins.stop = "", nil
	}
}

// stopLogin ends the wait for server's login, if one waits (its Iridium removed from the list).
func stopLogin(server string) {
	logins.mu.Lock()
	defer logins.mu.Unlock()
	if logins.at == server && logins.stop != nil {
		logins.stop()
		logins.at, logins.stop = "", nil
	}
}

// browserLogin asks server for a login, opens its page in the browser, tells said the code to
// check, and once the person allows it calls done with the address that logs the web view in.
func browserLogin(server, name string, open func(string) error, said func(map[string]string), done func(link, who string)) {
	ctx, cancel := context.WithTimeout(context.Background(), 11*time.Minute)
	logins.mu.Lock()
	if logins.stop != nil {
		logins.stop()
	}
	logins.at, logins.stop = server, cancel
	logins.mu.Unlock()
	go func() {
		defer cancel()
		ticket, who, err := loginFlow(ctx, server, name, open, said)
		switch {
		case errors.Is(err, context.Canceled):
		case err != nil:
			said(map[string]string{"error": err.Error()})
		default:
			done(server+"/_ir/app/finish?ticket="+ticket, who)
		}
	}()
}

// startLogin asks server for the app's login (app/start) as the computer name: the request, and
// the secret only the app holds.
func startLogin(ctx context.Context, server, name string) (loginStart, string, error) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	secret := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(secret))
	var st loginStart
	start := map[string]string{"name": name, "verifier": base64.RawURLEncoding.EncodeToString(sum[:])}
	if err := post(ctx, server+"/_ir/api/app/start", start, &st); err != nil {
		return st, "", fmt.Errorf("无法登录：%v", err)
	}
	if !strings.HasPrefix(st.URL, server+"/") || st.ID == "" {
		return st, "", errors.New("无法登录：服务器给的地址不对")
	}
	return st, secret, nil
}

// joinInApp is where the app's own window logs in to server by an issued link (invite, its
// /_ir/join#…) with no browser (docs/app.md "登录", kumo, 2026-12-07): its request asked for
// (app/start, as the browser's way: the name of the device), the link carrying it.
// The window makes its key there and enters; the device is the app's, its computer the login's.
// asked: the name a new login is offered. ok false: server knows no such way (one from before),
// or the link has no token: the browser's way then.
func joinInApp(ctx context.Context, server, invite, name, asked string) (link string, ok bool, err error) {
	if _, tok, _ := strings.Cut(invite, "#"); tok == "" {
		return "", false, nil
	}
	st, secret, err := startLogin(ctx, server, name)
	if err != nil || !st.Join {
		return "", false, err
	}
	link, ok = appJoinLink(server, invite, st.ID, secret, asked)
	return link, ok, nil
}

// appJoinLink is invite as the app's window opens it at server: the request id and its secret
// after the token in the fragment (never sent, never in a log; the page takes it out of the
// address bar), the name offered in the query.
func appJoinLink(server, invite, id, secret, asked string) (string, bool) {
	_, tok, _ := strings.Cut(invite, "#")
	tok, _, _ = strings.Cut(tok, "&")
	if tok == "" || id == "" || secret == "" {
		return "", false
	}
	q := ""
	if asked = strings.TrimSpace(asked); asked != "" {
		q = "?" + url.Values{"name": {asked}}.Encode()
	}
	frag := tok + "&" + url.Values{"app": {id}, "secret": {secret}}.Encode()
	return server + "/_ir/join" + q + "#" + frag, true
}

// loginFlow is the ticket, and the name of the login that allowed it.
func loginFlow(ctx context.Context, server, name string, open func(string) error, said func(map[string]string)) (string, string, error) {
	st, secret, err := startLogin(ctx, server, name)
	if err != nil {
		return "", "", err
	}
	number := func() { said(map[string]string{"number": strconv.Itoa(st.Number)}) }
	switch {
	case st.OneKey:
		said(map[string]string{"allow": "1"})
	case st.Number > 0:
		number()
	default:
		said(map[string]string{"code": st.Code})
	}
	if err := open(st.URL); err != nil {
		return "", "", fmt.Errorf("无法打开浏览器：%v", err)
	}
	told := !st.OneKey || st.Number == 0
	for {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(pollEvery):
		}
		var p struct {
			Status, Ticket, Name string
			Seen                 bool
		}
		err := post(ctx, server+"/_ir/api/app/poll", map[string]string{"id": st.ID, "secret": secret}, &p)
		var se statusError
		switch {
		case err == nil && p.Status == "pending" && p.Seen && !told:
			told = true
			number() // a browser elsewhere offers numbers: this one to pick
		case errors.As(err, &se) && se == http.StatusNotFound:
			return "", "", errors.New("已过期，请重新登录")
		case err != nil:
			continue // a weak link: asked again
		case p.Status == "denied":
			return "", "", errors.New("已拒绝")
		case p.Status == "allowed" && p.Ticket != "":
			return p.Ticket, p.Name, nil
		}
	}
}

type statusError int

func (e statusError) Error() string { return http.StatusText(int(e)) }

func post(ctx context.Context, url string, body, into any) error {
	_, err := postJSON(ctx, httpc, "", url, body, into)
	return err
}

// postJSON also returns the response headers for native device renewal.
func postJSON(ctx context.Context, client *http.Client, origin, url string, body, into any) (http.Header, error) {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, statusError(res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	return res.Header, json.Unmarshal(data, into)
}

// isIridium: does address answer as an Iridium (its /_ir/health)? Not one, not added.
func isIridium(ctx context.Context, address string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/_ir/health", nil)
	if err != nil {
		return err
	}
	res, err := httpc.Do(req)
	if err != nil {
		return fmt.Errorf("连不上 %s", hostOf(address))
	}
	defer res.Body.Close()
	var h struct{ OK bool }
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&h) != nil || !h.OK {
		return fmt.Errorf("%s 不是 Iridium 服务器", hostOf(address))
	}
	return nil
}

// refreshFaces fetches each Iridium's face (GET /v1/internal/face: a data: URL, "" for none) and
// keeps them; changed: one is not what it was. One that does not answer keeps the one it had.
func refreshFaces(c Config) (Config, bool) {
	faces := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, s := range c.Servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/v1/internal/face", nil)
			if err != nil {
				return
			}
			res, err := httpc.Do(req)
			if err != nil {
				return
			}
			defer res.Body.Close()
			face := ""
			switch res.StatusCode {
			case http.StatusOK:
				b, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
				ct := res.Header.Get("Content-Type")
				if err != nil || !strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "image/svg") {
					return
				}
				face = smallFace("data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(b))
			case http.StatusNotFound:
			default:
				return
			}
			mu.Lock()
			faces[s.URL] = face
			mu.Unlock()
		}()
	}
	wg.Wait()
	changed := false
	for _, s := range c.Servers {
		if f, ok := faces[s.URL]; ok && f != s.Face {
			changed = true
		}
	}
	if !changed {
		return c, false
	}
	c, err := updateConfig(func(c *Config) {
		for i := range c.Servers {
			if f, ok := faces[c.Servers[i].URL]; ok {
				c.Servers[i].Face = f
			}
		}
	})
	return c, err == nil
}
