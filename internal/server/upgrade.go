package server

import (
	"cmp"
	"encoding/json"
	"os"
	"regexp"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/upgrade"
)

// What this Iridium does once as the server is made (internal/upgrade: the steps of the other
// phases of a start are in upgrade_start.go). Append a step to upgrades; it runs after those
// before it.

const upgradePrefix = upgrade.Prefix

type upgradeStep struct {
	name string
	run  func(s *Server) error
}

var upgrades = []upgradeStep{
	{"0.2.109-file-refs", (*Server).upgradeFileRefs},
	{"0.2.109-shares", (*Server).upgradeShares},
	{"0.2.109-usage-machine", (*Server).upgradeUsageMachine},
	{"0.2.109-models", (*Server).upgradeModels},
	{"0.2.111-usage-link", (*Server).upgradeUsageLink},
	{"0.2.111-nicks", (*Server).upgradeNicks},
	{"0.2.112-no-dm", (*Server).upgradeNoDM},
	{"0.2.120-wake-web", (*Server).upgradeWakeWeb},
}

// gatedUpgrades run once the gate is open: they need the people (persons, Tag). 0.2.113's names
// ran before it, and the main instance's channels had a name to settle: the server stopped on a
// nil gate at each start.
var gatedUpgrades = []upgradeStep{
	{"0.2.113-names", (*Server).upgradeNames},
	{"0.2.114-role-names", (*Server).upgradeRoleNames},
	{"0.2.114-link-logins", (*Server).upgradeLinkLogins},
	{"0.2.115-owner", (*Server).upgradeOwner},
	{"0.2.115-dsh-plugin", (*Server).upgradeDshPlugin},
	{"0.2.115-node-name", (*Server).upgradeNodeName},
}

// upgrade runs each step of list not yet done, in order.
func (s *Server) upgrade(list []upgradeStep) {
	steps := make([]upgrade.Step, len(list))
	for i, u := range list {
		steps[i] = upgrade.Step{Name: u.name, Run: func() error { return u.run(s) }}
	}
	upgrade.Run(s.st, steps, s.logf)
}

// upgradeFileRefs: a message names its files by references of the session it is shown under
// (satori fileOwner: the channel, or the agent whose words it is). Ones from before 0.2.109 may
// name them by another's, the session they were given to then (a session made a channel since;
// a picture uploaded into one agent of a channel): each such file is given a link of its own
// (files.Link, good in any session), and the message names it by that.
func (s *Server) upgradeFileRefs() error {
	ms, err := s.st.MessagesWithFiles()
	if err != nil {
		return err
	}
	fixed, lost := 0, 0
	for _, row := range ms {
		var d channel.Data
		if json.Unmarshal([]byte(row.Data), &d) != nil || len(d.Files) == 0 {
			continue
		}
		owner := row.Channel
		if !d.Sent {
			owner = cmp.Or(d.Session, row.Channel)
		}
		changed := false
		for i, f := range d.Files {
			if f.Ref == "" || s.knownRef(owner, f.Ref) {
				continue
			}
			at, p := s.refElsewhere(row.Channel, owner, f)
			if p == "" {
				lost++
				continue
			}
			l, err := s.files.Link(at, p)
			if err != nil {
				lost++
				continue
			}
			d.Files[i].Ref = strings.TrimPrefix(l.Link, "ir:")
			changed = true
		}
		if !changed {
			continue
		}
		b, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if err := s.st.SetChannelMessageData(row.Channel, row.Seq, string(b)); err != nil {
			return err
		}
		fixed++
	}
	s.logf("server: upgrade: %d messages' files named anew, %d files found nowhere (left as they are)", fixed, lost)
	return nil
}

// knownRef: ref is a file of session id's here (or a link, any session's).
func (s *Server) knownRef(id, ref string) bool {
	_, err := s.files.Lookup(id, ref)
	return err == nil
}

// refElsewhere is the session and path f, named not by owner's reference, is of: one of
// channel's agents here, or the session an upload of f's path was given to.
func (s *Server) refElsewhere(ch, owner string, f api.FileRef) (string, string) {
	tried := map[string]bool{owner: true}
	try := func(id string) (string, string) {
		if id == "" || tried[id] || s.far.Far(id) != "" {
			return "", ""
		}
		tried[id] = true
		if p, err := s.files.Lookup(id, f.Ref); err == nil {
			return id, p
		}
		return "", ""
	}
	for _, a := range append([]string{ch}, s.ch.Agents(ch)...) {
		if at, p := try(a); p != "" {
			return at, p
		}
	}
	for _, id := range s.files.UploadSessions(f.Path) {
		if at, p := try(id); p != "" {
			return at, p
		}
	}
	return "", ""
}

// upgradeUsageMachine: a usage row from before the rows said where they ran (store migration 58)
// is given the computer its session is at (a hosted session's executor; any other, this one).
func (s *Server) upgradeUsageMachine() error {
	ids, err := s.st.UsageSessionsUnplaced()
	if err != nil {
		return err
	}
	for _, id := range ids {
		mid, _ := s.m.MachineOf(id)
		if err := s.st.PlaceUsage(id, mid); err != nil {
			return err
		}
	}
	s.logf("server: upgrade: the usage of %d sessions placed", len(ids))
	return nil
}

// upgradeUsageLink: the use of a session this Iridium ran for another (B) was counted to "link"
// before 0.2.111, no app or login here (the usage page said 已删除). Each such row is B's: the one
// its session is run for (drivenFor), or, that note gone (B done with it), the one Iridium
// linked here if there is one alone. Who called it at B was not kept: B's own (Via none).
func (s *Server) upgradeUsageLink() error {
	ids, err := s.st.UsageSessionsBy(oldLinkUsage)
	if err != nil || len(ids) == 0 {
		return err
	}
	only := ""
	if s.links != nil {
		if ls := s.links.List(); len(ls) == 1 {
			only = linkPeer{s: s, l: serverlink.Link{ID: ls[0].ID, App: ls[0].App}}.whose()
		}
	}
	var moved int64
	lost := 0
	for _, id := range ids {
		whose := cmp.Or(s.drivenFor(id), only)
		if whose == "" {
			lost++
			continue
		}
		n, err := s.st.RecountUsage(id, oldLinkUsage, whose)
		if err != nil {
			return err
		}
		moved += n
	}
	s.logf("server: upgrade: %d usage rows of %d sessions run for another Iridium counted to it; %d sessions not known whose", moved, len(ids)-lost, lost)
	return nil
}

// oldLinkUsage is what the use of a session run for another Iridium was counted to before 0.2.111.
const oldLinkUsage = "link"

// upgradeModels: a model kept as an older Iridium named it, a session's or a role's, named as
// now (harness.ModelNamer: dsh's of before 2026-11-08, of no provider).
func (s *Server) upgradeModels() error {
	n, err := s.m.UpgradeModels()
	if err != nil {
		return err
	}
	s.logf("server: upgrade: %d models named as now", n)
	return nil
}

// oldDefaultNick is a nick Iridium gave an agent before 0.2.111 as it joined a channel, not one
// chosen: its harness's name (agy's also by its Gemini model's code name) and hex digits of its
// session's id (Claude-b134).
var oldDefaultNick = regexp.MustCompile(`^(Agent|Claude|Codex|DeepSeek|Pi|Agy|Gemini|Argon|Hydrogen|Neon)-[0-9a-f]{4,}$`)

// upgradeNicks: before 0.2.111 Iridium gave each agent a nick (Claude-b134; a role's session its
// role's name, with hex digits of its own id after it where another had that: 克劳德大小姐-e444).
// Now an agent has none till it chooses one, and goes by its name (docs/channels.md "称呼"):
// those given are taken back; one chosen (Rin, Haku) stays. One of a session another Iridium runs
// is taken back too: its nick is that Iridium's (docs/link.md).
func (s *Server) upgradeNicks() error {
	nicks, err := s.st.OldNicks()
	if err != nil {
		return err
	}
	far, err := s.st.KeptUnder(farPrefix)
	if err != nil {
		return err
	}
	n := 0
	for id, nick := range nicks {
		if _, isFar := far[farPrefix+id]; !isFar && !oldDefaultNick.MatchString(nick) && !withOwnDigits(nick, id) {
			continue
		}
		if err := s.st.ForgetOldNick(id); err != nil {
			return err
		}
		n++
	}
	s.ch.Reread()
	s.logf("server: upgrade: %d nicks Iridium gave taken back", n)
	return nil
}

// withOwnDigits: nick is a name, "-" and hex digits that begin session's id (its hex digits, a
// dsh "session-" left out): one Iridium gave before 0.2.111 (克劳德大小姐-e444).
func withOwnDigits(nick, session string) bool {
	i := strings.LastIndex(nick, "-")
	if i <= 0 || len(nick)-i-1 < 4 {
		return false
	}
	digits := strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') {
			return r
		}
		return -1
	}, strings.ToLower(strings.TrimPrefix(session, "session-")))
	tail := nick[i+1:]
	return strings.Trim(tail, "0123456789abcdef") == "" && strings.HasPrefix(digits, tail)
}

// upgradeNoDM: Iridium has no private chats (kumo, 2026-12-06). Two people's channel was an
// ordinary channel marked by "dm:<the two>" kept in the store (seen by those two alone, never
// joined by an agent by itself); the marks are deleted, and each such channel is an ordinary one
// from now on, its members and messages as they are.
func (s *Server) upgradeNoDM() error {
	n, err := s.st.ForgetKeptUnder("dm:")
	if err != nil {
		return err
	}
	s.logf("server: upgrade: %d private chats made ordinary channels", n)
	return nil
}

// upgradeWakeWeb: a channel made at the page before 0.2.120 had its first agent woken by all of
// ir_web's logins ("ir_web/*", makerOn), a choice 唤醒 has no row for, said as the app (Ir-Web).
// Each of ir_web's logins is a person now, and they are all the members the page has: every such
// entry of a subscription's senders is everyone's ("*", 全体成员), as the page names it.
func (s *Server) upgradeWakeWeb() error {
	n, err := s.st.FromRenamed(channel.AppMember(api.WebApp), channel.Everyone)
	if err != nil {
		return err
	}
	s.ch.Reread()
	s.logf("server: upgrade: %d subscriptions of all of ir_web made everyone's", n)
	return nil
}

// upgradeNames: an agent's nick (one in all of this Iridium) is its name since 0.2.113, and its
// name in a channel is its member's (docs/channels.md "称呼", kumo, 2026-12-06). Each nick becomes
// its agent's name; one with none has no name (it is asked to choose one). In a channel where two
// go by one name now, the later to join is "<name>-2" there (-3…).
func (s *Server) upgradeNames() error {
	n, err := s.st.NicksToNames()
	if err != nil {
		return err
	}
	s.ch.Reread()
	if err := s.ch.Settle(); err != nil {
		return err
	}
	s.logf("server: upgrade: %d nicks made names", n)
	return nil
}

// upgradeRoleNames gives each session started as a role, with no name since 0.2.113, the role's
// name back (store.RoleNamesBack), then settles the channels' names as upgradeNames does.
func (s *Server) upgradeRoleNames() error {
	n, err := s.st.RoleNamesBack()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	s.ch.Reread()
	if err := s.ch.Settle(); err != nil {
		return err
	}
	s.logf("server: upgrade: %d sessions have their role's name back", n)
	return nil
}

// upgradeLinkLogins: another Iridium's logins here are its kinds of agent, one each (0.2.114,
// link.Check): one named apart (a role's name, Fable, Claude beside claude) goes, and leaves the
// channels, as do the rows of apps and logins removed before they left with them (revoked).
func (s *Server) upgradeLinkLogins() error {
	ls, err := s.st.Logins()
	if err != nil {
		return err
	}
	n := 0
	for _, l := range ls {
		if info, ok := s.gate().Endpoint(l.App); !ok || info.Type != linkAppType || api.Agent(l.ID).Known() {
			continue
		}
		if _, err := s.st.DeleteLogin(l.App, l.ID); err != nil {
			return err
		}
		n++
	}
	if ls, err = s.st.Logins(); err != nil {
		return err
	}
	there := map[string]bool{}
	for _, l := range ls {
		there[l.App+"/"+l.ID] = true
	}
	left := s.leaveAll(func(m string) bool {
		app, login, ok := strings.Cut(m, "/")
		if !ok || app == gate.HostID || app == gate.WebApp {
			return false
		}
		if _, ok := s.gate().Endpoint(app); !ok {
			return true
		}
		return login != "*" && !there[m]
	})
	s.logf("server: upgrade: %d logins of other Iridiums not a kind of agent removed; %d channel rows of ones gone", n, left)
	return nil
}

// upgradeOwner splits the host's "local" by what it meant (docs/node.md "升级"): a person (its
// window, its ir, its page) is a login of ir_web: the first not a guest, else one made, named as
// this machine's person was (the host's own name), else after the system account; Iridium's own
// words are system's (store.MergeLocal). The face the host had of its own (the desktop app's user)
// becomes that login's, where it has none. Run once, as 0.2.116 did; no mark is kept on the login
// (no owner since, kumo 2026-12-07), and on a fresh install, with nothing of the host's, no one is
// made.
func (s *Server) upgradeOwner() error {
	var info gate.EndpointInfo
	if ps := s.people(true); len(ps) > 0 {
		info = ps[0]
	} else if left, err := s.st.LocalLeft(); err != nil || len(left) == 0 {
		return err // a fresh install: nothing of the host's, no one made
	} else {
		var err error
		if info, err = s.newPerson(s.st.Kept("host:name")); err != nil {
			return err
		}
		s.logf("server: upgrade: the host's person made: %s", info.Name)
	}
	rep, err := s.st.MergeLocal(info.ID, info.Name)
	if err != nil {
		return err
	}
	s.logf("server: upgrade: %s", rep)
	if img, _, ok, err := s.st.Avatar("host:face"); err == nil && ok && info.Avatar == "" {
		if _, err := s.gate().UpdateProfile(info.ID, gate.Profile{Avatar: img}); err != nil {
			s.logf("server: upgrade: the host's face to %s: %v", info.Name, err)
		}
	}
	if left, err := s.st.LocalLeft(); err == nil && len(left) > 0 {
		s.logf("server: upgrade: rows naming local left: %v", left)
	}
	return nil
}

// upgradeDshPlugin archives the sessions the dsh plugin told of at other machines (docs/node.md
// "升级"): a computer runs no agent since 2026-12-04, and they filled the list.
func (s *Server) upgradeDshPlugin() error {
	dir := s.cfg.StatePath()
	if dir == "" {
		return nil
	}
	ids, err := discover.RemoteSessionsIn(dir)
	if err != nil {
		return err
	}
	n := 0
	for id, size := range ids {
		if row, ok, err := s.st.ShownRow(string(discover.RemoteAgent), id); err == nil && ok && !row.Shown {
			continue
		}
		if err := s.st.Hide(string(discover.RemoteAgent), id, size, 0); err != nil {
			return err
		}
		n++
	}
	s.logf("server: upgrade: %d of the dsh plugin's %d sessions archived", n, len(ids))
	return nil
}

// upgradeNodeName gives this node the name it had by default (docs/node.md "名字": the system's
// host name, its first label), kept, where it has none of its own and no app has that name.
func (s *Server) upgradeNodeName() error {
	if s.st.Kept(serverNameKey) != "" {
		return nil
	}
	n := defaultNodeName()
	if n == "" {
		return nil
	}
	// Not CheckName: this node's own name, unset, is the host name already (ownName).
	for _, e := range s.gate().Access().Endpoints {
		if gate.NameKey(e.Name) == gate.NameKey(n) {
			s.logf("server: upgrade: node name %q: %s has it", n, e.ID)
			return nil
		}
	}
	return s.st.Keep(serverNameKey, n)
}

// defaultNodeName is this machine's host name as a node's name: its first label (kumo-mac.local:
// kumo-mac), as names are written (gate.NormalizeName); "" none such.
func defaultNodeName() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(strings.TrimSpace(h), ".")
	n, err := gate.NormalizeName(h)
	if err != nil {
		return ""
	}
	return n
}
