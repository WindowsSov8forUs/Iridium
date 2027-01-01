package server

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A refusal says what was refused, whom the caller acts as here, the right it lacks and who can
// grant it (docs/access.md "拒绝"; kumo, 2026-12-15): an agent tells its person plainly, the
// person knows whom to ask. Where it is checked, access.Denied says what and why (What, Need,
// Rule); here alone, from the caller, the rest.

// rightsOf is where caller c's rights are held, and whose they are.
type rightsOf struct {
	node    string // this Iridium's name
	linked  bool   // c's rights are held in this Iridium's Link roster for another Iridium
	peer    string // that Iridium's name
	origin  string // origin Iridium's name when forwarded across a 3-node Link (origin != peer)
	back    bool   // a person of this Iridium, come back through that Iridium's Link
	local   bool   // the person logged in at this machine, the host's rights theirs
	person  string // whose rights: the person of c (of its turn, for an agent)
	noLogin bool   // peer sent no concrete account login (empty, local, or unknown)
	noCard  string // full ID (<node>/<login>) when a 3-node account has no card in the Link roster yet
	bound   string // of a Link's person, its pair here (docs/link.md "账号绑定"): the higher grant counts
	all     bool   // whether the grant covers all groups (so NeedUser is met on a linked roster)
	tier    string // what that person is here: Master, Admin, Member, Restricted, no access; "" none of a person's
}

// rightsAt is where c's rights are held (rightsOf).
func (s *Server) rightsAt(c caller) rightsOf {
	at := rightsOf{node: s.ownName()}
	if c.script != "" {
		at.person = "script " + c.script
		at.tier = tierName(s.canHost(c), false)
		return at
	}
	if l, p, ok := s.turnLink(c); ok {
		at.linked, at.peer = true, s.nodeName(l.App)
		id, valid := s.turnIdentity(c)
		login, name, originNode := id.Login, "", l.App
		if strings.HasPrefix(p.Login, ident.AgentPrefix) {
			if !valid {
				login = ""
			}
			if node, lg, ok := ident.Login(c.linkFor); ok && node != l.App {
				at.back = node == s.self
				login = lg
				if !at.back && ident.ValidNode(node) {
					originNode = node
					at.origin = s.nodeName(node)
				}
			}
			// Its person by the name that Iridium gave with its calls (keepLinkFor).
			if f, ok := s.linkForOf(s.loginID(c.App, c.Login)); ok && f.ID == c.linkFor {
				name = f.Name
			}
		} else if id.App != "" && id.App != l.App && id.App != s.self {
			originNode = id.App
			at.origin = s.nodeName(id.App)
		}
		at.person = cmp.Or(name, s.peerLoginName(originNode, login, p), login)
		if at.back {
			at.person = cmp.Or(s.webName(login), login)
		}
		// A bound pair: its grant is the higher of the Link's and the host's to its login here.
		at.noLogin = !at.back && (login == "" || login == gate.HostID || login == unknownOrigin)
		if !at.back && !at.noLogin && originNode != l.App && s.st != nil {
			who := ident.PersonOf(originNode, login)
			if m, err := s.st.AccessList("link:" + l.ID); err == nil {
				if _, ok := m.Users[who]; !ok {
					at.noCard = who
				}
			}
		}
		if b, ok := s.boundOf(ident.PersonOf(originNode, login)); ok && !at.noLogin && originNode == l.App && !at.back && b.Peer == originNode {
			at.bound = s.loginName(b.Here)
		}
		rights := s.linkRights(c)
		whole := s.usesWhole(c, store.Host)
		rights.Admin, rights.Bash = whole && rights.Admin, whole
		at.all = rights.All
		at.tier = tierName(rights, false)
		return at
	}
	switch {
	case c.Host():
		at.person, at.tier = "the host", "Master"
		if c.Login != "" && c.Login != gate.HostID {
			at.person, at.local = cmp.Or(c.Name, c.Login), true
		}
	case c.Web():
		at.person = cmp.Or(c.Name, c.Login)
		rights := s.canHost(c)
		whole := s.usesWhole(c, store.Host)
		rights.Admin, rights.Bash = whole && rights.Admin, whole
		at.tier = tierName(rights, s.hostMaster(c.ID()))
	default:
		info, ok := s.gate().Endpoint(c.App)
		name := cmp.Or(info.Name, c.App)
		switch {
		case ok && s.isComputer(info):
			at.person = "computer " + name
		case c.Bot:
			at.person = "Bot " + name
		case c.Login != "":
			at.person = cmp.Or(c.Name, c.Login) + " of app " + name
		default:
			at.person = "app " + name
		}
	}
	return at
}

// peerLoginName is login's name at app (another Iridium's person, as it named them here).
func (s *Server) peerLoginName(app, login string, p caller) string {
	if p.Login == login && p.Name != "" {
		return p.Name
	}
	if s.st == nil || login == "" {
		return ""
	}
	l, ok, err := s.st.Login(app, login)
	if err != nil || !ok {
		return ""
	}
	return l.Name
}

// webName is the name of login, a person of this Iridium.
func (s *Server) webName(login string) string {
	if info, ok := s.gate().Endpoint(login); ok {
		return info.Name
	}
	return ""
}

// tiers are the roles, least first (docs/access.md): an Admin manages this Iridium, a Member uses
// its shell and files.
var tiers = []string{"no access", "Restricted (selected groups)", "Restricted", "Member", "Admin", "Master"}

// needTier is the role need asks for; "" a need no role meets.
func needTier(need access.Need) string {
	switch need {
	case access.NeedUser:
		return "Restricted"
	case access.NeedBash:
		return "Member"
	case access.NeedAdmin:
		return "Admin"
	}
	return ""
}

// has: role tier meets need (a role's need, needTier).
func has(tier string, need access.Need) bool {
	t := needTier(need)
	return t != "" && tier != "" && slices.Index(tiers, tier) >= slices.Index(tiers, t)
}

// tierName is a's role in the words of the page's 身份.
func tierName(a store.Access, master bool) string {
	switch {
	case master:
		return "Master"
	case a.Admin:
		return "Admin"
	case a.Bash:
		return "Member"
	case a.All:
		return "Restricted"
	case len(a.Guilds) > 0:
		return "Restricted (selected groups)"
	}
	return "no access"
}

// actingAs is whom c acts as here, in a refusal's words.
func (s *Server) actingAs(c caller, at rightsOf) string {
	who := at.person
	switch {
	case at.back:
		who = at.node + "'s own " + at.person + ", through the Link of " + at.peer
	case at.linked && at.person == "" && at.origin != "":
		who = "app " + at.origin + " via " + at.peer + "'s Link, with " + at.tier
	case at.linked && at.person == "":
		who = "app " + at.peer + " through its Link, with " + at.tier
	case at.linked && at.origin != "":
		who = at.person + " of " + at.origin + " via " + at.peer + "'s Link, with " + at.tier
	case at.linked:
		who = at.person + " of " + at.peer + " through its Link, with " + at.tier
	case at.local:
		who += " on " + at.node + " (the host)"
	case c.Web():
		who += " on " + at.node + ", with " + at.tier
	}
	switch {
	case c.script != "":
		return "script " + c.script + " of " + at.node + ", with " + at.tier
	case c.byAgent():
		name := ""
		if s.ch != nil {
			name = s.ch.Shown(c.session)
		}
		if name == "" && c.linkCommand != nil {
			name = s.peerLoginName(c.linkCommand.App, c.linkCommand.Agent, c)
		}
		if name == "" {
			name = s.agentName(c.session)
		}
		if name != "" {
			return "agent " + name + " in a turn of " + who
		}
		return "an agent in a turn of " + who
	case at.linked && strings.HasPrefix(c.Login, ident.AgentPrefix):
		return "agent " + cmp.Or(s.peerLoginName(c.App, c.Login, caller{}), strings.TrimPrefix(c.Login, ident.AgentPrefix)) + " in a turn of " + who
	}
	return who
}

// lacking is need in words, at here.
func lacking(need access.Need, at rightsOf) string {
	on := " on " + at.node
	if at.linked {
		on = " on " + at.node + "'s Link for " + at.peer
	}
	switch need {
	case access.NeedLogin:
		return "a login"
	case access.NeedPerson:
		return "a person, in person, not an agent's ir"
	case access.NeedHost:
		return at.node + "'s own machine (its ir or window)"
	case access.NeedMember:
		return "one of the channel's people"
	case access.NeedGroups:
		return "the channel's folder group given" + on
	case access.NeedUser:
		if at.linked {
			return "Restricted (all groups) or Admin" + on
		}
		return "Restricted (all groups) or Member" + on
	case access.NeedBash:
		if at.linked {
			return "Admin" + on
		}
		return "Member" + on
	case access.NeedAdmin:
		return "Admin" + on
	case access.NeedShared:
		return "the channel's folder group given" + on
	case access.NeedOwner:
		return "the computer's owner"
	}
	return ""
}

func (at rightsOf) where() string {
	if !at.linked {
		return "Settings › 成员"
	}
	w := "Settings › 成员 › 来自 " + at.peer + " 的成员"
	if at.noCard != "" {
		w += " (no card there: 添加成员 " + at.noCard + ")"
	}
	return w
}

func (at rightsOf) give(right, hostRight string) string {
	if at.back {
		return at.node + " takes no other Iridium's call for its own people: " + at.person + " acts on " + at.node + " directly, or bind accounts first"
	}
	if at.tier == "" && !at.linked {
		return ""
	}
	if at.noLogin {
		return cmp.Or(at.origin, at.peer) + " sent no account for who this is: act in person from an account login, or bind accounts first"
	}
	g := "an Admin of " + at.node + " can give " + at.person + " " + right + " in " + at.where()
	if at.bound != "" && hostRight != "" {
		g += ", or give " + at.bound + " (the same person here) " + hostRight + " in Settings › 成员"
	}
	return g
}

func (s *Server) grantHarness(c caller, kind string) string {
	return s.rightsAt(c).give(kind+" in Harness", "")
}

// granting is who can grant c need, and where.
func granting(c caller, need access.Need, at rightsOf) string {
	if at.back {
		return at.give("", "")
	}
	switch need {
	case access.NeedLogin:
		return "log in first (ir login, or 登录 on the page)"
	case access.NeedPerson:
		if c.byAgent() || at.linked && strings.HasPrefix(c.Login, ident.AgentPrefix) {
			return "ask " + at.person + " to do it in person"
		}
	case access.NeedOwner:
		return "ask the computer's owner on " + at.node + " to act from their login, or to share it with " + at.person + " on its roster (Settings › Link › the computer › 允许谁用)"
	case access.NeedHost:
		return "do it at " + at.node + "'s own machine"
	case access.NeedGroups:
		if at.linked {
			return at.give("that folder group", "")
		}
		return at.give("that folder group", "that folder group")
	case access.NeedUser:
		if at.linked {
			return at.give("all-group Restricted access", "")
		}
		return at.give("all-group Restricted access", "all-group Restricted access")
	case access.NeedBash:
		if at.linked {
			return at.give("Admin", "Member")
		}
		return at.give("Member", "Member")
	case access.NeedAdmin:
		return at.give("Admin", "Admin")
	case access.NeedShared:
		return at.give("that folder group", "")
	}
	return ""
}

// deny is err told for caller c: a refusal (access.Denied) as checked, its lack, whom c acts as
// here and who can grant it filled; another error as it is.
func (s *Server) deny(c caller, err error) error {
	return s.denyAt(c, err, false)
}

func (s *Server) denyAt(c caller, err error, inSettings bool) error {
	var d *access.Denied
	if !errors.As(err, &d) || d.Told() {
		return err
	}
	if d.Asks != "" {
		s.askComputerNode(c, d.Asks, d.AsksFor)
	}
	at := s.rightsAt(c)
	need := d.Need
	ownSetting := false
	if has(at.tier, need) && (!at.linked || at.all || need != access.NeedUser) {
		// The role is there: an agent's ir, or not in person, keeps it from this.
		need = access.NeedRule
		if at.linked && !c.member && inSettings {
			ownSetting = true
		} else if c.byAgent() {
			need = access.NeedPerson
		}
	}
	lacks, grant := lacking(need, at), granting(c, need, at)
	if need == access.NeedRule && d.Need != access.NeedRule {
		lacks = lacking(d.Need, at) // what it is, said; none to grant
	}
	if ownSetting && d.Grant == "" && d.Rule == "" {
		origin := cmp.Or(at.origin, at.peer)
		d = d.Because("this is " + at.node + "'s own setting: switch to " + at.node + " in Settings on " + origin + ", or act from a login of " + at.node)
	}
	told := d.For(lacks, s.actingAs(c, at), cmp.Or(grant, d.Grant))
	s.logWatchdogDeny(c, cmp.Or(d.What, "access"), told)
	return told
}

// told is err told for r's caller (deny); a refusal that names no act names r's.
func (s *Server) told(r *http.Request, err error) error {
	var d *access.Denied
	if !errors.As(err, &d) || d.Told() {
		return err
	}
	if d.What == "" {
		d = d.Doing(r.Method + " " + strings.TrimPrefix(r.URL.Path, "/v1/"))
	}
	p, ok := strings.CutPrefix(r.URL.Path, "/v1/internal/")
	return s.denyAt(callerOf(r), d, ok && settingsPath(p))
}

// forbid refuses what r's caller may not do: 403 no_permission, err told for it (told).
func (s *Server) forbid(w http.ResponseWriter, r *http.Request, err error) bool {
	var d *access.Denied
	if err != nil && !errors.As(err, &d) {
		s.logWatchdogDeny(callerOf(r), r.Method+" "+strings.TrimPrefix(r.URL.Path, "/v1/"), err)
	}
	refuse(w, cmp.Or(fault.Of(err), fault.NoPermission).At(http.StatusForbidden), s.told(r, err).Error())
	return false
}

// errAppToken, errLinkToken: a route an app (another Iridium) calls with its own TOKEN alone.
var (
	errAppToken  = &access.Denied{Rule: "an app calls it with its own TOKEN"}
	errLinkToken = &access.Denied{Rule: "another Iridium calls it with its own TOKEN"}
)

// Tell is err of c's Satori call of method, told for c (deny); a refusal that names no act names
// method.
func (b satoriBackend) Tell(c satori.Caller, method string, err error) error {
	var d *access.Denied
	if !errors.As(err, &d) || d.Told() {
		return err
	}
	if d.What == "" {
		d = d.Doing(method)
	}
	return b.s.deny(b.s.callerAs(c), d)
}
