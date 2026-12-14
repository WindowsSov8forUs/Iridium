package webui

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andybalholm/brotli"
)

func brBytes(s string) []byte {
	var buf bytes.Buffer
	w := brotli.NewWriterLevel(&buf, brotli.BestCompression)
	_, _ = io.WriteString(w, s)
	_ = w.Close()
	return buf.Bytes()
}

func build() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                {Data: []byte(`<script type="module" src="/assets/index-abc.js"></script>`)},
		"assets/index-abc.js.br":    {Data: brBytes("console.log(1)")},
		"theme.js":                  {Data: []byte("theme")},
		"manifest.webmanifest":      {Data: []byte("{}")},
		".vite/manifest.json":       {Data: []byte("{}")},
		".gitkeep":                  {Data: nil},
		"logos/openai.svg":          {Data: []byte("<svg/>")},
		"assets/index-abc.css.br":   {Data: brBytes("body{}")},
		"assets/chat-xyz.js.br":     {Data: brBytes("chat")},
		"assets/lib~chat-qqq.js.br": {Data: brBytes("lib")},
	}
}

func get(t *testing.T, h http.Handler, path string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestServe(t *testing.T) {
	app := New(build())
	// The page: asked afresh each time, its own scripts only.
	w := get(t, app, "/", nil)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("/: %d %v", w.Code, w.Header())
	}
	// Asked again with its ETag: not modified.
	if w2 := get(t, app, "/", map[string]string{"If-None-Match": w.Header().Get("ETag")}); w2.Code != http.StatusNotModified {
		t.Errorf("/ with its etag: %d", w2.Code)
	}

	// A hashed .br-only file: kept for good; brotli straight for br, transcoded gzip for gzip, plain for identity.
	wbr := get(t, app, "/assets/index-abc.js", map[string]string{"Accept-Encoding": "gzip, deflate, br"})
	if wbr.Code != 200 || !strings.Contains(wbr.Header().Get("Cache-Control"), "immutable") || wbr.Header().Get("Content-Encoding") != "br" || !strings.HasPrefix(wbr.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("br: %d %v", wbr.Code, wbr.Header())
	}
	if b, err := io.ReadAll(brotli.NewReader(wbr.Body)); err != nil || string(b) != "console.log(1)" {
		t.Errorf("br body: %v %q", err, b)
	}
	if wbr.Header().Get("Vary") != "Accept-Encoding" {
		t.Errorf("vary: %q", wbr.Header().Get("Vary"))
	}

	wgz := get(t, app, "/assets/index-abc.js", map[string]string{"Accept-Encoding": "gzip"})
	zr, err := gzip.NewReader(wgz.Body)
	if err != nil || wgz.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip: %v %v", err, wgz.Header())
	}
	if b, _ := io.ReadAll(zr); string(b) != "console.log(1)" {
		t.Errorf("gzip body %q", b)
	}

	wid := get(t, app, "/assets/index-abc.js", map[string]string{"Accept-Encoding": "br;q=0, identity"})
	if wid.Header().Get("Content-Encoding") != "" || wid.Body.String() != "console.log(1)" {
		t.Errorf("identity: %v %q", wid.Header(), wid.Body.String())
	}
	wempty := get(t, app, "/assets/index-abc.js", nil)
	if wempty.Header().Get("Content-Encoding") != "" || wempty.Body.String() != "console.log(1)" {
		t.Errorf("empty accept-encoding: %v %q", wempty.Header(), wempty.Body.String())
	}

	// Representation-specific ETags: a cached br ETag never 304s a gzip or identity request.
	brTag := wbr.Header().Get("ETag")
	gzTag := wgz.Header().Get("ETag")
	idTag := wid.Header().Get("ETag")
	if brTag == gzTag || brTag == idTag || gzTag == idTag {
		t.Fatalf("etags must differ across encodings: br=%s gz=%s id=%s", brTag, gzTag, idTag)
	}
	if w := get(t, app, "/assets/index-abc.js", map[string]string{"Accept-Encoding": "br", "If-None-Match": brTag}); w.Code != http.StatusNotModified {
		t.Errorf("br with matching etag: %d", w.Code)
	}
	if w := get(t, app, "/assets/index-abc.js", map[string]string{"Accept-Encoding": "br", "If-None-Match": "W/" + brTag}); w.Code != http.StatusNotModified {
		t.Errorf("br with weak matching etag: %d", w.Code)
	}
	if w := get(t, app, "/assets/index-abc.js", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": brTag}); w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("gzip with br etag must not 304: %d %v", w.Code, w.Header())
	}
	if w := get(t, app, "/assets/index-abc.js", map[string]string{"Accept-Encoding": "identity", "If-None-Match": gzTag}); w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "" {
		t.Errorf("identity with gz etag must not 304: %d %v", w.Code, w.Header())
	}
	if w := get(t, app, "/assets/index-abc.js", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": gzTag}); w.Code != http.StatusNotModified {
		t.Errorf("gzip with matching etag: %d", w.Code)
	}

	// Concurrent transcoding race check.
	var wg sync.WaitGroup
	for i := range 18 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			encs := []string{"br", "gzip", ""}
			w := get(t, app, "/assets/chat-xyz.js", map[string]string{"Accept-Encoding": encs[i%3]})
			if w.Code != 200 {
				t.Errorf("concurrent %d: %d", i, w.Code)
			}
		}(i)
	}
	wg.Wait()

	// Files beside the page: no-cache, by their type.
	w = get(t, app, "/manifest.webmanifest", nil)
	if w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Content-Type") != "application/manifest+json" {
		t.Errorf("manifest: %v", w.Header())
	}
	if w = get(t, app, "/logos/openai.svg", nil); w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("svg: %v", w.Header())
	}
	// Never the build's own records, the .br paths directly, or what is not there.
	for _, p := range []string{"/.vite/manifest.json", "/.gitkeep", "/assets/index-abc.js.br", "/assets/chat-xyz.js.br", "/nothing", "/assets/none.js"} {
		if w := get(t, app, p, nil); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	// Writes are not the app's.
	r := httptest.NewRequest("POST", "/", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, r)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d", rec.Code)
	}
}

func TestWrap(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/internal/events":
			w.Header().Set("Content-Type", "text/event-stream")
			rc := http.NewResponseController(w)
			if err := rc.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
				t.Errorf("deadline through the wrapper: %v", err)
			}
			io.WriteString(w, "event: state\ndata: {}\n\n")
			rc.Flush()
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"ok":true}`)
		}
	})
	h := WrapApp(api, New(build()))
	// JSON, gzipped for a browser that takes it.
	w := get(t, h, "/v1/internal/sessions", map[string]string{"Accept-Encoding": "gzip"})
	if w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("json not gzipped: %v", w.Header())
	}
	zr, _ := gzip.NewReader(w.Body)
	if b, _ := io.ReadAll(zr); string(b) != `{"ok":true}` {
		t.Errorf("json %q", b)
	}
	if w := get(t, h, "/v1/internal/sessions", nil); w.Header().Get("Content-Encoding") != "" || w.Body.String() != `{"ok":true}` {
		t.Errorf("plain json: %v %q", w.Header(), w.Body.String())
	}
	// The event stream never: gzip would hold events back.
	w = get(t, h, "/v1/internal/events?sub=list", map[string]string{"Accept-Encoding": "gzip"})
	if w.Header().Get("Content-Encoding") != "" || !strings.HasPrefix(w.Body.String(), "event: state") || !w.Flushed {
		t.Errorf("stream: %v %q flushed=%v", w.Header(), w.Body.String(), w.Flushed)
	}
	// The gate's paths go to it too; the rest is the app.
	if w := get(t, h, "/_ir/login", nil); w.Body.String() != `{"ok":true}` {
		t.Errorf("/_ir/: %q", w.Body.String())
	}
	if w := get(t, h, "/", nil); !strings.Contains(w.Body.String(), "/assets/index-abc.js") {
		t.Errorf("/: %q", w.Body.String())
	}
}

// The page is told its node in index.html, plain and gzipped alike (no stale brotli twin).
func TestNodeInIndex(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":    {Data: []byte(`<html><head><title>x</title></head></html>`)},
		"index.html.br": {Data: brBytes(`<html><head><title>stale</title></head></html>`)},
	}
	h := New(fsys).Of(`ab"c`)
	want := `<head><meta name="ir-node" content="ab&#34;c"><title>`
	for _, enc := range []string{"", "gzip", "gzip, br"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Encoding", enc)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body := w.Body.Bytes()
		if w.Header().Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			body, _ = io.ReadAll(zr)
		} else if enc != "" {
			t.Fatalf("encoding %q: %q", enc, w.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(string(body), want) {
			t.Fatalf("encoding %q: %s", enc, body)
		}
	}
}
