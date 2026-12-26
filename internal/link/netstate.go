package link

// Trusted-network discovery, candidate address filtering, source-IP-bound dialing, and 5s
// network re-evaluation for direct links (docs/link.md "局域网直连").

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// DirectConfig is the runtime configuration for direct links (matching config.LinkDirect).
type DirectConfig struct {
	On     bool
	Port   int
	Nets   []api.DirectNet
	AnyNet bool
}

// netIface is one enabled non-loopback network interface with its private addresses and gateway.
type netIface struct {
	Name      string
	Addrs     []netip.Prefix
	HasGW     bool   // true when the interface has a default gateway route
	GW        string // lowercase aa:bb:cc:dd:ee:ff; "" when ARP/NDP is not yet resolved
	NetName   string // OS profile name when available (e.g. Windows)
	AutoTrust bool   // true for Windows Private / Domain networks
}

var (
	directPrivatePrefixes = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("fc00::/7"),
	}
	netPollEvery = 5 * time.Second
	netWakeGap   = 10 * time.Second
	readNets     = readPlatformNets
	netNow       = time.Now
	udpLocalIP   = defaultUDPLocalIP
)

func isDirectPrivate(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, p := range directPrivatePrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// ifaceNetID returns the network identifier for iface, or "" if it has a default gateway whose
// MAC address is not resolved yet (never falls back to "if:<name>" so public Wi-Fi is not
// accidentally trusted before ARP resolves).
func ifaceNetID(iface netIface) string {
	if iface.HasGW {
		if iface.GW == "" {
			return ""
		}
		return strings.ToLower(iface.GW)
	}
	if iface.Name == "" {
		return ""
	}
	return "if:" + iface.Name
}

func isTrustedIface(iface netIface, cfg DirectConfig) bool {
	if cfg.AnyNet || iface.AutoTrust {
		return true
	}
	id := ifaceNetID(iface)
	if id == "" {
		return false
	}
	for _, n := range cfg.Nets {
		if strings.EqualFold(strings.TrimSpace(n.GW), id) {
			return true
		}
	}
	return false
}

type netSnapshot struct {
	ifaces      []netIface
	trusted     []netip.Prefix
	trustedAddr map[netip.Addr]struct{}
	current     []api.DirectNet
	listenAddrs []netip.Addr
	fingerprint string
}

func buildSnapshot(ifaces []netIface, cfg DirectConfig) netSnapshot {
	snap := netSnapshot{
		ifaces:      ifaces,
		trustedAddr: map[netip.Addr]struct{}{},
		listenAddrs: []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()},
	}
	seenListen := map[netip.Addr]struct{}{
		netip.AddrFrom4([4]byte{127, 0, 0, 1}): {},
		netip.IPv6Loopback():                   {},
	}
	seenNets := map[string]api.DirectNet{}
	ifByNet := map[string][]string{}
	addrsByNet := map[string][]string{}
	seenAddrByNet := map[string]map[string]struct{}{}
	var fpParts []string

	sorted := slices.Clone(ifaces)
	slices.SortFunc(sorted, func(a, b netIface) int {
		return strings.Compare(a.Name, b.Name)
	})
	for _, iface := range sorted {
		var privPrefixes []netip.Prefix
		for _, p := range iface.Addrs {
			a := p.Addr().Unmap()
			if !isDirectPrivate(a) {
				continue
			}
			privPrefixes = append(privPrefixes, netip.PrefixFrom(a, p.Bits()))
		}
		if len(privPrefixes) == 0 {
			continue
		}
		slices.SortFunc(privPrefixes, func(a, b netip.Prefix) int {
			return strings.Compare(a.String(), b.String())
		})
		id := ifaceNetID(iface)
		trusted := isTrustedIface(iface, cfg)
		if id != "" {
			netName := iface.NetName
			if strings.EqualFold(netName, iface.Name) {
				netName = ""
			}
			prev, ok := seenNets[id]
			if !ok {
				seenNets[id] = api.DirectNet{GW: id, Name: netName, Auto: iface.AutoTrust}
				seenAddrByNet[id] = map[string]struct{}{}
			} else {
				if prev.Name == "" {
					prev.Name = netName
				}
				prev.Auto = prev.Auto || iface.AutoTrust
				seenNets[id] = prev
			}
			if iface.Name != "" && !slices.Contains(ifByNet[id], iface.Name) {
				ifByNet[id] = append(ifByNet[id], iface.Name)
			}
			for _, p := range privPrefixes {
				ps := p.String()
				if _, dup := seenAddrByNet[id][ps]; !dup {
					seenAddrByNet[id][ps] = struct{}{}
					addrsByNet[id] = append(addrsByNet[id], ps)
				}
			}
		}
		if trusted {
			for _, p := range privPrefixes {
				snap.trusted = append(snap.trusted, p)
				snap.trustedAddr[p.Addr()] = struct{}{}
				if _, ok := seenListen[p.Addr()]; !ok && len(snap.listenAddrs) < directMaxAddrs {
					seenListen[p.Addr()] = struct{}{}
					snap.listenAddrs = append(snap.listenAddrs, p.Addr())
				}
			}
		}
		var addrStrs []string
		for _, p := range privPrefixes {
			addrStrs = append(addrStrs, p.String())
		}
		autoTag := "0"
		if iface.AutoTrust {
			autoTag = "1"
		}
		trustTag := "0"
		if trusted {
			trustTag = "1"
		}
		gwTag := id
		if iface.HasGW && iface.GW == "" {
			gwTag = "?"
		}
		fpParts = append(fpParts, iface.Name+"|"+gwTag+"|"+autoTag+"|"+trustTag+"|"+strings.Join(addrStrs, ","))
	}
	for id, n := range seenNets {
		if names := ifByNet[id]; len(names) > 0 {
			n.If = strings.Join(names, " ")
		}
		n.Addrs = addrsByNet[id]
		snap.current = append(snap.current, n)
	}
	slices.SortFunc(snap.current, func(a, b api.DirectNet) int {
		aNoGW := strings.HasPrefix(a.GW, "if:")
		bNoGW := strings.HasPrefix(b.GW, "if:")
		if aNoGW != bNoGW {
			if !aNoGW {
				return -1
			}
			return 1
		}
		if c := strings.Compare(a.If, b.If); c != 0 {
			return c
		}
		return strings.Compare(a.GW, b.GW)
	})
	snap.fingerprint = strings.Join(fpParts, ";")
	return snap
}

func defaultUDPLocalIP(addr string) (netip.Addr, error) {
	c, err := net.Dial("udp", addr)
	if err != nil {
		return netip.Addr{}, err
	}
	defer c.Close()
	ua, ok := c.LocalAddr().(*net.UDPAddr)
	if !ok {
		return netip.Addr{}, net.InvalidAddrError("no udp local addr")
	}
	ip, ok := netip.AddrFromSlice(ua.IP)
	if !ok {
		return netip.Addr{}, net.InvalidAddrError("invalid udp local ip")
	}
	return ip.Unmap(), nil
}

// selectDialSource chooses the local source IP for dialing a direct-link candidate address:
//   - Loopback dials freely without source binding.
//   - Non-private targets are rejected.
//   - If the target falls inside a trusted interface prefix, bind that trusted IP directly.
//   - Otherwise (e.g. /32 or /128 VPN interfaces), consult a packetless UDP Dial to find the
//     kernel-selected source IP and proceed only if it belongs to the trusted set.
func selectDialSource(addr string, trusted []netip.Prefix, udpLocal func(string) (netip.Addr, error)) (netip.Addr, bool) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return netip.Addr{}, false
	}
	dst, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	dst = dst.Unmap()
	if dst.IsLoopback() {
		return netip.Addr{}, true
	}
	if !isDirectPrivate(dst) {
		return netip.Addr{}, false
	}
	for _, p := range trusted {
		if p.Addr().Is4() == dst.Is4() && p.Contains(dst) {
			return p.Addr(), true
		}
	}
	src, err := udpLocal(net.JoinHostPort(dst.String(), port))
	if err != nil {
		return netip.Addr{}, false
	}
	src = src.Unmap()
	for _, p := range trusted {
		if p.Addr() == src {
			return src, true
		}
	}
	return netip.Addr{}, false
}

// ConfigureDirect applies cfg, dynamically starting/stopping/rebinding direct-link listeners and
// the 5s network poller. Returns the bound port (0 when disabled) and any listen error.
func (m *Manager) ConfigureDirect(cfg DirectConfig, onPort func(int)) (int, error) {
	d := m.ensureDirect()
	d.mu.Lock()
	wasOn := d.on && !d.closed
	prevPort := d.cfg.Port
	d.onPort = onPort
	d.cfg = cfg
	d.listenAddrs = func() []netip.Addr {
		return d.currentListenAddrs()
	}
	d.dialCandidate = func(ctx context.Context, addr string) (net.Conn, error) {
		d.netMu.Lock()
		trusted := slices.Clone(d.snap.trusted)
		d.netMu.Unlock()
		src, ok := selectDialSource(addr, trusted, udpLocalIP)
		if !ok {
			return nil, errors.New("candidate outside trusted networks")
		}
		dl := &net.Dialer{Timeout: directDialTimeout}
		if src.IsValid() {
			dl.LocalAddr = &net.TCPAddr{IP: src.AsSlice()}
		}
		return dl.DialContext(ctx, "tcp", addr)
	}
	d.mu.Unlock()

	if !cfg.On {
		d.stopWatcher()
		m.DisableDirect()
		return 0, nil
	}

	snap := buildSnapshot(readNets(), cfg)
	d.netMu.Lock()
	prev := d.snap
	d.snap = snap
	d.lastPoll = netNow()
	d.netMu.Unlock()

	if !wasOn {
		port, err := m.EnableDirect(cfg.Port)
		// Keep watching even if binding failed so dial-only mode still follows §6.5 row 4.
		d.startWatcher()
		return port, err
	}
	// Already running (e.g. trusted nets updated): reconcile incrementally once instead of
	// tearing down listeners and broadcasting offers twice.
	d.startWatcher()
	if prev.fingerprint != snap.fingerprint || prevPort != cfg.Port {
		return d.applyNetChange(snap, false), nil
	}
	return m.DirectPort(), nil
}

// CurrentNets returns the last cached network snapshot for settings display (zero blocking I/O).
func (m *Manager) CurrentNets() []api.DirectNet {
	if m == nil {
		return nil
	}
	d := m.directMgr()
	if d == nil {
		return nil
	}
	d.netMu.Lock()
	defer d.netMu.Unlock()
	if len(d.snap.current) == 0 {
		return nil
	}
	return slices.Clone(d.snap.current)
}

func (d *directManager) currentListenAddrs() []netip.Addr {
	d.netMu.Lock()
	defer d.netMu.Unlock()
	if len(d.snap.listenAddrs) == 0 {
		return []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()}
	}
	return slices.Clone(d.snap.listenAddrs)
}

func (d *directManager) startWatcher() {
	d.mu.Lock()
	if d.watchStop != nil {
		d.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.watchStop = cancel
	d.mu.Unlock()

	go func() {
		t := time.NewTicker(netPollEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				d.pollOnce()
			}
		}
	}()
}

func (d *directManager) stopWatcher() {
	d.mu.Lock()
	cancel := d.watchStop
	d.watchStop = nil
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (d *directManager) pollOnce() {
	now := netNow()
	d.mu.Lock()
	if !d.on || d.closed {
		d.mu.Unlock()
		return
	}
	cfg := d.cfg
	d.mu.Unlock()

	next := buildSnapshot(readNets(), cfg)

	d.netMu.Lock()
	prev := d.snap
	last := d.lastPoll
	d.snap = next
	d.lastPoll = now
	d.netMu.Unlock()

	// Strip monotonic clock (Round(0)) so suspend/resume gaps are caught on Linux/macOS.
	woke := !last.IsZero() && now.Round(0).Sub(last.Round(0)) > netWakeGap
	if next.fingerprint == prev.fingerprint && !woke {
		return
	}
	d.applyNetChange(next, woke)
}

// applyNetChange implements §6.5's four-row action table:
//  1. Direct using a non-loopback localIP that disappeared or is no longer trusted -> close immediately.
//  2. Direct otherwise -> leave alone.
//  3. Public while listening -> rebind listeners, clear backoff, send offer immediately.
//  4. Public while dial-only -> clear backoff, send ask notice immediately.
func (d *directManager) applyNetChange(next netSnapshot, _ bool) int {
	type peerState struct {
		app     string
		path    string
		localIP netip.Addr
	}
	var apps []string
	d.m.Peers(func(app, _ string) {
		apps = append(apps, app)
	})
	var list []peerState
	hasPublic := false
	for _, app := range apps {
		up, path, _, localIP := d.m.PeerInfo(app)
		if up {
			list = append(list, peerState{app: app, path: path, localIP: localIP})
			if path == "public" {
				hasPublic = true
			}
		}
	}

	rebound := false
	listening := false
	var chosen int
	var wantPort int
	var onPort func(int)
	d.mu.Lock()
	if d.on && !d.closed {
		wantPort = d.cfg.Port
		if wantPort == 0 {
			wantPort = d.port
		}
		onPort = d.onPort
		p, err := d.syncListenersLocked(wantPort)
		if err != nil {
			d.m.logf("link: direct sync listeners: %v", err)
		} else {
			chosen = p
			rebound = true
		}
		listening = len(d.boundAddrs) > 0
	}
	d.mu.Unlock()
	if rebound && chosen != 0 && chosen != wantPort && onPort != nil {
		onPort(chosen)
	}

	if hasPublic {
		d.clearBackoff()
	}
	for _, ps := range list {
		if ps.path == "direct" {
			if ps.localIP.IsValid() && !ps.localIP.IsLoopback() {
				if _, ok := next.trustedAddr[ps.localIP.Unmap()]; !ok {
					d.m.closePeer(ps.app)
				}
			}
			continue
		}
		if listening {
			go d.sendOffer(ps.app, true)
		} else {
			go d.sendAsk(ps.app)
		}
	}
	return chosen
}

var (
	loopbackOnce   sync.Once
	loopbackCached []netIface
	readLoopback   = defaultReadLoopback
)

func defaultReadLoopback() []netIface {
	loopbackOnce.Do(func() {
		ifaces, err := net.Interfaces()
		if err != nil {
			return
		}
		for _, ifc := range ifaces {
			if ifc.Flags&net.FlagLoopback == 0 {
				continue
			}
			addrs, err := ifc.Addrs()
			if err != nil {
				continue
			}
			var prefixes []netip.Prefix
			for _, a := range addrs {
				ipn, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				addr, ok := netip.AddrFromSlice(ipn.IP)
				if !ok {
					continue
				}
				ones, _ := ipn.Mask.Size()
				prefixes = append(prefixes, netip.PrefixFrom(addr.Unmap(), ones))
			}
			if len(prefixes) > 0 {
				loopbackCached = append(loopbackCached, netIface{Name: ifc.Name, Addrs: prefixes})
			}
		}
	})
	return loopbackCached
}

func matchVia(ifaces []netIface, ip netip.Addr) *api.DirectVia {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return nil
	}
	// Prefer exact address match, then same-family prefix containment.
	for _, iface := range ifaces {
		for _, p := range iface.Addrs {
			if p.Addr().Unmap() == ip {
				return &api.DirectVia{If: iface.Name, Addr: netip.PrefixFrom(ip, p.Bits()).String()}
			}
		}
	}
	for _, iface := range ifaces {
		for _, p := range iface.Addrs {
			pa := p.Addr().Unmap()
			if pa.Is4() == ip.Is4() && p.Contains(ip) {
				return &api.DirectVia{If: iface.Name, Addr: netip.PrefixFrom(ip, p.Bits()).String()}
			}
		}
	}
	return nil
}

// PeerVia returns the local interface and address/prefix carrying app's active direct connection,
// or nil when app is offline, public, or unmatched.
func (m *Manager) PeerVia(app string) *api.DirectVia {
	up, path, _, localIP := m.PeerInfo(app)
	if !up || path != "direct" || !localIP.IsValid() {
		return nil
	}
	ip := localIP.Unmap()
	if ip.IsLoopback() {
		if via := matchVia(readLoopback(), ip); via != nil {
			return via
		}
		bits := 128
		if ip.Is4() {
			bits = 8
		}
		return &api.DirectVia{Addr: netip.PrefixFrom(ip, bits).String()}
	}
	d := m.directMgr()
	if d == nil {
		return nil
	}
	d.netMu.Lock()
	ifaces := d.snap.ifaces
	d.netMu.Unlock()
	return matchVia(ifaces, ip)
}
