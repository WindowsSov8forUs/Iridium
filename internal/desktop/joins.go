package desktop

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/cuhost"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
)

// prog is how the app says itself in its pairing and hello: the Iridium marks it as the app's.
// Update is off: the app updates as itself, not to its Iridium's release (update.go).
var prog = join.Program{Name: "Iridium", Self: "ir-app"}

// Joins runs this computer's join to each Iridium that is on, each in its own goroutine, keeps
// the last thing each said for the tray, and sets on each what its owner allows, at once (Sync).
type Joins struct {
	// Ask asks the person here q, from the Iridium at server; nil: none here to ask (a grant is
	// turned down).
	Ask     func(ctx context.Context, server, q string) bool
	Changed func() // a status changed
	// AskEach asks the person here about a request from the Iridium at server, item by item (the
	// app's panel); nil: Ask.
	AskEach func(ctx context.Context, server, by string, items []executor.Item) []bool
	// Widened is told what server may do here after a request the person allowed.
	Widened   func(server string, shell bool, roots []string)
	WidenedCU func(server string, shell, cu bool, roots []string)
	CUHost    *cuhost.Host
	// Terminal: asked at the terminal it runs in (no window), when Ask is nil.
	Terminal bool
	// Update: each join follows its Iridium's release (join.Program.Update); off where this
	// computer's own Iridium runs in the process, or the app's window updates the binary itself
	// (selfupdate.go): only executors with no screen and no server follow.
	Update bool
	// Record, when set, is kept on disk with the joins' states (iridium status).
	Record *Record
	// Settings: the joins follow the settings on disk (the runtime): a code used, or a join
	// taken away at its Iridium, is written back there.
	Settings bool
	// View: the window's. The joins run in the runtime (runtime.go), which follows the settings
	// on disk: Sync does nothing here, Status is the runtime's.
	View bool
	Logf func(string, ...any)

	mu      sync.Mutex
	running map[string]context.CancelFunc
	name    map[string]string // the computer's name each runs with: another, it starts again (none paired yet)
	code    map[string]string // what each was started with to come in by (comeBy): another, it starts again
	terms   map[string]joinState // what each may do here now
	live    map[string]*executor.Executor
	status  map[string]string

	links map[string]Link // each join's connection, as last looked at (saveLocked)
}

// Status is what the join to address said last.
func (j *Joins) Status(address string) string {
	if j.View {
		r, ok := RuntimeRecord()
		if !ok {
			return "ir 未运行"
		}
		if st, ok := r.Joins[address]; ok {
			return st
		}
		return "连接中"
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status[address]
}

// Sync starts the joins of c's servers that are on and stops the others; on those running it
// sets their terms (command lines, folders) at once, what runs there kept running.
func (j *Joins) Sync(c Config) {
	if j.View {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.running == nil {
		j.running, j.name, j.terms, j.live, j.status = map[string]context.CancelFunc{}, map[string]string{}, map[string]joinState{}, map[string]*executor.Executor{}, map[string]string{}
		j.code = map[string]string{}
	}
	if j.CUHost != nil {
		j.CUHost.SetEnabled(c.icuEnabled())
	}
	base, _ := join.BaseDir()
	shellModOff := c.ShellModOff
	cuModOff := c.ICUOn != nil && !*c.ICUOn
	want := map[string]joinState{}
	for _, s := range c.Servers {
		if c.joinWanted(s) {
			want[s.URL] = joinState{Server: effectiveJoinServer(base, c, s), shellModOff: shellModOff, cuModOff: cuModOff}
		}
	}
	for u, stop := range j.running {
		// A join code that came since (the page's line run again, the app's login there), or a
		// card to ask for: the join starts again with it.
		st, ok := want[u]
		s := st.Server
		// Another name matters only to one that pairs yet (with a TOKEN, the Iridium names it).
		renamed := ok && j.name[u] != s.computerName() && !hasToken(u)
		if !ok || renamed || ((s.Code != "" || s.Card) && comeBy(s) != j.code[u]) {
			stop()
			delete(j.running, u)
			delete(j.live, u)
			j.status[u] = "已断开"
		}
	}
	for u, st := range want {
		j.terms[u] = st
		s := st.Server
		if j.running[u] == nil {
			ctx, stop := context.WithCancel(context.Background())
			j.running[u], j.name[u], j.code[u] = stop, s.computerName(), comeBy(s)
			j.status[u] = "连接中"
			go j.run(ctx, st)
		} else if ex := j.live[u]; ex != nil {
			ex.SetWithState(!s.NoShell, s.CU, s.Link, st.shellModOff, st.cuModOff, s.Roots)
		}
	}
}

type joinState struct {
	Server
	shellModOff bool
	cuModOff    bool
}

const noFSDirName = "no-fs"

func effectiveJoinServer(base string, c Config, s Server) Server {
	out := s
	out.CU = c.icuEnabled() && s.CU
	out.Link = c.offersAgents(s)
	if s.Off || c.ShellModOff {
		out.NoShell = true
		if base != "" {
			emptyDir := filepath.Join(base, join.Key(s.URL), noFSDirName)
			_ = os.MkdirAll(emptyDir, 0o700)
			out.Roots = []string{emptyDir}
		}
	}
	return out
}

// hasToken: a TOKEN for the Iridium at address is kept here (it is paired).
func hasToken(address string) bool {
	base, err := join.BaseDir()
	return err == nil && join.HasToken(base, address)
}

// comeBy is what a join to s pairs by, as one string: its join code, whether by a card, and when
// it was last asked for (a join asked for again starts again).
func comeBy(s Server) string {
	c := s.Code
	if s.Card {
		c += " card"
	}
	if s.Asked != 0 {
		c += " " + strconv.FormatInt(s.Asked, 10)
	}
	return c
}

// Stop ends every join (the app quitting): the agents they started end with them.
// Busy is how many processes the joins running started are at work (command lines, agents but
// those their Iridium says idle between turns, executor.Busy): a restart would cut them short.
func (j *Joins) Busy() int {
	j.mu.Lock()
	var exs []*executor.Executor
	for u, ex := range j.live {
		if j.running[u] != nil && ex != nil {
			exs = append(exs, ex)
		}
	}
	j.mu.Unlock()
	n := 0
	for _, ex := range exs {
		n += ex.Busy()
	}
	return n
}

func (j *Joins) Stop() {
	j.mu.Lock()
	defer j.mu.Unlock()
	for u, stop := range j.running {
		stop()
		delete(j.running, u)
	}
	if j.Record != nil {
		j.Record.remove()
	}
}

func (j *Joins) run(ctx context.Context, st joinState) {
	s := st.Server
	address := s.URL
	base, err := join.BaseDir()
	if err != nil {
		j.set(address, "无法启动："+err.Error())
		return
	}
	o := join.Options{
		URL: address, Name: s.computerName(), Roots: s.Roots,
		SavedScope: func() ([]string, bool, bool) {
			c, err := loadConfig()
			if err != nil {
				return nil, false, false
			}
			orig := c.server(address)
			if orig == nil {
				return nil, false, false
			}
			return slices.Clone(orig.Roots), !orig.NoShell, true
		},
		HoldFiles: func() bool {
			c, err := loadConfig()
			if err != nil {
				return false
			}
			if cur := c.server(address); cur != nil {
				return c.offersAgents(*cur)
			}
			return false
		},
		Shell: !s.NoShell, CU: s.CU, Link: &s.Link, ShellModOff: st.shellModOff, CUModOff: st.cuModOff, CUHost: j.CUHost, Base: base, Prog: j.prog(), Proxy: s.Proxy,
		Code: s.Code, Card: s.Card,
		// The code answered (taken or not): out of the settings, never tried twice.
		CodeDone: func() {
			if !j.Settings {
				return
			}
			_, _ = updateConfig(func(c *Config) {
				if e := c.server(address); e != nil && e.Code == s.Code {
					e.Code = ""
				}
			})
		},
		CardDone: func() {
			if !j.Settings {
				return
			}
			_, _ = updateConfig(func(c *Config) {
				if e := c.server(address); e != nil {
					e.Card = false
				}
			})
		},
		Out: lineWriter(func(l string) { j.set(address, l) }), Logf: j.Logf, Ask: j.askFor(address),
		// The name it has there (renamed there, or paired by it): this computer's name there in
		// the settings too, so what is shown of it is the Iridium's.
		Named: func(name string) {
			j.mu.Lock()
			j.name[address] = name
			j.mu.Unlock()
			if !j.Settings || name == "" {
				return
			}
			_, _ = updateConfig(func(c *Config) {
				if e := c.server(address); e != nil && e.computerName() != name {
					e.Computer = name
				}
			})
		},
		WidenedCU: func(shell, cu bool, roots []string) {
			j.mu.Lock()
			t := j.terms[address]
			t.NoShell, t.CU, t.Roots = !shell, cu, roots
			j.terms[address] = t
			j.mu.Unlock()
			if j.WidenedCU != nil {
				j.WidenedCU(address, shell, cu, roots)
			} else if j.Widened != nil {
				cleanRoots := roots
				if executor.IsNoFSRoots(cleanRoots) {
					cleanRoots = nil
				}
				j.Widened(address, shell, cleanRoots)
			}
		},
		// Each executor made (again, as it pairs again) takes the terms as they are now.
		Live: func(ex *executor.Executor) {
			j.mu.Lock()
			if ctx.Err() == nil {
				j.live[address] = ex
			}
			t := j.terms[address]
			j.mu.Unlock()
			ex.SetWithState(!t.NoShell, t.CU, t.Link, t.shellModOff, t.cuModOff, t.Roots)
		},
	}
	if j.AskEach != nil {
		o.AskEach = func(ctx context.Context, by string, items []executor.Item) []bool {
			return resolveDesktopAsk(ctx, address, by, items, j.AskEach)
		}
	}
	if o.Ask == nil && !j.Terminal {
		// None to ask: whatever is not allowed already stays so.
		o.Ask = func(context.Context, string) bool { return false }
	}
	// A join ends on its own only for good (another runs for the same Iridium here); it is tried
	// again now and then, in case that one ends.
	for ctx.Err() == nil {
		err := o.Run(ctx)
		if err != nil && ctx.Err() == nil {
			j.set(address, err.Error())
		}
		switch {
		case errors.Is(err, join.ErrRemoved):
			// Taken away at that Iridium: not joined here either, till asked again.
			if !j.Settings {
				<-ctx.Done()
				break
			}
			_, _ = updateConfig(func(c *Config) {
				if e := c.server(address); e != nil {
					e.takeBack()
					e.Code, e.Card = "", false
				}
			})
			<-ctx.Done()
		case errors.Is(err, join.ErrNoCode):
			// Nothing to come in by yet: it waits for a code (the app's page there, logged in,
			// gets it one; Sync starts it again with it).
			j.set(address, waitingCode)
			<-ctx.Done()
		case errors.Is(err, join.ErrBadCode):
			<-ctx.Done()
		case errors.Is(err, join.ErrNameTaken), errors.Is(err, join.ErrBadName):
			// Its name there is this computer's to change (kumo, 2026-12-06): not asked again
			// till it is (Sync starts it again then).
			<-ctx.Done()
		case errors.Is(err, join.ErrDenied):
			// Declined there: not asked again by itself; asked for again, it is.
			if j.Settings {
				_, _ = updateConfig(func(c *Config) {
					if e := c.server(address); e != nil {
						e.Card = false
					}
				})
			}
			<-ctx.Done()
		}
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
		}
	}
}

// waitingCode is a join's state while it is on with nothing to come in by.
const waitingCode = "待接入"

func (j *Joins) prog() join.Program {
	p := prog
	p.Update = j.Update
	return p
}

func (j *Joins) set(address, line string) {
	// The terminal's wording: the app has no window to close for it.
	line, _, _ = strings.Cut(line, "：关闭此窗口即断开")
	j.mu.Lock()
	j.status[address] = line
	j.saveLocked()
	j.mu.Unlock()
	if j.Logf != nil {
		j.Logf("%s: %s", address, line)
	}
	if j.Changed != nil {
		j.Changed()
	}
}

// lineWriter calls f with each whole line written to it.
type lineWriter func(string)

func (f lineWriter) Write(p []byte) (int, error) {
	for _, l := range bytes.Split(bytes.TrimRight(p, "\n"), []byte("\n")) {
		if s := strings.TrimSpace(strings.TrimPrefix(string(l), "\a")); s != "" {
			f(s)
		}
	}
	return len(p), nil
}

// saveLocked writes the record (Record), with each join's connection as it is now.
func (j *Joins) saveLocked() {
	if j.Record == nil {
		return
	}
	if j.links == nil {
		j.links = map[string]Link{}
	}
	now := time.Now()
	for u := range j.running {
		up, rtt := false, time.Duration(0)
		if ex := j.live[u]; ex != nil {
			up, rtt = ex.Link()
		}
		l, had := j.links[u]
		if !had || l.Up != up {
			l.Since = now
		}
		l.Up, l.RTT = up, rtt.Milliseconds()
		j.links[u] = l
	}
	for u := range j.links {
		if j.running[u] == nil {
			delete(j.links, u)
		}
	}
	j.Record.Links = j.links
	j.Record.save(j.status)
}

// Save writes the record now (the runtime, every few seconds: round trips change unsaid).
func (j *Joins) Save() {
	j.mu.Lock()
	j.saveLocked()
	j.mu.Unlock()
}

// askFor is Ask for the join to address: none asked when it may have it all (AlwaysAllow).
func (j *Joins) askFor(address string) func(context.Context, string) bool {
	if j.Ask == nil {
		return nil
	}
	return func(ctx context.Context, q string) bool {
		if c, _ := loadConfig(); c.server(address) != nil && c.server(address).AlwaysAllow {
			return true
		}
		return j.Ask(ctx, address, q)
	}
}
