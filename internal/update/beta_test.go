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
	"strings"
	"sync"
	"testing"
	"time"
)

// releases serves a GitHub repository's releases: each published at its place in the list, a beta
// built on the release published last before it.
type releases struct {
	mu       sync.Mutex
	srv      *httptest.Server
	stable   string   // releases/latest
	list     []string // every release, betas among them, oldest first
	archives map[string][]byte
	schema   map[string]int    // the schema a release's notes say (none: 7)
	base     map[string]string // the release a beta was built on
}

func newReleases(t *testing.T, versions ...string) *releases {
	r := &releases{archives: map[string][]byte{}, schema: map[string]int{}, base: map[string]string{}}
	for _, v := range versions {
		r.archives[v] = tarGz(t, "iridium", script(v))
	}
	name := "iridium-" + platform() + ".tar.gz"
	rel := func(i int, v string) string {
		schema, ok := r.schema[v]
		if !ok {
			schema = 7
		}
		return fmt.Sprintf(`{"tag_name":%q,"prerelease":%v,"published_at":%q,"body":"notes %s\n<!-- iridium:assets -->\n<!-- iridium:schema %d -->\n<!-- iridium:base %s -->","assets":[{"name":%q,"browser_download_url":"%s/dl/%s/%s","size":%d,"digest":"sha256:%s"}]}`,
			v, !Stable(v), time.Unix(int64(i+1), 0).UTC().Format(time.RFC3339), v, schema, r.base[v], name, r.srv.URL, v, name, len(r.archives[v]), sum(r.archives[v]))
	}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch {
		case q.URL.Path == "/repos/o/r/releases/latest":
			fmt.Fprint(w, rel(slices.Index(r.list, r.stable), r.stable))
		case q.URL.Path == "/repos/o/r/releases":
			// GitHub's order, the newest made first.
			var out []string
			for i := len(r.list) - 1; i >= 0; i-- {
				out = append(out, rel(i, r.list[i]))
			}
			fmt.Fprint(w, "["+strings.Join(out, ",")+"]")
		case strings.HasPrefix(q.URL.Path, "/repos/o/r/releases/tags/"):
			v := strings.TrimPrefix(q.URL.Path, "/repos/o/r/releases/tags/")
			if i := slices.Index(r.list, v); i >= 0 {
				fmt.Fprint(w, rel(i, v))
			} else {
				http.NotFound(w, q)
			}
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
	r.base[v] = r.stable
	if Stable(v) {
		r.stable, r.base[v] = v, v
	}
}

const (
	betaA = "b.aaaaaaa"
	betaB = "b.bbbbbbb"
)

// Beta 更新 (kumo, 2026-12-09): off, every look is at stable releases alone; on, betas too, the newest
// by publish time. A release past a beta's is offered over it either way; on a release, the betas
// before it are not.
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
	// On the beta: nothing newer either way till the next release is out, then it either way.
	u = New(opts(betaA))
	for _, beta = range []bool{false, true} {
		if st, err := u.Check(ctx); err != nil || st.Available {
			t.Fatalf("on the beta (beta %v): %+v %v", beta, st, err)
		}
	}
	r.publish("v1.3.0")
	for _, beta = range []bool{false, true} {
		if st, err := u.Check(ctx); err != nil || !st.Available || st.Latest != "v1.3.0" {
			t.Fatalf("the next release out (beta %v): %+v %v", beta, st, err)
		}
	}
	// The switch on, a release is installed by hand.
	if st, err := u.Apply(ctx, false); err != nil || st.Phase != "restarting" || restarts != 2 {
		t.Fatalf("the release, by hand: %+v %v", st, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(script("v1.3.0")) {
		t.Fatalf("not replaced: %q", b)
	}
	// On that release: the betas before it are not offered.
	u = New(Options{Source: "github:o/r", GitHubAPI: r.srv.URL, Current: "v1.3.0", Base: "v1.3.0", Beta: func() bool { return true }})
	if st, err := u.Check(ctx); err != nil || st.Available || st.Latest != "" {
		t.Fatalf("the betas before the release: %+v %v", st, err)
	}
	if _, err := u.Apply(ctx, true); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("forced, no beta: %v", err)
	}
	// A manifest naming a beta: offered with the switch on alone.
	src := &source{binary: script("b.ccccccc")}
	msrv := serve(t, src)
	src.manifest = Manifest{Version: "b.ccccccc", URL: msrv.URL + "/iridium", SHA256: sum(src.binary)}
	m := New(Options{Source: msrv.URL + "/latest.json", Current: "1.3.0", Exe: exe, Beta: func() bool { return beta }})
	for _, beta = range []bool{false, true} {
		if st, err := m.Check(ctx); err != nil || st.Available != beta {
			t.Fatalf("manifest beta (beta %v): %+v %v", beta, st, err)
		}
	}
}

// A release past a running beta's, the switch on, no beta since (the tag pushed with main builds
// none): offered, installed by hand alone; then a beta built on it is the one.
func TestReleaseOverBeta(t *testing.T) {
	const betaX, betaY = "b.1111111", "b.2222222"
	dir := t.TempDir()
	exe := filepath.Join(dir, "iridium")
	os.WriteFile(exe, []byte("b.X"), 0o755)
	r := newReleases(t, "v0.2.126", betaX, "v0.2.127", betaY)
	r.publish("v0.2.126")
	r.publish(betaX)
	restarts := 0
	u := New(Options{Source: "github:o/r", GitHubAPI: r.srv.URL, Current: betaX, Base: "v0.2.126", Exe: exe, Beta: func() bool { return true },
		Schema: 7, Restart: func() error { restarts++; return nil }, Logf: t.Logf})
	ctx := context.Background()
	idle := func() time.Duration { return time.Hour }
	r.publish("v0.2.127")
	if st, err := u.Check(ctx); err != nil || !st.Available || st.Latest != "v0.2.127" || st.Notes != "# v0.2.127\n\nnotes v0.2.127" {
		t.Fatalf("the release: %+v %v", st, err)
	}
	u.looked = time.Time{}
	u.autoStep(ctx, idle)
	if b, _ := os.ReadFile(exe); restarts != 0 || u.auto != nil || string(b) != "b.X" {
		t.Fatalf("the release installed by itself: %d %q", restarts, b)
	}
	r.publish(betaY)
	u.looked = time.Time{}
	u.autoStep(ctx, idle)
	if b, _ := os.ReadFile(exe); restarts != 1 || string(b) != string(script(betaY)) || u.State().Latest != betaY {
		t.Fatalf("the beta built on it: %d %q %+v", restarts, b, u.State())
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
// 同步更新: the newest of the releases the Iridiums this one updates with run is installed by
// itself, Beta 更新 off, a beta too, once it was published after this binary's own; one published
// before it, one not published (a build from source there) and one that migrates the database are
// not, nor anything over a build from source here.
func TestFollow(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "iridium")
	os.WriteFile(exe, []byte("old"), 0o755)
	r := newReleases(t, "v1.2.0", "v1.2.1", betaA, betaB, "b.ccccccc")
	r.publish("v1.2.0")
	r.publish(betaB)
	r.publish("v1.2.1")
	var follow []string
	restarts := 0
	opts := func(current string) Options {
		return Options{Source: "github:o/r", GitHubAPI: r.srv.URL, Current: current, Exe: exe, Follow: func() []string { return follow },
			Restart: func() error { restarts++; return nil }, Schema: 7, Logf: t.Logf}
	}
	u := New(opts("v1.2.1"))
	ctx := context.Background()
	idle := func() time.Duration { return time.Hour }
	for _, follow = range [][]string{{betaB}, {"v1.2.2-dev.3+gabc1234"}} {
		if u.autoStep(ctx, idle); restarts != 0 || u.auto != nil {
			t.Fatalf("followed %s: %d", follow, restarts)
		}
	}
	r.publish("b.ccccccc")
	r.publish(betaA)
	r.schema[betaA] = 8
	follow = []string{betaA}
	if u.autoStep(ctx, idle); restarts != 0 || u.auto != nil {
		t.Fatalf("followed one that migrates: %d", restarts)
	}
	r.schema[betaA] = 7
	dev := New(opts("v1.2.1-dev.3+gabc1234"))
	if dev.autoStep(ctx, idle); restarts != 0 || dev.auto != nil {
		t.Fatalf("a build from source followed: %d", restarts)
	}
	follow = []string{"b.ccccccc", betaB, betaA, "v1.2.1"} // the newest: betaA, published after c
	if u.autoStep(ctx, idle); restarts != 1 {
		t.Fatalf("not followed: %d", restarts)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(script(betaA)) {
		t.Fatalf("not replaced: %q", b)
	}
}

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
	if u.autoFetch(context.Background(), nil); u.auto != nil {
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

// An update's notes: each version past this binary, newest first, down to the beta of its commit,
// 10 at most. Off, from a beta: the releases past the one it was built on; on, betas too.
func TestReleaseNotes(t *testing.T) {
	r := newReleases(t)
	for _, v := range []string{"v1.0.0", "b.0000001", "v1.1.0", betaA, betaB, "v1.2.0"} {
		r.publish(v)
	}
	notes := func(vs ...string) string {
		var l []string
		for _, v := range vs {
			l = append(l, "# "+v+"\n\nnotes "+v)
		}
		return strings.Join(l, "\n\n")
	}
	check := func(o Options, latest, want string) {
		t.Helper()
		o.Source, o.GitHubAPI = "github:o/r", r.srv.URL
		if st, err := New(o).Check(t.Context()); err != nil || st.Latest != latest || st.Notes != want {
			t.Errorf("%+v: %+v %v", o, st, err)
		}
	}
	check(Options{Current: "b.0000001", Base: "v1.0.0"}, "v1.2.0", notes("v1.2.0", "v1.1.0"))
	on := func() bool { return true }
	check(Options{Current: "v1.1.0", Beta: on}, "v1.2.0", notes("v1.2.0", betaB, betaA))
	check(Options{Current: betaA, Base: "v1.1.0", Beta: on}, "v1.2.0", notes("v1.2.0", betaB))
	var kept []string
	for i := range 12 {
		v := fmt.Sprintf("b.%07x", i+16)
		r.publish(v)
		kept = append([]string{v}, kept...)
	}
	check(Options{Current: betaB, Base: "v1.1.0", Beta: on}, kept[0], notes(kept[:10]...)+"\n\n## zh\n\n仅列最近 10 版\n\n## en\n\nThe latest 10 only")
}
