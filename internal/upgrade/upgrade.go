// Package upgrade runs what an Iridium does once, the first time it starts past the release a
// step is of: data an older one left made as this one keeps it, so that no code goes on reading
// it as it was (kumo, 2026-12-05). Each step done is kept (Prefix + its name) and never run
// again; one that failed is tried again at the next start. A step is deleted once every instance
// is past it.
//
// Steps run in three phases of a daemon's start: before its sessions are loaded (what is on disk:
// cmd/iridium), after they are known and before any is taken up (server.AfterLoad), and as the
// server is made (server/upgrade.go). Each named "<release>-<what>".
package upgrade

import "time"

// Prefix is where each step done is kept: Prefix + its name.
const Prefix = "upgrade:"

// KV is where the marks are kept (the store's meta table).
type KV interface {
	Kept(key string) string
	Keep(key, value string) error
}

// Step is one thing done once.
type Step struct {
	Name string
	Run  func() error
}

// Run runs each of steps not yet done, in order; ran: there was one.
func Run(kv KV, steps []Step, logf func(string, ...any)) (ran bool) {
	for _, u := range steps {
		if kv.Kept(Prefix+u.Name) != "" {
			continue
		}
		ran = true
		at := time.Now()
		if err := u.Run(); err != nil {
			logf("upgrade %s: %v (tried again at the next start)", u.Name, err)
			continue
		}
		if err := kv.Keep(Prefix+u.Name, time.Now().UTC().Format(time.RFC3339)); err != nil {
			logf("upgrade %s: %v", u.Name, err)
		}
		logf("upgrade %s done in %s", u.Name, time.Since(at).Round(time.Millisecond))
	}
	return ran
}
