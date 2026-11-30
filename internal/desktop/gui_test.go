package desktop

import (
	"context"
	"path/filepath"
	"testing"
)

func TestIsServer(t *testing.T) {
	c := Config{Servers: []Server{{URL: "https://ir.kumo.ltd"}, {URL: "http://127.0.0.1:7811"}}}
	for o, want := range map[string]bool{
		"https://ir.kumo.ltd": true, "https://IR.kumo.ltd": true, "http://ir.kumo.ltd": false, "https://ir.kumo.ltd.evil.com": false,
		"http://127.0.0.1:7811": true, "http://127.0.0.1:7810": false, "mygo://localhost": false, "": false, "null": false,
	} {
		if got := isServer(c, o); got != want {
			t.Errorf("isServer(%q) = %v", o, got)
		}
	}
}

// A question from an Iridium says which Iridium asks (otae, 2026-11-30): the join's address
// reaches the window's dialog, its host first in the words.
func TestAskNamesServer(t *testing.T) {
	if got, want := askWords("https://ir.example.com", "iridium v1 已下载，现在重启"), "ir.example.com：iridium v1 已下载，现在重启。允许？"; got != want {
		t.Errorf("askWords: %q, want %q", got, want)
	}
	if got := askWords("", "x"); got != "x。允许？" {
		t.Errorf("no server: %q", got)
	}
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	var asked string
	j := &Joins{Ask: func(_ context.Context, server, q string) bool { asked = server + " " + q; return true }}
	if !j.askFor("https://ir.example.com")(context.Background(), "q") || asked != "https://ir.example.com q" {
		t.Errorf("asked: %q", asked)
	}
}
