// Package update looks for a newer Iridium and installs it (plan "更新"), only when asked (kumo,
// 2026-11-26: nothing on a timer, nothing downloaded ahead; betas with Beta 更新 on excepted, kumo
// 2026-12-09, beta.go): Check reads the latest release from
// the configured source (the settings page asks as it opens); Apply downloads the new binary,
// checks it against its sha256, runs it once, puts it in place of the running one and restarts
// the service. Holders run in their own units, so hosted agents keep running.
//
// A source is a GitHub repository ("github:owner/repo", or https://github.com/owner/repo), whose
// latest release has an asset iridium-<GOOS>-<GOARCH>.tar.gz (the binary named iridium inside) or
// iridium-<GOOS>-<GOARCH>; its sha256 is the asset's digest, else the line for it in the release's
// SHA256SUMS. Any other URL answers a manifest, JSON:
//
//	{"version": "1.2.0", "notes": "…", "url": "https://…/iridium-linux-amd64", "sha256": "<hex>",
//	 "platforms": {"linux-arm64": {"url": "…", "sha256": "…"}}}
//
// A platforms entry for this GOOS-GOARCH wins over the top-level url and sha256.
//
// Betas (kumo, 2026-12-09, named as in #161): each push to main is published as a GitHub
// prerelease named for its commit, b.1a2b3c4 (version.IsBeta), its notes saying the release it was
// built on (<!-- iridium:base vX.Y.Z -->). Every binary has a release, itself or the one it was
// built on (Options.Base). With the switch Beta 更新 off (Options.Beta; config update.beta, off by
// default) a release newer than that is offered (GitHub's latest). On, the newest by publish time
// of those releases and the betas built on that release or a later one: a release supersedes the
// betas before it, a beta the release it was built on. A beta is offered when it is another
// commit than this binary's; one installs by itself (beta.go), a release only by hand. An update's
// notes are those of each of them past this binary, newest first (releaseNotes).
package update

import (
	"archive/tar"
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/version"
)

// DefaultSource is where a build looks when the config names none.
const DefaultSource = "github:kumoSleeping/Iridium"

// NotesEnd ends what a release's notes say to the settings page; after it (the sizes) is for
// the release page only (scripts/release.sh).
const NotesEnd = "<!-- iridium:assets -->"

// MaxBinary bounds a download.
const MaxBinary = 512 << 20

// staging names a downloaded binary waiting in the executable's directory.
const staging = ".iridium-update-"

type Manifest struct {
	Version   string           `json:"version"`
	Notes     string           `json:"notes,omitempty"`
	URL       string           `json:"url,omitempty"`
	SHA256    string           `json:"sha256,omitempty"`
	AppSizes  map[string]int64 `json:"appSizes,omitempty"`
	Size      int64            `json:"size,omitempty"`
	Platforms map[string]Asset `json:"platforms,omitempty"`
	// Schema is the database schema version the release migrates to (store.Schema), 0 unknown:
	// a GitHub release says it in its notes (<!-- iridium:schema N -->, scripts/release.sh).
	Schema int `json:"schema,omitempty"`
	// Patches: the way to it from this binary by patches (patch.go), in order; none, its archive
	// alone. Base: the sha256 this binary is to have for the first. A GitHub release's alone.
	Patches []Patch `json:"-"`
	Base    string  `json:"-"`
}

type Asset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size,omitempty"`
	// API: a GitHub release asset's API URL, the same bytes by another way (Accept:
	// application/octet-stream), tried when URL keeps failing: github.com's release downloads
	// answered 504 for days while the API served (2026-11-08).
	API string `json:"-"`
}

// Asset is the binary for this platform.
func (m Manifest) Asset() (Asset, error) {
	a, ok := m.Platforms[runtime.GOOS+"-"+runtime.GOARCH]
	if !ok {
		a = Asset{URL: m.URL, SHA256: m.SHA256, Size: m.Size}
	}
	if a.URL == "" {
		return a, fmt.Errorf("version %s has no binary for %s-%s", m.Version, runtime.GOOS, runtime.GOARCH)
	}
	if b, err := hex.DecodeString(a.SHA256); err != nil || len(b) != sha256.Size {
		return a, fmt.Errorf("version %s: no sha256 to check its binary against", m.Version)
	}
	return a, nil
}

type Options struct {
	Source  string // a GitHub repository or a manifest's URL; "" looks for nothing
	Current string // this binary's version
	// Commit is this binary's commit, "": version.Commit, else the one in Current's build metadata (a
	// build from source). Base is its release: Current when it is one, else the one it was built on
	// ("": version.Base; none for a build from source).
	Commit, Base string
	// Exe is the binary to replace; "" is this process's own (links resolved).
	Exe string
	// Restart runs once the new binary is in place: it restarts the service (or this process).
	Restart func() error
	// Publish gets every new state (the hub's "update").
	Publish func(api.UpdateState)
	Client  *http.Client
	// Beta says whether the beta channel is selected (the switch Beta 更新), asked at each look; nil: no.
	Beta func() bool
	// Follow is the release targets and running releases of the Iridiums this one updates with
	// (同步更新), asked at each look; none or nil: none (Auto).
	Follow func() []string
	// Schema is this binary's database schema version (store.Schema): a beta of another is never
	// installed by itself (Auto), only offered; 0: none is.
	Schema int
	// GitHubAPI is the API's base; "" is https://api.github.com.
	GitHubAPI string
	// GitHubWeb is GitHub's web base for rate-limit fallback; "" defaults to https://github.com
	// when GitHubAPI is defaulted (disabled when GitHubAPI is overridden in tests unless set).
	GitHubWeb string
	// GitHubTokens returns non-guest GitHub tokens in priority order for GitHubAPI requests;
	// never logged or sent to non-GitHubAPI hosts.
	GitHubTokens func() []string
	Logf         func(string, ...any)
}

type Updater struct {
	o Options

	applying  sync.Mutex // one Apply at a time
	mu        sync.Mutex
	st        api.UpdateState
	latest    *Manifest
	staged    string // the path of a downloaded version not yet in place, "" for none
	stagedV   string
	auto      *Manifest             // what Auto downloaded, to install once no one is at work
	autoNow   bool                  // auto is a release followed (同步更新): installed at once
	poke      chan struct{}         // Poke: Auto looks now
	looked    time.Time             // when Auto last looked
	followed  string                // the releases followed (Options.Follow) as Auto last looked, joined
	etagCache map[string]cachedJSON // URL -> last ETag + raw JSON body
	tokenCool map[[32]byte]time.Time
	now       func() time.Time
}

func New(o Options) *Updater {
	o.Commit = cmp.Or(o.Commit, version.Commit, version.TagCommit(o.Current))
	o.Base = cmp.Or(o.Base, version.Base)
	if version.IsRelease(o.Current) {
		o.Base = o.Current
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 10 * time.Minute}
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Publish == nil {
		o.Publish = func(api.UpdateState) {}
	}
	if o.GitHubAPI == "" {
		o.GitHubAPI = "https://api.github.com"
		if o.GitHubWeb == "" {
			o.GitHubWeb = "https://github.com"
		}
	}
	return &Updater{o: o, st: api.UpdateState{Current: o.Current, Source: o.Source != "", Phase: "idle"}, poke: make(chan struct{}, 1)}
}

// State is the update state now.
func (u *Updater) State() api.UpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.st
}

func (u *Updater) set(f func(*api.UpdateState)) api.UpdateState {
	u.mu.Lock()
	f(&u.st)
	st := u.st
	u.mu.Unlock()
	u.o.Publish(st)
	return st
}

// Clean drops what an earlier run left staged and the binary an update replaced on Windows.
func (u *Updater) Clean() {
	exe, err := u.exe()
	if err != nil {
		return
	}
	old, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), staging+"*"))
	for _, p := range old {
		os.Remove(p)
	}
	dropReplaced(exe)
}

// DropStaged removes the downloads left staged beside exe that have not changed for older: those
// of an updater no longer running (Clean drops them all; another updater on the same
// binary, the desktop app's, only those this old, not one another's still on its way).
func DropStaged(exe string, older time.Duration) {
	old, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), staging+"*"))
	for _, p := range old {
		if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) > older {
			os.Remove(p)
		}
	}
}

// Check reads the newest release to look at (githubManifest) and says whether it is one to install
// over this binary (offers); it downloads nothing.
func (u *Updater) Check(ctx context.Context) (api.UpdateState, error) { return u.check(ctx, u.beta()) }

// beta says whether betas are offered now.
func (u *Updater) beta() bool { return u.o.Beta != nil && u.o.Beta() }

// StableFloor is what a release must be newer than to be offered over current: its release (base:
// itself, or the one a beta was built on), or for a build from source (no base) its own version.
func StableFloor(current, base string) string { return cmp.Or(base, current) }

// offers says whether v is one to install over this binary: a release newer than StableFloor; with
// pre a beta of another commit than this binary's (githubManifest takes the newest; a build from
// source is never offered the beta of its own commit).
func (u *Updater) offers(v string, pre bool) bool {
	if version.IsBeta(v) {
		return pre && !version.SameCommit(version.TagCommit(v), u.o.Commit)
	}
	return Stable(v) && Newer(v, StableFloor(u.o.Current, u.o.Base))
}

func (u *Updater) check(ctx context.Context, pre bool) (api.UpdateState, error) {
	if u.o.Source == "" {
		return u.State(), errors.New("no update source configured (update.url)")
	}
	u.set(func(s *api.UpdateState) {
		if s.Phase != "downloading" && s.Phase != "restarting" {
			s.Phase = "checking"
		}
		s.Error = ""
	})
	m, err := u.manifest(ctx, pre)
	if err != nil {
		return u.set(func(s *api.UpdateState) {
			if s.Phase == "checking" {
				s.Phase = "failed"
			}
			s.Error = err.Error()
		}), err
	}
	var size int64
	if a, err := m.Asset(); err == nil {
		size = a.Size
	}
	u.mu.Lock()
	u.latest = &m
	u.mu.Unlock()
	st := u.set(func(s *api.UpdateState) {
		s.Latest, s.Notes, s.Size, s.Available = m.Version, m.Notes, size, u.offers(m.Version, pre)
		if len(m.AppSizes) > 0 {
			s.AppSizes = m.AppSizes
		}
		s.CheckedAt, s.Error = time.Now().UnixMilli(), ""
		if s.Phase == "checking" {
			s.Phase = "idle"
		}
	})
	return st, nil
}

// manifest is the source's latest version; pre (Beta 更新 on): betas too (githubManifest).
func (u *Updater) manifest(ctx context.Context, pre bool) (Manifest, error) {
	if repo, ok := GitHubRepo(u.o.Source); ok {
		return u.githubManifest(ctx, repo, pre)
	}
	var m Manifest
	if err := u.getJSON(ctx, u.o.Source, "application/json", &m); err != nil {
		return m, fmt.Errorf("update source: %w", err)
	}
	if strings.TrimSpace(m.Version) == "" {
		return m, errors.New("update source: no version")
	}
	return m, nil
}

// GitHubRepo is the "owner/repo" a source names, if it is a GitHub repository.
func GitHubRepo(source string) (string, bool) {
	s := strings.TrimSpace(source)
	if r, ok := strings.CutPrefix(s, "github:"); ok {
		s = r
	} else if r, ok := strings.CutPrefix(s, "https://github.com/"); ok {
		s = r
	} else {
		return "", false
	}
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	s, _, _ = strings.Cut(s, "/releases")
	parts := strings.Split(s, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	return parts[0] + "/" + parts[1], true
}

type release struct {
	Tag    string `json:"tag_name"`
	Body   string `json:"body"`
	At     string `json:"published_at"` // RFC 3339
	Assets []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		API    string `json:"url"` // the asset's API URL
		Size   int64  `json:"size"`
		Digest string `json:"digest"` // "sha256:<hex>"
	} `json:"assets"`
}

// githubManifest is the newest release to look at as a manifest: GitHub's latest with the switch
// off; on, the newest by publish time of the releases newer than this binary's (StableFloor) and
// the betas built on its release or a later one. Its notes are those of each of them past this
// binary (releaseNotes). The list is its first page, the newest 50: release.yml keeps 10 betas.
func (u *Updater) githubManifest(ctx context.Context, repo string, beta bool) (Manifest, error) {
	api := strings.TrimSuffix(u.o.GitHubAPI, "/") + "/repos/" + repo + "/releases"
	webFallback := func(orig error) (Manifest, error) {
		if !isRateLimited(orig) || u.o.GitHubWeb == "" {
			return Manifest{}, orig
		}
		m, werr := u.githubWebManifest(ctx, repo, beta)
		if werr != nil {
			u.o.Logf("update: %v; web fallback failed: %v", orig, werr)
			return Manifest{}, orig
		}
		u.o.Logf("update: %v; resolved %s via web fallback", orig, m.Version)
		return m, nil
	}
	var latest release
	if !beta {
		if err := u.getJSON(ctx, api+"/latest", "application/vnd.github+json", &latest); err != nil {
			return webFallback(fmt.Errorf("github %s: latest release: %w", repo, err))
		}
		if !u.offers(latest.Tag, false) {
			return u.fromRelease(ctx, repo, latest)
		}
	}
	var rs []release
	if err := u.getJSON(ctx, api+"?per_page=50", "application/vnd.github+json", &rs); err != nil {
		if !beta && latest.Tag != "" && isRateLimited(err) {
			u.o.Logf("update: github %s releases rate-limited (%v); using latest release directly", repo, err)
			return u.fromRelease(ctx, repo, latest)
		}
		return webFallback(fmt.Errorf("github %s: releases: %w", repo, err))
	}
	floor := StableFloor(u.o.Current, u.o.Base)
	var since []release
	for _, r := range rs {
		if Stable(r.Tag) && Newer(r.Tag, floor) || beta && version.IsBeta(r.Tag) && !Newer(u.o.Base, baseOf(r.Body)) {
			since = append(since, r)
		}
	}
	if len(since) == 0 {
		return Manifest{}, nil // with the switch on, nothing past this binary's release yet
	}
	slices.SortStableFunc(since, func(a, b release) int { return strings.Compare(b.At, a.At) })
	m, err := u.fromRelease(ctx, repo, since[0])
	m.Notes = releaseNotes(since, u.o.Commit)
	if err == nil {
		m.Patches, m.Base = u.patches(ctx, repo, rs, since[0], m.Platforms[runtime.GOOS+"-"+runtime.GOARCH].Size)
	}
	return m, err
}

// listed is how many releases an update's notes go back at most.
const listed = 10

// releaseNotes are the notes of each of since (newest first) under its tag, "# v0.2.127", down to
// the beta of this binary's commit, listed at most, and a line saying so where there were more.
func releaseNotes(since []release, commit string) string {
	end := slices.IndexFunc(since, func(r release) bool { return version.SameCommit(version.TagCommit(r.Tag), commit) })
	if end < 0 {
		end = len(since)
	}
	var notes []string
	for _, r := range since[:min(end, listed)] {
		body, _, _ := strings.Cut(r.Body, NotesEnd)
		notes = append(notes, "# "+r.Tag+"\n\n"+strings.TrimSpace(body))
	}
	if end > listed {
		notes = append(notes, "## zh\n\n仅列最近 10 版\n\n## en\n\nThe latest 10 only")
	}
	return strings.TrimSpace(strings.Join(notes, "\n\n"))
}

// baseOf is the release a beta was built on, as its notes say (<!-- iridium:base v0.2.127 -->,
// scripts/release.sh); "" none.
func baseOf(notes string) string { return marker(notes, "base") }

// fromRelease is release r as a manifest.
func (u *Updater) fromRelease(ctx context.Context, repo string, r release) (Manifest, error) {
	notes, rest, _ := strings.Cut(r.Body, NotesEnd)
	m := Manifest{Version: r.Tag, Notes: strings.TrimSpace(notes), Platforms: map[string]Asset{}, Schema: schemaOf(rest)}
	if strings.TrimSpace(m.Version) == "" {
		return m, fmt.Errorf("github %s: a release with no tag", repo)
	}
	var sums Asset
	for _, a := range r.Assets {
		if a.Name == "SHA256SUMS" || a.Name == "SHA256SUMS.txt" {
			sums = Asset{URL: a.URL, API: a.API}
		}
	}
	var listed map[string]string
	for _, a := range r.Assets {
		if strings.HasPrefix(a.Name, "iridium-app-") && a.Size > 0 {
			if m.AppSizes == nil {
				m.AppSizes = map[string]int64{}
			}
			m.AppSizes[a.Name] = a.Size
		}
		plat, ok := assetPlatform(a.Name)
		if !ok {
			continue
		}
		if old, dup := m.Platforms[plat]; dup && strings.HasSuffix(old.URL, ".tar.gz") {
			continue // the archive is the smaller one
		}
		sum, _ := strings.CutPrefix(a.Digest, "sha256:")
		if a.Digest == "" && sums.URL != "" {
			if listed == nil {
				if listed, _ = u.sums(ctx, sums); listed == nil {
					listed = map[string]string{}
				}
			}
			sum = listed[a.Name]
		}
		m.Platforms[plat] = Asset{URL: a.URL, SHA256: sum, Size: a.Size, API: a.API}
	}
	return m, nil
}

// assetPlatform is the GOOS-GOARCH of iridium-<GOOS>-<GOARCH>[.tar.gz].
func assetPlatform(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "iridium-")
	if !ok {
		return "", false
	}
	rest = strings.TrimSuffix(rest, ".tar.gz")
	if strings.ContainsAny(rest, ".") || strings.Count(rest, "-") != 1 {
		return "", false
	}
	return rest, true
}

// sums reads a SHA256SUMS: "<hex>  <name>" lines.
func (u *Updater) sums(ctx context.Context, a Asset) (map[string]string, error) {
	resp, err := u.get(ctx, a)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 {
			out[strings.TrimPrefix(f[1], "*")] = f[0]
		}
	}
	return out, sc.Err()
}

// ErrUpToDate: nothing newer to install.
var ErrUpToDate = errors.New("already the latest version")

// ErrBusy: another Apply or Prepare is going on (a download in the background).
var ErrBusy = errors.New("an update is already being installed")

// Apply installs the latest version (as Check finds it): download it (check the sha256, run it
// once; one an earlier Apply left staged is taken as it is), put it in place, restart. Unless
// force, only a newer one.
func (u *Updater) Apply(ctx context.Context, force bool) (api.UpdateState, error) {
	return u.ApplyWithTarget(ctx, force, nil)
}

// ApplyWithTarget is Apply with a callback for an offered GitHub release, after selecting it
// and before starting the installation. The callback must return without waiting for its peers.
func (u *Updater) ApplyWithTarget(ctx context.Context, force bool, target func(string)) (api.UpdateState, error) {
	pre := u.beta()
	if !u.applying.TryLock() {
		return u.State(), ErrBusy
	}
	defer u.applying.Unlock()
	var m Manifest
	if _, err := u.check(ctx, pre); err != nil {
		u.mu.Lock()
		cached := u.latest
		u.mu.Unlock()
		if cached == nil || cached.Version == "" || (!force && !u.offers(cached.Version, pre)) {
			return u.State(), err
		}
		u.o.Logf("update: check failed (%v); installing cached %s", err, cached.Version)
		u.set(func(s *api.UpdateState) { s.Error = "" })
		m = *cached
	} else {
		u.mu.Lock()
		m = *u.latest
		u.mu.Unlock()
		if m.Version == "" || !force && !u.offers(m.Version, pre) { // "": nothing past this binary's release yet
			return u.State(), ErrUpToDate
		}
	}
	if _, github := GitHubRepo(u.o.Source); target != nil && github && version.IsTagged(u.o.Current) && u.offers(m.Version, pre) && ctx.Err() == nil {
		target(m.Version)
	}
	return u.install(ctx, m, nil)
}

// install puts m in place (downloaded now, or staged already) and restarts; before, once the
// binary before is kept, it runs (the auto install's trial marker). With u.applying held.
func (u *Updater) install(ctx context.Context, m Manifest, before func(exe string) error) (api.UpdateState, error) {
	fail := func(err error) (api.UpdateState, error) {
		u.o.Logf("update: %v", err)
		return u.set(func(s *api.UpdateState) { s.Phase, s.Error = "failed", err.Error() }), err
	}
	exe, err := u.exe()
	if err != nil {
		return fail(err)
	}
	bin, err := u.stage(ctx, m)
	if err != nil {
		return u.State(), err
	}
	if err := keepPrev(exe); err != nil {
		return fail(fmt.Errorf("keeping the binary before: %w", err))
	}
	if before != nil {
		if err := before(exe); err != nil {
			return fail(err)
		}
	}
	// Restarting from here on: the binary on disk is the new one's while this process still runs
	// the old (macOS: signing it again takes seconds); the runtime that took this server over
	// waits for it to start again instead of stopping it as one of another version.
	u.set(func(s *api.UpdateState) { s.Phase, s.Error = "restarting", "" })
	// A new file renamed over the old, never written into it: the running binary keeps its inode
	// (macOS kills a process whose signed binary changes under it).
	if err := replace(bin, exe); err != nil {
		return fail(err)
	}
	if err := resign(exe, m.Version); err != nil {
		u.o.Logf("update: signing the app again: %v", err)
	}
	u.mu.Lock()
	u.staged, u.stagedV = "", ""
	u.mu.Unlock()
	u.o.Logf("update: %s installed over %s at %s", m.Version, u.o.Current, exe)
	st := u.set(func(s *api.UpdateState) { s.Phase, s.Available = "restarting", false })
	if u.o.Restart != nil {
		if err := u.o.Restart(); err != nil {
			return fail(fmt.Errorf("installed %s, but the restart failed: %w", m.Version, err))
		}
	}
	return st, nil
}

// Prepare downloads the latest version, if newer, ahead of an Apply (checked and run once, not
// put in place), saying which; "" none newer. Only the desktop app asks it (kumo, 2026-11-26:
// the app downloads its own update in the background; a server's updater downloads nothing
// unasked).
func (u *Updater) Prepare(ctx context.Context) (string, error) {
	if !u.applying.TryLock() {
		return "", ErrBusy
	}
	defer u.applying.Unlock()
	pre := u.beta()
	var m Manifest
	if _, err := u.check(ctx, pre); err != nil {
		u.mu.Lock()
		cached := u.latest
		u.mu.Unlock()
		if cached == nil || cached.Version == "" || !u.offers(cached.Version, pre) {
			return "", err
		}
		u.o.Logf("update: check failed (%v); staging cached %s", err, cached.Version)
		u.set(func(s *api.UpdateState) { s.Error = "" })
		m = *cached
	} else {
		u.mu.Lock()
		m = *u.latest
		u.mu.Unlock()
		if !u.offers(m.Version, pre) {
			return "", nil
		}
	}
	if _, err := u.stage(ctx, m); err != nil {
		return "", err
	}
	return m.Version, nil
}

// Prev is where Apply keeps the binary it replaced: beside it, named <exe>.prev (iridium.prev), a
// way back together with the database's copy (store: <db>.v<N>.bak).
func Prev(exe string) string { return exe + ".prev" }

// keepPrev makes exe's present file Prev(exe), in place of an older one: a hard link to the same
// inode (the rename over exe then leaves it there), else a copy. Made under another name and
// renamed, so a failure leaves the older one whole.
func keepPrev(exe string) error {
	prev := Prev(exe)
	tmp := prev + ".tmp"
	os.Remove(tmp)
	if err := link(exe, tmp); err != nil {
		if err := copyFile(exe, tmp); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, prev); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (u *Updater) exe() (string, error) {
	if u.o.Exe != "" {
		return u.o.Exe, nil
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	return exe, err
}

// stage gives the path of m's binary next to the executable, checked and run once: downloaded
// already, or now. With u.applying held.
func (u *Updater) stage(ctx context.Context, m Manifest) (string, error) {
	u.mu.Lock()
	if u.stagedV == m.Version && u.staged != "" {
		p := u.staged
		u.mu.Unlock()
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		u.mu.Lock()
		u.staged, u.stagedV = "", ""
	}
	old := u.staged
	u.mu.Unlock()
	fail := func(err error) (string, error) {
		u.set(func(s *api.UpdateState) { s.Phase, s.Error, s.Got = "failed", err.Error(), 0 })
		return "", err
	}
	asset, err := m.Asset()
	if err != nil {
		return fail(err)
	}
	exe, err := u.exe()
	if err != nil {
		return fail(err)
	}
	// By its patches where there is a way (patch.go); anything amiss, the archive.
	tmp := ""
	if len(m.Patches) > 0 {
		if tmp, err = u.patched(ctx, m, exe); err != nil {
			u.o.Logf("update: %s by %d patches: %v; the archive instead", m.Version, len(m.Patches), err)
		}
	}
	if tmp == "" {
		u.set(func(s *api.UpdateState) { s.Phase, s.Error, s.Got, s.Size = "downloading", "", 0, asset.Size })
		if tmp, err = u.download(ctx, asset, filepath.Dir(exe)); err != nil {
			return fail(err)
		}
	}
	if err := runs(ctx, tmp, m.Version); err != nil {
		os.Remove(tmp)
		return fail(err)
	}
	if old != "" {
		os.Remove(old)
	}
	u.mu.Lock()
	u.staged, u.stagedV = tmp, m.Version
	u.mu.Unlock()
	u.set(func(s *api.UpdateState) { s.Phase, s.Got = "idle", 0 })
	return tmp, nil
}

// download writes the asset's binary to a file in dir (so the rename stays on one file system),
// once its sha256 matched; an archive gives the binary named iridium (iridium.exe) in it.
func (u *Updater) download(ctx context.Context, a Asset, dir string) (string, error) {
	return u.fetch(ctx, a, dir, binName, true)
}

// fetch is download for the binary named bin; track: publish the progress (the update's own).
func (u *Updater) fetch(ctx context.Context, a Asset, dir, bin string, track bool) (string, error) {
	resp, err := u.get(ctx, a)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if a.Size == 0 && resp.ContentLength > 0 {
		a.Size = resp.ContentLength
		if track {
			u.set(func(s *api.UpdateState) { s.Size = a.Size })
		}
	}
	f, err := os.CreateTemp(dir, staging+"*"+exeExt)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var w io.Writer = io.MultiWriter(f, h)
	if track {
		w = io.MultiWriter(f, h, &progress{u: u, size: a.Size})
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, MaxBinary+1))
	if err == nil && n > MaxBinary {
		err = errors.New("the download is too large")
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), a.SHA256) {
		err = fmt.Errorf("the download's sha256 is %x, not %s", h.Sum(nil), a.SHA256)
	}
	if err == nil && isArchive(a.URL) {
		var out string
		out, err = unpack(f.Name(), dir, bin)
		os.Remove(f.Name())
		if err != nil {
			return "", err
		}
		return out, nil
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o755)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// retryWait is the wait before the first retry of a download; it doubles each time.
var retryWait = time.Second

// get opens asset a's download: its URL, again after a moment while the answer is a server's or a
// gateway's failure (5xx, 429) or no answer at all, then the same through its API URL (a GitHub
// release asset's), which may serve while github.com's downloads fail.
func (u *Updater) get(ctx context.Context, a Asset) (*http.Response, error) {
	type way struct{ url, accept string }
	ways := []way{{a.URL, ""}}
	if a.API != "" {
		ways = append(ways, way{a.API, "application/octet-stream"})
	}
	var last error
	for i, w := range ways {
		// Fewer tries where another way follows: a failing gateway may take its time to say so.
		tries := 3
		if i < len(ways)-1 {
			tries = 2
		}
		wait := retryWait
		for try := 0; try < tries; try++ {
			if try > 0 {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(wait):
				}
				wait *= 2
			}
			var (
				resp *http.Response
				err  error
			)
			if u.isGitHubAPI(w.url) {
				resp, err = u.doGitHubAPI(ctx, w.url, w.accept, "")
			} else {
				req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, w.url, nil)
				if rerr != nil {
					return nil, rerr
				}
				req.Header.Set("User-Agent", "iridium/"+u.o.Current)
				if w.accept != "" {
					req.Header.Set("Accept", w.accept)
				}
				resp, err = u.o.Client.Do(req)
			}
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				last = fmt.Errorf("download %s: %w", w.url, err)
				continue
			}
			if resp.StatusCode == http.StatusOK {
				return resp, nil
			}
			resp.Body.Close()
			last = fmt.Errorf("download %s: %s", w.url, resp.Status)
			if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				break // not to be had this way: the next way, if any
			}
			if try < tries-1 {
				u.o.Logf("update: %v, trying again", last)
			} else if i < len(ways)-1 {
				u.o.Logf("update: %v, trying the API", last)
			}
		}
	}
	return nil, last
}

func isArchive(rawURL string) bool {
	p := rawURL
	if pu, err := url.Parse(rawURL); err == nil {
		p = pu.Path
	}
	return strings.HasSuffix(p, ".tar.gz") || strings.HasSuffix(p, ".tgz")
}

// unpack takes the file named bin out of a .tar.gz into a new file in dir.
func unpack(archive, dir, bin string) (string, error) {
	in, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer in.Close()
	zr, err := gzip.NewReader(in)
	if err != nil {
		return "", fmt.Errorf("the archive: %w", err)
	}
	tr := tar.NewReader(zr)
	for {
		hd, err := tr.Next()
		if err == io.EOF {
			return "", fmt.Errorf("the archive has no %s in it", bin)
		}
		if err != nil {
			return "", fmt.Errorf("the archive: %w", err)
		}
		if hd.Typeflag != tar.TypeReg || path.Base(hd.Name) != bin {
			continue
		}
		out, err := os.CreateTemp(dir, staging+"*"+exeExt)
		if err != nil {
			return "", err
		}
		n, err := io.Copy(out, io.LimitReader(tr, MaxBinary+1))
		if err == nil && n > MaxBinary {
			err = errors.New("the binary is too large")
		}
		if err == nil {
			err = out.Chmod(0o755)
		}
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out.Name())
			return "", err
		}
		return out.Name(), nil
	}
}

// progress publishes how much has come, at most every 1%.
type progress struct {
	u         *Updater
	size, got int64
	last      int64
}

func (p *progress) Write(b []byte) (int, error) {
	p.got += int64(len(b))
	if p.size > 0 && (p.got-p.last)*100 >= p.size {
		p.last = p.got
		got := p.got
		p.u.set(func(s *api.UpdateState) { s.Got = got })
	}
	return len(b), nil
}

// runs checks that the new binary runs here and is the version it says.
func runs(ctx context.Context, path, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return fmt.Errorf("the new binary does not run: %w", err)
	}
	if !strings.Contains(string(out), strings.TrimPrefix(version, "v")) {
		return fmt.Errorf("the new binary says it is %q, not %s", strings.TrimSpace(string(out)), version)
	}
	return nil
}

// Newer reports whether version a is newer than b: dotted numbers, an optional leading v, and a
// pre-release (-beta, -rc.1) older than its release. A b that is no such version (dev) is never older.
func Newer(a, b string) bool {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return false
	}
	if c := compareNums(pa.nums, pb.nums); c != 0 {
		return c > 0
	}
	switch {
	case pa.pre == pb.pre:
		return false
	case pa.pre == "":
		return true
	case pb.pre == "":
		return false
	}
	return comparePre(pa.pre, pb.pre) > 0
}

// Stable says whether v is a version with no pre-release: a release, not a build from source
// (-dev.3) nor a beta (b.1a2b3c4, no version number).
func Stable(v string) bool {
	p, ok := parse(v)
	return ok && p.pre == ""
}

type ver struct {
	nums []int
	pre  string
}

func parse(s string) (ver, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, _, _ = strings.Cut(s, "+")
	core, pre, _ := strings.Cut(s, "-")
	var v ver
	for _, p := range strings.Split(core, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.nums = append(v.nums, n)
	}
	v.pre = pre
	return v, len(v.nums) > 0
}

// compareNums compares two versions' numbers, a missing one 0.
func compareNums(a, b []int) int {
	for i := range max(len(a), len(b)) {
		if x, y := at(a, i), at(b, i); x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}

func at(a []int, i int) int {
	if i < len(a) {
		return a[i]
	}
	return 0
}

// comparePre compares pre-releases field by field, numbers as numbers.
func comparePre(a, b string) int {
	fa, fb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(fa), len(fb)) {
		if i >= len(fa) {
			return -1
		}
		if i >= len(fb) {
			return 1
		}
		x, errx := strconv.Atoi(fa[i])
		y, erry := strconv.Atoi(fb[i])
		switch {
		case errx == nil && erry == nil && x != y:
			if x > y {
				return 1
			}
			return -1
		case (errx == nil) != (erry == nil):
			if errx == nil {
				return -1 // numbers sort before words
			}
			return 1
		case errx != nil && fa[i] != fb[i]:
			return strings.Compare(fa[i], fb[i])
		}
	}
	return 0
}

// schemaOf is the schema version a release's notes say (<!-- iridium:schema N -->), 0 for none.
func schemaOf(notes string) int {
	n, err := strconv.Atoi(marker(notes, "schema"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// marker is what <!-- iridium:<name> … --> in a release's notes says, "" none.
func marker(notes, name string) string {
	_, rest, ok := strings.Cut(notes, "<!-- iridium:"+name+" ")
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, "-->")
	return strings.TrimSpace(v)
}
