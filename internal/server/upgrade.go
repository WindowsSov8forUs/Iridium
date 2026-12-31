package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/computer/join"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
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

// oldWebApp is the built-in app of this node's people before 0.2.126 (store.NodeIDs made it the
// node's ID), as the steps before it read what was kept.
const oldWebApp = "ir_web"

var upgrades = []upgradeStep{
	{"0.2.109-file-refs", (*Server).upgradeFileRefs},
	{"0.2.109-shares", (*Server).upgradeShares},
	{"0.2.109-usage-machine", (*Server).upgradeUsageMachine},
	{"0.2.109-models", (*Server).upgradeModels},
	{"0.2.111-usage-link", (*Server).upgradeUsageLink},
	{"0.2.111-nicks", (*Server).upgradeNicks},
	{"0.2.112-no-dm", (*Server).upgradeNoDM},
	{"0.2.120-wake-web", (*Server).upgradeWakeWeb},
	{"0.2.121-link-kinds", (*Server).upgradeLinkKinds},
	{"0.2.121-link-offers", (*Server).upgradeLinkOffers},
	{"0.2.121-attached-links", (*Server).upgradeAttachedLinks},
	{"0.2.121-no-manual-ask", (*Server).upgradeNoManualAsk},
	{"0.2.121-secret-scope", (*Server).upgradeSecretScope},
	{"0.2.121-script-makers", (*Server).upgradeScriptMakers},
	{"0.2.121-far-ids", (*Server).upgradeFarIDs},
	{"0.2.122-link-usage-agents", (*Server).upgradeLinkUsageAgents},
	{"0.2.122-usage-models", (*Server).upgradeUsageModels},
	{"0.2.123-far-cards", (*Server).upgradeFarCards},
	{"0.2.124-far-login-kind", (*Server).upgradeFarLoginKind},
	{"0.2.124-wake-gone", (*Server).upgradeWakeGone},
	{"0.3.0-drop-web-token", (*Server).upgradeDropWebToken},
	{"0.3.0-agent-avatar-layers", (*Server).upgradeAgentAvatarLayers},
	{"0.3.0-far-agent-ids", (*Server).upgradeFarAgentIDs},
	{"0.3.0-ownership-backfill", (*Server).upgradeOwnershipBackfill},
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
	{"0.2.121-computer-groups", (*Server).upgradeComputerGroups},
	{"0.2.122-link-login-names", (*Server).upgradeLinkLoginNames},
	{"0.2.123-at-places", (*Server).upgradeAtPlaces},
	{"0.2.123-computer-type", (*Server).upgradeComputerType},
	{"0.2.125-own-agent-logins", (*Server).upgradeOwnAgentLogins},
	{"0.3.0-active-names", (*Server).upgradeActiveNames},
	{"0.3.0-held-sessions", (*Server).upgradeHeldSessions},
	{"0.3.0-drop-memories", (*Server).upgradeDropMemories},
	{"0.3.0-access", (*Server).upgradeAccess},
	{"0.3.0-access-invites", func(s *Server) error { return s.st.UpgradeInviteAccess() }},
	{"0.3.0-link-access", (*Server).upgradeLinkAccess},
	{"0.3.0-drop-link-master", (*Server).upgradeDropLinkMaster},
	{"0.3.0-ir-places", (*Server).upgradeIrPlaces},
	{"0.3.0-host-master", (*Server).upgradeHostMaster},
	{"0.3.0-personal-computers", (*Server).upgradePersonalComputers},
	{"0.3.0-unbind-computer-groups", (*Server).upgradeUnbindComputerGroups},
	{"0.3.0-archive-released-peer-sessions", (*Server).upgradeArchiveReleasedPeerSessions},
	{"0.3.0-archive-orphan-channel-agents", (*Server).upgradeArchiveOrphanChannelAgents},
	{"0.3.0-secret-access", func(s *Server) error { return s.st.UpgradeSecretAccess() }},
	{"0.3.0-actor-access", (*Server).upgradeActorAccess},
	{"0.3.0-clamp-link-members", (*Server).upgradeClampLinkMembers},
	{"0.3.0-drop-link-ceiling", (*Server).upgradeDropLinkCeiling},
	{"0.3.0-normalize-multihop-usage", (*Server).upgradeNormalizeMultiHopUsage},
}

// upgradeNormalizeMultiHopUsage collapses multi-hop "<peerA>/<peerB>/<login>" rows in usage down
// to terminal = "<peerB>/<login>" (setting via = <peerA> when empty), while leaving local Bot
// logins ("<self>/<botApp>/<botLogin>") untouched.
func (s *Server) upgradeNormalizeMultiHopUsage() error {
	isLocalBot := func(app string) bool {
		if app == s.self {
			return false
		}
		info, ok := s.gate().Endpoint(app)
		return ok && info.Type != linkAppType && !info.Host()
	}
	n, err := s.st.NormalizeUsageTerminals(func(terminal string) (string, string, bool) {
		first, rest, ok := ident.Split(terminal)
		if !ok || !ident.ValidNode(first) || rest == "" {
			return "", "", false
		}
		second, tail, ok2 := ident.Split(rest)
		if !ok2 || !ident.ValidNode(second) || tail == "" {
			return "", "", false
		}
		if first == s.self && isLocalBot(second) {
			return "", "", false
		}
		via := ""
		if first != s.self {
			via = first
		}
		cur := rest
		for {
			n1, r1, ok3 := ident.Split(cur)
			if !ok3 || !ident.ValidNode(n1) || r1 == "" {
				break
			}
			n2, r2, ok4 := ident.Split(r1)
			if !ok4 || !ident.ValidNode(n2) || r2 == "" {
				break
			}
			if n1 == s.self && isLocalBot(n2) {
				break
			}
			cur = r1
		}
		return cur, via, cur != terminal
	})
	if err != nil {
		return err
	}
	if n > 0 {
		s.logf("server: upgrade: %d multi-hop usage rows normalized", n)
	}
	return nil
}

// webUpgrades run once the web is there too: they list the people as the apps' list has them
// (allApps: their passkeys and browsers).
var webUpgrades = []upgradeStep{
	{"0.3.0-wake-people", (*Server).upgradeWakePeople},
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

// upgradeAttachedLinks: a file attached by its path (ir's -a, message.create's _data.paths, POST
// …/attach) was given a ref kept in memory alone before 0.2.121: after a restart a message of a
// channel (no record to find it in again) showed nothing where it was. The message keeps the
// file's path; each such file still there is given a link (files.Relink, of the session the ref
// was given in: the message's owner or its channel), and the message names it by that. One gone
// is lost: nothing kept its bytes.
func (s *Server) upgradeAttachedLinks() error {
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
			if f.Ref == "" || files.IsLink(f.Ref) || s.knownRef(owner, f.Ref) {
				continue
			}
			id, err := s.files.Relink(owner, f.Ref, f.Path)
			if err != nil && owner != row.Channel {
				id, err = s.files.Relink(row.Channel, f.Ref, f.Path)
			}
			if err != nil {
				lost++
				continue
			}
			d.Files[i].Ref = id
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
	s.logf("server: upgrade: %d messages' attached files given links, %d files gone (left as they are)", fixed, lost)
	return nil
}

// upgradeNoManualAsk: the ask for manual approval (kind "manual", its request "manual-<uuid>";
// kumo, 2026-11-25) is gone since 0.2.121, the one step asked (…/confirm) in its place. A
// channel's message of one, kept past its close, is dropped: nothing reads that kind now.
func (s *Server) upgradeNoManualAsk() error {
	ms, err := s.st.AskMessages()
	if err != nil {
		return err
	}
	n := 0
	for _, m := range ms {
		var d channel.Data
		_ = json.Unmarshal([]byte(m.Data), &d)
		_, request, _ := strings.Cut(strings.TrimPrefix(m.Ref, "ask:"), ":")
		if !strings.HasPrefix(request, "manual-") && (d.Asked == nil || d.Asked.Kind != "manual") {
			continue
		}
		if err := s.st.DropChannelMessage(m.Channel, m.Seq); err != nil {
			return err
		}
		n++
	}
	s.logf("server: upgrade: %d messages of asks for manual approval dropped", n)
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
		drivenWhose, _, _ := strings.Cut(s.st.Kept(oldDrivenPrefix+id), "/")
		whose := cmp.Or(drivenWhose, only)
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
const (
	oldLinkUsage    = "link"
	oldDrivenPrefix = "driven:"
	oldJoinedPrefix = "joined:"
	oldDrovePrefix  = "drove:"
)

// upgradeDropWebToken removes the file the web layer's own TOKEN was kept in: it is in memory only
// (webapp.AppToken).
func (s *Server) upgradeDropWebToken() error {
	if err := os.Remove(filepath.Join(s.cfg.StatePath(), "web-token")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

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
	n, err := s.st.FromRenamed(oldWebApp+"/*", channel.Everyone)
	if err != nil {
		return err
	}
	s.ch.Reread()
	s.logf("server: upgrade: %d subscriptions of all of ir_web made everyone's", n)
	return nil
}

// upgradeNames: an agent's nick (one in all of this Iridium) is its name since 0.2.113, and its
// name in a channel is its member's (docs/channels.md "称呼", kumo, 2026-12-06). Each nick becomes
// its agent's name; one with none is asked to choose one.
func (s *Server) upgradeNames() error {
	n, err := s.st.NicksToNames()
	if err != nil {
		return err
	}
	s.ch.Reread()
	s.logf("server: upgrade: %d nicks made names", n)
	return nil
}

// upgradeRoleNames gives each session started as a role, with no name since 0.2.113, the role's
// name back (store.RoleNamesBack).
func (s *Server) upgradeRoleNames() error {
	n, err := s.st.RoleNamesBack()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	s.ch.Reread()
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
		if !ok || app == gate.HostID || app == oldWebApp || app == s.self {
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

func remoteSessionsIn(state string) (map[string]int64, error) {
	out := map[string]int64{}
	dir := filepath.Join(state, "remote-dsh")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range ents {
		if _, ok := strings.CutSuffix(e.Name(), ".json"); !ok || e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var d struct {
			Sessions map[string]*struct {
				Size int64 `json:"size"`
			} `json:"sessions"`
		}
		if json.Unmarshal(b, &d) != nil {
			continue
		}
		for id, s := range d.Sessions {
			if s != nil {
				out[id] = s.Size
			}
		}
	}
	return out, nil
}

// upgradeDshPlugin archives the sessions the dsh plugin told of at other machines (docs/node.md
// "升级"): a computer runs no agent since 2026-12-04, and they filled the list.
func (s *Server) upgradeDshPlugin() error {
	dir := s.cfg.StatePath()
	if dir == "" {
		return nil
	}
	ids, err := remoteSessionsIn(dir)
	if err != nil {
		return err
	}
	const legacyRemoteAgent = "dsh"
	n := 0
	for id, size := range ids {
		if row, ok, err := s.st.ShownRow(legacyRemoteAgent, id); err == nil && ok && !row.Shown {
			continue
		}
		if err := s.st.Hide(legacyRemoteAgent, id, size, 0); err != nil {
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
	n := join.MachineName()
	// Not CheckName: this node's own name, unset, is the host name already (ownName). Compared
	// with the nodes' alone (kumo #4310: a computer's or an app's may be the same).
	for _, e := range s.gate().Access().Endpoints {
		if isNode(e) && gate.NameKey(e.Name) == gate.NameKey(n) {
			s.logf("server: upgrade: node name %q: %s has it", n, e.ID)
			return nil
		}
	}
	return s.st.Keep(serverNameKey, n)
}

// upgradeLinkKinds: another Iridium's agent's kind was kept beside its login here
// ("linkagent:<app>/agent:<session>" in meta) before 0.2.121; now with the login (logins.agent,
// told with its profile, docs/link.md "谁"). Each is moved onto its login; what it runs as is had
// as its Iridium next registers it. The meta keys go.
func (s *Server) upgradeLinkKinds() error {
	const prefix = "linkagent:"
	kept, err := s.st.KeptUnder(prefix)
	if err != nil {
		return err
	}
	for k, kind := range kept {
		app, login, ok := strings.Cut(strings.TrimPrefix(k, prefix), "/")
		if !ok || !api.Agent(kind).Known() {
			continue
		}
		l, there, err := s.st.Login(app, login)
		if err != nil {
			return err
		}
		if there && l.Agent == "" {
			if _, err := s.st.SetLoginAgent(app, login, kind, l.Runs); err != nil {
				return err
			}
		}
	}
	_, err = s.st.ForgetKeptUnder(prefix)
	return err
}

// upgradeLinkOffers: a link's offers kept before 0.2.114 (a role's, a login named apart from its
// kind) were made over as each read of links.json read them; now once, and kept so.
func (s *Server) upgradeLinkOffers() error {
	if s.links == nil {
		return nil
	}
	n, err := s.links.UpgradeOffers()
	if err != nil {
		return err
	}
	s.logf("server: upgrade: the offers of %d links made one login a kind of agent", n)
	return nil
}

// upgradeComputerGroups: before 0.2.121 a folder group was made of each folder at another
// computer a session was found or made in; one is made there by hand alone now (kumo,
// 2026-12-08). A group there holding a row a person opened, not archived (api.Session.Own), is
// kept, as made by hand; the others go, their rows to none as discovery's (a group made there by
// hand later takes them).
func (s *Server) upgradeComputerGroups() error {
	ws, err := s.st.Workspaces()
	if err != nil {
		return err
	}
	at := map[int64]bool{}
	for _, w := range ws {
		if place.FromKey(w.Path).App != "" {
			at[w.ID] = true
		}
	}
	if len(at) == 0 {
		return nil
	}
	l, err := s.m.List(context.Background())
	if err != nil {
		return err
	}
	keep, in := map[int64]bool{}, map[int64][]string{}
	for _, row := range l {
		if !at[row.Workspace] {
			continue
		}
		in[row.Workspace] = append(in[row.Workspace], row.ID)
		if row.Own && !row.Archived {
			keep[row.Workspace] = true
		}
	}
	var moved []string
	dropped := 0
	for id := range at {
		if keep[id] {
			continue
		}
		if err := s.st.DropWorkspace(id); err != nil {
			return err
		}
		dropped++
		moved = append(moved, in[id]...)
	}
	if len(moved) > 0 {
		s.m.Refresh(moved)
	}
	s.logf("server: upgrade: %d folder groups at other computers removed, %d kept", dropped, len(at)-dropped)
	return nil
}

// upgradeSecretScope: a secret's scope "owner" (before 2026-11-27) is "all", as it was read since.
func (s *Server) upgradeSecretScope() error {
	n, err := s.st.SecretScopesAll()
	if err != nil {
		return err
	}
	s.logf("server: upgrade: %d secrets' scope made all", n)
	return nil
}

// upgradeScriptMakers: a script made or changed by Iridium before 0.2.115 says so by "iridium";
// it is "system" (api.SystemID), as the page read it since.
func (s *Server) upgradeScriptMakers() error {
	n, err := s.st.ScriptMakersSystem()
	if err != nil {
		return err
	}
	s.logf("server: upgrade: %d scripts' makers made system", n)
	return nil
}

// upgradeFarIDs: each session another Iridium runs is asked of it again (pending: the next time
// it connects past 0.2.120, openPending). One this Iridium named by an ID of its own before
// 0.2.108 (that Iridium made another for it then, and took this one's ID for it on every call:
// Alias, gone in 0.2.121) is answered by that Iridium's ID for it, and every record of it here is
// renamed to that one, once (farRenamed): the two Iridiums name it alike from then on.
func (s *Server) upgradeFarIDs() error {
	rows, err := s.st.KeptUnder(farPrefix)
	if err != nil {
		return err
	}
	n := 0
	for k, v := range rows {
		var r farRow
		if v == "" || json.Unmarshal([]byte(v), &r) != nil || r.App == "" || r.Pending {
			continue
		}
		r.Pending = true
		if err := s.keepFar(strings.TrimPrefix(k, farPrefix), r); err != nil {
			return err
		}
		n++
	}
	s.logf("server: upgrade: %d sessions elsewhere to be asked again by their ID there", n)
	return nil
}

// upgradeLinkLoginNames: a person of another Iridium's pages was named there by its app's name,
// ir_web, as it first spoke here (its linkLogin before 0.2.121), and stays so till they speak
// here again: the usage page named their rows ir_web. Each such login of another Iridium linked
// takes the name its calls of the sessions run for it gave (keepUsageName), where one did; the
// rest are left (none known) till that Iridium names them.
func (s *Server) upgradeLinkLoginNames() error {
	ls, err := s.st.Logins()
	if err != nil {
		return err
	}
	named, left := 0, 0
	for _, l := range ls {
		if l.Name != oldWebApp {
			continue
		}
		if info, ok := s.gate().Endpoint(l.App); !ok || info.Type != linkAppType {
			continue
		}
		n := s.st.Kept(usageNameKey(api.Sender(l.App, l.ID)))
		if n == "" || n == oldWebApp {
			left++
			continue
		}
		if _, err := s.st.RenameLogin(l.App, l.ID, n); err != nil {
			return err
		}
		named++
	}
	s.logf("server: upgrade: %d logins of other Iridiums named ir_web named as their calls say; %d not known", named, left)
	return nil
}

// upgradeLinkUsageAgents: a session of the kind link (before 0.2.108: another Iridium's agent,
// driven there) wrote its turns' usage here as of agent "link" (the usage page drew Iridium's
// mark beside the model). Each such row is of the agent it was: the kind its far row keeps
// (upgradeLinkSessions), else its last state's, else the one its model is alone ("claude-…"
// Claude's, "gpt-…" Codex's); else it is left.
func (s *Server) upgradeLinkUsageAgents() error {
	ids, err := s.st.UsageSessionsOf(string(agents.Link))
	if err != nil || len(ids) == 0 {
		return err
	}
	var moved int64
	for _, id := range ids {
		kind := api.Agent("")
		var r farRow
		if v := s.st.Kept(farPrefix + id); v != "" && json.Unmarshal([]byte(v), &r) == nil {
			kind = r.Kind
		}
		if !kind.Known() {
			var st api.SessionState
			if v := s.st.Kept(farStatePrefix + id); v != "" && json.Unmarshal([]byte(v), &st) == nil {
				kind = st.Agent
			}
		}
		n, err := s.st.SetUsageAgent(id, string(agents.Link), func(model string) string {
			if kind.Known() {
				return string(kind)
			}
			return string(agentOfModel(model))
		})
		if err != nil {
			return err
		}
		moved += n
	}
	s.logf("server: upgrade: %d usage rows of %d sessions of another Iridium's agent said of its kind", moved, len(ids))
	return nil
}

// agentOfModel is the agent a model as its row names it is only ever run by: a bare Claude model
// Claude Code's, a bare GPT Codex's; "" any other (pi and dsh name a provider before theirs).
func agentOfModel(model string) api.Agent {
	switch m := strings.ToLower(model); {
	case strings.Contains(m, "/"):
		return ""
	case strings.HasPrefix(m, "claude-"):
		return api.AgentClaude
	case strings.HasPrefix(m, "gpt-"):
		return api.AgentCodex
	}
	return ""
}

// upgradeUsageModels: a usage row that names no model (the usage page said its agent's name in its
// place, priced at nothing) is of the model its session's rows of the same agent name nearest it;
// none, it is left (未知模型).
func (s *Server) upgradeUsageModels() error {
	n, err := s.st.FillUsageModels()
	if err != nil {
		return err
	}
	s.logf("server: upgrade: %d usage rows of no model given their session's", n)
	return nil
}

// folderRef is a place link in words (docs/channels.md "元素" "@"): ir:folder/<where>, <…> round it when
// it has a space.
var folderRef = regexp.MustCompile(`(<ir:folder/)([^<>\n]+)>|(ir:folder/)([^\s()<>\[\]]+)`)

// upgradeAtPlaces: a place is written whole, <computer>@<node>:<path> (docs/node.md "名字"; kumo,
// #4457). A message's place links are written so: a path alone (a path here) and a host's reserved
// name are this node's host, host@<this one>; a node's name alone, or @<node>, that node's host,
// host@<node>; a computer's name or ID alone, or <computer>@, a computer here, <computer>@<this
// one>. What is stored as a key (a group's folder: <app ID>:<path>) has no names.
func oldColonSplit(s string) (name, path string, ok bool) {
	i := strings.IndexByte(s, ':')
	if i <= 0 || place.IsDrive(s) {
		return "", s, false
	}
	name = s[:i]
	if strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, "~") {
		return "", s, false
	}
	return name, s[i+1:], true
}

func (s *Server) upgradeAtPlaces() error {
	ms, err := s.st.MessagesWithText("ir:folder/")
	if err != nil {
		return err
	}
	own := s.ownName()
	whole := func(where string) string {
		if strings.HasPrefix(where, place.Prefix) {
			return where
		}
		name, path, ok := oldColonSplit(where)
		if !ok || place.IsDrive(where) {
			return place.At("", own) + ":" + where
		}
		comp, node, at := place.Ref(name)
		switch {
		case at && comp != "" && node != "":
			return where
		case at:
			return place.At(comp, cmp.Or(node, own)) + ":" + path
		case place.IsHost(comp):
			return place.At("", own) + ":" + path
		}
		if info, ok := s.gate().FindAppWhere(comp, isNode); ok {
			return place.At("", info.Name) + ":" + path
		}
		return place.At(comp, own) + ":" + path
	}
	fixed := 0
	for _, m := range ms {
		text := folderRef.ReplaceAllStringFunc(m.Text, func(ref string) string {
			sub := folderRef.FindStringSubmatch(ref)
			if sub[1] != "" {
				return sub[1] + whole(sub[2]) + ">"
			}
			return sub[3] + whole(sub[4])
		})
		if text == m.Text {
			continue
		}
		if err := s.st.SetChannelMessageText(m.Channel, m.Seq, text); err != nil {
			return err
		}
		fixed++
	}
	s.logf("server: upgrade: %d messages' places written <computer>@<node>:<path>", fixed)
	return nil
}

// upgradeIrPlaces rewrites legacy ir:folder/<computer>@<node>:<path> links in stored messages to
// the colon-free ir:folder//@ir/<computer>@<node>/<path> form.
func (s *Server) upgradeIrPlaces() error {
	ms, err := s.st.MessagesWithText("ir:folder/")
	if err != nil {
		return err
	}
	convert := func(where string) string {
		if strings.HasPrefix(where, place.Prefix) {
			return where
		}
		if name, path, ok := oldColonSplit(where); ok {
			return place.Join(name, path)
		}
		return where
	}
	fixed := 0
	for _, m := range ms {
		text := folderRef.ReplaceAllStringFunc(m.Text, func(ref string) string {
			sub := folderRef.FindStringSubmatch(ref)
			if sub[1] != "" {
				return sub[1] + convert(sub[2]) + ">"
			}
			return sub[3] + convert(sub[4])
		})
		if text == m.Text {
			continue
		}
		if err := s.st.SetChannelMessageText(m.Channel, m.Seq, text); err != nil {
			return err
		}
		fixed++
	}
	s.logf("server: upgrade: %d messages' places written /@ir/<computer>@<node>/<path>", fixed)
	return nil
}

// upgradeComputerType: a computer's name is unique among computers' alone since 2026-12-09
// (kumo #4310, gate nameClass), by its type. One paired before its type was kept (its executor's
// hello its only mark: the machines table) is given the type computer, to be named among them.
func (s *Server) upgradeComputerType() error {
	rows, err := s.st.Machines()
	if err != nil {
		return err
	}
	set := 0
	for _, r := range rows {
		info, ok := s.gate().Endpoint(r.Terminal)
		if !ok || info.Kind != gate.KindChannel || info.Host() || info.Type == api.TypeComputer || isNode(info) {
			continue
		}
		if _, err := s.gate().SetType(info.ID, api.TypeComputer); err != nil {
			return err
		}
		set++
	}
	s.logf("server: upgrade: %d computers given the type computer", set)
	return nil
}

// upgradeWakeGone: a member that leaves a channel is taken out of what wakes the others there
// since 0.2.124 (channel.Service.Leave); those that left before are taken out now, once (kumo,
// 2026-12-09: an agent's wake-ups listed one moved out, by its ID).
func (s *Server) upgradeWakeGone() error {
	if s.ch == nil {
		return nil
	}
	n, err := s.ch.UnsubscribeGone()
	s.logf("server: upgrade: %d channels' wake-ups had agents no longer in them", n)
	return err
}

// upgradeFarLoginKind: a session another Iridium runs is asked of it by the login it shares, which
// is the kind of its agent (docs/link.md, 2026-12-07). One kept under another name from before
// (a role's: the main instance's one "Neon", refused at each connection, "Neon is not shared") is
// kept under the kind its state kept here names.
func (s *Server) upgradeFarLoginKind() error {
	rows, err := s.st.KeptUnder(farPrefix)
	if err != nil {
		return err
	}
	set := 0
	for k, v := range rows {
		var r farRow
		var st api.SessionState
		id := strings.TrimPrefix(k, farPrefix)
		if json.Unmarshal([]byte(v), &r) != nil || json.Unmarshal([]byte(s.st.Kept(farStatePrefix+id)), &st) != nil {
			continue
		}
		if st.Agent == "" || r.Login == string(st.Agent) {
			continue
		}
		r.Login, r.Kind = string(st.Agent), st.Agent
		if err := s.keepFar(id, r); err != nil {
			return err
		}
		set++
	}
	s.logf("server: upgrade: %d sessions of other Iridiums asked for by their agent's kind", set)
	return nil
}

// upgradeFarCards: a session another Iridium runs has its card there since 0.2.123 (its persona,
// its face: sessions.Sessions.Card, Face); what was kept of it here
// is deleted, each of them, once (kumo, 2026-12-09).
func (s *Server) upgradeFarCards() error {
	rows, err := s.st.KeptUnder(farPrefix)
	if err != nil {
		return err
	}
	cards, faces := 0, 0
	for k := range rows {
		key := store.ChannelProfileKey(strings.TrimPrefix(k, farPrefix))
		if s.st.Profile(key) != (store.Profile{}) {
			cards++
		}
		_, _, face, err := s.st.Avatar(key)
		if err != nil {
			return err
		}
		if face {
			faces++
		}
		if err := s.st.DropProfile(key); err != nil {
			return err
		}
	}
	s.logf("server: upgrade: of %d sessions elsewhere, %d cards and %d faces kept here deleted", len(rows), cards, faces)
	return nil
}

// upgradeOwnAgentLogins removes "<peer>/agent:<sid>" logins where sid is a session in this
// Iridium's local session manager: rewrites all stored references to "<self>/agent:<sid>",
// removes bogus channel member rows, and deletes the bogus login row and avatar.
func (s *Server) upgradeOwnAgentLogins() error {
	ls, err := s.st.Logins()
	if err != nil {
		return err
	}
	var gone []string
	var rewritten int64
	for _, l := range ls {
		if !s.ownAgentLogin(l.App, l.ID) {
			continue
		}
		sid := strings.TrimPrefix(l.ID, ident.AgentPrefix)
		bad := s.loginID(l.App, l.ID)
		good := ident.AgentOf(s.self, sid)
		if err := s.st.DeleteAvatar(s.loginAvatarKey(l.App, l.ID)); err != nil {
			s.logf("server: upgrade: delete avatar %s/%s: %v", l.App, l.ID, err)
		}
		rows, err := s.st.RewriteMemberID(bad, good)
		if err != nil {
			return err
		}
		for _, n := range rows {
			rewritten += n
		}
		if _, err := s.st.DeleteLogin(l.App, l.ID); err != nil {
			return err
		}
		gone = append(gone, bad)
	}
	if len(gone) == 0 {
		return nil
	}
	left := s.leaveAll(func(m string) bool { return slices.Contains(gone, m) })
	s.logf("server: upgrade: %d own-agent peer logins removed, %d rows rewritten, %d channel rows dropped", len(gone), rewritten, left)
	return nil
}

func (s *Server) upgradeActiveNames() error {
	return s.st.UpgradeActiveNames(func(id string) int64 {
		st, err := s.m.State(id)
		if err != nil {
			s.logf("server: upgrade: cannot read last activity of %s: %v", id, err)
			return 0
		}
		return st.UpdatedAt
	})
}

// upgradeHeldSessions merges single-owner driven:<id> and secondary joined:<whose>/<id> keys into
// per-session held:<id>/<whose> keys, and converts single-owner drove:<id>=<whose> keys into
// drove:<id>/<whose>=1 keys.
func (s *Server) upgradeHeldSessions() error {
	driven, err := s.st.KeptUnder(oldDrivenPrefix)
	if err != nil {
		return err
	}
	migrated := 0
	for k, v := range driven {
		id := strings.TrimPrefix(k, oldDrivenPrefix)
		whose, _, ok := strings.Cut(v, "/")
		if ok && id != "" && whose != "" {
			if err := s.st.Keep(heldKey(id, whose), session.HeldPeer); err != nil {
				return err
			}
			migrated++
		}
	}
	if _, err := s.st.ForgetKeptUnder(oldDrivenPrefix); err != nil {
		return err
	}
	joined, err := s.st.KeptUnder(oldJoinedPrefix)
	if err != nil {
		return err
	}
	for k, v := range joined {
		rest := strings.TrimPrefix(k, oldJoinedPrefix)
		whose, id, ok := strings.Cut(rest, "/")
		if ok && v != "" && whose != "" && id != "" && s.st.Kept(heldKey(id, whose)) == "" {
			if err := s.st.Keep(heldKey(id, whose), s.joinHeldValue(id)); err != nil {
				return err
			}
			migrated++
		}
	}
	if _, err := s.st.ForgetKeptUnder(oldJoinedPrefix); err != nil {
		return err
	}
	drove, err := s.st.KeptUnder(oldDrovePrefix)
	if err != nil {
		return err
	}
	for k, v := range drove {
		rest := strings.TrimPrefix(k, oldDrovePrefix)
		if strings.Contains(rest, "/") {
			continue
		}
		if rest != "" && v != "" {
			if err := s.st.Keep(droveKey(rest, v), "1"); err != nil {
				return err
			}
		}
		if err := s.st.ForgetKept(k); err != nil {
			return err
		}
	}
	if migrated > 0 {
		s.m.Refresh(nil)
	}
	s.logf("server: upgrade: %d remote session holds migrated", migrated)
	return nil
}

// upgradeDropMemories removes the retired memories table and all historical memory rows.
func (s *Server) upgradeDropMemories() error {
	if err := s.st.DropMemories(); err != nil {
		return err
	}
	s.logf("server: upgrade: memories table dropped")
	return nil
}

// Host logins and explicit channel memberships move in schema 85, before
// the old columns go. Computer app types are known after the gated upgrades.
func (s *Server) upgradeAccess() error {
	if err := s.st.UpgradeComputerAccess(); err != nil {
		return err
	}
	host, err := s.st.AccessList(store.Host)
	if err != nil {
		return err
	}
	var lines []string
	for _, e := range s.gate().Access().Endpoints {
		switch {
		case e.Kind == gate.KindPanel:
			who := s.personID(e.ID)
			a := host.Users[who]
			lines = append(lines, fmt.Sprintf("host %s %q admin=%t bash=%t guilds=%v", who, e.Name, a.Admin, a.Bash, a.Guilds))
		case e.Type == api.TypeComputer:
			m, err := s.st.AccessList(e.ID)
			if err != nil {
				return err
			}
			var shared []string
			for who, a := range m.Users {
				if a.Bash {
					shared = append(shared, who)
				}
			}
			slices.Sort(shared)
			lines = append(lines, fmt.Sprintf("Computer %s %q Master=%q bash=%v", e.ID, e.Name, m.Master, shared))
		}
	}
	if s.links != nil {
		for _, l := range s.links.List() {
			lines = append(lines, fmt.Sprintf("link:%s %q app=%s on=%t", l.ID, l.Name, l.App, l.On))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	slices.Sort(lines)
	return os.WriteFile(filepath.Join(s.cfg.StatePath(), "iridium.access.txt"), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func (s *Server) upgradeLinkAccess() error {
	if s.links == nil || len(s.links.List()) == 0 {
		return nil
	}
	if err := s.links.UpgradeAccess(func(l serverlink.Link) error {
		if l.App == "" || l.Token == "" {
			return nil
		}
		cur, err := s.st.AccessList("link:" + l.ID)
		if err != nil || len(cur.Users) > 0 {
			return err
		}
		return s.st.ChangeAccess("link:"+l.ID, l.App+"/*", "", &store.Access{All: true, Harness: []string{api.AllHarness}})
	}); err != nil {
		return err
	}
	p := filepath.Join(s.cfg.StatePath(), "iridium.access.txt")
	file, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	for _, l := range s.links.List() {
		if _, err := fmt.Fprintf(file, "link:%s on=%t bash=%s/*\n", l.ID, l.On, l.App); err != nil {
			return err
		}
	}
	return nil
}

// upgradeClampLinkMembers is superseded by 0.3.0-drop-link-ceiling, which clamps member rows
// directly from legacy links.json ceiling fields before rewriting links.json without them.
func (s *Server) upgradeClampLinkMembers() error {
	return nil
}

// upgradeDropLinkCeiling compresses each outgoing Link's legacy ceiling (all, groups, offered)
// into every existing member row of link:<ID> so removing the Link ceiling changes no login's
// effective permissions, then rewrites links.json without those removed fields.
func (s *Server) upgradeDropLinkCeiling() error {
	if s.links == nil || s.st == nil {
		return nil
	}
	clamped := 0
	migrated, err := s.links.DropCeilings(func(id string, c serverlink.LegacyCeiling) error {
		m, err := s.st.AccessList("link:" + id)
		if err != nil {
			return err
		}
		offered := offerKinds(c.Offered)
		everyOffered := true
		for _, k := range api.Agents {
			if !slices.Contains(offered, k) {
				everyOffered = false
				break
			}
		}
		for who, a := range m.Users {
			next := a
			changed := false
			var harness []string
			if slices.Contains(a.Harness, api.AllHarness) {
				if everyOffered {
					harness = a.Harness
				} else {
					harness = make([]string, 0, len(offered))
					for _, k := range api.Agents {
						if slices.Contains(offered, k) {
							harness = append(harness, string(k))
						}
					}
					changed = true
				}
			} else {
				harness = make([]string, 0, len(a.Harness))
				for _, k := range a.Harness {
					if slices.Contains(offered, api.Agent(k)) {
						harness = append(harness, k)
					} else {
						changed = true
					}
				}
			}
			next.Harness = harness
			if !c.All {
				if a.All {
					next.All = false
					next.Guilds = slices.Clone(c.Groups)
					if next.Guilds == nil {
						next.Guilds = []int64{}
					}
					changed = true
				} else {
					gs := make([]int64, 0, len(a.Guilds))
					for _, g := range a.Guilds {
						if slices.Contains(c.Groups, g) {
							gs = append(gs, g)
						} else {
							changed = true
						}
					}
					next.Guilds = gs
				}
			}
			if !changed {
				continue
			}
			if err := s.st.ChangeAccess("link:"+id, who, "", &next); err != nil {
				return err
			}
			clamped++
		}
		return nil
	})
	if err != nil {
		return err
	}
	if migrated > 0 || clamped > 0 {
		s.logf("server: upgrade: dropped Link ceiling on %d links (%d member rows clamped)", migrated, clamped)
	}
	return nil
}

// upgradeDropLinkMaster moves any legacy non-empty Master in links.json into the
// Link's access roster (user tier, all=1) and rewrites links.json without Master fields.
func (s *Server) upgradeDropLinkMaster() error {
	if s.links == nil {
		return nil
	}
	n, err := s.links.DropMasters(func(id, who string) error {
		m, err := s.st.AccessList("link:" + id)
		if err != nil {
			return err
		}
		a := store.Access{All: true}
		if _, had := m.Users[who]; !had {
			a.Harness = []string{api.AllHarness}
		}
		return s.st.ChangeAccess("link:"+id, who, "", &a)
	})
	if err != nil {
		return err
	}
	if n > 0 {
		s.logf("server: upgrade: %d Link Masters moved to access roster", n)
	}
	return nil
}

// upgradeHostMaster assigns the earliest registered non-guest admin login as host Master on
// upgraded instances where no host Master is set yet.
func (s *Server) upgradeHostMaster() error {
	host, err := s.st.AccessList(store.Host)
	if err != nil || host.Master != "" {
		return err
	}
	var best gate.EndpointInfo
	found := false
	for _, e := range s.gate().Access().Endpoints {
		if e.Kind != gate.KindPanel {
			continue
		}
		a := host.Users[s.personID(e.ID)]
		if !a.Admin || !a.Bash {
			continue
		}
		if !found || e.CreatedAt.Before(best.CreatedAt) || (e.CreatedAt.Equal(best.CreatedAt) && e.ID < best.ID) {
			best = e
			found = true
		}
	}
	if !found {
		return nil
	}
	who := s.personID(best.ID)
	if err := s.st.SetHostMaster(who); err != nil {
		return err
	}
	s.logf("server: upgrade: default host Master %s (%s)", best.Name, who)
	return nil
}

// upgradePersonalComputers locks remaining computers strictly to their single owner: any computer
// without a valid panel login owner is deleted, and any shared access rows on owned computers are
// removed.
func (s *Server) upgradePersonalComputers() error {
	deleted, unshared := 0, 0
	for _, e := range s.gate().Access().Endpoints {
		if !s.isComputer(e) {
			continue
		}
		o, ok := s.gate().Endpoint(e.Owner)
		if e.Owner == "" || !ok || o.Kind != gate.KindPanel {
			if err := s.gate().Revoke(e.ID); err != nil {
				return err
			}
			_ = s.st.DropAccess(e.ID)
			_ = s.st.ForgetMachine(e.ID)
			deleted++
			continue
		}
		if m, err := s.st.AccessList(e.ID); err == nil && len(m.Users) > 0 {
			if err := s.st.DropAccess(e.ID); err != nil {
				return err
			}
			unshared += len(m.Users)
		}
	}
	if deleted > 0 || unshared > 0 {
		s.logf("server: upgrade: deleted %d unowned computers, cleared %d shared computer grants", deleted, unshared)
	}
	return nil
}

// upgradeUnbindComputerGroups converts any legacy computer-bound folder groups
// ("<computer>:<path>") into ordinary unbound groups (path ""), preserving their
// names, avatars, order, and assigned channels while clearing remote computer
// attributes from those groups and their channels (pointing migrated remote
// channels at this host's scratch folder).
func (s *Server) upgradeUnbindComputerGroups() error {
	ws, err := s.st.Workspaces()
	if err != nil {
		return err
	}
	at := map[int64]bool{}
	for _, w := range ws {
		if place.FromKey(w.Path).App != "" {
			at[w.ID] = true
		}
	}
	if len(at) == 0 {
		return nil
	}
	empty := ""
	for id := range at {
		if err := s.st.UpdateWorkspace(id, nil, &empty); err != nil {
			return err
		}
	}
	assigned, err := s.st.Assignments()
	if err != nil {
		return err
	}
	var scratch string
	var moved []string
	for _, c := range s.ch.Channels() {
		if !at[assigned[c.ID].Workspace] || c.Machine == "" {
			continue
		}
		if scratch == "" {
			if dir, err := s.scratchAt(context.Background(), ""); err == nil {
				scratch = dir
			}
		}
		dir := scratch
		if err := s.ch.Update(c.ID, nil, "", &dir); err != nil {
			return err
		}
		moved = append(moved, c.ID)
	}
	s.m.PublishGuilds()
	if len(moved) > 0 {
		s.m.Refresh(moved)
	}
	s.logf("server: upgrade: %d computer-bound groups converted to unbound groups (%d channels updated)", len(at), len(moved))
	return nil
}

// upgradeArchiveReleasedPeerSessions archives peer-started sessions already released via
// linkPeer.Close (drove:<id>/<whose> present, no active held:<id>/*, no local channel) whose
// shown=1 markers would otherwise keep occupying names in activeNames / name_pool (#172).
func (s *Server) upgradeArchiveReleasedPeerSessions() error {
	drove, err := s.st.KeptUnder("drove:")
	if err != nil {
		return err
	}
	if len(drove) == 0 {
		return nil
	}
	vis, err := s.st.Visibility()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var hide []store.HideItem
	var refreshed []string
	archived := 0
	for k, v := range drove {
		if v == "" {
			continue
		}
		rest := strings.TrimPrefix(k, "drove:")
		id, _, ok := strings.Cut(rest, "/")
		if !ok || id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if rem, _ := s.holdersOf(id); len(rem) > 0 {
			continue
		}
		if s.ch != nil && len(s.ch.Of(id)) > 0 {
			continue
		}
		if s.m != nil {
			if st, err := s.m.State(id); err == nil {
				if !st.Archived {
					if err := s.m.ArchiveTree(context.Background(), id, true); err != nil {
						return err
					}
					archived++
				}
				continue
			}
		}
		matched := false
		for vk, row := range vis {
			if vk[1] == id && row.Shown {
				hide = append(hide, store.HideItem{Agent: vk[0], Session: vk[1], Size: row.Size})
				matched = true
			}
		}
		if matched {
			refreshed = append(refreshed, id)
			archived++
		}
	}
	if len(hide) > 0 {
		if err := s.st.HideAll(hide); err != nil {
			return err
		}
		if s.m != nil {
			s.m.Refresh(refreshed)
		}
	}
	s.logf("server: upgrade: %d released peer sessions archived", archived)
	return nil
}

// upgradeArchiveOrphanChannelAgents archives legacy channel-spawned agents (spawned:<id> present)
// that are no longer in any unarchived channel and not held by a remote Link, so no orphan agents
// survive outside channels after removing the Agents settings page (kumo #871, #881).
func (s *Server) upgradeArchiveOrphanChannelAgents() error {
	kept, err := s.st.KeptUnder(spawnedKey(""))
	if err != nil {
		return err
	}
	if len(kept) == 0 {
		return nil
	}
	vis, err := s.st.Visibility()
	if err != nil {
		return err
	}
	shared, err := s.upgradeSharedAgents()
	if err != nil {
		return err
	}
	shown := func(ch string) bool {
		row, ok := vis.Row("", ch)
		return !ok || row.Shown
	}
	// Pre-index visible rows by session ID once so the loop never scans the full visibility map.
	visBySession := make(map[string][]store.HideItem)
	for vk, row := range vis {
		if row.Shown {
			visBySession[vk[1]] = append(visBySession[vk[1]], store.HideItem{Agent: vk[0], Session: vk[1], Size: row.Size})
		}
	}
	var list []api.Session
	var byID map[string]api.Session
	if s.m != nil {
		list, err = s.m.List(context.Background())
		if err != nil {
			return err
		}
		byID = make(map[string]api.Session, len(list))
		for _, row := range list {
			byID[row.ID] = row
		}
	}
	var archiveRoots []string
	var hide []store.HideItem
	var refreshed []string
	archived := 0
	for k, v := range kept {
		sp := parseSpawned(v)
		if sp == nil {
			continue
		}
		id := strings.TrimPrefix(k, spawnedKey(""))
		if id == "" || shared[id] {
			continue
		}
		chs := s.ch.Of(id)
		if slices.ContainsFunc(chs, shown) {
			continue
		}
		did := false
		if s.m != nil {
			if row, ok := byID[id]; ok {
				if !row.Archived {
					archiveRoots = append(archiveRoots, id)
					did = true
				}
			} else if items := visBySession[id]; len(items) > 0 {
				hide = append(hide, items...)
				refreshed = append(refreshed, id)
				did = true
			}
		} else if items := visBySession[id]; len(items) > 0 {
			hide = append(hide, items...)
			did = true
		}
		// Clean up memberships in already-archived channels so they remain recoverable there.
		for _, ch := range chs {
			member := ident.AgentOf(s.self, id)
			if was, ok := s.memberRow(ch, member); ok {
				if err := s.ch.Leave(ch, member); err != nil {
					return err
				}
				s.keepArchived(ch, was)
			}
		}
		if did {
			archived++
		}
	}
	if len(archiveRoots) > 0 {
		ids := session.ArchiveIDs(list, archiveRoots, true)
		if err := s.m.ArchiveBatch(context.Background(), ids, true); err != nil {
			return err
		}
	}
	if len(hide) > 0 {
		if err := s.st.HideAll(hide); err != nil {
			return err
		}
		if s.m != nil {
			s.m.Refresh(refreshed)
		}
	}
	s.logf("server: upgrade: %d orphan channel agents archived", archived)
	return nil
}

// upgradeWakePeople: a wake list names people, never everyone (kumo, 2026-12-15). In each
// agent's, the archived agents' too, everyone ("*") is each person of its channel now
// (wakePeople).
func (s *Server) upgradeWakePeople() error {
	n := 0
	for _, c := range s.ch.Channels() {
		people := s.wakePeople(c.ID)
		changed, err := s.ch.EveryoneToPeople(c.ID, people)
		if err != nil {
			return err
		}
		kept, err := s.st.KeptUnder(archivedKey(c.ID, ""))
		if err != nil {
			return err
		}
		for k, v := range kept {
			var a archivedMember
			if v == "" || json.Unmarshal([]byte(v), &a) != nil {
				continue
			}
			on, ok := channel.EveryoneTo(a.On, people)
			if !ok {
				continue
			}
			a.On, changed = on, true
			b, _ := json.Marshal(a)
			if err := s.st.Keep(k, string(b)); err != nil {
				return err
			}
		}
		if changed {
			n++
		}
	}
	s.logf("server: upgrade: %d channels' wake lists name their people for everyone", n)
	return nil
}

// wakePeople are the people of channel ch as its wake lists name them: this node's persons among
// its people, and each Link's (all of it, where it is in whole); no bot.
func (s *Server) wakePeople(ch string) []string {
	var out []string
	add := func(m string) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	if all, err := s.allApps(); err == nil {
		for _, l := range all.Logins {
			if m := s.loginID(l.App, l.ID); l.App == s.self && ident.KindOf(m) == ident.Person && s.ch.Has(ch, m) {
				add(m)
			}
		}
	}
	apps, logins, _, err := s.peopleOf(ch)
	if err != nil {
		return out
	}
	for _, a := range apps {
		switch {
		case a.Type != linkAppType:
		case a.Whole:
			add(a.Member)
		default:
			for _, l := range logins {
				if l.App == a.ID {
					add(l.Member)
				}
			}
		}
	}
	return out
}

// avatarMigStats counts the agents by what they had: no avatar of their own (ChangedToRole: of
// those, the ones a role card's shows on now), the copy of their role card's, one of their own.
type avatarMigStats struct {
	NoOwn         int
	ChangedToRole int
	FollowedRole  int
	KeptOwn       int
}

// migrateAgentAvatarLayers finds the role card each agent of rows was started from (the one card
// whose name and persona it has, else the one whose picture it has) and has it follow that card's
// avatar, its own copy of it dropped. An avatar that is its model's default stays its own: it is
// that default because it was given to this agent, and dropped it would be lost as the agent's
// model changes.
func migrateAgentAvatarLayers(st *store.Store, rows []api.Session) (stats avatarMigStats, changed []string, err error) {
	appearances, err := st.Appearances("")
	if err != nil {
		return stats, nil, err
	}
	profs, err := st.Profiles("")
	if err != nil {
		return stats, nil, err
	}
	vers, err := st.AvatarVersions("")
	if err != nil {
		return stats, nil, err
	}
	// The face under key: its glyph, or its image's version; "" none.
	faceOf := func(key string) string {
		if g := profs[key].Avatar; g != "" {
			return "glyph:" + g
		}
		return vers[key]
	}
	for _, row := range rows {
		key := store.ChannelProfileKey(row.ID)
		prof, own := profs[key], faceOf(key)
		only := func(is func(r api.Appearance) bool) (id string) {
			for _, r := range appearances {
				if !is(r) {
					continue
				}
				if id != "" {
					return ""
				}
				id = r.ID
			}
			return id
		}
		if prof.FaceAppearance != "" {
			continue
		}
		role := ""
		if prof.Persona != "" {
			role = only(func(a api.Appearance) bool {
				t, ok, _ := st.Template(a.ID)
				return ok && t.Name == prof.Role && t.Persona == prof.Persona
			})
		}
		if role == "" && own != "" {
			role = only(func(r api.Appearance) bool { return faceOf(store.AppearanceProfileKey(r.ID)) == own })
		}
		card := ""
		if role != "" {
			card = faceOf(store.AppearanceProfileKey(role))
		}
		switch {
		case own == "":
			stats.NoOwn++
			if card != "" {
				stats.ChangedToRole++
			}
		case own == card:
			stats.FollowedRole++
		default:
			stats.KeptOwn++
		}
		if role == "" {
			continue
		}
		prof.FaceAppearance = role
		if own == card {
			prof.Avatar = ""
		}
		if err := st.SetProfile(key, prof); err != nil {
			return stats, nil, err
		}
		// After it follows the card: stopped between the two, it is not left with neither.
		if own != "" && own == card {
			if err := st.DeleteAvatar(key); err != nil {
				return stats, nil, err
			}
		}
		changed = append(changed, row.ID)
	}
	return stats, changed, nil
}

// upgradeAgentAvatarLayers has the agents started from a role card follow its avatar, which each
// had a copy of (docs/channels.md "头像"). The role cards' own are never altered.
func (s *Server) upgradeAgentAvatarLayers() error {
	rows, err := s.m.AgentRows(context.Background())
	if err != nil {
		return err
	}
	stats, changed, err := migrateAgentAvatarLayers(s.st, rows)
	if err != nil {
		return err
	}
	s.logf("upgrade: agent avatar layers: total=%d no_own=%d (changed_to_role=%d) followed_role=%d kept_own=%d",
		len(rows), stats.NoOwn, stats.ChangedToRole, stats.FollowedRole, stats.KeptOwn)
	if len(changed) > 0 {
		s.facesChanged()
		s.m.Refresh(changed)
	}
	return nil
}

// upgradeFarAgentIDs rewrites legacy <self>/agent:<farSid> IDs to <running-node>/agent:<farSid>
// after backing up the database to <path>.pre-agent-id.bak.
func (s *Server) upgradeFarAgentIDs() error {
	rep, err := s.st.UpgradeFarAgentIDs()
	if err != nil {
		return err
	}
	if rep.Changed == 0 {
		return nil
	}
	s.ch.Reread()
	s.facesChanged()
	s.logf("server: upgrade: %d legacy far agent IDs rewritten in %dms (backup: %s)", rep.Changed, rep.Ms, rep.Backup)
	return nil
}

func (s *Server) upgradeSharedAgents() (map[string]bool, error) {
	held, err := s.st.KeptUnder(session.HeldKey)
	if err != nil {
		return nil, err
	}
	shared := make(map[string]bool)
	for key, value := range held {
		if id, _, ok := session.ParseHeldKey(key); ok {
			if _, valid := session.ParseHeldValue(value); valid {
				shared[id] = true
			}
		}
	}
	return shared, nil
}
