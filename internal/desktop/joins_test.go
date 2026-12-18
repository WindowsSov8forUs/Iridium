package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// This computer's own Iridium is never joined to itself: refused, said why (test instance,
// 2026-12-07: joined at its own address, it said only 未接入).
func TestJoinOwnRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("IR_APP_CONFIG", t.TempDir()+"/app.json")
	cfg := filepath.Join(home, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"listen":"127.0.0.1:7899"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IRIDIUM_CONFIG", cfg)
	if err := Join(Terms{Addrs: []string{"http://127.0.0.1:7899"}}); !errors.Is(err, ErrOwn) {
		t.Fatalf("own address: %v", err)
	}
	if err := Join(Terms{Addrs: []string{"https://other.example"}}); err != nil {
		t.Fatalf("another: %v", err)
	}
}

// A join run again keeps what it is not given (a rename widened its folders to all, test
// instance, 2026-12-07); what it is given replaces.
func TestJoinAgainKeepsUnset(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("IR_APP_CONFIG", t.TempDir()+"/app.json")
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(home, "none.json"))
	const a = "https://other.example"
	all := []string{"roots", "shell", "proxy"}
	if err := Join(Terms{Addrs: []string{a}, Roots: []string{"/tmp"}, NoShell: true, Unset: []string{"proxy"}}); err != nil {
		t.Fatal(err)
	}
	if err := Join(Terms{Addrs: []string{a}, Name: "box", Unset: all}); err != nil {
		t.Fatal(err)
	}
	c, _ := loadConfig()
	if e := c.server(a); e == nil || !slices.Equal(e.Roots, []string{"/tmp"}) || !e.NoShell || e.Computer != "box" {
		t.Fatalf("kept: %+v", e)
	}
	if err := Join(Terms{Addrs: []string{a}, Unset: []string{"shell", "proxy"}}); err != nil {
		t.Fatal(err)
	}
	if c, _ := loadConfig(); len(c.server(a).Roots) != 0 || !c.server(a).NoShell {
		t.Fatalf("roots given (all): %+v", c.server(a))
	}
}
