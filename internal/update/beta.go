package update

// Betas installed by themselves (kumo, 2026-12-09): the one exception to updates only when asked.
// With Beta 更新 on, Auto looks every AutoEvery, downloads a newer beta in the background and puts it
// in place once no person has used the web page or the app for AutoIdle (the restart is an update's:
// the holders keep the agents running). Never one that touches the database: a beta whose schema
// (its notes', Manifest.Schema) is not this binary's (Options.Schema), or not told, is only offered,
// for a person to install; nor a stable release. The beta is on trial (exe.trial) till it has run
// TrialFor: a binary that does not get that far twice is put back with the binary before it (the
// binary alone: the database is the same), and the beta is refused (exe.refused) for good. Turned
// off, the switch stops all of it at once and drops a beta downloaded (Discard).
//
// 同步更新 (kumo, 2026-12-11; docs/link.md "同步更新"): Auto installs the newest of the releases the
// Iridiums this one updates with run (Options.Follow, their hellos'), beta or not, with Beta 更新
// off too, the same way: looked for as soon as one changes, from this one's own source (its GitHub
// releases, by its tag), never from those Iridiums; only one published after this binary's own (a
// build from source, not published, follows nothing), never one that touches the database.
//
// The desktop app downloads a beta as it does a release (Prepare) and keeps it for its next launch
// (MarkNext, InstallNext).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/version"
)

var (
	AutoEvery = 10 * time.Minute // how often Auto looks for a beta
	AutoIdle  = 5 * time.Minute  // how long no person has done anything before one is installed
	TrialFor  = 2 * time.Minute  // how long a beta installed by itself runs before it is kept
	autoTick  = time.Minute
	// trialStarts: the start that finds the beta has not run TrialFor this many times puts the
	// binary before back.
	trialStarts = 3
)

// Auto installs betas by itself while Beta is on, till ctx ends; idle is how long since a person
// last did anything on the web page or in the app.
func (u *Updater) Auto(ctx context.Context, idle func() time.Duration) {
	for {
		u.autoStep(ctx, idle)
		select {
		case <-ctx.Done():
			return
		case <-time.After(autoTick):
		}
	}
}

// autoStep is one turn of Auto: off (neither Beta 更新 nor 同步更新), drop what is downloaded; on,
// look when it is time or the release followed changed, download a newer beta or the release
// followed, and put one downloaded in place when no one is at work.
func (u *Updater) autoStep(ctx context.Context, idle func() time.Duration) {
	if u.o.Source == "" {
		return
	}
	follow := u.follow()
	if !u.beta() && len(follow) == 0 {
		u.Discard()
		return
	}
	u.mu.Lock()
	due := time.Since(u.looked) >= AutoEvery || strings.Join(follow, " ") != u.followed
	u.mu.Unlock()
	if due {
		u.autoFetch(ctx, follow)
	}
	u.mu.Lock()
	ready := u.auto != nil
	u.mu.Unlock()
	if ready && idle() >= AutoIdle {
		u.autoInstall(ctx)
	}
}

// autoFetch downloads the newest of the releases followed (follow) where it is newer than this
// binary, else a beta (as Check with Beta on) newer, one never put back.
func (u *Updater) autoFetch(ctx context.Context, follow []string) {
	if !u.applying.TryLock() {
		return
	}
	defer u.applying.Unlock()
	u.mu.Lock()
	u.looked, u.followed = time.Now(), strings.Join(follow, " ")
	u.mu.Unlock()
	m, ok := u.followRelease(ctx, follow)
	if !ok {
		if !u.beta() {
			return
		}
		if _, err := u.check(ctx, true); err != nil {
			return
		}
		u.mu.Lock()
		m = *u.latest
		u.mu.Unlock()
		if !version.IsBeta(m.Version) || !u.offers(m.Version, true) {
			return
		}
	}
	exe, err := u.exe()
	if err != nil || slices.Contains(Refused(exe), m.Version) {
		return
	}
	if m.Schema == 0 || m.Schema != u.o.Schema {
		u.o.Logf("update: %s migrates the database (schema %d, here %d): offered, not installed by itself", m.Version, m.Schema, u.o.Schema)
		return
	}
	if _, err := u.stage(ctx, m); err != nil {
		return
	}
	if !u.beta() && len(u.follow()) == 0 { // turned off meanwhile
		u.discard()
		return
	}
	u.mu.Lock()
	u.auto = &m
	u.mu.Unlock()
	u.o.Logf("update: %s downloaded, installed once no one is at work", m.Version)
}

// follow is the releases followed (Options.Follow).
func (u *Updater) follow() []string {
	if u.o.Follow == nil {
		return nil
	}
	return u.o.Follow()
}

// followRelease is the newest of vs, the releases followed, as a manifest, where it is one to
// install over this binary: published on the source's GitHub after this one's own, this one's
// published too (a build from source follows nothing). None of them: false.
func (u *Updater) followRelease(ctx context.Context, vs []string) (Manifest, bool) {
	repo, ok := GitHubRepo(u.o.Source)
	if len(vs) == 0 || !ok {
		return Manifest{}, false
	}
	api := strings.TrimSuffix(u.o.GitHubAPI, "/") + "/repos/" + repo + "/releases/tags/"
	var own release
	if err := u.getJSON(ctx, api+url.PathEscape(u.o.Current), "application/vnd.github+json", &own); err != nil {
		return Manifest{}, false
	}
	rs := []release{own}
	var newest *release
	for _, v := range vs {
		if sameTag(v, u.o.Current) {
			continue
		}
		var it release
		if err := u.getJSON(ctx, api+url.PathEscape(v), "application/vnd.github+json", &it); err != nil || it.At <= own.At {
			continue
		}
		rs = append(rs, it)
		if newest == nil || it.At > newest.At {
			newest = &rs[len(rs)-1]
		}
	}
	if newest == nil {
		return Manifest{}, false
	}
	it := *newest
	m, err := u.fromRelease(ctx, repo, it)
	if err != nil {
		return Manifest{}, false
	}
	m.Patches, m.Base = u.patches(ctx, repo, rs, it, m.Platforms[runtime.GOOS+"-"+runtime.GOARCH].Size)
	u.o.Logf("update: following %s", it.Tag)
	return m, true
}

// autoInstall puts the beta downloaded in place, on trial, and restarts.
func (u *Updater) autoInstall(ctx context.Context) {
	if !u.applying.TryLock() {
		return
	}
	defer u.applying.Unlock()
	u.mu.Lock()
	m := u.auto
	u.mu.Unlock()
	if m == nil || !u.beta() && len(u.follow()) == 0 {
		return
	}
	at := time.Now()
	t := trial{Version: m.Version, From: u.o.Current, At: at}
	u.o.Logf("update: installing beta %s by itself", m.Version)
	if _, err := u.install(ctx, *m, func(exe string) error { return writeJSON(trialPath(exe), t) }); err != nil {
		if exe, err := u.exe(); err == nil {
			os.Remove(trialPath(exe))
		}
		u.mu.Lock()
		u.auto = nil
		u.mu.Unlock()
	}
}

// Discard drops a beta downloaded and not yet in place, and the desktop app's kept for its next
// launch: Beta 更新 turned off. One being put in place now is too far along.
func (u *Updater) Discard() {
	if !u.applying.TryLock() {
		return
	}
	defer u.applying.Unlock()
	u.discard()
}

func (u *Updater) discard() {
	u.mu.Lock()
	p, v := u.staged, u.stagedV
	if version.IsBeta(v) {
		u.staged, u.stagedV = "", ""
	} else {
		p = ""
	}
	u.auto = nil
	u.looked = time.Time{}
	u.mu.Unlock()
	if p != "" {
		os.Remove(p)
		u.o.Logf("update: beta %s downloaded, dropped (Beta 更新 off)", v)
	}
	if exe, err := u.exe(); err == nil {
		if n, err := readNext(exe); err == nil && version.IsBeta(n.Version) {
			os.Remove(n.Path)
			os.Remove(nextPath(exe))
		}
	}
	u.set(func(s *api.UpdateState) {
		if s.Available && version.IsBeta(s.Latest) {
			s.Available = false
		}
	})
}

// trial is a beta put in place by itself, till it has run TrialFor.
type trial struct {
	Version string    `json:"version"`
	From    string    `json:"from"`
	At      time.Time `json:"at"`
	Starts  int       `json:"starts"`
}

func trialPath(exe string) string   { return exe + ".trial" }
func refusedPath(exe string) string { return exe + ".refused" }

// StartTrial is the daemon's first step: running a beta on trial, it counts this start; the
// trialStarts-th puts the binary before back, refuses the beta and says true: the caller restarts
// into it.
func StartTrial(exe, current string, logf func(string, ...any)) bool {
	var t trial
	if err := readJSON(trialPath(exe), &t); err != nil {
		return false
	}
	if t.Version != current {
		os.Remove(trialPath(exe))
		return false
	}
	t.Starts++
	if t.Starts < trialStarts {
		writeJSON(trialPath(exe), t)
		return false
	}
	logf("update: beta %s did not stay up (%d starts); back to %s", t.Version, t.Starts-1, t.From)
	if err := rollBack(exe); err != nil {
		logf("update: putting %s back: %v", t.From, err)
		writeJSON(trialPath(exe), t)
		return false
	}
	refuse(exe, t.Version)
	os.Remove(trialPath(exe))
	return true
}

// PassTrial keeps the beta on trial: it has run TrialFor.
func PassTrial(exe, current string) {
	var t trial
	if readJSON(trialPath(exe), &t) == nil && t.Version == current {
		os.Remove(trialPath(exe))
	}
}

// rollBack puts the binary before (Prev) back in place. The database is as it was: a beta that
// migrates it is never installed by itself.
func rollBack(exe string) error {
	tmp := exe + ".back"
	os.Remove(tmp)
	if err := copyFile(Prev(exe), tmp); err != nil {
		return err
	}
	if err := replace(tmp, exe); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Refused are the betas put back after their trial, never installed by themselves again.
func Refused(exe string) []string {
	b, _ := os.ReadFile(refusedPath(exe))
	return strings.Fields(string(b))
}

func refuse(exe, v string) {
	if slices.Contains(Refused(exe), v) {
		return
	}
	f, err := os.OpenFile(refusedPath(exe), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		fmt.Fprintln(f, v)
		f.Close()
	}
}

// next is the desktop app's beta downloaded, put in place at its next launch.
type next struct {
	From    string `json:"from"` // the version that kept it (checked its schema against its own)
	Version string `json:"version"`
	Path    string `json:"path"`
}

func nextPath(exe string) string { return exe + ".next" }

func readNext(exe string) (next, error) {
	var n next
	err := readJSON(nextPath(exe), &n)
	return n, err
}

// MarkNext keeps the beta Prepare downloaded for the next launch (the desktop app's); a release
// is not, nor a beta that migrates the database (as Auto): they wait for a restart asked for.
func (u *Updater) MarkNext() error {
	u.mu.Lock()
	p, v := u.staged, u.stagedV
	schema := 0
	if u.latest != nil && u.latest.Version == v {
		schema = u.latest.Schema
	}
	u.mu.Unlock()
	if p == "" || !version.IsBeta(v) || schema == 0 || schema != u.o.Schema {
		return nil
	}
	exe, err := u.exe()
	if err != nil {
		return err
	}
	return writeJSON(nextPath(exe), next{From: u.o.Current, Version: v, Path: p})
}

// InstallNext puts the beta kept for this launch in place, saying which ("" none): the caller
// starts again on it. One kept by another version than current (the binary replaced meanwhile),
// of current's commit, refused, or gone is dropped.
func InstallNext(exe, current string) (string, error) {
	n, err := readNext(exe)
	if err != nil {
		return "", nil
	}
	os.Remove(nextPath(exe))
	if _, err := os.Stat(n.Path); err != nil || filepath.Dir(n.Path) != filepath.Dir(exe) {
		return "", nil
	}
	u := New(Options{Current: current, Exe: exe})
	if n.From != current || !version.IsBeta(n.Version) || !u.offers(n.Version, true) || slices.Contains(Refused(exe), n.Version) {
		os.Remove(n.Path)
		return "", nil
	}
	if err := keepPrev(exe); err != nil {
		return "", err
	}
	if err := replace(n.Path, exe); err != nil {
		return "", err
	}
	_ = resign(exe, n.Version) // as Apply: the binary is in place either way
	return n.Version, nil
}

// OwnExe is this program's binary, links resolved.
func OwnExe() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	return exe, err
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
