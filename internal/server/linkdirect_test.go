package server

import (
	"net"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/store"
)

// startDelayedProxy forwards TCP to targetURL with delay added per chunk on both directions so
// same-machine loopback tests exercise the real 80% RTT upgrade threshold without changing it.
func startDelayedProxy(t *testing.T, targetURL string, delay time.Duration) string {
	t.Helper()
	u, err := url.Parse(targetURL)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	copyDelayed := func(dst, src net.Conn) {
		defer dst.Close()
		buf := make([]byte, 32*1024)
		for {
			n, rerr := src.Read(buf)
			if n > 0 {
				time.Sleep(delay)
				if _, werr := dst.Write(buf[:n]); werr != nil {
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}

	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(in net.Conn) {
				out, derr := net.DialTimeout("tcp", u.Host, 2*time.Second)
				if derr != nil {
					_ = in.Close()
					return
				}
				go copyDelayed(out, in)
				copyDelayed(in, out)
			}(c)
		}
	}()
	return "http://" + ln.Addr().String()
}

func TestLinkDirectEndToEnd(t *testing.T) {
	t.Parallel()
	var pathA, pathB string
	startCfg := func(dst *string) *live {
		return startWith(t, func(s *Server, cfg config.Config, _ string) {
			p := filepath.Join(filepath.Dir(cfg.StateDir), "config.json")
			if err := cfg.Save(p); err != nil {
				t.Fatal(err)
			}
			s.ConfigPath = p
			*dst = p
		})
	}
	b := startCfg(&pathB)
	a := startCfg(&pathA)
	proxyURL := startDelayedProxy(t, b.base, 20*time.Millisecond)

	var made serverlink.View
	a.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{
		Name: "Bee",
		URL:  proxyURL,
		As:   "east",
	}, &made)

	waitLink := func(what string, ok func(v serverlink.View) bool) serverlink.View {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(25 * time.Millisecond) {
			var vs []serverlink.View
			a.want(200, "socket", "GET", "/v1/internal/serverlinks", nil, &vs)
			for _, v := range vs {
				if v.ID == made.ID && ok(v) {
					return v
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %+v", what, vs)
			}
		}
	}

	waitLink("pending code", func(v serverlink.View) bool { return v.Pairing == "pending" && v.Code != "" })
	var ns api.Needs
	b.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
	var needID string
	for _, n := range ns.Pending {
		if n.Kind == api.NeedAppJoin && n.Name == "east" {
			needID = n.ID
			break
		}
	}
	if needID == "" {
		t.Fatalf("missing pairing need at B: %+v", ns)
	}
	b.want(200, "socket", "POST", "/v1/internal/needs/"+needID, api.NeedAnswer{Allow: true}, nil)

	// Default off: connected over public path and zero direct port persisted.
	v := waitLink("public connected", func(v serverlink.View) bool { return v.Connected && v.Path == "public" })
	if v.Via != nil {
		t.Fatalf("expected Via nil on public path, got %+v", v.Via)
	}
	if a.s.links.DirectPort() != 0 || b.s.links.DirectPort() != 0 {
		t.Fatalf("expected direct disabled by default, ports a=%d b=%d", a.s.links.DirectPort(), b.s.links.DirectPort())
	}
	if v.Path != "public" {
		t.Fatalf("expected public path, got %+v", v)
	}

	// Enable A first (B still off -> 409 direct_off), then B -> auto-upgrades to direct.
	on, off := true, false
	var stA, stB api.Settings
	a.want(200, "socket", "PUT", "/v1/internal/settings", api.SettingsPatch{LinkDirect: &api.LinkDirectPatch{On: &on}}, &stA)
	b.want(200, "socket", "PUT", "/v1/internal/settings", api.SettingsPatch{LinkDirect: &api.LinkDirectPatch{On: &on}}, &stB)
	if !stA.LinkDirect.On || !stB.LinkDirect.On || a.s.links.DirectPort() == 0 || b.s.links.DirectPort() == 0 {
		t.Fatalf("direct not enabled: a=%+v (port %d) b=%+v (port %d)", stA.LinkDirect, a.s.links.DirectPort(), stB.LinkDirect, b.s.links.DirectPort())
	}
	cfgA, err := config.Load(pathA)
	if err != nil || cfgA.LinkDirect.Port != a.s.links.DirectPort() {
		t.Fatalf("port A not persisted: cfg=%+v err=%v live=%d", cfgA.LinkDirect, err, a.s.links.DirectPort())
	}
	cfgB, err := config.Load(pathB)
	if err != nil || cfgB.LinkDirect.Port != b.s.links.DirectPort() {
		t.Fatalf("port B not persisted: cfg=%+v err=%v live=%d", cfgB.LinkDirect, err, b.s.links.DirectPort())
	}

	v = waitLink("direct upgrade", func(v serverlink.View) bool { return v.Connected && v.Path == "direct" })
	var apps api.Apps
	b.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
	var peerApp *api.App
	for i := range apps.Apps {
		if apps.Apps[i].Name == "east" && apps.Apps[i].Type == "iridium" {
			peerApp = &apps.Apps[i]
			break
		}
	}
	if v.Via == nil || (v.Via.Addr != "127.0.0.1/8" && v.Via.Addr != "::1/128") || v.Via.If == "" {
		t.Fatalf("expected A's ServerLink.Via loopback with iface, got %+v", v.Via)
	}
	if peerApp == nil || !peerApp.Online || peerApp.Path != "direct" {
		t.Fatalf("expected B's App row online over direct, got %+v", peerApp)
	}
	if peerApp.Via == nil || (peerApp.Via.Addr != "127.0.0.1/8" && peerApp.Via.Addr != "::1/128") || peerApp.Via.If == "" {
		t.Fatalf("expected B's App.Via loopback with iface, got %+v", peerApp.Via)
	}
	// Verify adminBash gating on /apps, /serverlinks, and /settings.
	// Note: store.ChangeAccess promotes host Admin to Bash=true (internal/store/access.go), so
	// worker (Member: Admin=false, Bash=true) is the highest non-adminBash tier.
	var adminLinks []serverlink.View
	a.want(200, "socket", "GET", "/v1/internal/serverlinks", nil, &adminLinks)
	if len(adminLinks) == 0 || adminLinks[0].Via == nil || (adminLinks[0].Via.Addr != "127.0.0.1/8" && adminLinks[0].Via.Addr != "::1/128") {
		t.Fatalf("admin GET /serverlinks missing Via: %+v", adminLinks)
	}
	worker := a.addGuest("worker")
	if err := a.s.setHostAccess(worker, store.Access{Harness: []string{"claude"}, All: true}); err != nil {
		t.Fatal(err)
	}
	var workerSt api.Settings
	if code := a.asLogin(a.s.webToken, worker, "GET", "/v1/internal/settings", nil, &workerSt); code != 200 {
		t.Fatalf("worker GET settings: %d", code)
	}
	if len(workerSt.LinkDirect.Current) != 0 {
		t.Fatalf("worker saw linkDirect.current: %+v", workerSt.LinkDirect.Current)
	}
	var workerApps api.Apps
	if code := a.asLogin(a.s.webToken, worker, "GET", "/v1/internal/apps", nil, &workerApps); code != 200 {
		t.Fatalf("worker GET apps: %d", code)
	}
	for _, ln := range workerApps.Links {
		if ln.Via != nil {
			t.Fatalf("worker saw Links.Via: %+v", ln.Via)
		}
	}
	for _, ap := range workerApps.Apps {
		if ap.Via != nil {
			t.Fatalf("worker saw Apps.Via: %+v", ap.Via)
		}
	}
	if code := a.asLogin(a.s.webToken, worker, "GET", "/v1/internal/serverlinks", nil, nil); code != 403 {
		t.Fatalf("worker GET serverlinks: %d, want 403", code)
	}
	t.Logf("upgraded: A.path=%s A.lat=%dms A.via=%+v B.path=%s B.lat=%dms B.via=%+v", v.Path, v.Latency, *v.Via, peerApp.Path, peerApp.Latency, *peerApp.Via)

	// Disable on both: listeners stop and connection falls back to public.
	a.want(200, "socket", "PUT", "/v1/internal/settings", api.SettingsPatch{LinkDirect: &api.LinkDirectPatch{On: &off}}, &stA)
	b.want(200, "socket", "PUT", "/v1/internal/settings", api.SettingsPatch{LinkDirect: &api.LinkDirectPatch{On: &off}}, &stB)
	v = waitLink("fallback to public", func(v serverlink.View) bool { return v.Connected && v.Path == "public" })
	if v.Via != nil {
		t.Fatalf("expected Via nil after fallback to public, got %+v", v.Via)
	}
	t.Logf("fell back: A.path=%s A.lat=%dms", v.Path, v.Latency)
}

func TestLinkDirectSettingsAuthAndValidation(t *testing.T) {
	t.Parallel()
	l := start(t)
	on := true
	var adminSt api.Settings
	l.want(200, "socket", "PUT", "/v1/internal/settings", api.SettingsPatch{
		LinkDirect: &api.LinkDirectPatch{
			On:   &on,
			Nets: &[]api.DirectNet{{GW: "aa:bb:cc:dd:ee:ff", Name: "Office"}},
		},
	}, &adminSt)
	if !adminSt.LinkDirect.On || len(adminSt.LinkDirect.Nets) != 1 || adminSt.LinkDirect.Port == 0 {
		t.Fatalf("admin should see linkDirect settings: %+v", adminSt.LinkDirect)
	}

	// Non-admin with harness (bash=true, admin=false) must not read or mutate linkDirect.
	worker := l.addGuest("worker")
	if err := l.s.setHostAccess(worker, store.Access{Harness: []string{"claude"}, All: true}); err != nil {
		t.Fatal(err)
	}
	var workerSt api.Settings
	if code := l.asLogin(l.s.webToken, worker, "GET", "/v1/internal/settings", nil, &workerSt); code != 200 {
		t.Fatalf("worker GET settings: %d", code)
	}
	if workerSt.LinkDirect.On || workerSt.LinkDirect.Port != 0 || workerSt.LinkDirect.AnyNet || len(workerSt.LinkDirect.Nets) != 0 || len(workerSt.LinkDirect.Current) != 0 {
		t.Fatalf("worker saw linkDirect details: %+v", workerSt.LinkDirect)
	}
	if code := l.asLogin(l.s.webToken, worker, "PUT", "/v1/internal/settings", api.SettingsPatch{
		LinkDirect: &api.LinkDirectPatch{AnyNet: &on},
	}, nil); code != 403 {
		t.Fatalf("worker PUT linkDirect: %d, want 403", code)
	}
	lang := "en"
	if code := l.asLogin(l.s.webToken, worker, "PUT", "/v1/internal/settings", api.SettingsPatch{Lang: &lang}, nil); code != 200 {
		t.Fatalf("worker PUT non-linkDirect settings: %d, want 200", code)
	}
	reap := "30m"
	if code := l.asLogin(l.s.webToken, worker, "PUT", "/v1/internal/settings", api.SettingsPatch{IdleReap: &reap}, nil); code != 403 {
		t.Fatalf("worker PUT idleReap (Master-only Harness setting): %d, want 403", code)
	}

	// Admin sending invalid gateway IDs gets 400.
	for _, badGW := range []string{"not-a-mac", "if:", "if:bad name", "aa:bb:cc"} {
		l.want(400, "socket", "PUT", "/v1/internal/settings", api.SettingsPatch{
			LinkDirect: &api.LinkDirectPatch{Nets: &[]api.DirectNet{{GW: badGW}}},
		}, nil)
	}
	// Valid "if:<name>" is accepted.
	l.want(200, "socket", "PUT", "/v1/internal/settings", api.SettingsPatch{
		LinkDirect: &api.LinkDirectPatch{Nets: &[]api.DirectNet{{GW: "if:eth0", Name: "LAN"}}},
	}, &adminSt)
	if len(adminSt.LinkDirect.Nets) != 1 || adminSt.LinkDirect.Nets[0].GW != "if:eth0" {
		t.Fatalf("expected if:eth0 kept, got %+v", adminSt.LinkDirect.Nets)
	}
}
