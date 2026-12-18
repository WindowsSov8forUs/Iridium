package installer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

func TestPackageSourceAndPreflight(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix package layouts")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	pkg := filepath.Join(root, "lib/node_modules/@deepseek-ai/dsh")
	for _, dir := range []string{bin, pkg} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"package.json": `{"name":"@deepseek-ai/dsh","bin":{"dsh":"cli.js"}}`, "cli.js": ""} {
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(pkg, "cli.js"), filepath.Join(bin, "dsh")); err != nil {
		t.Fatal(err)
	}
	e := New(root, []string{"PATH=" + bin})
	var last []string
	e.Run = func(_ context.Context, exe string, args ...string) (string, error) {
		last = append([]string{exe}, args...)
		return "dsh 0.2.2-rc.1", nil
	}
	e.Fetch = func(_ context.Context, url string) (io.ReadCloser, error) {
		if !strings.HasSuffix(url, "@deepseek-ai%2fdsh/latest") {
			t.Fatal(url)
		}
		return io.NopCloser(strings.NewReader(`{"version":"1.2.3"}`)), nil
	}
	ctx := t.Context()
	i := e.Inspect(ctx, api.AgentDsh, "dsh")
	if i.Source != "npm" || i.Version != "0.2.2-rc.1" {
		t.Fatal(i)
	}
	if v, err := e.Latest(ctx, i); err != nil || v != "1.2.3" {
		t.Fatal(v, err)
	}
	e.Writable = func(string) error { return errors.New("denied") }
	if _, err := e.Plan(ctx, i, "upgrade", ""); err == nil {
		t.Fatal("write preflight skipped")
	}
	e.Writable = func(string) error { return nil }
	if _, err := e.Plan(ctx, i, "upgrade;bad", ""); err == nil {
		t.Fatal("unexpected action")
	}
	run, err := e.Plan(ctx, i, "uninstall", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil || !slices.Equal(last, []string{"npm", "uninstall", "--global", "--prefix", root, "--no-audit", "--no-fund", "@deepseek-ai/dsh"}) {
		t.Fatal(last, err)
	}
	if actions := e.Inspect(ctx, api.AgentDsh, filepath.Join(bin, "dsh")).Actions; len(actions) > 0 {
		t.Fatal("custom program not protected")
	}
}

func TestAgyRejectsBadArchive(t *testing.T) {
	root := t.TempDir()
	e := New(root, nil)
	e.Fetch = func(_ context.Context, url string) (io.ReadCloser, error) {
		text := "corrupt"
		if strings.HasSuffix(url, ".json") {
			text = `{"version":"1.2.3","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/test","sha512":"` + strings.Repeat("0", 128) + `"}`
		}
		return io.NopCloser(strings.NewReader(text)), nil
	}
	if err := e.installAgy(t.Context(), root, true); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatal(err)
	}
}
