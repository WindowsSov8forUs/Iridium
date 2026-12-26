package desktop

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/version"
)

// The app updates itself (docs/app.md "更新", kumo, 2026-11-26): the window looks for the latest
// release on GitHub as a server's updater does (internal/update, the same Updater), not following
// the Iridiums it is joined to. A newer one is downloaded in the background and waits; restarting
// puts it in place and starts the app again on it. This computer's Iridium, run by the runtime
// from the same binary, starts again on it too: the runtime sees its binary replaced
// (runtime.go). Published builds only. With the app's Beta switch on, a downloaded beta
// can be installed at the next launch. Turning it off drops the download and waits for
// the next stable release.

const (
	// updateEvery is how often it is looked for, by the clock on the wall: a computer asleep has
	// not looked. Every 6 h of the app awake, one was seen only on the settings page, which looks
	// itself (kumo, 2026-12-23).
	updateEvery = 10 * time.Minute
	updateAgain = 10 * time.Minute // at least this apart when the list is opened
	updateBack  = 3 * time.Minute  // and when a server is back (serverBack)
	// lookBeforeRestart is how long a restart onto the binary on disk waits to hear of a newer one.
	lookBeforeRestart = 5 * time.Second
)

// selfUpdate is the app's own update.
type selfUpdate struct {
	up       *update.Updater // nil: not a release build
	changed  func()          // what it shows changed
	relaunch func()          // the app started again on the binary on disk
	onDisk   func() string   // the version of the binary on disk ("": not known)
	logf     func(string, ...any)
	beta     func() bool
	// open puts a version before the person to install, which the app itself cannot (a phone's): it
	// is only looked for, not downloaded. nil: the app does.
	open func(version string) error

	mu       sync.Mutex
	st       api.UpdateState
	disk     string // the binary on disk is this other version (put there by another): only a restart
	checked  time.Time
	checking bool
	recheck  bool   // coalesce forced checks during a download into one fresh look
	ready    string // the version Prepare downloaded, waiting for a restart
	// applying: its restart pressed, the update being put in place (fetched again first where the
	// one downloaded is gone); failed: why the last one did not (otae-c #1113: pressed, nothing
	// was seen happen, and nothing said why).
	applying bool
	failed   string
	last     updView
}

// updView is what is shown of it: Phase "" (nothing), "downloading" (Pct), "ready" (Version),
// "applying" (its restart pressed: Pct while it downloads), or "failed" (Error).
type updView struct {
	Phase   string
	Pct     int
	Version string
	Error   string
}

// newSelfUpdate makes the app's update; o is the Updater's own (its Source the default where
// empty), changed told of what is shown changing.
func newSelfUpdate(o update.Options, release bool, changed, relaunch func(), logf func(string, ...any)) *selfUpdate {
	s := &selfUpdate{changed: changed, relaunch: relaunch, logf: logf, beta: func() bool { return false }}
	if o.Beta != nil {
		s.beta = o.Beta
	}
	s.onDisk = s.diskVersion
	if !release {
		return s
	}
	if o.Source == "" {
		o.Source = update.DefaultSource
	}
	if o.Current == "" {
		o.Current = version.Version
	}
	o.Logf = logf
	o.Restart = func() error { s.relaunch(); return nil }
	o.Publish = func(st api.UpdateState) {
		s.mu.Lock()
		s.st = st
		s.mu.Unlock()
		s.tell()
	}
	s.up = update.New(o)
	return s
}

// run looks now, then each updateEvery. A download staged by an earlier run long ago (the app
// quit before its restart) is dropped first.
func (s *selfUpdate) run() {
	if s.up == nil {
		return
	}
	if exe, err := ownExe(); err == nil && s.open == nil {
		// A beta downloaded before is put in place at this launch, Beta 更新 still on (kumo,
		// 2026-12-09); off, it goes.
		if s.beta() {
			if v, err := update.InstallNext(exe, version.Version); err != nil {
				s.logf("update: beta at launch: %v", err)
			} else if v != "" {
				s.logf("update: beta %s put in place at launch", v)
				s.relaunch()
				return
			}
		} else {
			s.up.Discard()
		}
		update.DropStaged(exe, time.Hour)
	}
	envRead.Wait() // the way to GitHub may be a proxy the shell's files name
	s.check(true)
	for range time.Tick(time.Minute) {
		s.checkAfter(updateEvery)
	}
}

// checkAfter looks where the last look is at least d ago.
func (s *selfUpdate) checkAfter(d time.Duration) {
	s.mu.Lock()
	due := time.Now().Round(0).Sub(s.checked) >= d
	s.mu.Unlock()
	if due {
		s.check(true)
	}
}

// serverBack: an Iridium's stream is up again. It may have started again on a new release, which
// is one for the app too.
func (s *selfUpdate) serverBack() { s.checkAfter(updateBack) }

// check looks for a newer release (with !force, only if not looked for a little before): none
// while the binary on disk is already another, which a restart starts.
func (s *selfUpdate) check(force bool) {
	s.mu.Lock()
	if s.checking {
		s.recheck = s.recheck || force
		s.mu.Unlock()
		return
	}
	s.checking = true
	for {
		s.mu.Unlock()
		s.checkOnce(force)
		s.mu.Lock()
		if !s.recheck {
			s.checking = false
			s.mu.Unlock()
			return
		}
		s.recheck = false
		force = true
	}
}

func (s *selfUpdate) checkOnce(force bool) {
	if v := s.onDisk(); v != "" && v != version.Version {
		s.mu.Lock()
		s.disk, s.failed = v, ""
		s.mu.Unlock()
		s.tell()
		return
	}
	if s.up == nil {
		return
	}
	s.mu.Lock()
	if !force && time.Now().Round(0).Sub(s.checked) < updateAgain {
		s.mu.Unlock()
		return
	}
	s.checked = time.Now().Round(0)
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if s.open != nil {
		st, err := s.up.Check(ctx)
		if err != nil {
			s.logf("update: %v", err)
			return
		}
		s.mu.Lock()
		s.ready, s.failed = "", ""
		if st.Available {
			s.ready = st.Latest
		}
		s.mu.Unlock()
		s.tell()
		return
	}
	if !s.beta() {
		// Stop offering the discarded beta even if the stable check fails offline.
		s.mu.Lock()
		if version.IsBeta(s.ready) {
			s.ready = ""
		}
		s.mu.Unlock()
		s.up.Discard()
	}
	v, err := s.up.Prepare(ctx)
	if err != nil {
		s.logf("update: %v", err)
	}
	if err == nil && version.IsBeta(v) {
		if !s.beta() { // switched off during the download
			s.up.Discard()
			v = ""
		} else if err := s.up.MarkNext(); err != nil { // put in place at the next launch
			s.logf("update: %v", err)
		}
	}
	if err == nil {
		s.mu.Lock()
		s.ready = v
		if !s.applying {
			s.failed = ""
		}
		s.mu.Unlock()
		s.tell()
	}
}

// view is what is shown now.
func (s *selfUpdate) view() updView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.viewLocked()
}

func (s *selfUpdate) viewLocked() updView {
	st := s.st
	switch {
	case s.applying:
		v := updView{Phase: "applying", Version: cmp.Or(st.Latest, s.ready), Pct: -1}
		if st.Phase == "downloading" && st.Size > 0 {
			v.Pct = min(int(st.Got*100/st.Size), 99)
		}
		return v
	case s.failed != "":
		return updView{Phase: "failed", Version: cmp.Or(st.Latest, s.ready), Error: s.failed}
	case s.disk != "":
		return updView{Phase: "ready", Version: s.disk}
	case st.Phase == "restarting":
		return updView{Phase: "ready", Version: st.Latest}
	case s.ready != "" && st.Phase != "downloading" && st.Phase != "failed":
		return updView{Phase: "ready", Version: s.ready}
	case st.Phase == "downloading":
		pct := 0
		if st.Size > 0 {
			pct = int(st.Got * 100 / st.Size)
		}
		return updView{Phase: "downloading", Pct: min(pct, 99), Version: st.Latest}
	case st.Phase == "failed" && st.Available:
		// A download that failed; a check that did (offline) is nothing to show.
		return updView{Phase: "failed", Version: st.Latest, Error: st.Error}
	}
	return updView{}
}

// tell says a change of what is shown (each percent of a download, not each write).
func (s *selfUpdate) tell() {
	s.mu.Lock()
	v := s.viewLocked()
	same := v == s.last
	s.last = v
	s.mu.Unlock()
	if !same && s.changed != nil {
		s.changed()
	}
}

// restart puts the update in place and starts the app again on it. One on disk already may have
// been put there a while ago: a newer one published since goes in first, or the app would start
// only to offer that one (kumo, 2026-12-23: each restart lit the key again). A failed one is tried
// again.
func (s *selfUpdate) restart() {
	s.mu.Lock()
	disk, ready := s.disk, s.ready
	if s.open != nil {
		s.mu.Unlock()
		if ready != "" {
			go func() {
				if err := s.open(ready); err != nil {
					s.logf("update: %v", err)
				}
			}()
		}
		return
	}
	if s.up == nil {
		s.mu.Unlock()
		if disk != "" {
			s.relaunch()
		}
		return
	}
	if s.applying {
		s.mu.Unlock()
		return
	}
	s.applying, s.failed = true, ""
	s.mu.Unlock()
	s.tell()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		var err error
		if disk == "" || s.pastDisk(ctx) {
			err = s.apply(ctx)
		} else {
			s.relaunch()
		}
		if err != nil && disk != "" { // the one on disk is still an update
			s.logf("update: %v; starting again on the one on disk", err)
			s.relaunch()
			err = nil
		}
		s.mu.Lock()
		s.applying = false
		if err != nil {
			s.failed = err.Error()
		}
		s.mu.Unlock()
		if err != nil {
			s.logf("update: %v", err)
		}
		s.tell()
	}()
}

// pastDisk says whether the latest version is another than the one on disk, asked now; not known
// soon (offline), or a build of someone's own on disk: no.
func (s *selfUpdate) pastDisk(ctx context.Context) bool {
	disk := s.onDisk()
	if !version.IsTagged(disk) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, lookBeforeRestart)
	defer cancel()
	st, err := s.up.Check(ctx)
	return err == nil && st.Available && st.Latest != disk
}

// apply is Apply, after a download going on in the background (ErrBusy) is done: the one it
// staged is put in place then, not refused.
func (s *selfUpdate) apply(ctx context.Context) error {
	for {
		_, err := s.up.Apply(ctx, false)
		if !errors.Is(err, update.ErrBusy) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// diskVersion asks the binary on disk its version (iridium version).
func (s *selfUpdate) diskVersion() string {
	self, err := ownExe()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "version")
	quiet(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(string(bytes.TrimSpace(out)), "iridium "))
}

// ownExe is this program's binary, links resolved.
func ownExe() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(self); err == nil {
		self = r
	}
	return self, nil
}

// fields are what the app's pages are told of it (AppState.update, updatePct, updateError).
func (v updView) fields(m map[string]any) map[string]any {
	m["update"] = ""
	switch v.Phase {
	case "ready":
		m["update"] = version.Short(v.Version)
	case "downloading":
		m["updatePct"] = v.Pct
	case "applying":
		m["updating"] = true
		if v.Pct >= 0 {
			m["updatePct"] = v.Pct
		}
	case "failed":
		m["updateError"] = v.Error
	}
	return m
}
