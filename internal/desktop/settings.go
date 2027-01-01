package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/computer/join"
)

// What ir start, ir server and a join (ir computer, the window, this computer's own Iridium) change: the settings the runtime follows (and
// the window shows), app.json.

// Fresh: no settings yet (ir has never been started or opened here).
func Fresh() bool { return !configExists() }

// SetServer turns this computer's own Iridium on (adding it if absent) or off.
func SetServer(on bool) error {
	_, err := setServer(on)
	return err
}

// Refresh the local address in place without switching away from the last remote.
func setServer(on bool) (Config, error) {
	var addr string
	if on {
		var err error
		addr, err = localAddress()
		if err != nil {
			return Config{}, err
		}
	}
	return updateConfig(func(c *Config) {
		c.NoServer = !on
		if on {
			c.ServerMode = "full"
			c.setLocal(addr, c.current() == "")
		} else if c.ServerMode == "full" {
			c.ServerMode = "off"
		}
	})
}

// SetServerMode sets this computer's server mode: "off", "link" (headless Agent Link only,
// zero TCP/web), or "full" (standard web + Link).
func SetServerMode(mode string) error {
	switch mode {
	case "full", "on":
		return SetServer(true)
	case "link":
		_, err := updateConfig(func(c *Config) {
			c.NoServer = true
			c.ServerMode = "link"
			c.setModule(modLink, true)
		})
		return err
	case "off":
		_, err := updateConfig(func(c *Config) {
			c.NoServer = true
			c.ServerMode = "off"
			c.setModule(modLink, false)
		})
		return err
	default:
		return fmt.Errorf("unknown server mode %q", mode)
	}
}

// ServerMode reports the effective local daemon mode: "off", "link", or "full".
func ServerMode() string {
	c, _ := loadConfig()
	return c.effectiveServerMode()
}

// The parts of this computer it lends out, each with a switch in 应用设置.
const (
	modShell = "shell" // terminals and files
	modICU   = "icu"   // Computer Use
	modLink  = "agent" // Link: the whole computer, its agents too
)

// heldBy is the part that keeps mod on ("": none): Link lends everything, Computer Use a terminal
// with it (kumo, 2026-12-22).
func (c *Config) heldBy(mod string) string {
	switch {
	case mod != modLink && c.linkWanted():
		return "Link"
	case mod == modShell && c.icuEnabled():
		return "Computer Use"
	}
	return ""
}

// setModule turns a part on or off, for every Iridium this computer is given to; one held on by
// another stays (false).
func (c *Config) setModule(mod string, on bool) bool {
	if !on && c.heldBy(mod) != "" {
		return false
	}
	switch mod {
	case modShell:
		c.ShellModOff = !on
	case modICU:
		c.ICUOn = &on
		if on {
			c.ShellModOff = false
		}
	case modLink:
		c.AgentOn = on
		if on {
			c.setModule(modICU, true)
		} else if c.ServerMode == "link" {
			c.ServerMode = "off"
		}
	}
	for i := range c.Servers {
		if s := &c.Servers[i]; s.given() {
			switch {
			case mod == modLink && !on:
				s.Link = false
			case on:
				c.give(s)
			}
		}
	}
	return true
}

// given: this computer is given to s, in part or whole.
func (s Server) given() bool { return !s.Local && (!s.Off || s.CU || s.Link) }

// give gives s every part that is on.
func (c *Config) give(s *Server) {
	s.StandbyOff = false
	s.Off = c.ShellModOff
	if c.icuEnabled() {
		s.CU, s.NoShell = true, false
	}
	if c.AgentOn {
		s.Link, s.Roots = true, nil
	}
}

// takeBack gives s nothing more; it stays in the window's list and does not auto-reconnect.
func (s *Server) takeBack() { s.Off, s.CU, s.Link, s.Standby, s.KeepAlive, s.StandbyOff = true, false, false, false, false, true }

// enableLoggedInStandby turns on 0-privilege keepalive standby for remote servers already signed in
// unless they were explicitly disconnected before (StandbyOff, or pre-upgrade servers that already
// paired/connected and were turned off before StandbyOff existed).
func enableLoggedInStandby(c *Config) bool {
	changed := false
	for i := range c.Servers {
		s := &c.Servers[i]
		if s.Local || s.given() || s.Standby || s.StandbyOff {
			continue
		}
		if hasToken(s.URL) || s.Asked != 0 {
			s.StandbyOff = true
			changed = true
			continue
		}
		if s.LoggedIn {
			s.Standby = true
			changed = true
		}
	}
	return changed
}

// SetICU turns the Computer Use module on or off in app.json.
func SetICU(on bool) error {
	held := false
	_, err := updateConfig(func(c *Config) { held = !c.setModule(modICU, on) })
	if err == nil && held {
		return errors.New("Computer Use stays on while Link is on (ir server off)")
	}
	return err
}

// ICUOn reports whether the Computer Use module is enabled in app.json.
func ICUOn() bool {
	c, _ := loadConfig()
	return c.icuEnabled()
}

// icuEnabled: never chosen, it is on where some Iridium was given it.
func (c Config) icuEnabled() bool {
	if c.ICUOn != nil {
		return *c.ICUOn
	}
	return slices.ContainsFunc(c.Servers, func(s Server) bool { return !s.Local && s.CU })
}

// linkWanted: Link is on, this computer a node as one with its web page is, that page apart
// (kumo, 2026-12-22).
func (c Config) linkWanted() bool { return c.AgentOn || c.ServerMode == "link" }

// Agent-only joins need the computer handshake too. effectiveJoinServer
// keeps shell, files and screen off unless separately enabled.
func (c Config) offersAgents(s Server) bool {
	return c.AgentOn && !s.Local && s.Link
}

func (c Config) effectiveServerMode() string {
	if c.serverOn() {
		return "full"
	}
	if c.linkWanted() {
		return "link"
	}
	return "off"
}

func (c Config) standbyWanted(s Server) bool {
	return !s.Local && !s.StandbyOff && ((s.Standby && s.LoggedIn) || (s.KeepAlive && hasToken(s.URL)))
}

func (c Config) isStandby(s Server) bool {
	return c.standbyWanted(s) && !s.given()
}

func (c Config) joinWanted(s Server) bool {
	if s.Local {
		return false
	}
	return (!s.Off && !c.ShellModOff) || (c.icuEnabled() && s.CU) || c.offersAgents(s) || c.standbyWanted(s)
}

// ServerOn: is this computer's own Iridium on in the settings?
func ServerOn() bool {
	c, _ := loadConfig()
	return c.serverOn()
}

// serverOn: this computer's own Iridium is in the list and not turned off.
func (c Config) serverOn() bool { return c.local() != nil && !c.NoServer }

// Needed: does anything here need the runtime (ir as a service): this computer's own Iridium on,
// or an Iridium joined? Only showing others in the window needs none.
func Needed() bool {
	c, _ := loadConfig()
	return c.needed()
}

func (c Config) needed() bool {
	return c.effectiveServerMode() != "off" || slices.ContainsFunc(c.Servers, c.joinWanted)
}

// Join puts t's Iridiums in the settings, joined under t's terms (this computer's name there too,
// when given).
func Join(t Terms) error {
	c, _ := loadConfig()
	own, _ := localAddress()
	for _, a := range t.Addrs {
		if l := c.local(); a == own || l != nil && l.URL == a {
			return ErrOwn
		}
	}
	_, err := updateConfig(func(c *Config) {
		for _, a := range t.Addrs {
			s := t.server(a)
			fresh := c.server(a) == nil
			if fresh {
				c.Servers = append(c.Servers, Server{URL: a})
			}
			e := c.server(a)
			given := func(k string) bool { return fresh || !slices.Contains(t.Unset, k) }
			e.Off = false
			if given("shell") {
				e.NoShell = s.NoShell
			}
			if given("roots") {
				e.Roots = s.Roots
			}
			if given("cu") {
				e.CU = s.CU
			}
			if given("proxy") {
				e.Proxy = s.Proxy
			}
			e.Code, e.Card, e.Asked = t.Code, t.Card, time.Now().UnixMilli()
			if t.Name != "" {
				e.Computer = t.Name
			}
		}
	})
	return err
}

// ErrOwn: the address is this computer's own Iridium; it is this computer, never joined to itself
// (test instance, 2026-12-07: joined at its own address, the entry was taken as 此电脑 and the
// join said only 未接入).
var ErrOwn = errors.New("这是本机自己的 Iridium，不用加入")

// Rejoin asks for the join to address again, its terms as they are: one not paired yet, stopped
// (declined there, its name refused), pairs again by a card unless it has a join code.
func Rejoin(address string) error {
	_, err := updateConfig(func(c *Config) {
		if e := c.server(address); e != nil && !e.Local {
			e.Off, e.Asked = false, time.Now().UnixMilli()
			if e.Code == "" && !hasToken(address) {
				e.Card = true
			}
		}
	})
	return err
}

// RenameAt makes name this computer's name at the Iridium at address (none: the host name):
// paired, renamed there too, by its TOKEN (join.Rename: ErrNameTaken, ErrBadName), the name it
// has there kept; not yet, what it pairs by.
func RenameAt(ctx context.Context, address, name string) error {
	name = strings.TrimSpace(name)
	if hasToken(address) {
		base, err := join.BaseDir()
		if err != nil {
			return err
		}
		if name, err = join.Rename(ctx, base, address, cmp.Or(name, join.MachineName())); err != nil {
			return err
		}
	}
	if name == join.MachineName() {
		name = ""
	}
	_, err := updateConfig(func(c *Config) {
		if s := c.server(address); s != nil && !s.Local {
			s.Computer = name
		}
	})
	return err
}

// Leave stops joining address (it stays in the window's list, not joined).
func Leave(address string) error {
	a, err := normalize(address)
	if err != nil {
		return err
	}
	found := false
	_, err = updateConfig(func(c *Config) {
		if s := c.server(a); s != nil && (s.given() || c.joinWanted(*s)) {
			s.takeBack()
			found = true
		}
	})
	if err == nil && !found {
		return fmt.Errorf("not joined to %s", a)
	}
	return err
}

// JoinState is this computer's join to an Iridium, as the settings and the runtime say it.
type JoinState struct {
	URL    string
	Status string // what the runtime last said of it; "": none yet
	Up     bool   // connected now
	RTT    int64  // ms, the last round trip while up
	// As the settings have it: this computer's name there, command lines, the only folders
	// (none: all).
	Name  string
	Shell bool
	CU    bool
	Roots []string
}

// JoinStates are the Iridiums the settings join, each with its join's state; running false: no
// runtime follows the settings here (nothing joins).
func JoinStates() (out []JoinState, running bool) {
	rec, running := RuntimeRecord()
	c, _ := loadConfig()
	for _, u := range Joined() {
		st := JoinState{URL: u, Status: rec.Joins[u], Up: rec.Links[u].Up, RTT: rec.Links[u].RTT}
		if s := c.server(u); s != nil {
			st.Name, st.Shell, st.CU, st.Roots = s.computerName(), !s.Off && !c.ShellModOff && !s.NoShell, c.icuEnabled() && s.CU, s.Roots
		}
		out = append(out, st)
	}
	return out, running
}

// JoinStatus is the join to address (normalized), as JoinStates says it; ok false: not joined.
func JoinStatus(address string) (st JoinState, running, ok bool) {
	all, running := JoinStates()
	for _, s := range all {
		if s.URL == address {
			return s, running, true
		}
	}
	return JoinState{}, running, false
}

// Paired: a TOKEN for the Iridium at address is kept here; its join needs no pairing.
func Paired(address string) bool { return hasToken(address) }

// Normalize is address as the settings keep one.
func Normalize(address string) (string, error) { return normalize(address) }

// Joined are the Iridiums the settings join.
func Joined() []string {
	c, _ := loadConfig()
	var out []string
	for _, s := range c.Servers {
		if c.joinWanted(s) && !slices.Contains(out, s.URL) {
			out = append(out, s.URL)
		}
	}
	return out
}

// RuntimeRecord is the running runtime's record; ok false: none runs.
func RuntimeRecord() (Record, bool) {
	for _, r := range Running() {
		if r.Kind == "runtime" {
			return r, true
		}
	}
	return Record{}, false
}
