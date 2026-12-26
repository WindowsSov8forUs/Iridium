package link

// Authenticated LAN/loopback direct transport between paired Iridiums (docs/link.md "局域网直连").
// The existing public peer connection carries one-time offers and ask notices (DirectPath); the
// direct TCP listener speaks only TLS 1.3 with an in-memory self-signed certificate pinned by its
// SHA-256 fingerprint, followed by an exporter-bound HMAC proof and an RTT check before handing
// the connection to attachPeer(..., direct=true).

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"
)

// DirectPath is the peer-only route used for direct-link offers and ask notices.
const DirectPath = "/v1/internal/link/direct"

// DirectVersion is the current direct-link protocol version.
const DirectVersion = 1

const (
	directExporterLabel   = "iridium link direct"
	directDefaultTTL      = 60
	directMaxAddrs        = 8
	directMaxOffers       = 256
	directMaxLine         = 1024
	directMaxHandshakes   = 32
	directMaxDialsPerPeer = 2
	directMaxDialsGlobal  = 16
	directSeenIDTTL       = 2 * time.Minute
	directRateWindow      = 10 * time.Second
	directRateLimit       = 5
)

var (
	directStepTimeout  = 5 * time.Second
	directDialTimeout  = 2 * time.Second
	directPublicBudget = 2 * time.Second
	directAskThrottle  = 10 * time.Second
	directBackoffMin   = time.Minute
	directBackoffMax   = 10 * time.Minute
	directStableAfter  = 10 * time.Minute
)

// ErrDirectOff is returned by HandleDirect when direct links are disabled locally.
var ErrDirectOff = fault.New(fault.DirectOff, "direct link is off")

// DirectMsg is the JSON body of POST /v1/internal/link/direct (both offer and ask).
type DirectMsg struct {
	V     int      `json:"v"`
	Ask   bool     `json:"ask,omitempty"`
	ID    string   `json:"id,omitempty"`
	Addrs []string `json:"addrs,omitempty"`
	Cert  string   `json:"cert,omitempty"`
	Key   string   `json:"key,omitempty"`
	TTL   int      `json:"ttl,omitempty"`
}

// DirectHello is the first newline-delimited JSON line sent by the dialer after TLS 1.3.
type DirectHello struct {
	V    int    `json:"v"`
	ID   string `json:"id"`
	Node string `json:"node"`
	MAC  string `json:"mac"`
}

type directOffer struct {
	id      string
	app     string
	key     []byte
	expires time.Time
	used    bool
}

type directManager struct {
	m *Manager

	// Injectable hooks for network-state integration (Commit 3) and deterministic tests.
	listenAddrs   func() []netip.Addr
	dialCandidate func(ctx context.Context, addr string) (net.Conn, error)
	publicPing    func(*yamux.Session) (time.Duration, error)
	publicBudget  func(context.Context) (context.Context, context.CancelFunc)
	onPort        func(port int)

	netMu    sync.Mutex
	snap     netSnapshot
	lastPoll time.Time

	mu           sync.Mutex
	on           bool
	activeCtx    context.Context
	activeCancel context.CancelFunc
	pendingConns map[net.Conn]struct{}
	cfg          DirectConfig
	watchStop    context.CancelFunc
	port         int
	cert         tls.Certificate
	certFP       string
	certReady    bool
	listeners    map[netip.Addr]net.Listener
	boundAddrs   []string
	offers       map[string]*directOffer
	seenOffers   map[string]time.Time
	activeDials  map[string]int
	totalDials   int
	askAt        map[string]time.Time
	reofferAt    map[string]time.Time
	backoff      map[string]time.Duration
	retryTimers  map[string]*time.Timer
	limiter      ipRateLimiter
	sem          chan struct{}
	closed       bool
}

func (m *Manager) directMgr() *directManager {
	m.peers.mu.Lock()
	d := m.peers.direct
	m.peers.mu.Unlock()
	return d
}

func (m *Manager) ensureDirect() *directManager {
	m.peers.mu.Lock()
	defer m.peers.mu.Unlock()
	if m.peers.direct == nil {
		d := &directManager{
			m:           m,
			listeners:   map[netip.Addr]net.Listener{},
			offers:      map[string]*directOffer{},
			seenOffers:  map[string]time.Time{},
			activeDials: map[string]int{},
			askAt:       map[string]time.Time{},
			reofferAt:   map[string]time.Time{},
			backoff:     map[string]time.Duration{},
			retryTimers: map[string]*time.Timer{},
			limiter:     ipRateLimiter{hits: map[string][]time.Time{}},
			sem:         make(chan struct{}, directMaxHandshakes),
		}
		d.listenAddrs = func() []netip.Addr {
			return []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()}
		}
		d.dialCandidate = func(ctx context.Context, addr string) (net.Conn, error) {
			if !validDirectCandidate(addr) {
				return nil, errors.New("candidate outside loopback/private ranges")
			}
			return (&net.Dialer{Timeout: directDialTimeout}).DialContext(ctx, "tcp", addr)
		}
		d.publicPing = func(s *yamux.Session) (time.Duration, error) { return s.Ping() }
		d.publicBudget = func(parent context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(parent, directPublicBudget)
		}
		m.peers.direct = d
	}
	return m.peers.direct
}

// DirectPort returns the currently bound direct-link port, or 0 if not listening.
func (m *Manager) DirectPort() int {
	d := m.directMgr()
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.port
}

// EnableDirect turns direct links on, binds listeners on loopback plus any trusted addresses
// returned by listenAddrs, and announces offers to connected public peers. A port of 0 picks a
// random port; if the requested port is in use, a new random port is picked and reported via onPort.
func (m *Manager) EnableDirect(port int) (int, error) {
	d := m.ensureDirect()
	d.mu.Lock()
	if err := d.ensureCertLocked(); err != nil {
		d.mu.Unlock()
		return 0, err
	}
	d.closed = false
	d.on = true
	if d.activeCancel == nil {
		d.activeCtx, d.activeCancel = context.WithCancel(context.Background())
	}
	clear(d.backoff)
	for app, tm := range d.retryTimers {
		tm.Stop()
		delete(d.retryTimers, app)
	}
	chosen, err := d.syncListenersLocked(port)
	onPort := d.onPort
	d.mu.Unlock()
	if err != nil {
		return 0, err
	}
	if chosen != 0 && chosen != port && onPort != nil {
		onPort(chosen)
	}
	m.Peers(func(app, _ string) {
		go d.sendOffer(app, true)
	})
	return chosen, nil
}

func (d *directManager) resetActiveLocked() (context.CancelFunc, []net.Listener, []net.Conn) {
	d.on = false
	d.port = 0
	cancel := d.activeCancel
	d.activeCtx = nil
	d.activeCancel = nil
	ls := make([]net.Listener, 0, len(d.listeners))
	for _, ln := range d.listeners {
		ls = append(ls, ln)
	}
	d.listeners = nil
	d.boundAddrs = nil
	pending := make([]net.Conn, 0, len(d.pendingConns))
	for c := range d.pendingConns {
		pending = append(pending, c)
	}
	d.pendingConns = nil
	clear(d.offers)
	clear(d.seenOffers)
	for app, tm := range d.retryTimers {
		tm.Stop()
		delete(d.retryTimers, app)
	}
	return cancel, ls, pending
}

// DisableDirect stops listening, aborts in-flight handshakes, and closes active direct sessions.
func (m *Manager) DisableDirect() {
	d := m.directMgr()
	if d == nil {
		return
	}
	d.mu.Lock()
	cancel, ls, pending := d.resetActiveLocked()
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, c := range pending {
		_ = c.Close()
	}
	for _, l := range ls {
		_ = l.Close()
	}
	var apps []string
	m.Peers(func(app, _ string) {
		apps = append(apps, app)
	})
	for _, app := range apps {
		if up, path, _, _ := m.PeerInfo(app); up && path == "direct" {
			m.closePeer(app)
		}
	}
}

func (d *directManager) stop() {
	d.stopWatcher()
	d.mu.Lock()
	d.closed = true
	cancel, ls, pending := d.resetActiveLocked()
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, c := range pending {
		_ = c.Close()
	}
	for _, l := range ls {
		_ = l.Close()
	}
}

func (d *directManager) enabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.on && !d.closed
}

func (d *directManager) listening() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.on && !d.closed && len(d.boundAddrs) > 0
}

func (d *directManager) ensureCertLocked() error {
	if d.certReady {
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(der)
	d.cert = tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
	d.certFP = base64.RawURLEncoding.EncodeToString(sum[:])
	d.certReady = true
	return nil
}

// syncListenersLocked reconciles active listeners with listenAddrs incrementally:
// unchanged addresses keep their existing net.Listener, removed addresses are closed,
// and only new addresses are bound. Closing a Listener leaves accepted direct sessions intact.
func (d *directManager) syncListenersLocked(wantPort int) (int, error) {
	if d.listeners == nil {
		d.listeners = map[netip.Addr]net.Listener{}
	}
	if wantPort != 0 && d.port != 0 && wantPort != d.port {
		for ip, ln := range d.listeners {
			_ = ln.Close()
			delete(d.listeners, ip)
		}
		d.port = 0
	}

	raw := d.listenAddrs()
	want := make([]netip.Addr, 0, min(len(raw), directMaxAddrs))
	wantSet := make(map[netip.Addr]bool, len(raw))
	for _, ip := range raw {
		ip = ip.Unmap()
		if !ip.IsValid() || wantSet[ip] {
			continue
		}
		wantSet[ip] = true
		want = append(want, ip)
		if len(want) >= directMaxAddrs {
			break
		}
	}

	for ip, ln := range d.listeners {
		if !wantSet[ip] {
			_ = ln.Close()
			delete(d.listeners, ip)
		}
	}
	if len(want) == 0 {
		d.port = 0
		d.boundAddrs = nil
		return 0, nil
	}

	p := d.port
	if p == 0 {
		p = wantPort
	}
	bindMissing := func(port int) (int, error) {
		cur := port
		var opened []netip.Addr
		for i, ip := range want {
			if _, ok := d.listeners[ip]; ok {
				continue
			}
			addr := net.JoinHostPort(ip.String(), strconv.Itoa(cur))
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				if i == 0 && len(d.listeners) == 0 {
					return 0, err
				}
				d.m.logf("link: direct listen %s: %v", addr, err)
				continue
			}
			if cur == 0 {
				cur = ln.Addr().(*net.TCPAddr).Port
			}
			d.listeners[ip] = ln
			opened = append(opened, ip)
		}
		for _, ip := range opened {
			go d.acceptLoop(d.listeners[ip])
		}
		return cur, nil
	}

	cur, err := bindMissing(p)
	if err != nil && len(d.listeners) == 0 && p != 0 && isAddrInUse(err) {
		cur, err = bindMissing(0)
	}
	if err != nil {
		d.port = 0
		d.boundAddrs = nil
		return 0, err
	}
	if len(d.listeners) == 0 {
		d.port = 0
		d.boundAddrs = nil
		return 0, nil
	}
	d.port = cur
	bound := make([]string, 0, len(d.listeners))
	for _, ip := range want {
		if _, ok := d.listeners[ip]; ok {
			bound = append(bound, net.JoinHostPort(ip.String(), strconv.Itoa(cur)))
		}
	}
	d.boundAddrs = bound
	return cur, nil
}

func isAddrInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	var se syscall.Errno
	// WSAEADDRINUSE on Windows is 10048.
	return errors.As(err, &se) && se == 10048
}

func (d *directManager) acceptLoop(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		select {
		case d.sem <- struct{}{}:
		default:
			_ = c.Close()
			continue
		}
		ip := remoteHost(c.RemoteAddr())
		if !d.limiter.allow(ip, time.Now()) {
			<-d.sem
			_ = c.Close()
			continue
		}
		go func(conn net.Conn) {
			defer func() { <-d.sem }()
			d.serveConn(conn)
		}(c)
	}
}

func remoteHost(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	if h, _, err := net.SplitHostPort(addr.String()); err == nil {
		return h
	}
	return addr.String()
}

type ipRateLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func (r *ipRateLimiter) allow(ip string, now time.Time) bool {
	cutoff := now.Add(-directRateWindow)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.hits) > 1024 {
		for k, ts := range r.hits {
			kept := ts[:0]
			for _, t := range ts {
				if t.After(cutoff) {
					kept = append(kept, t)
				}
			}
			if len(kept) == 0 {
				delete(r.hits, k)
			} else {
				r.hits[k] = kept
			}
		}
	}
	ts := r.hits[ip]
	kept := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= directRateLimit {
		r.hits[ip] = kept
		return false
	}
	r.hits[ip] = append(kept, now)
	return true
}

func (d *directManager) serveConn(c net.Conn) {
	d.mu.Lock()
	if !d.on || d.closed || !d.certReady {
		d.mu.Unlock()
		_ = c.Close()
		return
	}
	if d.pendingConns == nil {
		d.pendingConns = map[net.Conn]struct{}{}
	}
	d.pendingConns[c] = struct{}{}
	cfg := &tls.Config{
		Certificates: []tls.Certificate{d.cert},
		MinVersion:   tls.VersionTLS13,
	}
	d.mu.Unlock()

	tc := tls.Server(c, cfg)
	handed := false
	defer func() {
		d.mu.Lock()
		delete(d.pendingConns, c)
		d.mu.Unlock()
		if !handed {
			_ = tc.Close()
		}
	}()

	_ = tc.SetDeadline(time.Now().Add(directStepTimeout))
	if err := tc.Handshake(); err != nil {
		return
	}
	line, err := readLine(tc, directMaxLine)
	if err != nil {
		return
	}
	var hello DirectHello
	if err := json.Unmarshal(line, &hello); err != nil || hello.V != DirectVersion || hello.ID == "" || hello.Node == "" || hello.MAC == "" {
		return
	}
	gotMAC, err := base64.RawURLEncoding.DecodeString(hello.MAC)
	if err != nil || len(gotMAC) != sha256.Size {
		return
	}
	cs := tc.ConnectionState()
	exporter, err := cs.ExportKeyingMaterial(directExporterLabel, []byte(hello.ID), 32)
	if err != nil {
		return
	}

	d.mu.Lock()
	o := d.offers[hello.ID]
	now := time.Now()
	if o == nil || !now.Before(o.expires) || o.used {
		d.mu.Unlock()
		return
	}
	if ident.ValidNode(o.app) && hello.Node != o.app {
		d.mu.Unlock()
		return
	}
	wantMAC := hmacSHA256(o.key, exporter)
	if !hmac.Equal(gotMAC, wantMAC) {
		d.mu.Unlock()
		return
	}
	o.used = true
	delete(d.offers, hello.ID)
	app := o.app
	d.mu.Unlock()

	_ = tc.SetDeadline(time.Now().Add(directStepTimeout))
	if _, err := io.WriteString(tc, `{"ok":true}`+"\n"); err != nil {
		return
	}
	useLine, err := readLine(tc, directMaxLine)
	if err != nil {
		return
	}
	var dec struct {
		Use bool `json:"use"`
	}
	if err := json.Unmarshal(useLine, &dec); err != nil || !dec.Use {
		return
	}
	d.mu.Lock()
	delete(d.pendingConns, c)
	d.mu.Unlock()
	_ = tc.SetDeadline(time.Time{})
	handed = true
	_ = d.m.attachPeer(app, hello.Node, tc, false, true)
}

// HandleDirect handles an incoming offer or ask message from authenticated peer app.
func (m *Manager) HandleDirect(app string, msg DirectMsg) error {
	d := m.directMgr()
	if d == nil || !d.enabled() {
		return ErrDirectOff
	}
	if msg.V != DirectVersion {
		return errors.New("unsupported direct link version")
	}
	if msg.TTL < 0 {
		return errors.New("invalid direct link ttl")
	}
	if msg.Ask {
		now := time.Now()
		d.mu.Lock()
		last := d.askAt[app]
		allow := now.Sub(last) >= directAskThrottle
		if allow {
			d.askAt[app] = now
		}
		d.mu.Unlock()
		if allow {
			if up, path, _, _ := m.PeerInfo(app); up && path == "public" {
				go d.sendOffer(app, true)
			}
		}
		return nil
	}
	if msg.ID == "" || len(msg.Addrs) == 0 || len(msg.Addrs) > directMaxAddrs || msg.Cert == "" || msg.Key == "" {
		return errors.New("invalid direct link offer")
	}
	rawKey, err := base64.RawURLEncoding.DecodeString(msg.Key)
	if err != nil || len(rawKey) != 32 {
		return errors.New("invalid direct link key")
	}
	rawCert, err := base64.RawURLEncoding.DecodeString(msg.Cert)
	if err != nil || len(rawCert) != sha256.Size {
		return errors.New("invalid direct link cert")
	}
	addrs := make([]string, 0, len(msg.Addrs))
	for _, addr := range msg.Addrs {
		if validDirectCandidate(addr) {
			addrs = append(addrs, addr)
		}
	}
	if len(addrs) == 0 {
		return errors.New("no valid direct link candidate addresses")
	}
	msg.Addrs = addrs
	if up, path, _, _ := m.PeerInfo(app); !up || path == "direct" {
		return nil
	}
	now := time.Now()
	d.mu.Lock()
	if !d.on || d.closed {
		d.mu.Unlock()
		return ErrDirectOff
	}
	d.pruneSeenOffersLocked(now)
	if _, dup := d.seenOffers[msg.ID]; dup {
		d.mu.Unlock()
		return nil
	}
	if d.activeDials[app] >= directMaxDialsPerPeer || d.totalDials >= directMaxDialsGlobal {
		d.mu.Unlock()
		return nil
	}
	if len(d.seenOffers) >= directMaxOffers {
		d.pruneSeenOffersOldestLocked()
	}
	d.seenOffers[msg.ID] = now.Add(directSeenIDTTL)
	d.activeDials[app]++
	d.totalDials++
	d.mu.Unlock()
	go func() {
		defer func() {
			d.mu.Lock()
			if d.activeDials[app] <= 1 {
				delete(d.activeDials, app)
			} else {
				d.activeDials[app]--
			}
			d.totalDials--
			d.mu.Unlock()
		}()
		d.dialOffer(app, msg, rawKey, rawCert)
	}()
	return nil
}

func validDirectCandidate(addr string) bool {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil || ap.Port() == 0 {
		return false
	}
	ip := ap.Addr().Unmap()
	return ip.IsLoopback() || isDirectPrivate(ip)
}

func (d *directManager) sendOffer(app string, ignoreBackoff bool) {
	if d.m.isDirect404(app) {
		return
	}
	if up, path, _, _ := d.m.PeerInfo(app); !up || path == "direct" {
		return
	}
	d.mu.Lock()
	if !d.on || d.closed || len(d.boundAddrs) == 0 {
		d.mu.Unlock()
		return
	}
	if !ignoreBackoff && d.backoff[app] > 0 && d.retryTimers[app] != nil {
		d.mu.Unlock()
		return
	}
	idBytes := make([]byte, 16)
	keyBytes := make([]byte, 32)
	if _, err := rand.Read(idBytes); err != nil {
		d.mu.Unlock()
		return
	}
	if _, err := rand.Read(keyBytes); err != nil {
		d.mu.Unlock()
		return
	}
	id := base64.RawURLEncoding.EncodeToString(idBytes)
	now := time.Now()
	d.pruneOffersLocked(now)
	d.offers[id] = &directOffer{
		id:      id,
		app:     app,
		key:     keyBytes,
		expires: now.Add(directDefaultTTL * time.Second),
	}
	addrs := append([]string(nil), d.boundAddrs...)
	certFP := d.certFP
	d.mu.Unlock()

	msg := DirectMsg{
		V:     DirectVersion,
		ID:    id,
		Addrs: addrs,
		Cert:  certFP,
		Key:   base64.RawURLEncoding.EncodeToString(keyBytes),
		TTL:   directDefaultTTL,
	}
	status := d.postDirect(app, msg)
	if status != http.StatusNoContent {
		d.mu.Lock()
		delete(d.offers, id)
		d.mu.Unlock()
		if status == http.StatusNotFound {
			d.m.markDirect404(app)
		}
	}
}

func (d *directManager) sendAsk(app string) {
	if d.m.isDirect404(app) {
		return
	}
	if up, path, _, _ := d.m.PeerInfo(app); !up || path == "direct" {
		return
	}
	status := d.postDirect(app, DirectMsg{V: DirectVersion, Ask: true})
	if status == http.StatusNotFound {
		d.m.markDirect404(app)
	}
}

func (d *directManager) postDirect(app string, msg DirectMsg) int {
	b, err := json.Marshal(msg)
	if err != nil {
		return 0
	}
	d.mu.Lock()
	ctx := d.activeCtx
	d.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+app+peerAppHost+DirectPath, bytes.NewReader(b))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.m.hc.Do(req)
	if err != nil {
		return 0
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func (d *directManager) dialOffer(app string, msg DirectMsg, rawKey, rawCert []byte) {
	d.mu.Lock()
	actCtx := d.activeCtx
	active := d.on && !d.closed && actCtx != nil
	d.mu.Unlock()
	if !active {
		return
	}
	dialCtx, dialCancel := context.WithCancel(actCtx)
	defer dialCancel()

	// Keep probeCtx independent of dialCtx so winning candidate TLS does not cancel RTT probing,
	// while still aborting promptly when DisableDirect/stop cancels actCtx.
	probeCtx, probeCancel, probeCh := d.startPublicProbe(actCtx, app)
	defer probeCancel()

	win := make(chan *tls.Conn, len(msg.Addrs))
	var wg sync.WaitGroup
	for _, addr := range msg.Addrs {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			dctx, dcancel := context.WithTimeout(dialCtx, directDialTimeout)
			defer dcancel()
			conn, err := d.dialCandidate(dctx, target)
			if err != nil {
				return
			}
			tcfg := &tls.Config{
				MinVersion:         tls.VersionTLS13,
				InsecureSkipVerify: true,
				VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
					if len(rawCerts) == 0 {
						return errors.New("missing peer certificate")
					}
					sum := sha256.Sum256(rawCerts[0])
					if !hmac.Equal(sum[:], rawCert) {
						return errors.New("certificate fingerprint mismatch")
					}
					return nil
				},
			}
			tc := tls.Client(conn, tcfg)
			_ = tc.SetDeadline(time.Now().Add(directStepTimeout))
			if err := tc.HandshakeContext(dctx); err != nil {
				_ = tc.Close()
				return
			}
			win <- tc
		}(addr)
	}
	go func() {
		wg.Wait()
		close(win)
	}()

	tc, ok := <-win
	if !ok || tc == nil {
		// All candidate dials failed; if we are listening, offer back (throttled) in case
		// the peer's firewall blocks inbound while ours is reachable (design §10).
		if up, path, _, _ := d.m.PeerInfo(app); up && path == "public" && d.listening() {
			now := time.Now()
			d.mu.Lock()
			allow := now.Sub(d.reofferAt[app]) >= directAskThrottle
			if allow {
				d.reofferAt[app] = now
			}
			d.mu.Unlock()
			if allow {
				go d.sendOffer(app, true)
			}
		}
		return
	}
	dialCancel()
	go func() {
		for extra := range win {
			if extra != nil {
				_ = extra.Close()
			}
		}
	}()

	d.mu.Lock()
	if !d.on || d.closed || d.activeCtx != actCtx {
		d.mu.Unlock()
		_ = tc.Close()
		return
	}
	if d.pendingConns == nil {
		d.pendingConns = map[net.Conn]struct{}{}
	}
	d.pendingConns[tc] = struct{}{}
	d.mu.Unlock()

	handed := false
	defer func() {
		d.mu.Lock()
		delete(d.pendingConns, tc)
		d.mu.Unlock()
		if !handed {
			_ = tc.Close()
		}
	}()

	_ = tc.SetDeadline(time.Now().Add(directStepTimeout))
	cs := tc.ConnectionState()
	exporter, err := cs.ExportKeyingMaterial(directExporterLabel, []byte(msg.ID), 32)
	if err != nil {
		return
	}
	hello := DirectHello{
		V:    DirectVersion,
		ID:   msg.ID,
		Node: d.m.local.Node(),
		MAC:  base64.RawURLEncoding.EncodeToString(hmacSHA256(rawKey, exporter)),
	}
	line, err := json.Marshal(hello)
	if err != nil {
		return
	}
	line = append(line, '\n')
	t0 := time.Now()
	if _, err := tc.Write(line); err != nil {
		return
	}
	okLine, err := readLine(tc, directMaxLine)
	if err != nil {
		return
	}
	var ack struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(okLine, &ack); err != nil || !ack.OK {
		return
	}
	dRTT := time.Since(t0)

	if actCtx.Err() != nil {
		return
	}
	if !d.decideUse(app, dRTT, probeCtx, probeCh) {
		if actCtx.Err() == nil {
			d.scheduleRetry(app)
		}
		return
	}
	_ = tc.SetDeadline(time.Now().Add(directStepTimeout))
	if _, err := io.WriteString(tc, `{"use":true}`+"\n"); err != nil {
		return
	}
	d.mu.Lock()
	delete(d.pendingConns, tc)
	d.mu.Unlock()
	_ = tc.SetDeadline(time.Time{})
	handed = true
	_ = d.m.attachPeer(app, d.m.local.Node(), tc, true, true)
}

type publicProbe struct {
	rtt time.Duration
	err error
}

// startPublicProbe measures the existing public session RTT in parallel with candidate dialing
// under a bounded budget strictly below the listener's 5s step timeout.
func (d *directManager) startPublicProbe(parent context.Context, app string) (context.Context, context.CancelFunc, <-chan publicProbe) {
	d.mu.Lock()
	pingFn := d.publicPing
	budgetFn := d.publicBudget
	d.mu.Unlock()

	ctx, cancel := budgetFn(parent)
	d.m.peers.mu.Lock()
	pc := d.m.peers.conns[app]
	d.m.peers.mu.Unlock()
	if pc == nil || pc.direct || pc.s.IsClosed() {
		return ctx, cancel, nil
	}
	ch := make(chan publicProbe, 1)
	go func(s *yamux.Session) {
		var minRTT time.Duration
		for i := range 3 {
			if ctx.Err() != nil {
				return
			}
			rtt, err := pingFn(s)
			if err != nil {
				ch <- publicProbe{err: err}
				return
			}
			if i == 0 || rtt < minRTT {
				minRTT = rtt
			}
		}
		ch <- publicProbe{rtt: minRTT}
	}(pc.s)
	return ctx, cancel, ch
}

func (d *directManager) decideUse(app string, dRTT time.Duration, probeCtx context.Context, probeCh <-chan publicProbe) bool {
	d.m.peers.mu.Lock()
	pc := d.m.peers.conns[app]
	d.m.peers.mu.Unlock()
	if pc == nil || pc.direct || pc.s.IsClosed() {
		return false
	}
	if probeCh == nil {
		return true
	}
	select {
	case res := <-probeCh:
		if res.err != nil {
			// Public ping failed: treat public as unstable/slow and switch to direct.
			return true
		}
		return dRTT*5 < res.rtt*4
	case <-probeCtx.Done():
		// Budget expired before 3 pings finished: treat public as slow and adopt direct before
		// the listener's 5s step deadline closes the connection.
		return true
	}
}

func (d *directManager) onPublicUp(app string) {
	if !d.listening() {
		return
	}
	go d.sendOffer(app, false)
}

func (d *directManager) onDirectUp(app string) {
	d.mu.Lock()
	if tm := d.retryTimers[app]; tm != nil {
		tm.Stop()
		delete(d.retryTimers, app)
	}
	d.mu.Unlock()
}

func (d *directManager) onDirectDown(app string, lived time.Duration) {
	d.mu.Lock()
	if lived >= directStableAfter {
		delete(d.backoff, app)
	}
	d.mu.Unlock()
	d.scheduleRetry(app)
}

func (d *directManager) clearBackoff() {
	d.mu.Lock()
	clear(d.backoff)
	for app, tm := range d.retryTimers {
		tm.Stop()
		delete(d.retryTimers, app)
	}
	d.mu.Unlock()
}

func (d *directManager) scheduleRetry(app string) {
	d.mu.Lock()
	if !d.on || d.closed {
		d.mu.Unlock()
		return
	}
	wait := d.backoff[app]
	if wait == 0 {
		wait = directBackoffMin
	} else {
		wait = min(wait*2, directBackoffMax)
	}
	d.backoff[app] = wait
	if tm := d.retryTimers[app]; tm != nil {
		tm.Stop()
	}
	d.retryTimers[app] = time.AfterFunc(wait, func() {
		d.mu.Lock()
		delete(d.retryTimers, app)
		d.mu.Unlock()
		d.sendOffer(app, true)
	})
	d.mu.Unlock()
}

func (d *directManager) pruneOffersLocked(now time.Time) {
	for id, o := range d.offers {
		if !now.Before(o.expires) || o.used {
			delete(d.offers, id)
		}
	}
	for len(d.offers) >= directMaxOffers {
		var oldestID string
		var oldestAt time.Time
		for id, o := range d.offers {
			if oldestID == "" || o.expires.Before(oldestAt) {
				oldestID, oldestAt = id, o.expires
			}
		}
		if oldestID == "" {
			break
		}
		delete(d.offers, oldestID)
	}
}

func (d *directManager) pruneSeenOffersLocked(now time.Time) {
	for id, exp := range d.seenOffers {
		if !now.Before(exp) {
			delete(d.seenOffers, id)
		}
	}
}

func (d *directManager) pruneSeenOffersOldestLocked() {
	var oldestID string
	var oldestAt time.Time
	for id, exp := range d.seenOffers {
		if oldestID == "" || exp.Before(oldestAt) {
			oldestID, oldestAt = id, exp
		}
	}
	if oldestID != "" {
		delete(d.seenOffers, oldestID)
	}
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

// readLine reads up to maxBytes until '\n' byte-by-byte with no buffering so subsequent yamux
// frames remain untouched on the underlying TLS connection.
func readLine(r io.Reader, maxBytes int) ([]byte, error) {
	var buf []byte
	var b [1]byte
	for len(buf) < maxBytes {
		n, err := r.Read(b[:])
		if n > 0 {
			if b[0] == '\n' {
				return buf, nil
			}
			buf = append(buf, b[0])
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, errors.New("line too long")
}
