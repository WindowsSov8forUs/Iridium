package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/desktop"
)

func TestPrintStatusDatabaseNewer(t *testing.T) {
	dir := t.TempDir()
	appCfg := filepath.Join(dir, "app.json")
	t.Setenv("IR_APP_CONFIG", appCfg)
	if err := desktop.SetServer(true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(dir, "config.json"))
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"listen":"127.0.0.1:1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(dir, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := desktop.Record{
		Kind:        "runtime",
		PID:         os.Getpid(),
		Since:       time.Now(),
		Server:      "未运行",
		ServerError: desktop.ServerErrorDatabaseNewer,
	}
	b, _ := json.Marshal(rec)
	pidFile := filepath.Join(runDir, strconv.Itoa(os.Getpid())+".json")
	if err := os.WriteFile(pidFile, b, 0o600); err != nil {
		t.Fatal(err)
	}

	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	printStatus(filepath.Join(dir, "config.json"), "iridium-missing-unit")
	_ = w.Close()
	os.Stdout = orig
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	if s := buf.String(); !strings.Contains(s, "本机数据已由更新的版本升级，请更新程序") {
		t.Fatalf("status missing database-newer message:\n%s", s)
	}
}

func TestPrintStatusUnknownConfigWithNewerDB(t *testing.T) {
	dir := t.TempDir()
	cfgPath := makeSchemaConfig(t, 9999)
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(b), "{", `{"futureUnknownField":true,`, 1)
	if err := os.WriteFile(cfgPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IR_APP_CONFIG", filepath.Join(dir, "app.json"))
	t.Setenv("IRIDIUM_CONFIG", cfgPath)

	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	printStatus(cfgPath, "iridium-missing-unit")
	_ = w.Close()
	os.Stdout = orig
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	if s := buf.String(); !strings.Contains(s, "本机数据已由更新的版本升级，请更新程序") || strings.Contains(s, "配置读不了") {
		t.Fatalf("status unknown config with newer DB:\n%s", s)
	}
}
