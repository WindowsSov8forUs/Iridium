package server

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/upgrade"
)

// The upgrade steps of a daemon's start before the server is made (internal/upgrade): those
// before its sessions are loaded (BeforeLoad), and those after, before any is taken up
// (AfterLoad). The server's own are in upgrade.go.

// BeforeLoad runs the steps of what an older Iridium left on disk, before the sessions it hosts
// are loaded (session.Manager.Load): l is the launcher their holders run under.
func BeforeLoad(cfg config.Config, st *store.Store, l platform.Launcher, logf func(string, ...any)) (ran bool) {
	unitPrefix := cmp.Or(cfg.UnitPrefix, session.UnitPrefix)
	return upgrade.Run(st, []upgrade.Step{
		{Name: "0.2.109-link-sessions", Run: func() error { return upgradeLinkSessions(cfg.StatePath(), st, l, unitPrefix, logf) }},
		{Name: "0.2.121-quota-machines", Run: func() error { return upgradeQuota(cfg.StatePath(), logf) }},
		{Name: "0.2.126-node-ids", Run: func() error { return upgradeNodeIDs(st, logf) }},
		{Name: "0.2.127-rename-leftovers", Run: func() error { return upgradeRenameLeftovers(st, logf) }},
		{Name: "0.2.127-github-reseal", Run: func() error {
			n, err := st.ResealGitHub()
			if err == nil {
				logf("server: upgrade: %d GitHub bindings resealed", n)
			}
			return err
		}},
		{Name: "0.3.2-quota-providers", Run: func() error { return session.UpgradeBalanceProviders(cfg.StatePath()) }},
		{Name: "0.3.2-bot-users", Run: func() error {
			n, err := st.BotUsers()
			if err == nil && n > 0 {
				logf("server: upgrade: %d Bots are logins of this node now", n)
			}
			return err
		}},
	}, logf)
}

// upgradeNodeIDs: this node's ID made, the app ir_web made it, and every identity kept written
// whole (store.NodeIDs; docs/node.md "身份"). Before the gate reads the node's logins.
func upgradeNodeIDs(st *store.Store, logf func(string, ...any)) error {
	rep, err := st.NodeIDs()
	if err != nil {
		return err
	}
	if rep.Backup == "" {
		logf("server: upgrade: node %s, nothing to write whole", rep.Node)
		return nil
	}
	keys := make([]string, 0, len(rep.Changed))
	for k := range rep.Changed {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		logf("server: upgrade: node %s: %s %d", rep.Node, k, rep.Changed[k])
	}
	logf("server: upgrade: node %s, a copy before it at %s", rep.Node, rep.Backup)
	return nil
}

// upgradeRenameLeftovers: what 0.2.126's rename of a linked Iridium's app to its node ID left
// under its old ID renamed again (store.RenameLeftovers).
func upgradeRenameLeftovers(st *store.Store, logf func(string, ...any)) error {
	renamed, err := st.RenameLeftovers()
	for old, next := range renamed {
		logf("server: upgrade: what app %s left renamed to its node ID %s", old, next)
	}
	return err
}

// AfterLoad runs the steps of a start with the sessions known (m.Load) and none taken up, no
// server made: nothing else reads or writes what they change.
func AfterLoad(cfg config.Config, m *session.Manager, logf func(string, ...any)) {
	upgrade.Run(m.Store(), []upgrade.Step{
		{Name: "0.2.109-own-channels", Run: func() error { return moveOwn(cfg, m, logf) }},
		{Name: "0.2.111-no-own-channel", Run: func() error { return noOwn(cfg, m, logf) }},
	}, logf)
}

// upgradeLinkSessions: each session of the kind ("link") an Iridium had for another Iridium's
// agent before 0.2.108 is kept as that Iridium's (a far row, pending: it is asked to carry it on
// the next time it connects, openPending), its last state the kind it was; whose it is not known
// (no link:<id> kept), it is no session any more. Either way its holder is stopped and its
// directory put aside (released/).
func upgradeLinkSessions(state string, st *store.Store, l platform.Launcher, unitPrefix string, logf func(string, ...any)) error {
	metas, err := filepath.Glob(filepath.Join(session.HoldRoot(state), "*", session.MetaFile))
	if err != nil {
		return err
	}
	for _, p := range metas {
		var mt struct {
			ID    string    `json:"id"`
			Agent api.Agent `json:"agent"`
		}
		dir := filepath.Dir(p)
		if readJSONFile(p, &mt) != nil || mt.ID != filepath.Base(dir) || mt.Agent != "link" {
			continue
		}
		var old struct {
			App   string `json:"app"`
			Login string `json:"login"`
		}
		if v := st.Kept("link:" + mt.ID); v != "" && json.Unmarshal([]byte(v), &old) == nil && old.App != "" {
			var far struct {
				Kind api.Agent `json:"kind"`
			}
			_ = readJSONFile(filepath.Join(dir, "far-record.json"), &far)
			kind := cmp.Or(far.Kind, api.Agent(old.Login))
			b, _ := json.Marshal(farRow{App: old.App, Login: old.Login, Kind: kind, Pending: true})
			if err := st.Keep(farPrefix+mt.ID, string(b)); err != nil {
				return err
			}
			if st.Kept(farStatePrefix+mt.ID) == "" {
				b, _ := json.Marshal(api.SessionState{Session: api.Session{ID: mt.ID, Agent: kind}})
				if err := st.Keep(farStatePrefix+mt.ID, string(b)); err != nil {
					return err
				}
			}
			logf("server: session %s is another Iridium's (app %s) now", mt.ID, old.App)
		} else {
			logf("server: session %s of another Iridium: whose it is not known; put aside", mt.ID)
		}
		if err := session.PutAside(state, l, unitPrefix+mt.ID, mt.ID); err != nil {
			return err
		}
		if err := st.Keep("link:"+mt.ID, ""); err != nil {
			return err
		}
	}
	return nil
}

func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// upgradeQuota: the quota an earlier Iridium kept of another computer's login (session.UpgradeQuota)
// is dropped, once; it was left out at each read before.
func upgradeQuota(state string, logf func(string, ...any)) error {
	n, err := session.UpgradeQuota(state)
	if err != nil {
		return err
	}
	if n > 0 {
		logf("server: upgrade: %d quotas of another computer dropped", n)
	}
	return nil
}
