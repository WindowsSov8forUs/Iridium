package desktop

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
)

func TestStandbyZeroPrivilegeKeepalive(t *testing.T) {
	base := t.TempDir()
	s := Server{
		URL:      "https://kumo.example",
		Off:      true,
		LoggedIn: true,
		Standby:  true,
	}
	cfg := Config{Servers: []Server{s}}
	if !cfg.joinWanted(s) {
		t.Fatal("Standby + LoggedIn should want a keepalive join")
	}
	eff := effectiveJoinServer(base, cfg, s)
	if !eff.NoShell || eff.CU || !executor.IsNoFSRoots(eff.Roots) {
		t.Fatalf("Standby join must remain 0-privilege: NoShell=%v CU=%v Roots=%v", eff.NoShell, eff.CU, eff.Roots)
	}

	// Signing out stops the keepalive join.
	signedOut := s
	signedOut.LoggedIn = false
	if cfg.joinWanted(signedOut) {
		t.Fatal("Signed-out server must not keep a Standby join")
	}

	// Explicit takeBack clears Standby and marks StandbyOff so future logins do not auto-reconnect.
	s.takeBack()
	if s.Standby || !s.StandbyOff || cfg.joinWanted(s) {
		t.Fatalf("takeBack should stop Standby permanently until re-joined: %+v", s)
	}
}

func TestStandbyRemovedOnServerClearsStandbyAndDoesNotReconnect(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_STATE_HOME", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	t.Setenv("IR_APP_CONFIG", filepath.Join(home, "app.json"))
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(home, "config.json"))

	// Server rejects the computer's token with 401 (removed on server).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	base, err := join.BaseDir()
	if err != nil {
		t.Fatal(err)
	}
	tokDir := filepath.Join(base, "tokens")
	if err := os.MkdirAll(tokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tokDir, join.Key(srv.URL)), []byte("revoked-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := updateConfig(func(c *Config) {
		c.Servers = []Server{{
			URL:      srv.URL,
			Off:      true,
			LoggedIn: true,
			Standby:  true,
		}}
	})
	if err != nil {
		t.Fatal(err)
	}

	joins := &Joins{Settings: true}
	defer joins.Stop()
	joins.Sync(cfg)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := loadConfig()
		if err == nil {
			if s := got.server(srv.URL); s != nil && !s.Standby && s.StandbyOff {
				if got.joinWanted(*s) || got.wantsCode(*s) {
					t.Fatalf("removed standby server must neither want join nor request a new join code: %+v", *s)
				}
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	got, _ := loadConfig()
	t.Fatalf("timed out waiting for ErrRemoved to clear Standby and set StandbyOff: %+v", got.server(srv.URL))
}

func TestEnableLoggedInStandbyOnStartup(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_STATE_HOME", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	base, err := join.BaseDir()
	if err != nil {
		t.Fatal(err)
	}
	// Pre-upgrade server that was previously paired and manually turned off (still has a kept token).
	legacyOffURL := "https://legacy-off.example"
	tokDir := filepath.Join(base, "tokens")
	if err := os.MkdirAll(tokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tokDir, join.Key(legacyOffURL)), []byte("old-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	c := Config{
		Servers: []Server{
			{URL: "http://127.0.0.1:7810", Local: true, LoggedIn: true},
			{URL: "https://existing.example", Off: true, LoggedIn: true},
			{URL: "https://disconnected.example", Off: true, LoggedIn: true, StandbyOff: true},
			{URL: "https://signedout.example", Off: true, LoggedIn: false},
			{URL: legacyOffURL, Off: true, LoggedIn: true},
			{URL: "https://asked-off.example", Off: true, LoggedIn: true, Asked: 12345},
		},
	}
	if !enableLoggedInStandby(&c) {
		t.Fatal("expected already-logged-in remote server to enter Standby")
	}
	if c.Servers[0].Standby {
		t.Fatal("local server must not set Standby")
	}
	if !c.Servers[1].Standby || !c.joinWanted(c.Servers[1]) {
		t.Fatalf("already-logged-in remote server should enter Standby: %+v", c.Servers[1])
	}
	if c.Servers[2].Standby || c.joinWanted(c.Servers[2]) {
		t.Fatalf("explicitly disconnected server must stay out of Standby: %+v", c.Servers[2])
	}
	if c.Servers[3].Standby || c.joinWanted(c.Servers[3]) {
		t.Fatalf("signed-out server must not enter Standby: %+v", c.Servers[3])
	}
	if c.Servers[4].Standby || !c.Servers[4].StandbyOff || c.joinWanted(c.Servers[4]) {
		t.Fatalf("pre-upgrade manually disconnected server (has token) must migrate to StandbyOff and not reconnect: %+v", c.Servers[4])
	}
	if c.Servers[5].Standby || !c.Servers[5].StandbyOff || c.joinWanted(c.Servers[5]) {
		t.Fatalf("pre-upgrade previously joined server (Asked>0) must migrate to StandbyOff and not reconnect: %+v", c.Servers[5])
	}
}
