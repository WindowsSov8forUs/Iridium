package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
)

// This computer's window is its Iridium's host with the public address on only with the local
// window's cookie (docs/public.md "本机窗口"; otae-c, 2026-12-01): the app asks the daemon for it
// over its socket (the host's own way in) and sets it in its pages' cookies before a page of it is
// made, and once the daemon answers after starting (the pages then load again).

// setCookie sets c in the app's pages' cookies; tests change it.
var setCookie = func(c mygo.Cookie) error { return mygo.Cookies.Set(c) }

// localWindowAsk asks this computer's Iridium for the local window's way in, over its socket.
var localWindowAsk = func(ctx context.Context) (api.LocalWindow, error) {
	var lw api.LocalWindow
	cfg, err := config.Load(localPath())
	if err != nil {
		return lw, err
	}
	hc := socketClient(cfg.SocketPath(), 5*time.Second)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://ir/v1/internal/public/local", nil)
	res, err := hc.Do(req)
	if err != nil {
		return lw, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return lw, fmt.Errorf("local window: %s", res.Status)
	}
	err = json.NewDecoder(res.Body).Decode(&lw)
	if err == nil && (lw.Cookie == "" || lw.CookieValue == "") {
		err = fmt.Errorf("local window: no cookie")
	}
	return lw, err
}

// localCookieFor is the cookie lw gives this computer's pages at address: HttpOnly, SameSite
// strict, of its host alone (no port: a cookie has none), not Secure (http on loopback).
func localCookieFor(address string, lw api.LocalWindow) (mygo.Cookie, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return mygo.Cookie{}, fmt.Errorf("local window: address %q", address)
	}
	return mygo.Cookie{
		Name: lw.Cookie, Value: lw.CookieValue, Domain: strings.ToLower(u.Hostname()), Path: "/",
		Expires: time.Now().Add(400 * 24 * time.Hour), HTTPOnly: true, SameSite: mygo.CookieSameSiteStrict,
	}, nil
}

// localCookies remembers what was set: the value by address.
var localCookies struct {
	mu  sync.Mutex
	set map[string]string
}

// localCookie sets this computer's window's cookies for address if it is this computer's
// Iridium's: the local window's, and its login's the first time (hostname.go); changed: one was
// not set so till now (its pages are to load again).
func localCookie(address string, logf func(string, ...any)) (changed bool) {
	return windowCookie(address, logf) || windowLogin(address, logf)
}

// windowCookie sets the local window's cookie for address if it is this computer's Iridium's.
func windowCookie(address string, logf func(string, ...any)) (changed bool) {
	c, _ := loadConfig()
	if s := c.local(); s == nil || s.URL != address {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	lw, err := localWindowAsk(ctx)
	if err != nil {
		logf("local window: %v", err)
		return false
	}
	ck, err := localCookieFor(address, lw)
	if err != nil {
		logf("%v", err)
		return false
	}
	localCookies.mu.Lock()
	defer localCookies.mu.Unlock()
	if localCookies.set[address] == ck.Value {
		return false
	}
	if err := setCookie(ck); err != nil {
		logf("local window: setting its cookie: %v", err)
		return false
	}
	if localCookies.set == nil {
		localCookies.set = map[string]string{}
	}
	localCookies.set[address] = ck.Value
	return true
}
