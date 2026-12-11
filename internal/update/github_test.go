package update

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGitHubETagCache(t *testing.T) {
	var (
		mu          sync.Mutex
		ifNoneMatch []string
		etag        = `W/"v1"`
		tag         = "v1.3.0"
	)
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ifNoneMatch = append(ifNoneMatch, r.Header.Get("If-None-Match"))
		curTag, curETag := tag, etag
		mu.Unlock()

		if r.Header.Get("If-None-Match") == curETag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", curETag)
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": curTag, "body": "notes " + curTag})
		case "/repos/o/r/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"tag_name": curTag, "body": "notes " + curTag, "published_at": "2026-12-11T00:00:00Z"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	u := New(Options{Source: "github:o/r", GitHubAPI: apiSrv.URL, Current: "v1.2.0"})

	st1, err := u.Check(context.Background())
	if err != nil || st1.Latest != "v1.3.0" || !st1.Available {
		t.Fatalf("first check: %+v err=%v", st1, err)
	}
	st2, err := u.Check(context.Background())
	if err != nil || st2.Latest != "v1.3.0" || !st2.Available {
		t.Fatalf("second check (304): %+v err=%v", st2, err)
	}

	mu.Lock()
	if len(ifNoneMatch) != 4 || ifNoneMatch[2] != `W/"v1"` || ifNoneMatch[3] != `W/"v1"` {
		t.Fatalf("expected If-None-Match on second check, got %v", ifNoneMatch)
	}
	etag = `W/"v2"`
	tag = "v1.4.0"
	mu.Unlock()

	st3, err := u.Check(context.Background())
	if err != nil || st3.Latest != "v1.4.0" {
		t.Fatalf("third check: %+v err=%v", st3, err)
	}
}

func TestGitHubTokenAuthFailoverAndNoLeak(t *testing.T) {
	const (
		tok1 = "gho_secret_token_one_123456"
		tok2 = "gho_secret_token_two_654321"
	)
	var (
		mu        sync.Mutex
		seenAuth  []string
		cdnAuth   string
		tok2Limit bool
	)
	archive := tarGz(t, binName, script("v1.3.0"))
	digest := "sha256:" + sum(archive)

	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cdnAuth = r.Header.Get("Authorization")
		mu.Unlock()
		_, _ = w.Write(archive)
	}))
	defer cdn.Close()

	var apiSrv *httptest.Server
	apiSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		seenAuth = append(seenAuth, auth)
		limit2 := tok2Limit
		mu.Unlock()

		switch auth {
		case "Bearer " + tok1:
			w.WriteHeader(http.StatusUnauthorized)
			return
		case "Bearer " + tok2:
			if limit2 {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", time.Now().Add(30*time.Minute).Unix()))
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}

		if r.URL.Path == "/repos/o/r/releases/assets/99" {
			http.Redirect(w, r, cdn.URL+"/asset.tar.gz", http.StatusFound)
			return
		}
		asset := map[string]any{
			"name":                 "iridium-" + platform() + ".tar.gz",
			"browser_download_url": cdn.URL + "/bad-direct-500",
			"url":                  apiSrv.URL + "/repos/o/r/releases/assets/99",
			"size":                 len(archive),
			"digest":               digest,
		}
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v1.3.0", "assets": []any{asset}})
		case "/repos/o/r/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"tag_name": "v1.3.0", "published_at": "2026-12-11T00:00:00Z", "assets": []any{asset}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	var logs strings.Builder
	u := New(Options{
		Source:       "github:o/r",
		GitHubAPI:    apiSrv.URL,
		Current:      "v1.2.0",
		GitHubTokens: func() []string { return []string{tok1, tok2, tok1} },
		Logf:         func(f string, a ...any) { fmt.Fprintf(&logs, f+"\n", a...) },
	})

	// 1. tok1 gets 401 -> automatically falls over to tok2 and cools down tok1.
	st, err := u.Check(context.Background())
	if err != nil || st.Latest != "v1.3.0" {
		t.Fatalf("check 1: %+v err=%v", st, err)
	}
	mu.Lock()
	want1 := []string{"Bearer " + tok1, "Bearer " + tok2, "Bearer " + tok2}
	if !slices.Equal(seenAuth, want1) {
		t.Fatalf("auth sequence 1 = %v, want %v", seenAuth, want1)
	}
	seenAuth = nil
	tok2Limit = true
	mu.Unlock()

	// 2. tok1 is still cooled down; tok2 hits 403 -> silently falls back to anonymous "".
	st, err = u.Check(context.Background())
	if err != nil || st.Latest != "v1.3.0" {
		t.Fatalf("check 2 (anon fallback): %+v err=%v", st, err)
	}
	mu.Lock()
	want2 := []string{"Bearer " + tok2, "", ""}
	if !slices.Equal(seenAuth, want2) {
		t.Fatalf("auth sequence 2 = %v, want %v", seenAuth, want2)
	}
	mu.Unlock()

	// 3. Asset API redirect to cross-origin CDN must strip Authorization header.
	u.mu.Lock()
	clear(u.tokenCool)
	u.mu.Unlock()
	mu.Lock()
	tok2Limit = false
	mu.Unlock()
	resp, err := u.get(context.Background(), Asset{
		URL: apiSrv.URL + "/missing-direct",
		API: apiSrv.URL + "/repos/o/r/releases/assets/99",
	})
	if err != nil {
		t.Fatalf("get via asset API: %v", err)
	}
	resp.Body.Close()
	mu.Lock()
	gotCDNAuth := cdnAuth
	mu.Unlock()
	if gotCDNAuth != "" {
		t.Fatalf("Authorization leaked to CDN redirect: %q", gotCDNAuth)
	}

	// 4. Custom non-GitHub update source never receives any GitHub token.
	var customAuth string
	custom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		customAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(Manifest{Version: "v1.3.0"})
	}))
	defer custom.Close()
	uCustom := New(Options{
		Source:       custom.URL + "/latest.json",
		Current:      "v1.2.0",
		GitHubTokens: func() []string { return []string{tok2} },
	})
	if _, err := uCustom.Check(context.Background()); err != nil {
		t.Fatalf("custom source check: %v", err)
	}
	if customAuth != "" {
		t.Fatalf("GitHub token sent to non-GitHub source: %q", customAuth)
	}

	if strings.Contains(logs.String(), tok1) || strings.Contains(logs.String(), tok2) {
		t.Fatalf("token leaked into logs: %s", logs.String())
	}
}

func TestApplyReusesCachedManifestOnRateLimit(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, binName)
	if err := os.WriteFile(exe, script("v1.2.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	archive := tarGz(t, binName, script("v1.3.0"))

	var (
		mu       sync.Mutex
		rateLim  bool
		restarts int
	)
	dl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer dl.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rl := rateLim
		mu.Unlock()
		if rl {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		asset := map[string]any{
			"name":                 "iridium-" + platform() + ".tar.gz",
			"browser_download_url": dl.URL + "/iridium.tar.gz",
			"size":                 len(archive),
			"digest":               "sha256:" + sum(archive),
		}
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v1.3.0", "assets": []any{asset}})
		case "/repos/o/r/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"tag_name": "v1.3.0", "published_at": "2026-12-11T00:00:00Z", "assets": []any{asset}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	u := New(Options{
		Source:    "github:o/r",
		GitHubAPI: apiSrv.URL,
		Current:   "v1.2.0",
		Exe:       exe,
		Restart:   func() error { restarts++; return nil },
	})

	if st, err := u.Check(context.Background()); err != nil || !st.Available {
		t.Fatalf("initial check: %+v err=%v", st, err)
	}

	mu.Lock()
	rateLim = true
	mu.Unlock()

	st, err := u.Apply(context.Background(), false)
	if err != nil {
		t.Fatalf("apply with cached manifest failed: %v", err)
	}
	if st.Phase != "restarting" || st.Error != "" || restarts != 1 {
		t.Fatalf("unexpected state after apply: %+v restarts=%d", st, restarts)
	}
	got, err := os.ReadFile(exe)
	if err != nil || !strings.Contains(string(got), "v1.3.0") {
		t.Fatalf("binary not replaced: %q err=%v", string(got), err)
	}

	betaOn := true
	u2 := New(Options{
		Source:    "github:o/r",
		GitHubAPI: apiSrv.URL,
		Current:   "v1.2.0",
		Base:      "v1.2.0",
		Beta:      func() bool { return betaOn },
		Exe:       exe,
	})
	u2.latest = &Manifest{Version: "b.9999999", Platforms: map[string]Asset{platform(): {URL: dl.URL + "/iridium.tar.gz", SHA256: sum(archive)}}}
	betaOn = false
	if _, err := u2.Apply(context.Background(), false); err == nil {
		t.Fatal("expected Apply to refuse cached beta when Beta switch is off")
	}
}

func TestGitHubWebFallbackStable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, binName)
	if err := os.WriteFile(exe, script("v1.2.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	archive := tarGz(t, binName, script("v1.3.0"))
	assetName := "iridium-" + platform() + ".tar.gz"

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer apiSrv.Close()

	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/o/r/releases/latest":
			http.Redirect(w, r, "/o/r/releases/tag/v1.3.0", http.StatusFound)
		case "/o/r/releases/download/v1.3.0/SHA256SUMS":
			fmt.Fprintf(w, "%s  %s\n", sum(archive), assetName)
		case "/o/r/releases/download/v1.3.0/" + assetName:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer webSrv.Close()

	var restarted bool
	u := New(Options{
		Source:    "github:o/r",
		GitHubAPI: apiSrv.URL,
		GitHubWeb: webSrv.URL,
		Current:   "v1.2.0",
		Exe:       exe,
		Restart:   func() error { restarted = true; return nil },
	})

	st, err := u.Check(context.Background())
	if err != nil || st.Latest != "v1.3.0" || !st.Available {
		t.Fatalf("web fallback stable check: %+v err=%v", st, err)
	}
	if _, err := u.Apply(context.Background(), false); err != nil || !restarted {
		t.Fatalf("web fallback stable apply: err=%v restarted=%v", err, restarted)
	}
	got, _ := os.ReadFile(exe)
	if !strings.Contains(string(got), "v1.3.0") {
		t.Fatalf("binary not updated via web fallback: %q", string(got))
	}
}

func TestGitHubWebFallbackBetaAndAutoSafety(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, binName)
	if err := os.WriteFile(exe, script("b.1111111"), 0o755); err != nil {
		t.Fatal(err)
	}
	archive := tarGz(t, binName, script("b.9999999"))
	assetName := "iridium-" + platform() + ".tar.gz"

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer apiSrv.Close()

	atom := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>tag:github.com,2008:Repository/1/b.0000001</id>
    <updated>2026-12-09T01:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/o/r/releases/tag/b.0000001"/>
    <title>b.0000001</title>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/1/v1.2.0</id>
    <updated>2026-12-10T00:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/o/r/releases/tag/v1.2.0"/>
    <title>v1.2.0</title>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/1/b.9999999</id>
    <updated>2026-12-11T02:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/o/r/releases/tag/b.9999999"/>
    <title>b.9999999</title>
  </entry>
</feed>`

	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/o/r/releases.atom":
			_, _ = w.Write([]byte(atom))
		case "/o/r/releases/download/b.9999999/SHA256SUMS":
			fmt.Fprintf(w, "%s  %s\n", sum(archive), assetName)
		case "/o/r/releases/download/b.9999999/" + assetName:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer webSrv.Close()

	var restarted bool
	u := New(Options{
		Source:    "github:o/r",
		GitHubAPI: apiSrv.URL,
		GitHubWeb: webSrv.URL,
		Current:   "b.1111111",
		Base:      "v1.2.0",
		Beta:      func() bool { return true },
		Schema:    7,
		Exe:       exe,
		Restart:   func() error { restarted = true; return nil },
	})

	st, err := u.Check(context.Background())
	if err != nil || st.Latest != "b.9999999" || !st.Available {
		t.Fatalf("web fallback beta check: %+v err=%v", st, err)
	}
	u.mu.Lock()
	schema := u.latest.Schema
	u.mu.Unlock()
	if schema != 0 {
		t.Fatalf("web fallback beta must have Schema=0, got %d", schema)
	}

	u.autoFetch(context.Background(), nil)
	u.mu.Lock()
	autoQueued := u.auto
	u.mu.Unlock()
	if autoQueued != nil {
		t.Fatalf("Auto must not queue web-fallback beta without schema marker, got %+v", autoQueued)
	}

	if _, err := u.Apply(context.Background(), false); err != nil || !restarted {
		t.Fatalf("web fallback beta manual apply: err=%v restarted=%v", err, restarted)
	}
	got, _ := os.ReadFile(exe)
	if !strings.Contains(string(got), "b.9999999") {
		t.Fatalf("binary not updated to b.9999999: %q", string(got))
	}
}
