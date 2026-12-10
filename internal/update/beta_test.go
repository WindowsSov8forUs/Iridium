package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// releases serves a GitHub repository's releases: each published at its place in the list.
type releases struct {
	mu       sync.Mutex
	srv      *httptest.Server
	stable   string   // releases/latest
	list     []string // every release, betas among them, oldest first
	archives map[string][]byte
	schema   map[string]int // the schema a release's notes say (none: 7)
}

func newReleases(t *testing.T, versions ...string) *releases {
	r := &releases{archives: map[string][]byte{}, schema: map[string]int{}}
	for _, v := range versions {
		r.archives[v] = tarGz(t, "iridium", script(v))
	}
	name := "iridium-" + platform() + ".tar.gz"
	rel := func(i int, v string) string {
		schema, ok := r.schema[v]
		if !ok {
			schema = 7
		}
		return fmt.Sprintf(`{"tag_name":%q,"prerelease":%v,"published_at":%q,"body":"notes %s\n<!-- iridium:assets -->\n<!-- iridium:schema %d -->","assets":[{"name":%q,"browser_download_url":"%s/dl/%s/%s","size":%d,"digest":"sha256:%s"}]}`,
			v, !Stable(v), time.Unix(int64(i+1), 0).UTC().Format(time.RFC3339), v, schema, name, r.srv.URL, v, name, len(r.archives[v]), sum(r.archives[v]))
	}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch {
		case q.URL.Path == "/repos/o/r/releases/latest":
			fmt.Fprint(w, rel(slices.Index(r.list, r.stable), r.stable))
		case q.URL.Path == "/repos/o/r/releases":
			// GitHub's order, the newest made first; a draft passed over.
			var out []string
			for i := len(r.list) - 1; i >= 0; i-- {
				out = append(out, rel(i, r.list[i]))
			}
			out = append(out, `{"tag_name":"v9.0.0-beta+g0000000","prerelease":true,"draft":true}`)
			size, _ := strconv.Atoi(q.URL.Query().Get("per_page"))
			page, _ := strconv.Atoi(q.URL.Query().Get("page"))
			if size <= 0 || page <= 0 {
				http.Error(w, "missing pagination", http.StatusBadRequest)
				return
			}
			batch := out[min((page-1)*size, len(out)):min(page*size, len(out))]
			fmt.Fprint(w, "["+strings.Join(batch, ",")+"]")
		case strings.HasPrefix(q.URL.Path, "/dl/"):
			w.Write(r.archives[strings.Split(q.URL.Path, "/")[2]])
		default:
			http.NotFound(w, q)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *releases) publish(v string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, v)
	if Stable(v) {
		r.stable = v
	}
}

const (
	betaA = "b.aaaaaaa"
	betaB = "b.bbbbbbb"
)

// Beta 更新 (kumo, 2026-12-09): off, every look is at stable releases alone; on, the newest beta by
// publish time. Switching off on a beta takes its stable base as the lower bound.
func TestBetaSwitch(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "iridium")
	os.WriteFile(exe, []byte("old"), 0o755)
	r := newReleases(t, "v1.2.0", betaA, betaB, "v1.3.0")
	r.publish("v1.2.0")
	r.publish(betaB) // b published before a: a is the newest
	r.publish(betaA)
	beta := false
	restarts := 0
	opts := func(current string) Options {
		return Options{Source: "github:o/r", GitHubAPI: r.srv.URL, Current: current, Base: "v1.2.0", Exe: exe, Beta: func() bool { return beta },
			Restart: func() error { restarts++; return nil }, Logf: t.Logf}
	}
	ctx := context.Background()
	u := New(opts("v1.2.0"))
	if st, err := u.Check(ctx); err != nil || st.Available || st.Latest != "v1.2.0" {
		t.Fatalf("off: %+v %v", st, err)
	}
	if _, err := u.Apply(ctx, false); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("off, apply: %v", err)
	}
	beta = true
	if st, err := u.Check(ctx); err != nil || !st.Available || st.Latest != betaA || st.Notes != "# "+betaA+"\n\nnotes "+betaA+"\n\n# "+betaB+"\n\nnotes "+betaB {
		t.Fatalf("on: %+v %v", st, err)
	}
	if st, err := u.Apply(ctx, false); err != nil || st.Phase != "restarting" || restarts != 1 {
		t.Fatalf("on, apply: %+v %v", st, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(script(betaA)) {
		t.Fatalf("not replaced: %q", b)
	}
	// On the beta: nothing newer either way till its release is out, then it with beta off.
	u = New(opts(betaA))
	for _, beta = range []bool{false, true} {
		if st, err := u.Check(ctx); err != nil || st.Available {
			t.Fatalf("on the beta (beta %v): %+v %v", beta, st, err)
		}
	}
	r.publish("v1.3.0")
	for _, beta = range []bool{false, true} {
		if st, err := u.Check(ctx); err != nil || st.Available == beta || beta && st.Latest != betaA || !beta && st.Latest != "v1.3.0" {
			t.Fatalf("its release out (beta %v): %+v %v", beta, st, err)
		}
	}
	// A manifest naming a beta: offered with the switch on alone.
	src := &source{binary: script("1.4.0-beta+gccccccc")}
	msrv := serve(t, src)
	src.manifest = Manifest{Version: "1.4.0-beta+gccccccc", URL: msrv.URL + "/iridium", SHA256: sum(src.binary)}
	m := New(Options{Source: msrv.URL + "/latest.json", Current: "1.3.0", Exe: exe, Beta: func() bool { return beta }})
	for _, beta = range []bool{false, true} {
		if st, err := m.Check(ctx); err != nil || st.Available != beta {
			t.Fatalf("manifest beta (beta %v): %+v %v", beta, st, err)
		}
	}
}

// Auto (kumo, 2026-12-09): on, a beta is downloaded and put in place once no one has been at work
// for AutoIdle, on trial; never a release, nor a beta that migrates the database; off, a beta
// downloaded goes.
func TestAuto(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "iridium")
	os.WriteFile(exe, []byte("old"), 0o755)
	r := newReleases(t, "v1.2.0", "v1.2.1", betaA, betaB)
	r.publish("v1.2.0")
	r.publish("v1.2.1")
	r.schema[betaB] = 8
	beta, restarts := true, 0
	u := New(Options{Source: "github:o/r", GitHubAPI: r.srv.URL, Current: "v1.2.0", Exe: exe, Beta: func() bool { return beta },
		Restart: func() error { restarts++; return nil }, Schema: 7, Logf: t.Logf})
	ctx := context.Background()
	busy := func() time.Duration { return time.Minute }
	idle := func() time.Duration { return time.Hour }
	staged := func() []string { l, _ := filepath.Glob(filepath.Join(dir, staging+"*")); return l }
	// A release only: neither downloaded nor installed.
	u.autoStep(ctx, idle)
	if restarts != 0 || len(staged()) != 0 {
		t.Fatalf("a release installed by itself: %d %v", restarts, staged())
	}
	// A beta that migrates the database: offered, neither downloaded nor installed.
	r.publish(betaB)
	u.looked = time.Time{}
	u.autoStep(ctx, idle)
	if st := u.State(); restarts != 0 || len(staged()) != 0 || !st.Available || st.Latest != betaB {
		t.Fatalf("a beta that migrates: %d %v %+v", restarts, staged(), st)
	}
	// A beta: downloaded, waiting while someone is at work.
	r.publish(betaA)
	u.looked = time.Time{}
	u.looked = time.Time{}
	u.autoStep(ctx, busy)
	if restarts != 0 || len(staged()) != 1 || u.auto == nil {
		t.Fatalf("downloaded: %d %v", restarts, staged())
	}
	// Not looked again before AutoEvery.
	if u.autoStep(ctx, busy); len(staged()) != 1 {
		t.Fatalf("again: %v", staged())
	}
	// Off: dropped, nothing installed.
	beta = false
	u.autoStep(ctx, idle)
	if restarts != 0 || len(staged()) != 0 || u.auto != nil {
		t.Fatalf("off: %d %v", restarts, staged())
	}
	if st := u.State(); st.Available {
		t.Fatalf("off, still offered: %+v", st)
	}
	// On again, no one at work: in place, on trial.
	beta = true
	u.autoStep(ctx, idle)
	if restarts != 1 {
		t.Fatalf("not installed: %d", restarts)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(script(betaA)) {
		t.Fatalf("not replaced: %q", b)
	}
	var tr trial
	if err := readJSON(trialPath(exe), &tr); err != nil || tr.Version != betaA || tr.From != "v1.2.0" {
		t.Fatalf("trial %+v %v", tr, err)
	}
}

// A beta on trial that does not stay up is put back with the binary before it and refused for good;
// one that does is kept.
func TestTrial(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "iridium")
	os.WriteFile(exe, []byte("before"), 0o755)
	if err := keepPrev(exe); err != nil {
		t.Fatal(err)
	}
	os.Remove(exe)
	os.WriteFile(exe, []byte("beta"), 0o755)
	writeJSON(trialPath(exe), trial{Version: betaA, From: "v1.2.0", At: time.Now()})
	for i := 1; i < trialStarts; i++ {
		if StartTrial(exe, betaA, t.Logf) {
			t.Fatalf("put back at start %d", i)
		}
	}
	if !StartTrial(exe, betaA, t.Logf) {
		t.Fatal("not put back")
	}
	if b, _ := os.ReadFile(exe); string(b) != "before" {
		t.Fatalf("binary %q", b)
	}
	if !slices.Contains(Refused(exe), betaA) {
		t.Fatalf("refused %v", Refused(exe))
	}
	if _, err := os.Stat(trialPath(exe)); err == nil {
		t.Fatal("trial left")
	}
	// The binary before starts: nothing to do.
	if StartTrial(exe, "v1.2.0", t.Logf) {
		t.Fatal("again")
	}
	// A refused beta is not downloaded by itself again.
	r := newReleases(t, "v1.2.0", betaA)
	r.publish("v1.2.0")
	r.publish(betaA)
	u := New(Options{Source: "github:o/r", GitHubAPI: r.srv.URL, Current: "v1.2.0", Exe: exe, Beta: func() bool { return true }, Schema: 7, Logf: t.Logf})
	if u.autoFetch(context.Background()); u.auto != nil {
		t.Fatal("a refused beta downloaded")
	}
	// One that stays up: kept, its trial gone.
	writeJSON(trialPath(exe), trial{Version: betaB, From: "v1.2.0", At: time.Now()})
	if StartTrial(exe, betaB, t.Logf) {
		t.Fatal("put back at its first start")
	}
	PassTrial(exe, betaB)
	if _, err := os.Stat(trialPath(exe)); err == nil {
		t.Fatal("trial left once passed")
	}
}

// The desktop app's beta, downloaded, put in place at its next launch; with the switch off, gone.
func TestNextLaunch(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "iridium")
	os.WriteFile(exe, []byte("old"), 0o755)
	r := newReleases(t, "v1.2.0", betaA)
	r.publish("v1.2.0")
	r.publish(betaA)
	beta := true
	u := New(Options{Source: "github:o/r", GitHubAPI: r.srv.URL, Current: "v1.2.0", Exe: exe, Beta: func() bool { return beta }, Schema: 7, Logf: t.Logf})
	ctx := context.Background()
	if v, err := u.Prepare(ctx); err != nil || v != betaA {
		t.Fatalf("prepare %q %v", v, err)
	}
	if err := u.MarkNext(); err != nil {
		t.Fatal(err)
	}
	if v, err := InstallNext(exe, "v1.2.0"); err != nil || v != betaA {
		t.Fatalf("at launch: %q %v", v, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(script(betaA)) {
		t.Fatalf("not replaced: %q", b)
	}
	if v, _ := InstallNext(exe, betaA); v != "" {
		t.Fatalf("twice: %s", v)
	}
	// A different running build has not checked this staged beta against its own schema.
	if _, err := u.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if err := u.MarkNext(); err != nil {
		t.Fatal(err)
	}
	if v, err := InstallNext(exe, "v1.4.0"); err != nil || v != "" {
		t.Fatalf("changed build: %s, %v", v, err)
	}
	// Off: the beta kept for the next launch goes.
	os.WriteFile(exe, []byte("old"), 0o755)
	if _, err := u.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	u.MarkNext()
	beta = false
	u.Discard()
	if l, _ := filepath.Glob(filepath.Join(dir, staging+"*")); len(l) != 0 {
		t.Fatalf("left %v", l)
	}
	if v, _ := InstallNext(exe, "v1.2.0"); v != "" {
		t.Fatalf("installed with the switch off: %s", v)
	}
}

// Interleaved channels: stable notes are bounded by the beta's stable base;
// beta notes end before the installed commit even when this is a stable build.
func TestReleaseHistory(t *testing.T) {
	r := newReleases(t)
	// A stable backport is newer by publication date than an intermediate release on page two.
	r.publish("v1.1.0")
	for i := range 50 {
		r.publish(fmt.Sprintf("nightly-%d", i))
	}
	for _, tag := range []string{"v1.0.0", betaA, betaB, "v1.2.0"} {
		r.publish(tag)
	}
	opts := Options{Source: "github:o/r", GitHubAPI: r.srv.URL, Current: betaA, Base: "v1.0.0"}
	st, err := New(opts).Check(t.Context())
	if err != nil || st.Latest != "v1.2.0" || st.Notes != "# v1.2.0\n\nnotes v1.2.0\n\n# v1.1.0\n\nnotes v1.1.0" {
		t.Fatalf("stable chain: %+v %v", st, err)
	}
	blocked := New(Options{Source: opts.Source, GitHubAPI: opts.GitHubAPI, Current: betaA, Base: "v1.2.0"})
	if _, err := blocked.Apply(t.Context(), true); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("forced downgrade to stable base: %v", err)
	}
	opts.Beta = func() bool { return true }
	opts.Current, opts.Commit = "v1.2.0", "aaaaaaa0"
	st, err = New(opts).Check(t.Context())
	if err != nil || st.Latest != betaB || st.Notes != "# "+betaB+"\n\nnotes "+betaB {
		t.Fatalf("beta chain: %+v %v", st, err)
	}
	// A stable release date is no boundary on the beta chain.
	opts.Commit = "ddddddd"
	st, err = New(opts).Check(t.Context())
	if err != nil || !strings.Contains(st.Notes, betaA) || !strings.Contains(st.Notes, betaB) {
		t.Fatalf("unmatched stable commit: %+v %v", st, err)
	}
	opts.Commit = "bbbbbbb0"
	st, err = New(opts).Check(t.Context())
	if err != nil || st.Available || st.Notes != "" {
		t.Fatalf("same build: %+v %v", st, err)
	}

	opts.Current, opts.Commit = "b.ccccccc", "ccccccc"
	for i := range 12 {
		r.publish(fmt.Sprintf("b.%07x", i))
	}
	st, err = New(opts).Check(t.Context())
	if err != nil || !st.Available || strings.Count(st.Notes, "# b.") != 10 || !strings.HasPrefix(st.Notes, "# b.000000b") || strings.Contains(st.Notes, "b.0000001") || !strings.Contains(st.Notes, "Only the 10") {
		t.Fatalf("pruned chain: %+v %v", st, err)
	}
}
