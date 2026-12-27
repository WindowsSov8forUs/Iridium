// Package gate is the core's door: who a request on the TCP address is, by TOKEN alone, and the
// registry of apps and this node's logins (names, avatars, revocation, tracked connections).
//
// Wrap identifies an app by its TOKEN (Authorization: Bearer ir_…), an agent's ir at an app's
// machine by its session's TOKEN (irs_…), and the host only through the one in-process trust edge
// (AsHost). It knows no cookie, passkey, invite or public origin: those are the web layer's, package
// webapp, which stands in front of it on the TCP address. See docs/gate.md and docs/web.md.
package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/ident"
)

const (
	// HostID is the host's storage ID (docs/gate.md "应用和登录"): the machine Iridium runs on, the
	// local `ir`, and the web page in local-only mode. Shown as HostName, Iridium (kumo,
	// 2026-11-15: never 主机), the tag Iridium's own words have too: those are told apart by
	// their terminal (api.SourceIridium), never by the tag.
	HostID   = "local"
	HostName = "Iridium"
	// LocalExecApp is the identity App of a local loopback executor authenticated via the
	// per-user local-exec credential file (only accepted on GET /v1/internal/exec from loopback).
	LocalExecApp = "local-exec"
	// AvatarPrefix is where avatars are served (to anyone identified).
	AvatarPrefix = "/_ir/avatar/"

	touchEvery = time.Minute // how often an app's or login's last-seen time is written
	sweepEvery = 30 * time.Second
	maxBody    = 64 << 10
)

// Config configures a Gate.
type Config struct {
	// Store holds the apps and this node's logins. Required.
	Store Store

	// Self is this node's ID (docs/node.md "身份"): the built-in app of the pages (package webapp),
	// an app row of its own with a TOKEN, whose logins are this node's people. Required.
	Self string

	// ClientIPHeader carries the client address for rate limiting. It is trusted only from
	// loopback peers. Default "CF-Connecting-IP"; behind Caddy use what it sets (see docs).
	ClientIPHeader string

	// OnRevoke runs after an app or login of this node is removed and its tracked connections closed.
	OnRevoke func(endpointID string)

	// OnComputerName runs synchronously outside g.mu after a TypeComputer app is created, renamed,
	// or typed as TypeComputer under name.
	OnComputerName func(name string)

	// SessionToken resolves a session's own bearer token (one with its prefix, never a channel's):
	// the channel whose machine the session runs at (or HostID for a local session), and the
	// session. nil: none is taken.
	SessionToken func(token string) (endpointID, session string, ok bool)

	// LocalExecToken checks a local loopback executor's bearer token (irl_… from the state
	// directory credential file). Only ever checked for direct loopback GET /v1/internal/exec.
	LocalExecToken func(token string) bool

	// OnTerminals runs, on its own goroutine, after a terminal came, went, or changed what the
	// pages show of it (name, kind, avatar); not on a last-seen time alone.
	OnTerminals func()
	// OnUsers runs, on its own goroutine, after who uses a computer may have changed: an app's
	// owner or users changed, or an app or a login was removed.
	OnUsers func(computer string)
	// OnProfile runs, on its own goroutine, after an endpoint's name or avatar changed
	// (UpdateProfile).
	OnProfile func(endpointID string)

	// Open says which requests pass with no TOKEN, as no one: executors asking to pair
	// (docs/exec.md), whose handlers check and limit them themselves; Satori's /v1/events, whose
	// IDENTIFY carries the TOKEN; the app's icons and manifest.
	Open func(*http.Request) bool

	// LoginNameTaken: a name the web layer holds for a login yet to join (an invite's), which a
	// login renamed may not take. nil: none. Called without the gate's lock (the web layer calls in
	// holding its own).
	LoginNameTaken func(name string) bool

	// NodeName is this node's own name (docs/node.md "名字"), which no app takes: the nodes' and
	// computers' names are unique, this one's too. nil or "": none. Called with the gate's lock
	// held: it must not call the gate.
	NodeName func() string

	// ComputerNameTaken reports whether a phone already uses name (computers and phones share a
	// name space). Called with the gate's lock held: it must not call the gate.
	ComputerNameTaken func(name string) bool

	// Manager: the identity manages, so may change another's profile (the server's: a person not a
	// guest, or the host). nil: the host alone.
	Manager func(Identity) bool

	// Host keeps the host's own name and face (host.go). nil: the host is Iridium, unchangeable.
	Host HostStore

	Logger *slog.Logger     // default slog.Default()
	Now    func() time.Time // default time.Now; for tests
}

// Gate is the core's middleware and the registry of apps and this node's logins.
type Gate struct {
	cfg      Config
	ipHeader string
	store    Store
	log      *slog.Logger
	now      func() time.Time

	mu   sync.Mutex // guards st and host; held across store.Apply
	st   *memState
	host HostProfile // the host's own name and face (host.go)

	connMu sync.Mutex
	conns  map[*conn]struct{}

	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// Identity is who sent a request, as Wrap found it: an app, and the login within it that spoke.
type Identity struct {
	Limited bool // the originating node did not grant host use
	// App: an app's ID (its TOKEN), Self (this node's people: a browser with a passkey), or
	// HostID (the host).
	App string
	// Login: the login within App; for Self the person's login. "" for an app's TOKEN and for
	// the host.
	Login string
	Name  string // the login's name, else the app's
	// Bot: a Bot of this node, a login of it as a person is: App and Login are both its login
	// ("bot:<id>"), its own app to everything told by app.
	Bot bool
	// Session: the request came with a session's own TOKEN (Config.SessionToken): the ir of an
	// agent hosted at that app's machine. It acts as that app, for that session.
	Session string
	// Local: it came by this machine's own trust edge (the local ir, this machine's window, the
	// page with no public origin): the server speaks it as its owner's login (docs/node.md
	// "所有者"), with the host's full rights.
	Local bool
	// Self: this node's ID, which App is when a person of this node speaks (ID, Web). The gate
	// sets it on what it identifies; whoever makes an Identity otherwise sets it too.
	Self string
	// Node: App is a node (this one, or another Iridium linked here): its logins are people,
	// "<App>/<Login>" (docs/node.md "身份").
	Node bool
}

// Host: the host (the local ir, or the page with no public origin); full rights. The gate gives
// it as HostIdentity; the server makes it its owner's login, Local kept.
func (id Identity) Host() bool { return id.Local || id.App == HostID }

// Web: a person of this node (a login of the built-in app Self), a browser with a passkey or
// this machine's way in as that login.
func (id Identity) Web() bool {
	return id.Self != "" && id.App == id.Self && id.Login != "" && !strings.HasPrefix(id.Login, "script:")
}

// ID is the identity's ID (docs/node.md "身份"), which permissions, usage and openers are kept
// by: a login of a node (this one, or a linked Iridium) "<app>/<login>", a Bot's
// "<self>/bot:<id>"; an app that speaks as none of its logins, the host not logged in (HostID),
// Iridium's own and the like by their own IDs.
func (id Identity) ID() string {
	switch {
	case id.Bot:
		return id.Self + "/" + id.Login
	case id.Login != "" && (id.Node || id.Web()):
		return id.App + "/" + id.Login
	}
	return id.App
}

// Endpoint is the gate's own key of the identity (an app's or a login's of Self, as Access lists
// them): what its connections end with.
func (id Identity) Endpoint() string {
	if id.Web() {
		return id.Login
	}
	return id.App
}

// Self is this node's ID (Config.Self).
func (g *Gate) Self() string { return g.cfg.Self }

// Who is the identity login (none: "") of app speaks as, named name: what the gate would make of
// it (Self, Node set as Wrap sets them).
func (g *Gate) Who(app, login, name string) Identity {
	if app == g.cfg.Self && ident.IsBotLogin(login) {
		app = login
	}
	id := Identity{App: app, Login: login, Name: name, Self: g.cfg.Self}
	switch {
	case app == "" || app == HostID || app == LocalExecApp || app == g.cfg.Self:
		id.Node = app == g.cfg.Self && app != ""
		return id
	case ident.IsBotLogin(app):
		id.Login, id.Bot = app, true
		return id
	}
	g.mu.Lock()
	e, ok := g.st.endpoints[app]
	g.mu.Unlock()
	id.Node = ok && e.Kind == KindChannel && e.Type == TypeIridium
	return id
}

// manages reports whether id may change another's profile: as Config.Manager says, else the host
// alone.
func (g *Gate) manages(id Identity) bool {
	if g.cfg.Manager != nil {
		return g.cfg.Manager(id)
	}
	return id.Host()
}

// HostIdentity is the host's identity.
var HostIdentity = Identity{App: HostID, Name: HostName}

// Host is HostIdentity, this node's.
func (g *Gate) Host() Identity { id := HostIdentity; id.Self = g.cfg.Self; return id }

type ctxKey struct{}

// FromContext returns the identity Wrap attached to the request context.
func FromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

// NewContext attaches id: the unix socket's handler (the host, or an agent's session's opener),
// and the server as it narrows an app to the login it speaks as.
func NewContext(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

type hostEdge struct{}

// AsHost is the one trust edge into the core from the network side, in-process only: package
// webapp, with the web layer off (no public origin), hands over a browser on this machine whose
// Host and Origin it checked (against DNS rebinding) as the host. Nothing a request carries can set
// it.
func AsHost(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), hostEdge{}, true))
}

func asHost(r *http.Request) bool { v, _ := r.Context().Value(hostEdge{}).(bool); return v }

type appEdge struct{}

// AsApp is the other trust edge, in-process only: a request another Iridium sent on its
// connection with this one (package link, PeerServer), app that Iridium here, which authenticated
// the connection as it was made. A TOKEN it carries goes first; none, it is that app's. Nothing a
// request carries can set it.
func AsApp(r *http.Request, app string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), appEdge{}, app))
}

func asApp(r *http.Request) string { v, _ := r.Context().Value(appEdge{}).(string); return v }

// PeerApp returns the app authenticated via AsApp on a peer connection.
func PeerApp(r *http.Request) string { return asApp(r) }

// New opens the gate: loads the store. Close stops its sweeper.
func New(cfg Config) (*Gate, error) {
	if cfg.Store == nil {
		return nil, errors.New("gate: Config.Store is required")
	}
	if cfg.Self == "" {
		return nil, errors.New("gate: Config.Self is required")
	}
	g := &Gate{
		cfg:      cfg,
		store:    cfg.Store,
		log:      cfg.Logger,
		now:      cfg.Now,
		ipHeader: cfg.ClientIPHeader,
		conns:    map[*conn]struct{}{},
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	if g.log == nil {
		g.log = slog.Default()
	}
	if g.now == nil {
		g.now = time.Now
	}
	if g.ipHeader == "" {
		g.ipHeader = "CF-Connecting-IP"
	}
	s, err := cfg.Store.Load()
	if err != nil {
		return nil, fmt.Errorf("gate: load: %w", err)
	}
	g.st = newMemState(s)
	if cfg.Host != nil {
		if g.host, err = cfg.Host.LoadHost(); err != nil {
			return nil, fmt.Errorf("gate: load the host: %w", err)
		}
	}
	go g.loop()
	return g, nil
}

// Close stops the background sweeper.
func (g *Gate) Close() error {
	g.closeOnce.Do(func() { close(g.stop) })
	<-g.done
	return nil
}

func bearer(r *http.Request) (string, bool) {
	v := r.Header.Get("Authorization")
	if len(v) > 7 && strings.EqualFold(v[:7], "bearer ") {
		return strings.TrimSpace(v[7:]), true
	}
	return "", false
}

// ClientKey is who r comes from, as the gate's rate limits count it.
func (g *Gate) ClientKey(r *http.Request) string { return ClientKey(r, g.ipHeader) }

// Wrap returns next behind the gate: a request with a TOKEN is its app (or its session's), one
// handed over by AsHost the host, one Config.Open lets in no one; the rest 401. Handlers read the
// caller with FromContext. Avatars (AvatarPrefix) are served here to anyone identified.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id Identity
		switch _, hasToken := bearer(r); {
		case hasToken:
			var ok bool
			if id, ok = g.authorize(w, r); !ok {
				return
			}
		case asHost(r):
			id = g.Host()
		case asApp(r) != "":
			g.mu.Lock()
			e, live := g.st.endpoints[asApp(r)]
			g.mu.Unlock()
			if !live || e.Kind != KindChannel {
				writeJSON(w, http.StatusUnauthorized, apiError{"unauthenticated"})
				return
			}
			id = g.identityOf(e)
		case g.cfg.Open != nil && g.cfg.Open(r):
			next.ServeHTTP(w, r)
			return
		default:
			writeJSON(w, http.StatusUnauthorized, apiError{"unauthenticated"})
			return
		}
		r = r.WithContext(NewContext(r.Context(), id))
		if strings.HasPrefix(r.URL.Path, AvatarPrefix) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			g.serveAvatar(w, r, strings.TrimPrefix(r.URL.Path, AvatarPrefix))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authorize identifies r by its bearer TOKEN; when it fails it has answered.
func (g *Gate) authorize(w http.ResponseWriter, r *http.Request) (Identity, bool) {
	now := g.now()
	id, ok := g.identify(r, now)
	if ok {
		return id, true
	}
	// No lockout for failures (kumo, 2026-11-18): a TOKEN is 256 random bits, and a client held
	// off got 429 where 401 would have told it its TOKEN was gone.
	g.log.Info("gate: bad bearer token", "client", ClientKey(r, g.ipHeader))
	writeJSON(w, http.StatusUnauthorized, apiError{"unauthenticated"})
	return Identity{}, false
}

// identify finds the app or Bot behind r's bearer TOKEN, or the session whose own TOKEN it is.
func (g *Gate) identify(r *http.Request, now time.Time) (Identity, bool) {
	tok, _ := bearer(r)
	if g.cfg.LocalExecToken != nil && r.Method == http.MethodGet && r.URL.Path == "/v1/internal/exec" &&
		strings.HasPrefix(tok, "irl_") && isDirectLoopback(r) && g.cfg.LocalExecToken(tok) {
		return Identity{App: LocalExecApp, Name: HostName, Self: g.cfg.Self}, true
	}
	if g.cfg.SessionToken != nil && strings.HasPrefix(tok, sessionTokenPrefix) {
		id, session, found := g.cfg.SessionToken(tok)
		if !found {
			return Identity{}, false
		}
		if id == HostID {
			return Identity{App: HostID, Name: HostName, Session: session, Self: g.cfg.Self}, true
		}
		g.mu.Lock()
		e, live := g.st.endpoints[id]
		g.mu.Unlock()
		if !live || e.Kind != KindChannel || e.ID == g.cfg.Self {
			return Identity{}, false // its machine's app removed
		}
		who := g.identityOf(e)
		who.Session = session
		return who, true
	}
	if !wellFormedChannel(tok) {
		return Identity{}, false
	}
	h := hashToken(tok)
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, e := range g.st.endpoints {
		if e.speaks() && e.TokenHash != "" && hashEqual(e.TokenHash, h) {
			if now.Sub(e.LastSeenAt) >= touchEvery {
				e.LastSeenAt = now
				g.commitLocked(Change{Endpoints: []Endpoint{e}})
			}
			return g.identityOf(e), true
		}
	}
	return Identity{}, false
}

func (g *Gate) identityOf(e Endpoint) Identity { return g.IdentityOf(infoOf(e)) }

// isDirectLoopback reports whether r came directly from loopback (not forwarded through a tunnel
// or reverse proxy such as cloudflared).
func isDirectLoopback(r *http.Request) bool {
	if r.Header.Get("CF-Connecting-IP") != "" || r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// commitLocked persists c, then applies it in memory. g.mu must be held.
func (g *Gate) commitLocked(c Change) error {
	if c.empty() {
		return nil
	}
	shown := len(c.DeleteEndpoints) > 0
	var users []string
	for _, id := range c.DeleteEndpoints {
		if g.st.endpoints[id].Type == TypeComputer {
			users = append(users, id)
		}
	}
	for _, e := range c.Endpoints {
		if e.ID == g.cfg.Self {
			continue // never listed
		}
		old, ok := g.st.endpoints[e.ID]
		shown = shown || !ok || old.Name != e.Name || old.Kind != e.Kind || old.AvatarVersion != e.AvatarVersion
		if old.Type == TypeComputer && old.Owner != "" && old.Owner != e.Owner {
			users = append(users, e.ID)
		}
	}
	if err := g.store.Apply(c); err != nil {
		g.log.Error("gate: store", "err", err)
		return err
	}
	g.st.apply(c)
	if shown && g.cfg.OnTerminals != nil {
		go g.cfg.OnTerminals()
	}
	if g.cfg.OnUsers != nil {
		for _, id := range users {
			go g.cfg.OnUsers(id)
		}
	}
	return nil
}

// hasWebLoginLocked reports whether any login of this node is registered.
func (g *Gate) hasWebLoginLocked() bool {
	for _, e := range g.st.endpoints {
		if e.Kind == KindPanel {
			return true
		}
	}
	return false
}

// conn is a tracked long-lived connection.
type conn struct {
	endpoint string // closes when this app or login is revoked
	close    func()
}

// of: c ends with endpoint id.
func (c *conn) of(id string) bool { return c.endpoint == id }

// Track registers a long-lived connection (WebSocket, event stream) of request r, which
// must have come through Wrap. closeFn is called once, from another goroutine, when its app or
// login is revoked. Call untrack when the connection ends by itself. (A browser's connection
// also ends as it logs out: package webapp cancels the request's context.)
func (g *Gate) Track(r *http.Request, closeFn func()) (untrack func()) {
	id, _ := FromContext(r.Context())
	c := &conn{endpoint: id.Endpoint(), close: sync.OnceFunc(closeFn)}
	if id.Host() {
		c.endpoint = "" // the host is never removed
	}
	g.connMu.Lock()
	first := !g.onlineLocked(c.endpoint)
	g.conns[c] = struct{}{}
	g.connMu.Unlock()
	if first {
		g.botTurned(c.endpoint)
	}
	return func() {
		g.connMu.Lock()
		_, open := g.conns[c]
		delete(g.conns, c)
		last := open && !g.onlineLocked(c.endpoint)
		g.connMu.Unlock()
		if last {
			g.botTurned(c.endpoint)
		}
	}
}

// onlineLocked: endpoint has a tracked connection. Under connMu.
func (g *Gate) onlineLocked(endpoint string) bool {
	for c := range g.conns {
		if c.endpoint == endpoint {
			return true
		}
	}
	return false
}

// botTurned tells the pages that a Bot came online or went: its face lights up or greys in place.
func (g *Gate) botTurned(endpoint string) {
	if ident.IsBotLogin(endpoint) && g.cfg.OnTerminals != nil {
		go g.cfg.OnTerminals()
	}
}

func (g *Gate) closeConns(match func(*conn) bool) {
	g.connMu.Lock()
	var hit []*conn
	for c := range g.conns {
		if match(c) {
			hit = append(hit, c)
			delete(g.conns, c)
		}
	}
	g.connMu.Unlock()
	for _, c := range hit {
		c.close()
		g.botTurned(c.endpoint)
	}
}

func (g *Gate) loop() {
	defer close(g.done)
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		select {
		case <-g.stop:
			return
		case <-t.C:
			g.sweep()
		}
	}
}

// Reload reads the gate's state from its store again, written past the gate (an app renamed:
// store.RenameApp): the connections of an app or login no longer there are closed.
func (g *Gate) Reload() error {
	st, err := g.store.Load()
	if err != nil {
		return fmt.Errorf("gate: load: %w", err)
	}
	g.mu.Lock()
	g.st = newMemState(st)
	g.mu.Unlock()
	g.sweep()
	return nil
}

// sweep closes connections left without an app or login.
func (g *Gate) sweep() {
	g.mu.Lock()
	endpoints := make(map[string]bool, len(g.st.endpoints))
	for id := range g.st.endpoints {
		endpoints[id] = true
	}
	g.mu.Unlock()
	g.closeConns(func(c *conn) bool { return c.endpoint != "" && !endpoints[c.endpoint] })
}

// apiError is a refusal: its code (decision 8: 401 unauthenticated only for a TOKEN or login
// that is not valid; the rest 403 or other statuses with a code).
type apiError struct {
	Code string `json:"code"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-store")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
