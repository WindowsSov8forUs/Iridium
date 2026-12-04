package join

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/testagent"
)

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"ir.kumo.ltd":            "https://ir.kumo.ltd",
		"https://IR.kumo.ltd/x/": "https://ir.kumo.ltd",
		"127.0.0.1:7811":         "http://127.0.0.1:7811",
		"localhost:7811":         "http://localhost:7811",
		"http://10.0.0.2:7810":   "http://10.0.0.2:7810",
	} {
		if got, err := Address(in); err != nil || got != want {
			t.Errorf("Address(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "ftp://x", "https://u:p@x"} {
		if _, err := Address(bad); err == nil {
			t.Errorf("Address(%q): no error", bad)
		}
	}
	o := Options{URL: "http://127.0.0.1:7811", Base: "/b"}
	if o.key() != "127.0.0.1-7811" || o.tokenFile() != filepath.FromSlash("/b/tokens/127.0.0.1-7811") {
		t.Errorf("key %q, token file %q", o.key(), o.tokenFile())
	}
}

func write(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

// A login entry left from before (--install) goes when it runs: stopped and removed, the
// one-time run by it removing it without stopping itself and ending cleanly.
func TestRemoveOld(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	unit := filepath.Join(cfg, "systemd", "user", "iridium-join-ir.example.com.service")
	write := func() {
		if err := os.MkdirAll(filepath.Dir(unit), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(unit, []byte("[Service]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var ran []string
	run := func(name string, args ...string) error {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return nil
	}
	o := Options{URL: "https://ir.example.com"}
	if ok, err := removeEntry("linux", o.oldName(), run, true); ok || err != nil || len(ran) != 0 {
		t.Fatalf("none there: %v %v %q", ok, err, ran)
	}
	write()
	if ok, err := removeEntry("linux", o.oldName(), run, true); !ok || err != nil {
		t.Fatalf("removed: %v %v", ok, err)
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Errorf("the unit kept: %v", err)
	}
	if want := []string{"systemctl --user disable --now iridium-join-ir.example.com.service", "systemctl --user daemon-reload"}; !slices.Equal(ran, want) {
		t.Errorf("ran %q", ran)
	}
	ran = nil
	write()
	if ok, _ := removeEntry("linux", o.oldName(), run, false); !ok || slices.ContainsFunc(ran, func(s string) bool { return strings.Contains(s, "--now") }) {
		t.Errorf("not to stop: %v %q", ok, ran)
	}
	ran = nil
	if ok, _ := removeEntry("windows", o.oldName(), run, false); !ok || !slices.Equal(ran, []string{"schtasks /Query /TN iridium-join-ir.example.com", "schtasks /Delete /TN iridium-join-ir.example.com /F"}) {
		t.Errorf("windows: %v %q", ok, ran)
	}
}

// The dsh plugin and the dev scripts file an Iridium's TOKEN and holders under the same name ir
// join does, so a machine left for another Iridium and brought back finds them.
func TestKeyAsPlugin(t *testing.T) {
	plugin := testagent.DSHPlugin(t)
	urls := []string{"https://ir.kumo.ltd", "http://127.0.0.1:7811", "https://IR.Kumo.ltd", "http://[::1]:7810", "https://host.example:8443"}
	script := `import(` + strconv.Quote("file://"+filepath.ToSlash(filepath.Join(plugin, "executor.js"))) + `).then((m) => { for (const u of process.argv.slice(1)) console.log(m.iridiumKey(u)) })`
	out, err := exec.Command("node", append([]string{"-e", script}, urls...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, u := range urls {
		if want := (&Options{URL: u}).key(); i >= len(got) || got[i] != want {
			t.Errorf("%s: plugin %q, ir join %q", u, got, want)
		}
	}
}
