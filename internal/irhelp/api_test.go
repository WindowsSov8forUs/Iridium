package irhelp

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The reference has every route the server registers under /v1/internal and every Satori method,
// once each, and nothing else: ir api help is all an agent learns the API from.
func TestAPICoversRoutes(t *testing.T) {
	files, _ := filepath.Glob("../server/*.go")
	re := regexp.MustCompile(`HandleFunc\("(GET|POST|PUT|PATCH|DELETE) /v1/(internal/[^"]+)"`)
	want := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			// A rest parameter ({member...}: an ID with "/" in it) is written as any other.
			want[m[1]+" "+strings.ReplaceAll(m[2], "...}", "}")] = true
		}
	}
	// satori.Features (read, not imported: satori imports this package by way of session).
	b, err := os.ReadFile("../satori/satori.go")
	if err != nil {
		t.Fatal(err)
	}
	feats := regexp.MustCompile(`(?s)var Features = \[\]string\{(.*?)\}`).FindSubmatch(b)
	if feats == nil {
		t.Fatal("no satori.Features")
	}
	for _, m := range regexp.MustCompile(`"([a-z.]+)"`).FindAllSubmatch(feats[1], -1) {
		want["POST "+string(m[1])] = true
	}
	want["POST meta"] = true
	want["POST internal/button"] = true // the satori package's own
	want["POST internal/block.list"] = true
	want["POST internal/block.get"] = true
	want["POST internal/block.outline"] = true
	if len(want) < 100 {
		t.Fatalf("only %d routes found in ../server", len(want))
	}
	got := map[string]bool{}
	for _, r := range Routes() {
		k := r.Method + " " + r.Path
		if got[k] {
			t.Errorf("%s twice", k)
		}
		got[k] = true
		if !want[k] {
			t.Errorf("%s: not a route", k)
		}
	}
	for k := range want {
		if !got[k] {
			t.Errorf("%s: not in api.txt", k)
		}
	}
}

// A route marked "! " (GET internal/apps: an agent is told its person's computers, kumo
// 2026-12-08) is known, its view kept, printed when named, but in no list, search or closest name.
func TestHiddenRoute(t *testing.T) {
	const line = "GET internal/apps - -> Apps"
	r, ok := Match("GET", "internal/apps")
	if !ok || !r.Hidden || len(r.View) == 0 || !Known("GET", "internal/apps") {
		t.Fatalf("not known: %v %+v", ok, r)
	}
	if got := Find([]string{"GET", "internal/apps"}); !strings.HasPrefix(got, line) {
		t.Errorf("named: %q", got)
	}
	for _, words := range [][]string{{"all"}, {"common"}, {"apps"}, {"computer"}, {"owner"}, {"GET", "internal/app"}} {
		if got := Find(words); strings.Contains(got, line) {
			t.Errorf("%v lists it:\n%s", words, got)
		}
	}
	if strings.Contains(API, "GET internal/apps)") || strings.Contains(API, "GET internal/apps:") {
		t.Error("a note points to GET internal/apps")
	}
}

func TestMatchSlots(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		wantRoute    string
		wantSegs     []string
	}{
		{"GET", "internal/sessions/abc/first", "internal/sessions/{id}/first", []string{"internal", "sessions", "abc", "first"}},
		{"GET", "internal/sessions/n1/s1", "internal/sessions/{id}", []string{"internal", "sessions", "n1/s1"}},
		{"GET", "internal/sessions/n1/s1/first", "internal/sessions/{id}/first", []string{"internal", "sessions", "n1/s1", "first"}},
		{"POST", "internal/channels/n1/c1/members", "internal/channels/{id}/members", []string{"internal", "channels", "n1/c1", "members"}},
		{"DELETE", "internal/channels/n1/c1/members/n2/agent:s1", "internal/channels/{id}/members/{member}", []string{"internal", "channels", "n1/c1", "members", "n2/agent:s1"}},
		{"GET", "internal/sessions/n1/c1/files/n1/r1/thumb", "internal/sessions/{id}/files/{ref}/thumb", []string{"internal", "sessions", "n1/c1", "files", "n1/r1", "thumb"}},
		{"GET", "internal/members/n2/alice", "internal/members/{who}", []string{"internal", "members", "n2/alice"}},
		{"PUT", "internal/machines/A/link/access/B/person", "internal/machines/{m}/access/{who}", []string{"internal", "machines", "A/link", "access", "B/person"}},
		{"PUT", "internal/secrets/a/b", "", nil},
		{"GET", "internal/channels/a/b/c/members", "", nil},
	} {
		r, segs, ok := MatchSlots(tc.method, tc.path)
		if tc.wantRoute == "" {
			if ok {
				t.Errorf("MatchSlots(%s, %s) = (%s, %v), want no match", tc.method, tc.path, r.Path, segs)
			}
			continue
		}
		if !ok || r.Path != tc.wantRoute || !slices.Equal(segs, tc.wantSegs) {
			t.Errorf("MatchSlots(%s, %s) = (%s, %v, %v), want (%s, %v, true)", tc.method, tc.path, r.Path, segs, ok, tc.wantRoute, tc.wantSegs)
		}
	}
}
