package desktop

import "testing"

func TestStandbyZeroPrivilegeKeepalive(t *testing.T) {
	base := t.TempDir()
	s := Server{
		URL:      "https://ir.example.com",
		Off:      true,
		LoggedIn: true,
		Standby:  true,
	}
	cfg := Config{Servers: []Server{s}}
	if !cfg.joinWanted(s) {
		t.Fatal("Standby + LoggedIn should want a keepalive join")
	}
	eff := effectiveJoinServer(base, cfg, s)
	if !eff.NoShell || eff.CU || !isNoFSRoots(eff.Roots) {
		t.Fatalf("Standby join must remain 0-privilege: NoShell=%v CU=%v Roots=%v", eff.NoShell, eff.CU, eff.Roots)
	}

	// Signing out drops the keepalive join immediately.
	signedOut := s
	signedOut.LoggedIn = false
	if cfg.joinWanted(signedOut) {
		t.Fatal("Signed-out server must not keep a Standby join")
	}

	// Explicit takeBack clears Standby and marks StandbyOff so future logins do not auto-reconnect.
	s.takeBack()
	if s.Standby || !s.StandbyOff || cfg.joinWanted(s) {
		t.Fatalf("takeBack must disable standby permanently until re-enabled: %+v", s)
	}
}
