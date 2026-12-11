package webapp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kumoSleeping/iridium/internal/gate"
)

// 本机登录 (docs/web.md "本机登录"; kumo, 2026-12-07): this machine's own ways in (its window, the
// page with no public origin, ir on its socket) are no one till one logs in as a person: a
// device's login of that person's, made here by this machine's own account (which has the host's
// rights: it could issue a link for any login as well). It has no key: its token is the
// credential, kept by the window as a cookie (LocalLoginCookie: HttpOnly, SameSite=Strict, not
// Secure, http on loopback) or by ir in a file of its user's. It is listed among the person's
// devices and removed there as any other; it lives SessionTTL.

const (
	// ViaLocal: 本机登录, made at this machine by its own account (its window, ir on its socket).
	ViaLocal = "local"
	// LocalLoginCookie is this machine's page's local login: its token.
	LocalLoginCookie = "ir_local_login"
)

// ErrNotPerson: the login named is no approved login of this node.
var ErrNotPerson = errors.New("webapp: no such person here")

type localLoginKey struct{}

// LocalLoginOf is the login this machine's own page came as (its local login), "" none: set by
// the web layer on what it forwards as the host.
func LocalLoginOf(ctx context.Context) string {
	l, _ := ctx.Value(localLoginKey{}).(string)
	return l
}

// LocalDevice makes a local login of login's: its token, its row. platform names it as listed
// (this machine's, and whether ir's or a window's).
func (w *Web) LocalDevice(login, platform string) (string, Session, error) {
	info, ok := w.core.Endpoint(login)
	if !ok || info.Kind != gate.KindPanel || info.ApprovedAt.IsZero() {
		return "", Session{}, ErrNotPerson
	}
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	token, s := w.newSessionLocked(login, ViaLocal, nil, nil, r, now)
	s.ExpiresAt, s.CookieUntil = now.Add(SessionTTL), now.Add(SessionTTL)
	s.Platform, s.Device = platform, DeviceComputer
	if err := w.commitLocked(Change{Sessions: []Session{s}}); err != nil {
		return "", Session{}, err
	}
	w.log.Info("webapp: local login made", "endpoint", login, "device", s.ID)
	return token, s, nil
}

// LocalSession is the local login token is, while it is one.
func (w *Web) LocalSession(token string) (Session, bool) {
	if !gate.WellFormedSecret(token) {
		return Session{}, false
	}
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	id, ok := w.st.byHash[gate.HashSecret(token)]
	s, found := w.st.sessions[id]
	if !ok || !found || s.Via != ViaLocal || sessionExpired(s, now) {
		return Session{}, false
	}
	if info, live := w.core.Endpoint(s.Login); !live || info.Kind != gate.KindPanel {
		return Session{}, false
	}
	if now.Sub(s.LastSeenAt) >= touchEvery {
		s.LastSeenAt = now
		w.commitLocked(Change{Sessions: []Session{s}})
	}
	return s, true
}

// LocalLoginCookieOf is the cookie that keeps local login token in this machine's page, till until;
// token "": the one that clears it.
func LocalLoginCookieOf(token string, until time.Time) *http.Cookie {
	c := &http.Cookie{Name: LocalLoginCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if token == "" {
		c.MaxAge = -1
	} else {
		c.Expires = until
	}
	return c
}

// localForward forwards this machine's own page's request to the core as the host, as its
// local login if its cookie names one.
func (w *Web) localForward(rw http.ResponseWriter, r *http.Request, site http.HandlerFunc) {
	var s Session
	ok := false
	if c, err := r.Cookie(LocalLoginCookie); err == nil {
		s, ok = w.LocalSession(c.Value)
	}
	r = gate.AsHost(stripped(r))
	if !ok {
		w.forward(rw, r, "", "", time.Time{}, site)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), localLoginKey{}, s.Login))
	w.forward(rw, r, s.ID, s.Login, s.ExpiresAt, site)
}
