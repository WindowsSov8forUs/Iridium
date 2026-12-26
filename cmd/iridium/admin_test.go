package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/kumoSleeping/iridium/internal/store"
)

func makeSchemaConfig(t *testing.T, schemaVer int) string {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(map[string]string{"stateDir": state})
	if err := os.WriteFile(cfg, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if schemaVer > 0 {
		db, err := sql.Open("sqlite", filepath.Join(state, "iridium.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		stmt := "PRAGMA user_version = " + strconv.Itoa(schemaVer)
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func TestResolveServiceExe(t *testing.T) {
	own := store.Schema()
	prefix := t.TempDir()
	installed := filepath.Join(prefix, "iridium")
	if err := os.WriteFile(installed, []byte("installed"), 0o755); err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(t.TempDir(), "self")
	if err := os.WriteFile(self, []byte("self"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Newer database with installed binary in prefix: keep it, print one notice, never call place.
	newerCfg := makeSchemaConfig(t, own+1)
	var out bytes.Buffer
	placed := false
	got, err := resolveServiceExe(newerCfg, prefix, prefix, prefix, true, &out,
		func() (string, error) { return self, nil },
		func(exe, p, b string) (string, error) { placed = true; return "", nil },
	)
	if err != nil || got != installed || placed {
		t.Fatalf("newer with installed: got=%q placed=%v err=%v", got, placed, err)
	}
	if s := out.String(); !strings.Contains(s, "不覆盖已安装的") || strings.Count(s, "\n") != 1 {
		t.Fatalf("notice: %q", s)
	}

	// Newer database with empty custom prefix: refuse with clear error.
	emptyPrefix := t.TempDir()
	placed = false
	if _, err := resolveServiceExe(newerCfg, emptyPrefix, emptyPrefix, prefix, true, &out,
		func() (string, error) { return self, nil },
		func(exe, p, b string) (string, error) { placed = true; return "", nil },
	); err == nil || placed || !strings.Contains(err.Error(), "未找到已安装的程序") {
		t.Fatalf("newer without installed: placed=%v err=%v", placed, err)
	}

	// Same schema or no db: place runs normally.
	for _, ver := range []int{0, own} {
		cfg := makeSchemaConfig(t, ver)
		placed = false
		got, err := resolveServiceExe(cfg, prefix, prefix, prefix, true, &out,
			func() (string, error) { return self, nil },
			func(exe, p, b string) (string, error) { placed = true; return filepath.Join(p, "iridium"), nil },
		)
		if err != nil || !placed || got != installed {
			t.Fatalf("ver=%d: got=%q placed=%v err=%v", ver, got, placed, err)
		}
	}
}

func TestResolveServiceExeServerOffPlacesNormally(t *testing.T) {
	own := store.Schema()
	newerCfg := makeSchemaConfig(t, own+2)
	emptyPrefix := t.TempDir()
	self := filepath.Join(t.TempDir(), "self")
	if err := os.WriteFile(self, []byte("self"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	placed := false
	got, err := resolveServiceExe(newerCfg, emptyPrefix, emptyPrefix, emptyPrefix, false, &out,
		func() (string, error) { return self, nil },
		func(exe, p, b string) (string, error) { placed = true; return filepath.Join(p, "iridium"), nil },
	)
	if err != nil || !placed || got != filepath.Join(emptyPrefix, "iridium") {
		t.Fatalf("serverOff should place normally: got=%q placed=%v err=%v", got, placed, err)
	}
}

func TestDelegateStart(t *testing.T) {
	own := store.Schema()
	prefix := t.TempDir()
	installed := filepath.Join(prefix, "iridium")
	if err := os.WriteFile(installed, []byte("installed"), 0o755); err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(t.TempDir(), "self")
	if err := os.WriteFile(self, []byte("self"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Config with unknown future field + newer DB: delegates with original args.
	newerCfg := makeSchemaConfig(t, own+2)
	b, _ := os.ReadFile(newerCfg)
	_ = os.WriteFile(newerCfg, []byte(strings.Replace(string(b), "{", `{"futureUnknownField":true,`, 1)), 0o600)

	var out bytes.Buffer
	var gotExe string
	var gotArgs []string
	rawArgs := []string{"--headless", "-config", newerCfg}
	code, delegated := delegateStart(newerCfg, prefix, prefix, rawArgs, &out,
		func() (string, error) { return self, nil },
		func(exe string, args []string) int { gotExe, gotArgs = exe, args; return 0 },
	)
	if !delegated || code != 0 || gotExe != installed {
		t.Fatalf("delegate newer: delegated=%v code=%d exe=%q", delegated, code, gotExe)
	}
	if want := append([]string{"start"}, rawArgs...); strings.Join(gotArgs, "|") != strings.Join(want, "|") {
		t.Fatalf("delegate args = %v, want %v", gotArgs, want)
	}
	if !strings.Contains(out.String(), "不覆盖已安装的") {
		t.Fatalf("missing notice: %q", out.String())
	}

	// Installed binary is self: must not delegate to itself.
	called := false
	if _, delegated := delegateStart(newerCfg, prefix, prefix, rawArgs, &out,
		func() (string, error) { return installed, nil },
		func(string, []string) int { called = true; return 0 },
	); delegated || called {
		t.Fatalf("must not exec self: delegated=%v called=%v", delegated, called)
	}

	// Same schema: does not delegate.
	sameCfg := makeSchemaConfig(t, own)
	if _, delegated := delegateStart(sameCfg, prefix, prefix, rawArgs, &out,
		func() (string, error) { return self, nil },
		func(string, []string) int { called = true; return 0 },
	); delegated || called {
		t.Fatalf("same schema must not delegate: delegated=%v called=%v", delegated, called)
	}
}

func TestServeOnceConfigErrorWithNewerDatabaseExits78(t *testing.T) {
	own := store.Schema()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(state, "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = " + strconv.Itoa(own+2)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	cfg := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(map[string]any{"stateDir": state, "futureUnknownField": true})
	if err := os.WriteFile(cfg, b, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _ := serveOnce(cfg, false)
	if code != 78 {
		t.Fatalf("serveOnce exit code = %d, want 78", code)
	}
}
