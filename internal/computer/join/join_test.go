package join

import (
	"os/exec"
	"path/filepath"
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
