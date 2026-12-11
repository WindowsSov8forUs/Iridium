package update

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

// chain serves releases one after another, each but the first with its binary as a patch from the
// one before (release.sh patch), and counts what is downloaded.
type chain struct {
	srv      *httptest.Server
	mu       sync.Mutex
	list     []string          // oldest first
	from     map[string]string // a release's patch's release
	bin      map[string]string // the sha256 its notes say of its binary, where not its own
	archives int               // archives downloaded
	patches  int               // patches downloaded
}

func newChain(t *testing.T, versions ...string) *chain {
	c := &chain{list: versions, from: map[string]string{}, bin: map[string]string{}}
	for i := 1; i < len(versions); i++ {
		c.from[versions[i]] = versions[i-1]
	}
	patch := func(v string) []byte {
		e, err := zstd.NewWriter(nil, zstd.WithEncoderDictRaw(0, script(c.from[v])))
		if err != nil {
			t.Fatal(err)
		}
		return e.EncodeAll(script(v), nil)
	}
	archive := func(v string) []byte { return tarGz(t, "iridium", script(v)) }
	rel := func(i int, v string) map[string]any {
		bin := sum(script(v))
		if b, ok := c.bin[v]; ok {
			bin = b
		}
		body := fmt.Sprintf("notes %s\n<!-- iridium:assets -->\n<!-- iridium:schema 7 -->\n<!-- iridium:base v1.2.0 -->\n<!-- iridium:bin %s %s -->", v, platform(), bin)
		a := archive(v)
		assets := []map[string]any{{"name": "iridium-" + platform() + ".tar.gz", "browser_download_url": c.srv.URL + "/dl/" + v + "/iridium.tar.gz", "size": len(a), "digest": "sha256:" + sum(a)}}
		if f := c.from[v]; f != "" {
			body += "\n<!-- iridium:from " + f + " -->"
			p := patch(v)
			assets = append(assets, map[string]any{"name": patchName(), "browser_download_url": c.srv.URL + "/dl/" + v + "/patch", "size": len(p), "digest": "sha256:" + sum(p)})
		}
		return map[string]any{"tag_name": v, "prerelease": !Stable(v), "published_at": time.Unix(int64(i+1), 0).UTC().Format(time.RFC3339), "body": body, "assets": assets}
	}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		p := q.URL.Path
		switch {
		case p == "/repos/o/r/releases":
			var out []map[string]any
			for i := len(c.list) - 1; i >= 0; i-- {
				out = append(out, rel(i, c.list[i]))
			}
			json.NewEncoder(w).Encode(out)
		case strings.HasPrefix(p, "/repos/o/r/releases/tags/"):
			for i, v := range c.list {
				if v == strings.TrimPrefix(p, "/repos/o/r/releases/tags/") {
					json.NewEncoder(w).Encode(rel(i, v))
					return
				}
			}
			http.NotFound(w, q)
		case strings.HasSuffix(p, ".tar.gz"):
			c.archives++
			w.Write(archive(strings.Split(p, "/")[2]))
		case strings.HasSuffix(p, "/patch"):
			c.patches++
			w.Write(patch(strings.Split(p, "/")[2]))
		default:
			http.NotFound(w, q)
		}
	}))
	t.Cleanup(c.srv.Close)
	return c
}

// An update a few releases on goes by their patches, each made from the binary before it here;
// this binary not its release's own (a build from source, a changed file), or a binary made that
// is not the one its notes say, the archive, as before. A patch is no platform's download for an
// older Iridium.
func TestPatches(t *testing.T) {
	c := newChain(t, "v1.2.0", betaA, betaB)
	dir := t.TempDir()
	exe := filepath.Join(dir, "iridium")
	apply := func(own []byte) {
		t.Helper()
		os.WriteFile(exe, own, 0o755)
		u := New(Options{Source: "github:o/r", GitHubAPI: c.srv.URL, Current: "v1.2.0", Exe: exe, Beta: func() bool { return true },
			Restart: func() error { return nil }, Logf: t.Logf})
		if _, err := u.Apply(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(exe); string(b) != string(script(betaB)) {
			t.Fatalf("not replaced: %q", b)
		}
	}
	apply(script("v1.2.0"))
	if c.patches != 2 || c.archives != 0 {
		t.Fatalf("by patches: %d patches, %d archives", c.patches, c.archives)
	}
	apply([]byte("built from source"))
	if c.patches != 2 || c.archives != 1 {
		t.Fatalf("another binary: %d patches, %d archives", c.patches, c.archives)
	}
	// Its notes say another binary than its patch makes: the archive (checked by its own sum).
	c.mu.Lock()
	c.bin[betaB] = strings.Repeat("0", 64)
	c.mu.Unlock()
	apply(script("v1.2.0"))
	if c.patches != 4 || c.archives != 2 {
		t.Fatalf("a binary made amiss: %d patches, %d archives", c.patches, c.archives)
	}
	if _, ok := assetPlatform(patchName()); ok {
		t.Fatal("a patch taken for a platform's download")
	}
}

// The way by patches back to this binary's release: at most maxHops of them, together at most
// patchShare of the archive, none missing; else none, the archive.
func TestPatchWay(t *testing.T) {
	versions := []string{"v1.0.0", "v1.0.1", "v1.0.2", "v1.0.3", "v1.0.4", "v1.0.5", "v1.0.6"}
	rs := map[string]release{}
	for i, v := range versions {
		r := release{Tag: v, Body: "<!-- iridium:assets -->\n<!-- iridium:bin " + platform() + " " + sum(script(v)) + " -->"}
		if i > 0 {
			r.Body += "\n<!-- iridium:from " + versions[i-1] + " -->"
			r.Assets = append(r.Assets, struct {
				Name   string `json:"name"`
				URL    string `json:"browser_download_url"`
				API    string `json:"url"`
				Size   int64  `json:"size"`
				Digest string `json:"digest"`
			}{Name: patchName(), URL: "https://example.com/" + v, Size: 10, Digest: "sha256:" + sum([]byte(v))})
		}
		rs[v] = r
	}
	list := func(vs ...string) []release {
		var out []release
		for _, v := range vs {
			out = append(out, rs[v])
		}
		return out
	}
	none := httptest.NewServer(http.NotFoundHandler()) // a tag asked for: not there
	defer none.Close()
	way := func(current, to string, archive int64) int {
		u := New(Options{Source: "github:o/r", GitHubAPI: none.URL, Current: current})
		p, base := u.patches(context.Background(), "o/r", list(versions...), rs[to], archive)
		if p != nil && base != sum(script("v"+strings.TrimPrefix(current, "v"))) {
			t.Fatalf("%s to %s: base %s", current, to, base)
		}
		return len(p)
	}
	if n := way("1.0.1", "v1.0.6", 1000); n != 5 { // its v left out: the same release
		t.Fatalf("five: %d", n)
	}
	if n := way("v1.0.6", "v1.0.6", 1000); n != 0 { // installed again: its archive
		t.Fatalf("none: %d", n)
	}
	if n := way("v1.0.0", "v1.0.6", 1000); n != 0 {
		t.Fatalf("six: %d", n)
	}
	if n := way("v1.0.4", "v1.0.6", 33); n != 0 { // 20 of 33: over 60%
		t.Fatalf("over the share: %d", n)
	}
	if n := way("v1.0.4", "v1.0.6", 34); n != 2 {
		t.Fatalf("within the share: %d", n)
	}
	u := New(Options{Source: "github:o/r", GitHubAPI: none.URL, Current: "v1.0.4"})
	if p, _ := u.patches(context.Background(), "o/r", list("v1.0.6", "v1.0.4"), rs["v1.0.6"], 1000); p != nil { // v1.0.5 not to be had
		t.Fatalf("a step missing: %d", len(p))
	}
}
