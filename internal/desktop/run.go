package desktop

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Options are what one start of the window was given.
type Options struct {
	NoServer bool // no Iridium of this computer's own (not started, nor put in the list)
}

// Terms are what a join's Iridiums may do here (iridium computer join, the page's line, the
// --join of a service of before): the same for each of them.
type Terms struct {
	Addrs   []string // normalized
	Name    string   // this computer's name there; "": the one it has there, else the host name
	Roots   []string // the only folders served (absolute); none: all
	NoShell bool     // no command lines
	Proxy   bool     // fetch iridium through them (Server.Proxy)
	Code    string   // a join code to come in by (Server.Code)
	Card    bool     // no code: pair by a card there (Server.Card)
	// Unset: of "roots", "shell", "proxy", the ones not given: an entry there already keeps its
	// own (a join run again to rename it widened its folders to all, test instance, 2026-12-07).
	Unset []string
}

// ParseTerms makes Terms of the flags' words: addresses normalized, folders made absolute.
func ParseTerms(addrs []string, name, roots string, noShell bool) (Terms, error) {
	t := Terms{Name: name, NoShell: noShell}
	for _, a := range addrs {
		n, err := normalize(a)
		if err != nil {
			return t, err
		}
		if !slices.Contains(t.Addrs, n) {
			t.Addrs = append(t.Addrs, n)
		}
	}
	for _, r := range strings.Split(roots, ",") {
		if r = strings.TrimSpace(r); r != "" {
			abs, err := filepath.Abs(r)
			if err != nil {
				return t, err
			}
			t.Roots = append(t.Roots, abs)
		}
	}
	return t, nil
}

// server is the list's entry for address under these terms, joined.
func (t Terms) server(address string) Server {
	return Server{URL: address, NoShell: t.NoShell, Roots: t.Roots, Proxy: t.Proxy, Computer: t.Name}
}

// ImportJoins puts the joins a service of before says on its command line (iridium serve --join
// <address> --name … --roots … --no-shell) in the settings, once each (Config.Imported): joined
// under those terms, one in the list already (shown in the window, not joined) too. Later starts
// leave each as the settings have it then (left, renamed). The addresses put in.
func ImportJoins(t Terms) ([]string, error) {
	var added []string
	_, err := updateConfig(func(c *Config) {
		for _, a := range t.Addrs {
			if slices.Contains(c.Imported, a) {
				continue
			}
			c.Imported = append(c.Imported, a)
			added = append(added, a)
			e := c.server(a)
			if e == nil {
				c.Servers = append(c.Servers, t.server(a))
				continue
			}
			if e.Local {
				continue
			}
			e.Off, e.NoShell, e.Roots, e.Proxy = false, t.NoShell, t.Roots, t.Proxy
			if t.Name != "" {
				e.Computer = t.Name
			}
		}
	})
	return added, err
}

// RunJoins joins the Iridiums the settings join, following the settings as they change, till ctx
// ends: what the runtime does of them, for a service of before that runs no runtime (iridium serve
// --join …, its joins imported: ImportJoins). Its record is the runtime's, so what reads that
// (iridium computer, ir status) reads this; ir start puts the runtime in its place. A grant one
// of them asks for is asked at the terminal it runs in, and with none (a service) turned down.
// update: the executor follows its Iridium's release (no server of this computer's runs in the
// same process to update the binary).
func RunJoins(ctx context.Context, update bool, logf func(string, ...any)) {
	j := &Joins{Terminal: true, Logf: logf, Update: update, Settings: true, Record: &Record{Kind: "runtime", JoinsOnly: true}}
	defer j.Stop()
	var seen time.Time
	for {
		if p, err := configPath(); err == nil {
			if t := modTime(p); seen.IsZero() || !t.Equal(seen) {
				seen = t
				if c, err := loadConfig(); err != nil {
					logf("joins: settings: %v", err)
				} else {
					j.Sync(joinsOf(c))
				}
			}
		}
		j.Save()
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
