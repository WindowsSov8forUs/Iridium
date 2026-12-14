// Package webapp is the web layer: Iridium's web page on the TCP address, its own layer
// in front of the core (package gate's Wrap and the API behind it).
//
// It owns what only browsers need: passkeys (register, log in, log out), the session cookie,
// invites and the first-run setup link, the public origin with its Host and Origin checks, private
// caching, and the page itself. A browser logged in with a cookie goes on to the core as the web
// layer speaking for that login: its own TOKEN and Satori-User-ID. A request with a TOKEN of its
// own (an app, an executor, a remote ir) goes through untouched. With no public origin the web layer
// is off: no login, no cookie, and a browser on this machine is the host's page, handed to the core
// through gate.AsHost. See docs/web.md.
package webapp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/kumoSleeping/iridium/internal/connectscript"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/joinscript"
)

const (
	Prefix     = "/_ir/"     // the web layer's own routes
	CookieName = "__Host-ir" // a login's session cookie
	// A device's login (设备登录) holds 180 days from when it was made, used or not, however it
	// came, in a browser and in the desktop app alike (kumo, 2026-12-02; 180 days before).
	SessionTTL = 180 * 24 * time.Hour
	// KeepExpired: an expired one's row is kept so long after, for that device to renew it (续期)
	// with the login's authenticator; its cookie lives as long.
	KeepExpired = 90 * 24 * time.Hour
	InviteTTL   = 10 * time.Minute
	// CookieTTL: a cookie's life. The device gets the next one by signing a challenge with its
	// key (devicekey.go), ahead of the end; a copied cookie dies with it.
	CookieTTL = 10 * time.Minute
	// UnboundTTL: a device's login with no key of its own (no WebCrypto or IndexedDB there): its
	// cookie is the browser's session's, and it holds so long at most.
	UnboundTTL = 12 * time.Hour

	// How a device's login came (Session.Via).
	ViaIssue   = "issue"   // 签发: a one-time link one not a guest or the host issued
	ViaDevice  = "device"  // 添加设备: another device of the login allowed it (applogin.go)
	ViaPasskey = "passkey" // 通行密钥
	ViaRenew   = "renew"   // 续期: an expired one renewed on the same device with the authenticator
	// 命令行: ir at a terminal (ir login), allowed by another device of the login as 添加设备 is.
	// Its key lies in a file there, where what runs on that computer reads it too: it is let to
	// what the chat uses alone (Config.Chat), allows no device and is not renewed by a code.
	ViaCLI = "cli"

	// Headers the web layer speaks for a login with (Satori's), set on every browser request it
	// forwards.
	HeaderPlatform = "Satori-Platform"
	HeaderUser     = "Satori-User-ID"

	setupFile  = "setup-token"
	tokenFile  = "web-token" // the web layer's own TOKEN (0600)
	touchEvery = time.Minute
	sweepEvery = 30 * time.Second
)

// Errors.
var (
	ErrNotFound    = errors.New("webapp: no such invite")
	ErrLastPasskey = errors.New("webapp: cannot remove the last login of this node with a passkey")
	ErrNotPublic   = errors.New("webapp: no public origin configured")
)

// Config configures a Web.
type Config struct {
	// PublicOrigin is public.origin, e.g. "https://ir.example.com". Empty: the web layer is off (the
	// browser on this machine is the host). It must be https, or http on localhost for
	// development. Its host name is the passkey RP ID: changing it invalidates every passkey.
	PublicOrigin string

	// Core is the core's registry (this node's logins are rows there). Required.
	Core *gate.Gate
	// Token is the web layer's own TOKEN (AppToken). Required with a public origin.
	Token string
	// Store holds the passkeys, invites and web sessions. Required.
	Store Store

	// StateDir receives the first-run setup link, file "setup-token" (0600), while this node has no
	// login. Empty: no setup file (CreateInvite still works).
	StateDir string

	// Probe says whether a token is a public address's check under way (public.Flow.Probing):
	// /_ir/health?probe=<it> is answered whatever the Host, with how this request is seen.
	Probe func(token string) bool
	// Hosts adds accepted Host header values: "name" for any port, or "name:port". By default
	// the public mode accepts the public origin's host only, and the local mode loopback names.
	Hosts []string

	// ClientIPHeader carries the client address for rate limiting (as gate.Config's).
	ClientIPHeader string

	// OnJoin runs after a new login registered, before its browser hears so.
	OnJoin func(Joined)
	// OnPasskey runs after a passkey or an authenticator was bound to a login, or its devices
	// changed (one locked, one's renewal locked).
	OnPasskey func(login string)
	// OnAppDevice runs after the desktop app on computer machine logged in as login (AppOn).
	OnAppDevice func(login, machine string)

	// Open says which requests pass with no login, as no one (gate.Config.Open's).
	Open func(*http.Request) bool
	// Chat says which requests a terminal's login (ViaCLI) may make: what the chat uses. nil: none.
	Chat func(*http.Request) bool

	// LocalWindow is no longer read: the window is this machine's with its cookie (localwindow.go;
	// otae-c, 2026-11-30, 2026-12-01; docs/public.md "本机窗口"). Was: with a public origin, a request to a loopback name from a loopback peer that
	// did not come through a proxy (no forwarding headers) is served as in the local-only mode:
	// the host. The desktop app's window on http://127.0.0.1 (config public.localWindow).
	LocalWindow bool

	Logger *slog.Logger
	Now    func() time.Time
}

// Joined is a login of this node just registered: Perms, its invite's (Invite.Perms).
type Joined struct {
	Endpoint gate.EndpointInfo
	Perms    []byte
	Setup    bool // it came by the first-run link
}

// Web is the web layer: the middleware in front of the core, and the WebAuthn relying party.
type Web struct {
	cfg      Config
	core     *gate.Gate
	public   bool
	origin   string // "https://ir.example.com"
	host     string // its Host header value
	secure   bool   // https
	hosts    []string
	ipHeader string
	wa       *webauthn.WebAuthn
	store    Store
	log      *slog.Logger
	now      func() time.Time

	mu sync.Mutex // guards st, prevCookies, challenges; held across store.Apply
	st *memState
	// prevCookies: a session's cookie before its current one, good till its own end.
	prevCookies map[string]prevCookie
	challenges  map[string]challenge // devicekey.go

	flows *flows
	apps  appLogins // the devices asking to be added, the desktop app among them (applogin.go)
	tries limiter   // failures by client (limiter.go)
	totps pendingTOTPs

	localSecret string     // the local window's cookie value (localwindow.go)
	codes       localCodes // one-time codes for it

	reqMu sync.Mutex
	reqs  map[*inFlight]struct{}

	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// inFlight is a browser request forwarded to the core: cancelled as its session ends, or as the
// cookie it came with does (a stream lives no longer than its cookie: one copied from the browser
// keeps nothing open past CookieTTL).
type inFlight struct {
	session string // the session's ID; "" for the host's page
	login   string
	until   time.Time // its cookie's end; zero for the host's page
	cancel  context.CancelFunc
}

// New opens the web layer: loads the store, drops what has expired and, with a public origin and no
// login yet, writes a fresh setup link to StateDir. Close stops its sweeper.
func New(cfg Config) (*Web, error) {
	if cfg.Store == nil || cfg.Core == nil {
		return nil, errors.New("webapp: Config.Store and Config.Core are required")
	}
	w := &Web{
		cfg: cfg, core: cfg.Core, store: cfg.Store, log: cfg.Logger, now: cfg.Now, ipHeader: cfg.ClientIPHeader,
		flows: newFlows(), apps: appLogins{m: map[string]*appLogin{}}, reqs: map[*inFlight]struct{}{},
		tries: limiter{m: map[string]*tries{}}, totps: pendingTOTPs{m: map[string]pendingTOTP{}},
		prevCookies: map[string]prevCookie{}, challenges: map[string]challenge{},
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	if w.log == nil {
		w.log = slog.Default()
	}
	if w.now == nil {
		w.now = time.Now
	}
	if w.ipHeader == "" {
		w.ipHeader = "CF-Connecting-IP"
	}
	for _, h := range cfg.Hosts {
		w.hosts = append(w.hosts, strings.ToLower(h))
	}
	secret, err := loadLocalSecret(cfg.StateDir)
	if err != nil {
		return nil, fmt.Errorf("webapp: the local window's secret: %w", err)
	}
	w.localSecret = secret
	if cfg.PublicOrigin != "" {
		if cfg.Token == "" {
			return nil, errors.New("webapp: Config.Token is required with a public origin")
		}
		u, err := parseOrigin(cfg.PublicOrigin)
		if err != nil {
			return nil, err
		}
		w.public, w.secure = true, u.Scheme == "https"
		w.origin, w.host = u.Scheme+"://"+u.Host, u.Host
		w.wa, err = webauthn.New(&webauthn.Config{
			RPID:                  u.Hostname(),
			RPDisplayName:         "Iridium",
			RPOrigins:             []string{w.origin},
			AttestationPreference: protocol.PreferNoAttestation,
			AuthenticatorSelection: protocol.AuthenticatorSelection{
				RequireResidentKey: protocol.ResidentKeyRequired(),
				ResidentKey:        protocol.ResidentKeyRequirementRequired,
				UserVerification:   protocol.VerificationRequired,
			},
			Timeouts: webauthn.TimeoutsConfig{
				Login:        webauthn.TimeoutConfig{Timeout: flowTTL},
				Registration: webauthn.TimeoutConfig{Timeout: flowTTL},
			},
			// Some passkey providers add extension outputs nobody asked for; none are used here.
			ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
		})
		if err != nil {
			return nil, fmt.Errorf("webapp: public origin: %w", err)
		}
	}
	s, err := cfg.Store.Load()
	if err != nil {
		return nil, fmt.Errorf("webapp: load: %w", err)
	}
	w.st = newMemState(s)
	w.mu.Lock()
	err = w.commitLocked(w.expiredLocked(w.now()))

	w.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if cfg.StateDir != "" {
		if err := w.ensureSetup(); err != nil {
			return nil, err
		}
	}
	go w.loop()
	return w, nil
}

// AppToken is the web layer's own TOKEN, made anew at each start (the web and the core are one process:
// nothing holds the old one) and kept in stateDir (file "web-token", 0600) for a web run on its
// own; core takes it as this node's app's. With no stateDir it lives in memory only.
func AppToken(core *gate.Gate, stateDir string) (string, error) {
	tok := "ir_" + gate.NewSecret()
	if stateDir != "" {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			return "", err
		}
		if err := gate.WriteFileAtomic(filepath.Join(stateDir, tokenFile), []byte(tok+"\n")); err != nil {
			return "", err
		}
	}
	if err := core.SetAppToken(core.Self(), tok); err != nil {
		return "", err
	}
	return tok, nil
}

// Close stops the background sweeper.
func (w *Web) Close() error {
	w.closeOnce.Do(func() { close(w.stop) })
	<-w.done
	return nil
}

// Public reports whether a public origin is configured: the web layer is on.
func (w *Web) Public() bool { return w.public }

// CanBindPasskey reports that the public origin has an active WebAuthn relying party.
func (w *Web) CanBindPasskey() bool { return w.public && w.wa != nil }

// Origin is the public origin ("https://ir.example.com"), "" with the web layer off.
func (w *Web) Origin() string { return w.origin }

// parseOrigin accepts a bare origin: https, or http on a loopback name.
func parseOrigin(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("webapp: public origin %q is not an origin like https://ir.example.com", s)
	}
	u.Host = strings.ToLower(u.Host)
	switch u.Scheme {
	case "https":
		u.Host = strings.TrimSuffix(u.Host, ":443")
	case "http":
		if !loopbackName(u.Hostname()) {
			return nil, fmt.Errorf("webapp: public origin %q must be https", s)
		}
		u.Host = strings.TrimSuffix(u.Host, ":80")
	default:
		return nil, fmt.Errorf("webapp: public origin %q must be https", s)
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

func loopbackName(name string) bool {
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	if name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(strings.Trim(name, "[]"))
	return err == nil && a.Unmap().IsLoopback()
}

func hostOnly(h string) string {
	if name, _, err := net.SplitHostPort(h); err == nil {
		return name
	}
	return strings.Trim(h, "[]")
}

// hostAllowed checks the Host header, which DNS rebinding cannot forge.
func (w *Web) hostAllowed(h string) bool {
	h = strings.ToLower(h)
	if w.public {
		if h == w.host || (w.secure && h == w.host+":443") || (!w.secure && h == w.host+":80") {
			return true
		}
	} else if loopbackName(hostOnly(h)) {
		return true
	}
	for _, a := range w.hosts {
		if h == a || hostOnly(h) == a {
			return true
		}
	}
	return false
}

// originOK checks that an unsafe request or WebSocket upgrade comes from our own page.
func (w *Web) originOK(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	if site != "" && site != "same-origin" {
		return false
	}
	origin := r.Header.Get("Origin")
	if w.public {
		return strings.EqualFold(origin, w.origin)
	}
	if origin == "" {
		return true // not a browser: local-only mode trusts this machine
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

func isUpgrade(r *http.Request) bool { return r.Header.Get("Upgrade") != "" }

func hasBearer(r *http.Request) bool {
	v := r.Header.Get("Authorization")
	return len(v) > 7 && strings.EqualFold(v[:7], "bearer ")
}

// toCore: the path is the core's (the API, Satori, avatars, the install/connect scripts and the
// release archives), not the page's files.
func toCore(p string) bool {
	return p == "/v1" || strings.HasPrefix(p, "/v1/") ||
		strings.HasPrefix(p, gate.AvatarPrefix) ||
		joinscript.Path(p) || joinscript.BinaryPath(p) || connectscript.Path(p)
}

// Handler is the web layer in front of core (the gate-wrapped API) and app (the page's files). See the
// package doc for who goes where.
func (w *Web) Handler(core, app http.Handler) http.Handler {
	site := func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ir/link" && r.Method == http.MethodGet {
			w.gateHeaders(rw.Header())
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			data, _ := webFS.ReadFile("web/link.html")
			_, _ = rw.Write(data)
			return
		}
		if toCore(r.URL.Path) {
			core.ServeHTTP(rw, r)
		} else {
			app.ServeHTTP(rw, r)
		}
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		// An app's TOKEN is a secret no rebound page has: it may come by a loopback name (a plugin
		// on this machine) even when the public origin is the only host.
		token := hasBearer(r)
		if p := r.URL.Query().Get("probe"); p != "" && r.URL.Path == "/_ir/health" && w.cfg.Probe != nil && w.cfg.Probe(p) {
			// Outside: not what this machine's own window or a direct private LAN peer would send
			// (loopback, own address, or private IP without proxy headers). A tunnel or LAN proxy
			// that omits forwarding headers would make outside traffic look direct: the check
			// refuses it (docs/public.md "外网检查").
			writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "probe": p, "outside": !localWindow(r) && !ownAddress(r) && !privateDirect(r)})
			return
		}
		// Direct unproxied local/private access: loopback, own address, or private LAN/Tailscale IP
		// without proxy headers. Stays on serveLocal even after public.origin is enabled so local
		// and LAN browsers remain connected right after turning public access on (to bind a passkey
		// or manage public access) without hitting 421 bad_host or needing a CLI link.
		looksLocal := localWindow(r) || ownAddress(r) || privateDirect(r)
		if looksLocal && r.URL.Path == LocalPath {
			w.localExchange(rw, r)
			return
		}
		if w.public && !token && looksLocal {
			w.serveLocal(rw, r, site)
			return
		}
		if !w.hostAllowed(r.Host) && !(token && loopbackName(hostOnly(r.Host))) && !(!w.public && (ownAddress(r) || privateDirect(r))) {
			writeJSON(rw, http.StatusMisdirectedRequest, apiError{"bad_host"})
			return
		}
		if (r.URL.Path == "/_ir" || strings.HasPrefix(r.URL.Path, Prefix)) && !strings.HasPrefix(r.URL.Path, gate.AvatarPrefix) && r.URL.Path != "/_ir/link" {
			w.serveGate(rw, r)
			return
		}
		if token { // an app's own: untouched, to the core
			if w.public && !isUpgrade(r) {
				rw = &privateWriter{ResponseWriter: rw}
			}
			core.ServeHTTP(rw, r)
			return
		}
		// Cookies (and the host's page) are ambient credentials: a foreign page could make the
		// browser send them. On a path open to all, such a request still goes, as no one.
		crossSite := (unsafeMethod(r.Method) || isUpgrade(r)) && !w.originOK(r)
		open := w.cfg.Open != nil && w.cfg.Open(r)
		if !w.public { // the web layer off: the browser on this machine is the host's page
			switch {
			case !crossSite:
				w.localForward(rw, r, site)
			case open:
				site(rw, stripped(r))
			default:
				writeJSON(rw, http.StatusForbidden, apiError{"bad_origin"})
			}
			return
		}
		sess, until, ok := w.identifyCookie(r, w.now())
		switch {
		case ok && !crossSite && sess.Via == ViaCLI && !(toCore(r.URL.Path) && w.cfg.Chat != nil && w.cfg.Chat(r)):
			writeJSON(rw, http.StatusForbidden, apiError{"no_permission"})
		case ok && !crossSite:
			r = stripped(r)
			r.Header.Set("Authorization", "Bearer "+w.cfg.Token)
			r.Header.Set(HeaderPlatform, w.cfg.Core.Self())
			r.Header.Set(HeaderUser, sess.Login)
			if !isUpgrade(r) {
				rw = &privateWriter{ResponseWriter: rw}
			}
			w.forward(rw, r, sess.ID, sess.Login, until, site)
		case open:
			site(rw, stripped(r))
		case ok:
			writeJSON(rw, http.StatusForbidden, apiError{"bad_origin"})
		default:
			w.unauthenticated(rw, r)
		}
	})
}

// isPrivateAddr reports whether ip is loopback, RFC1918/ULA private, link-local unicast, or
// Tailscale CGNAT (100.64.0.0/10).
var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isPrivateAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnatPrefix.Contains(ip)
}

// privateDirect reports an unproxied request between private/LAN/Tailscale IP addresses (so
// Linux LAN/Tailscale browsers can configure the host directly before and after public.origin is
// enabled without 421 bad_host, while DNS rebinding via domain names and proxied requests stay
// blocked).
func privateDirect(r *http.Request) bool {
	if proxied(r) {
		return false
	}
	want, err := netip.ParseAddr(strings.Trim(hostOnly(r.Host), "[]"))
	if err != nil || !isPrivateAddr(want) {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	from, err := netip.ParseAddr(host)
	return err == nil && isPrivateAddr(from)
}

// ownAddress: a request to an IP address of this machine's, from that same address, that no proxy
// passed on: this machine itself, at the address it listens on when that is not loopback (listen
// set to a LAN or Tailscale address; the desktop app's window then opens that address). Another
// machine cannot send from this one's address, so the local-only mode stays this machine's.
func ownAddress(r *http.Request) bool {
	if proxied(r) {
		return false
	}
	want, err := netip.ParseAddr(strings.Trim(hostOnly(r.Host), "[]"))
	if err != nil {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	from, err := netip.ParseAddr(host)
	return err == nil && from.Unmap() == want.Unmap()
}

// proxied: a tunnel or a reverse proxy passed the request on.
func proxied(r *http.Request) bool {
	for _, h := range []string{"Cf-Connecting-Ip", "Cf-Ray", "X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "X-Real-Ip"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

// localWindow: a request to a loopback name, from a loopback peer, that no proxy passed on (the
// tunnel's carry Cf-Connecting-IP; a reverse proxy's X-Forwarded-For): this machine's own window.
func localWindow(r *http.Request) bool {
	if !loopbackName(hostOnly(r.Host)) || proxied(r) {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// serveLocal serves this machine's own window (with a public origin, its cookie: localwindow.go)
// as the local-only mode does: the host's page and API; of /_ir, only what that mode answers.
func (w *Web) serveLocal(rw http.ResponseWriter, r *http.Request, site http.HandlerFunc) {
	p := r.URL.Path
	if (p == "/_ir" || strings.HasPrefix(p, Prefix)) && !strings.HasPrefix(p, gate.AvatarPrefix) && p != "/_ir/link" {
		get := r.Method == http.MethodGet || r.Method == http.MethodHead
		w.gateHeaders(rw.Header())
		switch {
		case p == "/_ir/health" && get:
			writeJSON(rw, http.StatusOK, map[string]bool{"ok": true})
		case p == "/_ir/api/session" && get:
			writeJSON(rw, http.StatusOK, sessionReply{Authenticated: true, Name: w.core.HostName(), Local: true})
		case pages[p][0] != "" && get:
			http.Redirect(rw, r, "/", http.StatusFound) // nothing to log in to
		default:
			writeJSON(rw, http.StatusNotFound, apiError{"not_found"})
		}
		return
	}
	// The local-only mode's origin check: a page of this same loopback address, or no browser.
	site2 := r.Header.Get("Sec-Fetch-Site")
	origin := r.Header.Get("Origin")
	sameOrigin := site2 == "" || site2 == "same-origin"
	if sameOrigin && origin != "" {
		u, err := url.Parse(origin)
		sameOrigin = err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
	}
	if (unsafeMethod(r.Method) || isUpgrade(r)) && !sameOrigin {
		writeJSON(rw, http.StatusForbidden, apiError{"bad_origin"})
		return
	}
	w.localForward(rw, r, site)
}

// stripped is r without the web layer's cookie: the core never sees one. (Satori-Platform and
// Satori-User-ID stay: the host's page names itself so; for a login the web layer sets them.)
func stripped(r *http.Request) *http.Request {
	r = r.Clone(r.Context())
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name != CookieName && c.Name != LocalLoginCookie {
			r.AddCookie(c)
		}
	}
	r.Header.Del("Authorization")
	return r
}

// forward serves r by site under a context the web layer ends as the browser's session does (logout,
// expiry, removal) or as the web layer is replaced (CloseAll).
func (w *Web) forward(rw http.ResponseWriter, r *http.Request, session, login string, until time.Time, site http.HandlerFunc) {
	ctx, cancel := context.WithCancel(r.Context())
	if session != "" {
		ctx = context.WithValue(ctx, sessionKey{}, session)
	}
	f := &inFlight{session: session, login: login, until: until, cancel: cancel}
	w.reqMu.Lock()
	w.reqs[f] = struct{}{}
	w.reqMu.Unlock()
	defer func() {
		w.reqMu.Lock()
		delete(w.reqs, f)
		w.reqMu.Unlock()
		cancel()
	}()
	site(rw, r.WithContext(ctx))
}

// cancel ends the forwarded requests match picks.
func (w *Web) cancel(match func(*inFlight) bool) {
	w.reqMu.Lock()
	var hit []*inFlight
	for f := range w.reqs {
		if match(f) {
			hit = append(hit, f)
		}
	}
	w.reqMu.Unlock()
	for _, f := range hit {
		f.cancel()
	}
}

// CloseAll ends every browser request the web layer forwarded: it is being replaced (public.origin
// changed), and the browsers must come in again through the new one. Apps' TOKEN traffic stays.
func (w *Web) CloseAll() { w.cancel(func(*inFlight) bool { return true }) }

// identify finds the login behind r's session cookie.
func (w *Web) identify(r *http.Request, now time.Time) (Session, bool) {
	s, _, ok := w.identifyCookie(r, now)
	return s, ok
}

// identifyCookie finds the device's login behind r's cookie, and when that cookie ends: the
// session's current one, or the one before it till its end (another tab may not have the next
// yet). A session expired (kept for 续期) is no login; one past keeping goes.
func (w *Web) identifyCookie(r *http.Request, now time.Time) (Session, time.Time, bool) {
	c, err := r.Cookie(CookieName)
	if err != nil || !gate.WellFormedSecret(c.Value) {
		return Session{}, time.Time{}, false
	}
	h := gate.HashSecret(c.Value)
	w.mu.Lock()
	id, current := w.st.byHash[h]
	var until time.Time
	if current {
		until = w.st.sessions[id].cookieEnd()
	} else if p, ok := w.prevCookies[h]; ok && now.Before(p.until) {
		id, until = p.id, p.until
	}
	s, found := w.st.sessions[id]
	// A local login (ViaLocal) is this machine's alone: its token, sent as a browser's cookie
	// (from the public origin, past the Passkey gate), is no login.
	if !found || !now.Before(until) || s.Via == ViaLocal {
		w.mu.Unlock()
		return Session{}, time.Time{}, false
	}
	info, live := w.core.Endpoint(s.Login)
	if !live || info.Kind != gate.KindPanel || sessionGone(s, now) {
		w.commitLocked(Change{DeleteSessions: []string{s.ID}})
		w.mu.Unlock()
		w.cancel(func(f *inFlight) bool { return f.session == s.ID })
		return Session{}, time.Time{}, false
	}
	if sessionExpired(s, now) { // kept for 续期, no longer a login
		w.mu.Unlock()
		w.cancel(func(f *inFlight) bool { return f.session == s.ID })
		return Session{}, time.Time{}, false
	}
	if now.Sub(s.LastSeenAt) >= touchEvery {
		s.LastSeenAt = now
		w.commitLocked(Change{Sessions: []Session{s}})
	}
	w.mu.Unlock()
	return s, until, true
}

// cookieEnd is when s's current cookie ends: CookieUntil for a device with a key; its whole life
// for one without (未绑定) or from before.
func (s Session) cookieEnd() time.Time {
	if len(s.PubKey) > 0 && !s.CookieUntil.IsZero() {
		return s.CookieUntil
	}
	return s.ExpiresAt
}

// sessionExpired: s is no longer a login (its 180 days are over); its row may still be kept.
func sessionExpired(s Session, now time.Time) bool { return !now.Before(s.ExpiresAt) }

// sessionGone: s's row is not kept any more either.
func sessionGone(s Session, now time.Time) bool { return !now.Before(s.ExpiresAt.Add(KeepExpired)) }

// unauthenticated sends a browser navigation to the login page, anything else a 401.
func (w *Web) unauthenticated(rw http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isUpgrade(r) &&
		(r.Header.Get("Sec-Fetch-Mode") == "navigate" || strings.Contains(r.Header.Get("Accept"), "text/html")) {
		rw.Header().Set("Cache-Control", "no-store")
		http.Redirect(rw, r, "/_ir/login?next="+url.QueryEscape(safeNext(r.URL.RequestURI())), http.StatusFound)
		return
	}
	writeJSON(rw, http.StatusUnauthorized, apiError{"unauthenticated"})
}

// safeNext keeps a post-login redirect on this site and outside /_ir.
func safeNext(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || len(p) > 2048 ||
		p == "/_ir" || strings.HasPrefix(p, "/_ir/") && !strings.HasPrefix(p, "/_ir/link?code=") || strings.HasPrefix(p, "/_ir?") {
		return "/"
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f || p[i] == '\\' {
			return "/"
		}
	}
	return p
}

// commitLocked persists c, then applies it in memory. w.mu must be held.
func (w *Web) commitLocked(c Change) error {
	if c.empty() {
		return nil
	}
	if err := w.store.Apply(c); err != nil {
		w.log.Error("webapp: store", "err", err)
		return err
	}
	w.st.apply(c)
	return nil
}

// newSessionLocked is a device's login of login in the browser r came from, come via (ViaIssue…),
// with passkey (a credential ID) if one logged it in, bound to the device's key pub (PKIX; nil
// for none: 未绑定, UnboundTTL); its first cookie's value.
func (w *Web) newSessionLocked(login, via string, passkey, pub []byte, r *http.Request, now time.Time) (string, Session) {
	s := Session{
		ID:         w.newSessionIDLocked(),
		Login:      login,
		Via:        via,
		PubKey:     pub,
		Platform:   platformOf(r.UserAgent()),
		Place:      w.placeOf(r),
		Passkey:    passkey,
		Device:     deviceOfBrowser(r),
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(SessionTTL),
	}
	if len(pub) == 0 {
		s.ExpiresAt = now.Add(UnboundTTL)
	}
	token := w.nextCookieLocked(&s, now)
	return token, s
}

// nextCookieLocked gives s its next cookie (its value): the one before stays good till its end.
func (w *Web) nextCookieLocked(s *Session, now time.Time) string {
	if s.Hash != "" && now.Before(s.cookieEnd()) {
		w.prevCookies[s.Hash] = prevCookie{id: s.ID, until: s.cookieEnd()}
	}
	token := gate.NewSecret()
	s.Hash = gate.HashSecret(token)
	s.CookieUntil = now.Add(CookieTTL)
	if len(s.PubKey) == 0 || s.CookieUntil.After(s.ExpiresAt) {
		s.CookieUntil = s.ExpiresAt
	}
	return token
}

// prevCookie is a session's cookie before its current one.
type prevCookie struct {
	id    string
	until time.Time
}

func (w *Web) newSessionIDLocked() string {
	for {
		id := gate.NewID(5)
		if !slices.ContainsFunc(slices.Collect(maps.Values(w.st.sessions)), func(s Session) bool { return s.ID == id }) {
			return id
		}
	}
}

// placeOf is the country r's client is in as Cloudflare says (CF-IPCountry), when r came through
// it (a loopback peer, as the client's address is trusted from); "" if not known.
func (w *Web) placeOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.Unmap().IsLoopback() {
		return ""
	}
	c := strings.ToUpper(strings.TrimSpace(r.Header.Get("CF-IPCountry")))
	if len(c) != 2 || c == "XX" || c == "T1" || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
		return ""
	}
	return c
}

// hasPasskeyLocked: some login of this node there has a passkey: the login page offers it.
func (w *Web) hasPasskeyLocked() bool {
	for _, c := range w.st.creds {
		if len(c.Passkeys) > 0 {
			if _, ok := w.core.Endpoint(c.Login); ok {
				return true
			}
		}
	}
	return false
}

// needsSetupLocked: with a public origin, no login can be reached from a browser yet (none has a
// passkey or a device logged in; not a local login, which is this machine's alone).
func (w *Web) needsSetupLocked() bool {
	if !w.public {
		return false
	}
	for _, c := range w.st.creds {
		if _, ok := w.core.Endpoint(c.Login); ok && len(c.Passkeys) > 0 {
			return false
		}
	}
	for _, s := range w.st.sessions {
		if _, ok := w.core.Endpoint(s.Login); ok && s.Via != ViaLocal {
			return false
		}
	}
	return true
}

// onlyLogin is this node's one approved login, when there is one alone (a setup link is for it: the
// person this machine's window or ir logged in as, docs/node.md "本机"); "" none or several.
func (w *Web) onlyLogin() string {
	one := ""
	for _, e := range w.core.Access().Endpoints {
		if e.Kind != gate.KindPanel || e.ApprovedAt.IsZero() {
			continue
		}
		if one != "" {
			return ""
		}
		one = e.ID
	}
	return one
}

func (w *Web) joinURL(token string) string { return w.origin + "/_ir/join#" + token }

// setupInvitesLocked are the setup invites' IDs.
func (w *Web) setupInvitesLocked() []string {
	var ids []string
	for id, inv := range w.st.invites {
		if inv.Setup {
			ids = append(ids, id)
		}
	}
	return ids
}

// ensureSetup replaces any old setup token: a new one with a public origin while this node has
// no login, none after (nor with the web layer off), and then no file either.
func (w *Web) ensureSetup() error {
	path := filepath.Join(w.cfg.StateDir, setupFile)
	w.mu.Lock()
	ch := Change{DeleteInvites: w.setupInvitesLocked()}
	need := w.needsSetupLocked()
	var token string
	if need {
		token = gate.NewSecret()
		ch.Invites = []Invite{{ID: "setup", Hash: gate.HashSecret(token), Setup: true, Login: w.onlyLogin(), CreatedAt: w.now()}}
	}
	err := w.commitLocked(ch)
	w.mu.Unlock()
	if err != nil {
		return err
	}
	if !need {
		w.removeSetupFile()
		return nil
	}
	if err := os.MkdirAll(w.cfg.StateDir, 0o700); err != nil {
		return err
	}
	if err := gate.WriteFileAtomic(path, []byte(w.joinURL(token)+"\n")); err != nil {
		return err
	}
	w.log.Info("webapp: no login yet; open the setup link to register the first one", "file", path)
	return nil
}

func (w *Web) removeSetupFile() {
	if w.cfg.StateDir != "" {
		os.Remove(filepath.Join(w.cfg.StateDir, setupFile))
	}
}

func (w *Web) loop() {
	defer close(w.done)
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
			w.sweep()
		}
	}
}

// sweep drops the sessions and invites past keeping and ends the requests left without a live
// session.
func (w *Web) sweep() {
	now := w.now()
	w.mu.Lock()
	w.commitLocked(w.expiredLocked(now))
	sessions := make(map[string]bool, len(w.st.sessions))
	for id, s := range w.st.sessions {
		if !sessionExpired(s, now) {
			sessions[id] = true
		}
	}
	for h, p := range w.prevCookies {
		if !now.Before(p.until) {
			delete(w.prevCookies, h)
		}
	}
	for l, p := range w.totps.m {
		if !now.Before(p.expires) {
			delete(w.totps.m, l)
		}
	}
	for n, c := range w.challenges {
		if !now.Before(c.expires) {
			delete(w.challenges, n)
		}
	}
	w.mu.Unlock()
	// A request whose session is gone, or whose cookie has ended (a stream opened with a cookie
	// copied from the browser stays no longer than that cookie): its device gets the next cookie
	// by its key and opens it again.
	w.cancel(func(f *inFlight) bool { return f.session != "" && (!sessions[f.session] || !now.Before(f.until)) })
	w.flows.prune(now)
	w.tries.prune(now)
}

func (w *Web) expiredLocked(now time.Time) Change {
	var ch Change
	for id, s := range w.st.sessions {
		if info, ok := w.core.Endpoint(s.Login); !ok || info.Kind != gate.KindPanel || sessionGone(s, now) {
			ch.DeleteSessions = append(ch.DeleteSessions, id)
		}
	}
	for id, inv := range w.st.invites {
		if !inv.Setup && !now.Before(inv.ExpiresAt) {
			ch.DeleteInvites = append(ch.DeleteInvites, id)
		}
	}
	return ch
}

// privateWriter keeps shared caches (Cloudflare caches by file extension) from storing
// authenticated responses: Cache-Control always says private.
type privateWriter struct {
	http.ResponseWriter
	fixed bool
}

func (p *privateWriter) fix() {
	if !p.fixed {
		p.fixed = true
		h := p.ResponseWriter.Header()
		h.Set("Cache-Control", privateCacheControl(h.Get("Cache-Control")))
	}
}

func (p *privateWriter) WriteHeader(code int) {
	if code >= 200 {
		p.fix()
	}
	p.ResponseWriter.WriteHeader(code)
}

func (p *privateWriter) Write(b []byte) (int, error) { p.fix(); return p.ResponseWriter.Write(b) }

func (p *privateWriter) ReadFrom(r io.Reader) (int64, error) {
	p.fix()
	return io.Copy(p.ResponseWriter, r)
}

func (p *privateWriter) Flush() {
	p.fix()
	http.NewResponseController(p.ResponseWriter).Flush()
}

func (p *privateWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(p.ResponseWriter).Hijack()
}

func (p *privateWriter) Unwrap() http.ResponseWriter { return p.ResponseWriter }

// privateCacheControl drops public and s-maxage and adds private; with none set, the
// browser must revalidate.
func privateCacheControl(v string) string {
	if strings.TrimSpace(v) == "" {
		return "private, no-cache"
	}
	out := []string{"private"}
	for _, d := range strings.Split(v, ",") {
		d = strings.TrimSpace(d)
		name := strings.ToLower(d)
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		if d == "" || name == "public" || name == "private" || name == "s-maxage" {
			continue
		}
		out = append(out, d)
	}
	return strings.Join(out, ", ")
}

// apiError is a refusal: its code.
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
