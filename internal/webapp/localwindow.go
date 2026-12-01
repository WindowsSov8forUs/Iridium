package webapp

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// This machine's own window with a public origin (docs/public.md "本机窗口"; otae-c, 2026-12-01).
// The address and the headers (localWindow, ownAddress) are what a remote sender writes through a
// forwarder that keeps its Host and adds no header of its own (socat, ssh -R, HAProxy without
// forwardfor …): they are needed, not enough. What makes a request this machine's is a cookie whose
// value only this machine's user can have had: a secret kept in the state dir (0600), given out
// over the unix socket (the desktop app sets it in its window before loading the page), or for a
// browser for a one-time code that ir prints on this machine (LocalLink), exchanged at LocalPath.
//
// The secret is not changed as the public address is turned on: nothing but this machine's user
// ever had it (the socket, a code from the socket), so it carries no one in who was not the host
// before; changing it would sign the desktop window out in the middle of turning the address on
// from it. Removing the file (the daemon restarted) changes it.

const (
	// LocalCookie is the local window's cookie: HttpOnly, SameSite=Strict, host-only, not Secure
	// (http on loopback).
	LocalCookie = "ir_local"
	// LocalPath exchanges a one-time code for the cookie (GET ?code=).
	LocalPath = "/_ir/local"
	// localFile is the secret's file in StateDir.
	localFile = "local-window"
	// LocalCodeLife is how long a one-time code lives.
	LocalCodeLife  = 2 * time.Minute
	localCookieAge = 400 * 24 * time.Hour // browsers cap a cookie's life at 400 days
)

// localCodes are the one-time codes not yet used, by their SHA-256, till when.
type localCodes struct {
	mu sync.Mutex
	m  map[[32]byte]time.Time
}

// loadLocalSecret is the secret kept in dir (made there, 0600, if there is none); dir "": one of
// this run's own.
func loadLocalSecret(dir string) (string, error) {
	fresh := func() string {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		return hex.EncodeToString(b)
	}
	if dir == "" {
		return fresh(), nil
	}
	path := filepath.Join(dir, localFile)
	if b, err := os.ReadFile(path); err == nil {
		if v := strings.TrimSpace(string(b)); len(v) == 64 {
			return v, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	v := fresh()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(v+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return v, nil
}

// LocalSecret is the local window's cookie value: for the unix socket's callers alone (the
// desktop app's window).
func (w *Web) LocalSecret() string { return w.localSecret }

// LocalCode makes a one-time code for LocalPath: good once, for LocalCodeLife.
func (w *Web) LocalCode() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	code := hex.EncodeToString(b)
	now := w.now()
	w.codes.mu.Lock()
	defer w.codes.mu.Unlock()
	if w.codes.m == nil {
		w.codes.m = map[[32]byte]time.Time{}
	}
	for k, t := range w.codes.m {
		if !now.Before(t) {
			delete(w.codes.m, k)
		}
	}
	w.codes.m[sha256.Sum256([]byte(code))] = now.Add(LocalCodeLife)
	return code
}

// useCode spends code: true once, while it lives.
func (w *Web) useCode(code string) bool {
	if code == "" {
		return false
	}
	k := sha256.Sum256([]byte(code))
	w.codes.mu.Lock()
	defer w.codes.mu.Unlock()
	t, ok := w.codes.m[k]
	delete(w.codes.m, k)
	return ok && w.now().Before(t)
}

// hasLocalCookie: r carries the local window's cookie.
func (w *Web) hasLocalCookie(r *http.Request) bool {
	for _, c := range r.Cookies() {
		if c.Name == LocalCookie && subtle.ConstantTimeCompare([]byte(c.Value), []byte(w.localSecret)) == 1 {
			return true
		}
	}
	return false
}

// localExchange answers LocalPath: a live code gives the cookie, then the page (a page of this
// address that goes to /, so that the strict cookie goes with it); any other, 403 and no more.
func (w *Web) localExchange(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Set("Cache-Control", "no-store")
	rw.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet || !w.useCode(r.URL.Query().Get("code")) {
		writeJSON(rw, http.StatusForbidden, apiError{"bad_code"})
		return
	}
	http.SetCookie(rw, &http.Cookie{Name: LocalCookie, Value: w.localSecret, Path: "/", MaxAge: int(localCookieAge / time.Second), HttpOnly: true, SameSite: http.SameSiteStrictMode})
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.WriteHeader(http.StatusOK)
	_, _ = rw.Write([]byte(`<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=/"><title>Iridium</title><a href="/">Iridium</a>`))
}

// notLocal answers a request that looks like this machine's window and has no cookie, a public
// origin on: what anyone may have of it (/_ir/health, Config.Open's paths as no one), else
// bad_host; a page asked for says how to get in from this machine.
func (w *Web) notLocal(rw http.ResponseWriter, r *http.Request, site http.HandlerFunc) {
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case r.URL.Path == "/_ir/health" && get:
		w.gateHeaders(rw.Header())
		writeJSON(rw, http.StatusOK, map[string]bool{"ok": true})
	case w.cfg.Open != nil && w.cfg.Open(r):
		site(rw, stripped(r))
	case get && strings.Contains(r.Header.Get("Accept"), "text/html"):
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.WriteHeader(http.StatusMisdirectedRequest)
		_, _ = rw.Write([]byte("本机打开：在这台电脑上运行 ir public，打开它给出的本机链接。\nOn this computer: run ir public and open the local link it gives.\n"))
	default:
		writeJSON(rw, http.StatusMisdirectedRequest, apiError{"bad_host"})
	}
}
