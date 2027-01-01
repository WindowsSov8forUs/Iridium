package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

func (s *Server) linkRights(c caller) store.Access {
	l, _, ok := s.turnLink(c)
	if !ok || !l.On {
		return store.Access{}
	}
	id, valid := s.turnIdentity(c)
	if !valid {
		return store.Access{}
	}
	return s.linkGrant(l, id, hasDefault(id.Login, c.Limited))
}

func (s *Server) anyLinkHolder(c caller, match func(store.Access) bool) bool {
	hs := []caller{c}
	if c.linkCommand == nil && s.isLinkCaller(c) && strings.HasPrefix(c.Login, ident.AgentPrefix) {
		var rev bool
		if hs, rev = s.holders(c); rev {
			return false
		}
	}
	for _, h := range hs {
		if match(s.linkRights(h)) {
			return true
		}
	}
	return false
}

// hasDefault reports whether a peer's login with no row of its own has the Link's 默认配置
// (docs/access.md): every one, whatever it holds at home. Two names are no login's: "local" on a
// limited call (a third Iridium's person the peer has no login for) and unknownOrigin.
func hasDefault(login string, limited bool) bool {
	return login != unknownOrigin && !(limited && login == gate.HostID)
}

func (s *Server) linkGrant(l serverlink.Link, id gate.Identity, wildcard bool) store.Access {
	kind := ident.KindOf(id.ID())
	if !l.On || !id.Node || kind != ident.Person && kind != ident.Bot {
		return store.Access{}
	}
	if kind == ident.Bot {
		owner, ok := s.linkBotOwner(id)
		if !ok {
			return store.Access{}
		}
		g := s.linkGrantNode(l, owner, wildcard)
		g.Admin, g.Bash, g.ShareLink = false, false, false
		return g
	}
	return s.linkGrantNode(l, id, wildcard)
}

// linkBotOwner is the person who made Bot id, another Iridium's, as its calls name them
// (_data.for, keepLinkFor): one of that Iridium's, whoever it names.
func (s *Server) linkBotOwner(id gate.Identity) (gate.Identity, bool) {
	f, _ := s.linkForOf(id.ID())
	node, login, ok := ident.Login(f.ID)
	if !ok || node != id.App {
		return gate.Identity{}, false
	}
	return gate.Identity{Self: s.self, Node: true, App: node, Login: login, Limited: id.Limited}, true
}

func (s *Server) linkGrantNode(l serverlink.Link, id gate.Identity, wildcard bool) store.Access {
	if id.App == l.App {
		return s.boundLink(l, id.ID(), s.linkRow(l, id.ID(), wildcard))
	}
	// Forwarded 3-node caller: exact <originNode>/<login> row on this Link only (no wildcard, no binding).
	if ident.ValidNode(id.App) && id.App != s.self {
		return s.linkRow(l, id.ID(), false)
	}
	return store.Access{}
}

// receivedExact reports whether peer app's cached active Link roster explicitly lists who.
func (s *Server) receivedExact(who, app string) bool {
	if who == "" || app == "" {
		return false
	}
	v, ok := s.receivedAccess.Load(app)
	if !ok {
		return false
	}
	a := v.(api.LinkAccess)
	if !a.On {
		return false
	}
	return slices.ContainsFunc(a.Users, func(u api.MachineMember) bool { return u.Who == who })
}

// The receiving node may hide entries but the provider still checks each request.
func (s *Server) receivedGrant(c caller, app string) (store.Access, bool) {
	return s.receivedGrantForWho(c.ID(), (c.Web() || c.Host()) && hasDefault(c.Login, c.Limited), app)
}

func (s *Server) receivedGrantForWho(who string, allowDefault bool, app string) (store.Access, bool) {
	v, ok := s.receivedAccess.Load(app)
	if !ok {
		return store.Access{}, false
	}
	a := v.(api.LinkAccess)
	if !a.On {
		return store.Access{}, true
	}
	var wildcard store.Access
	for _, u := range a.Users {
		all := u.All || (a.All && u.Harness == nil && (u.Admin || u.Bash) && len(u.Guilds) == 0)
		harness := u.Harness
		// Keep older providers that predate MachineMember.Harness (e.g. b.ebb858b on
		// codex-a/b/c) working in the receiver's view; providers themselves read DB rows directly.
		if harness == nil && all {
			harness = []string{api.AllHarness}
		}
		g := store.Access{Admin: u.Admin, Bash: u.Bash, All: all, Guilds: u.Guilds, Harness: harness}
		if u.Who == who {
			return g, true
		}
		if u.Who == ident.People(s.self) && allowDefault {
			wildcard = g
		}
	}
	return wildcard, true
}

func (s *Server) peerGrant(p caller, app string) (grant store.Access, known, hostRow bool) {
	who, _, hostRow := s.outboundLinkPerson(p.Identity, app)
	if hostRow {
		g, ok := s.receivedGrantForWho(who, true, app)
		return g, ok, true
	}
	g, ok := s.receivedGrantForWho(who, (p.Web() || p.Host()) && hasDefault(p.Login, p.Limited), app)
	return g, ok, false
}

func (s *Server) receivedLinkOS(app string) string {
	v, ok := s.receivedAccess.Load(app)
	if !ok {
		return ""
	}
	return v.(api.LinkAccess).OS
}

func (s *Server) linkHasAgent(l serverlink.Link, agent string) bool {
	if !l.On || !linkOffersAgent(l, agent) {
		return false
	}
	kind := api.Agent(agent)
	a, err := s.st.AccessList("link:" + l.ID)
	if err != nil {
		return false
	}
	for who, row := range a.Users {
		if api.MachineGrant(s.boundLink(l, who, row)).Uses(kind) {
			return true
		}
	}
	for _, b := range s.boundAll() {
		if b.Peer == l.App {
			if _, had := a.Users[b.There]; !had && api.MachineGrant(s.boundLink(l, b.There, store.Access{})).Uses(kind) {
				return true
			}
		}
	}
	return false
}

func (s *Server) linkHasGroup(l serverlink.Link, g int64) bool {
	if !l.Shares(g) {
		return false
	}
	a, err := s.st.AccessList("link:" + l.ID)
	if err != nil {
		return false
	}
	for who, row := range a.Users {
		if s.boundLink(l, who, row).Allows(g) {
			return true
		}
	}
	for _, b := range s.boundAll() {
		if b.Peer == l.App {
			if _, had := a.Users[b.There]; !had && s.boundLink(l, b.There, store.Access{}).Allows(g) {
				return true
			}
		}
	}
	return false
}

func (s *Server) linkAccess(l serverlink.Link) (api.LinkAccess, error) {
	a, err := s.st.AccessList("link:" + l.ID)
	if err != nil {
		return api.LinkAccess{}, err
	}
	out := api.LinkAccess{OS: hostOS, On: l.On, Declined: l.Declined, Users: []api.MachineMember{}}
	out.Offered = []string{}
	for _, o := range l.Offered {
		out.Offered = append(out.Offered, o.Login)
	}
	for who, g := range a.Users {
		eff := s.boundLink(l, who, g)
		out.Users = append(out.Users, accessMember(who, eff))
	}
	// A bound pair's login there with no row of its own: by its pair (docs/link.md "账号绑定").
	for _, b := range s.boundAll() {
		if _, had := a.Users[b.There]; b.Peer == l.App && !had {
			if g := s.linkGrant(l, gate.Identity{Self: s.self, Node: true, App: l.App, Login: strings.TrimPrefix(b.There, l.App+"/")}, true); g.Admin || g.Bash || g.All || len(g.Guilds) > 0 || hasOfferedHarness(l, g) {
				out.Users = append(out.Users, accessMember(b.There, g))
			}
		}
	}
	slices.SortFunc(out.Users, func(a, b api.MachineMember) int { return strings.Compare(a.Who, b.Who) })
	groupSet := map[int64]bool{}
	for _, u := range out.Users {
		if u.All {
			out.All = true
		} else {
			for _, gid := range u.Guilds {
				if !slices.Contains(l.Declined, gid) {
					groupSet[gid] = true
				}
			}
		}
	}
	if !out.All && len(groupSet) > 0 {
		for gid := range groupSet {
			out.Groups = append(out.Groups, gid)
		}
		slices.Sort(out.Groups)
	}
	if l.On && (out.All || len(groupSet) > 0) {
		ws, err := s.st.Workspaces()
		if err != nil {
			return api.LinkAccess{}, err
		}
		faces, err := s.st.Faces()
		if err != nil {
			return api.LinkAccess{}, err
		}
		for _, w := range ws {
			if l.Shares(w.ID) && (out.All || groupSet[w.ID]) {
				g := api.LinkGroup{ID: w.ID, Name: w.Name, Color: api.Color(w.Color)}
				if v := faces.Versions[store.GuildAvatarKey(w.ID)]; v != "" {
					g.Avatar = fmt.Sprintf("/v1/internal/guilds/%d/avatar?v=%s", w.ID, v)
				}
				out.Folders = append(out.Folders, g)
			}
		}
	}
	return out, nil
}
func (s *Server) getLinkAccess(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	l, ok := s.linkOf(c)
	if !ok || !s.ownLinkToken(c) {
		s.forbid(w, r, errLinkToken)
		return
	}
	out, err := s.linkAccess(l)
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, 200, out)
}

// getLinkLogins is GET /v1/internal/link/logins: returns this node's person logins (id, name,
// avatar, online) to a paired peer over its bare Link token so the peer can list all people when
// configuring its Link, computer, or credential rosters.
func (s *Server) getLinkLogins(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.ownLinkToken(c) {
		s.forbid(w, r, errLinkToken)
		return
	}
	out := []api.Login{}
	for _, e := range s.gate().Access().Endpoints {
		if e.Kind != gate.KindPanel {
			continue
		}
		out = append(out, api.Login{
			App:        s.self,
			ID:         e.ID,
			Name:       e.Name,
			Avatar:     e.Avatar,
			Online:     e.Online > 0,
			LastSeenAt: ms(e.LastSeenAt),
			ApprovedAt: ms(e.ApprovedAt),
		})
	}
	slices.SortFunc(out, func(a, b api.Login) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	reply(w, 200, out)
}

// nodeLogins is GET /v1/internal/nodes/{node}/logins: lists the person logins of a linked peer
// (fetching live from the peer's /v1/internal/link/logins when connected and merging with any
// locally cached logins so offline or older peers still work).
func (s *Server) nodeLogins(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() || (!c.Web() && !c.Host()) {
		s.forbid(w, r, access.ErrManage)
		return
	}
	app, err := s.nodeRef(r.PathValue("node"))
	if err == nil && app == "" {
		err = errNoNode
	}
	if placeError(w, err) {
		return
	}
	byID := map[string]api.Login{}
	if others, err := s.st.Logins(); err == nil {
		for _, l := range others {
			if l.App != app || l.ID == "" || l.ID == gate.HostID || api.Agent(l.ID).Known() || strings.HasPrefix(l.ID, ident.AgentPrefix) || strings.HasPrefix(l.ID, "script:") || ident.IsBotLogin(l.ID) {
				continue
			}
			byID[l.ID] = api.Login{
				App:        app,
				ID:         l.ID,
				Name:       l.Name,
				Avatar:     s.loginAvatarURL(app, l.ID),
				CreatedAt:  ms(l.CreatedAt),
				LastSeenAt: ms(l.LastActive),
				ApprovedAt: ms(l.ApprovedAt),
			}
		}
	}
	if s.linkc != nil {
		if id, linked := s.linkc.Of(app); linked && s.linkc.Online(id) {
			qctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			req, err := http.NewRequestWithContext(qctx, http.MethodGet, "/v1/internal/link/logins", nil)
			if err == nil {
				if resp, err := s.linkc.Send(qctx, id, nil, req); err == nil {
					if resp.StatusCode == http.StatusOK {
						var remote []api.Login
						if raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20)); err == nil && json.Unmarshal(raw, &remote) == nil {
							for _, l := range remote {
								if l.ID == "" || l.ID == gate.HostID || api.Agent(l.ID).Known() || strings.HasPrefix(l.ID, ident.AgentPrefix) || strings.HasPrefix(l.ID, "script:") || ident.IsBotLogin(l.ID) {
									continue
								}
								l.App = app
								if l.Avatar != "" {
									l.Avatar = nodeFaceURL(app, l.Avatar)
								}
								byID[l.ID] = l
							}
						}
					}
					_ = resp.Body.Close()
				}
			}
			cancel()
		}
	}
	out := make([]api.Login, 0, len(byID))
	for _, l := range byID {
		s.pairShown(&l)
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b api.Login) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	reply(w, 200, out)
}

func (s *Server) publishAllLinkAccess() {
	if s.links == nil {
		return
	}
	for _, v := range s.links.List() {
		if _, ok := s.links.Outgoing(v.ID); ok {
			s.publishLinkAccess(v.ID)
		}
	}
}

func (s *Server) publishLinkAccess(id string) {
	l, ok := s.links.Get(id)
	if !ok {
		return
	}
	out, err := s.linkAccess(l)
	if err != nil {
		s.logf("link access: %v", err)
		return
	}
	s.linkFeed.Set(id, out)
	s.watching.again(l.App)
	if s.gate() != nil {
		for _, e := range s.gate().Access().Endpoints {
			if isBot(e) {
				s.watching.again(e.ID)
			}
		}
	}
}

// Push the same snapshot on the private sessions connection, outside the public watch keys; beside
// it the packs this Iridium's own have on (packs.go).
func (p linkPeer) WatchAccess(ctx context.Context, c sessions.Conn) {
	id := p.l.ID
	sub := p.s.linkFeed.Subscribe([]string{id, packsKey})
	// Do not hold a grant behind the UI coalescing interval while channel events flow.
	sub.MinInterval = 0
	defer sub.Close()
	p.s.publishLinkAccess(id)
	_ = sub.Run(ctx, func(event string, b []byte) error {
		if event != "state" {
			return nil
		}
		var ev struct {
			Key   string
			Value json.RawMessage
		}
		if err := json.Unmarshal(b, &ev); err != nil {
			return err
		}
		if ev.Key == packsKey {
			return c.Write(ctx, sessions.Msg{Packs: ev.Value})
		}
		return c.Write(ctx, sessions.Msg{Access: ev.Value})
	}, func() error { return nil }, func() {})
}

func (s *Server) linkHoldersFor(ctx context.Context, targetApp string) (string, bool, *[]string) {
	if c, ok := ctx.Value(callerKey{}).(caller); ok && c.session != "" && !s.isLinkCaller(c) {
		empty := []string{}
		hs, revoked := s.holders(c)
		if revoked || s.checkHop(c, targetApp) != nil {
			return s.noOne().ID(), true, &empty
		}
		list := s.formatLinkHolders(hs, targetApp)
		if len(list) == 0 {
			who := s.noOne().ID()
			if len(hs) > 0 {
				who = hs[0].ID()
			}
			return who, true, &empty
		}
		holders := slices.Clone(list)
		who := list[0]
		limited := true
		if node, login, ok := ident.Login(who); ok && node == s.self {
			if login == gate.HostID {
				limited = false
			} else {
				limited = !s.hasAllID(s.webWho(login, ""))
			}
		}
		return who, limited, &holders
	}
	id, ok := gate.FromContext(ctx)
	if !ok {
		return "", false, nil
	}
	who, limited := s.linkPerson(id)
	return who, limited, nil
}

func (s *Server) linkPerson(id gate.Identity) (string, bool) {
	if id.Host() {
		if id.Login == "" {
			return "", false
		}
		return s.personID(id.Login), false
	}
	if id.Node && !id.Web() {
		if id.Login != "" && !id.Limited {
			if b, ok := s.boundOf(ident.PersonOf(id.App, id.Login)); ok {
				_, here, _ := ident.Login(b.Here)
				return b.Here, !s.hasAllID(s.webWho(here, ""))
			}
		}
		if !id.Limited && s.linkRights(caller{Identity: id}).Bash {
			// A linked Admin without a bound local login still maps to this node's host ID for
			// channel-owned/host-delegated routes (docs/link.md:103, self-migration, Close).
			// Visitor-turn forwarding preserves <origin>/<login> via outboundLinkPerson.
			return s.personID(gate.HostID), false
		}
	}
	return id.ID(), !s.hasAllID(id)
}

// outboundLinkPerson returns the identity presented to targetApp for id:
// unbound visitors headed to a third node (id.App != targetApp) keep their
// origin <node>/<login> with limited=true; everyone else uses linkPerson.
// hostRow reports an unbound visitor mapped to <self>/host when returning
// to its origin node (targetApp == id.App), so cached list views check only
// the peer's row for <self>/host rather than treating id as Host().
func (s *Server) outboundLinkPerson(id gate.Identity, targetApp string) (who string, limited, hostRow bool) {
	who, limited = s.linkPerson(id)
	if id.Node && !id.Web() && !id.Host() && id.Login != "" && ident.ValidNode(id.App) &&
		who == s.personID(gate.HostID) {
		if id.App != targetApp {
			return ident.PersonOf(id.App, id.Login), true, false
		}
		return who, limited, true
	}
	return who, limited, false
}

func hasOfferedHarness(l serverlink.Link, grant store.Access) bool {
	return len(offeredHarness(l, grant)) > 0
}

func offersHarness(l serverlink.Link, grant store.Access, kind api.Agent) bool {
	return kind != "" && slices.Contains(offeredHarness(l, grant), string(kind))
}

func receivedShares(grant store.Access, offered []string) []string {
	g := api.MachineGrant(grant)
	var shares []string
	for _, login := range offered {
		if login == "" {
			continue
		}
		// Live offers set Login == Agent; LinkAccess only carries Offer.Login today, so
		// custom mismatched logins would need LinkAccess to carry the kind as well.
		if g.Uses(api.Agent(login)) {
			shares = append(shares, login)
		}
	}
	return shares
}

func (s *Server) receivedHasShares(grant store.Access, app string) bool {
	return len(s.receivedSharesAt(grant, app)) > 0
}

// grantOf is what app gives peers (peerActors) on its Link, together.
func (s *Server) grantOf(peers []caller, app string) api.MachineGrant {
	var grant api.MachineGrant
	for _, p := range peers {
		g, _, _ := s.peerGrant(p, app)
		grant = access.Higher(grant, api.MachineGrant(g))
	}
	return grant
}

// peerUsageOf is what c reads of Iridium app's usage (api.App.Usage), for the page to list it or
// not: that Iridium (settingsMember), or GET internal/usage here, decides as it is asked.
func (s *Server) peerUsageOf(c caller, app string) string {
	if g := s.grantOf(s.peerActors(c), app); g.Admin && g.Bash && s.asksNode(app) {
		return api.PeerUsageAll
	}
	if s.nonGuest(c) && s.readsShared(c, app) == nil {
		return api.PeerUsageOwn
	}
	return ""
}

// canUsePeerAgent reports whether caller c may launch agent on linked node app.
func (s *Server) canUsePeerAgent(c caller, app, agent string) bool {
	if !s.nonGuest(c) || app == "" || agent == "" {
		return false
	}
	info, ok := s.gate().Endpoint(app)
	if !ok || !isNode(info) || !slices.Contains(s.offeredLogins(app), agent) {
		return false
	}
	if err := s.readsShared(c, app); err != nil {
		return false
	}
	if v, ok := s.receivedAccess.Load(app); ok {
		la := v.(api.LinkAccess)
		if !la.On {
			return false
		}
		if peers := s.peerActors(c); len(peers) > 0 {
			grant := s.grantOf(peers, app)
			return slices.Contains(receivedShares(store.Access(grant), la.Offered), agent)
		}
	}
	return true
}

// receivedSharesAt are the agents app offers of those grant, given there, has.
func (s *Server) receivedSharesAt(grant store.Access, app string) []string {
	v, ok := s.receivedAccess.Load(app)
	if !ok {
		return nil
	}
	a := v.(api.LinkAccess)
	if !a.On {
		return nil
	}
	return receivedShares(grant, a.Offered)
}

// quotaPeers are the linked Iridiums to ask for their agents' quota on c's account, and what each
// answers by (as): two callers with the same as are answered the same. One known to give c no
// agent is not asked: it refuses, and Home, open, asks every few seconds (14,564 refusals in the
// log of 2026-12-23). A hint alone: the peer still judges each call.
func (s *Server) quotaPeers(c caller) (apps []string, as string) {
	var b strings.Builder
	apps = s.linkedNodes(func(app string) bool {
		if c.Web() || c.Host() {
			if grant, known := s.receivedGrant(c, app); known {
				shares := s.receivedSharesAt(grant, app)
				if len(shares) > 0 {
					fmt.Fprintf(&b, "|%s:%s", app, strings.Join(shares, ","))
				}
				return len(shares) > 0
			}
		}
		fmt.Fprintf(&b, "|%s?%s", app, c.ID())
		return true
	})
	return apps, b.String()
}

func allowsPeerCall(l serverlink.Link, method string, grant store.Access) bool {
	switch method {
	case "Choices", "Open", "PeerSessions", "PeerQuota":
		return hasOfferedHarness(l, grant)
	case "Close":
		return grant.Admin || grant.Bash || grant.All || len(grant.Guilds) > 0 || hasOfferedHarness(l, grant)
	case "Decline":
		return grant.All
	default:
		return false
	}
}

func (p linkPeer) allowsKind(kind api.Agent) bool {
	l := p.now()
	return slices.ContainsFunc(p.candidates, func(c linkHolderGrant) bool {
		return offersHarness(l, c.grant, kind)
	})
}

func (p linkPeer) allowsKindAdmin(kind api.Agent) bool {
	l := p.now()
	return slices.ContainsFunc(p.candidates, func(c linkHolderGrant) bool {
		return offersHarness(l, c.grant, kind) && c.admin
	})
}

func (p linkPeer) allowsAdmin() bool {
	return slices.ContainsFunc(p.candidates, func(c linkHolderGrant) bool {
		return c.admin
	})
}

func (p linkPeer) denyKind(kind api.Agent) error {
	return &access.Denied{
		What: "using " + string(kind) + " on " + p.s.ownName(),
		Need: access.NeedRule,
		Rule: "requires " + string(kind) + " in this login's Harness, granted by an Admin on " + p.s.ownName(),
	}
}

func (p linkPeer) peerCallDenied(l serverlink.Link, method string) *access.Denied {
	what := "calling " + method + " over the Link"
	switch method {
	case "Choices", "Open", "PeerSessions", "PeerQuota":
		return &access.Denied{
			What: what,
			Need: access.NeedRule,
			Rule: "requires an installed kind in this login's Harness, granted by an Admin on " + p.s.ownName(),
		}
	default:
		return &access.Denied{What: what, Need: access.NeedUser}
	}
}

func (p linkPeer) CheckCall(m sessions.Msg) (sessions.Peer, error) {
	// PeerUsage only reads rows already counted to the calling peer (p.whose()), so a peer can
	// always read its own usage even when this Link is off or scoped to specific callers.
	// PeerSync is that Iridium's own setting with this one, as PUT apps/{it}/sync by it is.
	if m.M == "PeerUsage" || m.M == "PeerSync" || m.M == "PeerGitHub" {
		return p, nil
	}
	l := p.now()
	what := "calling " + m.M + " over the Link"
	if !l.On {
		return nil, &access.Denied{What: what, Rule: "the Link is off"}
	}
	if m.M == "SyncOwnership" || m.M == "SyncSession" || m.M == "ArchiveFromHome" || m.M == "ClearSession" {
		return p, nil
	}
	// What that Iridium's people do to an agent this one runs for it (sessions.PeerMay, Drives
	// checked in answer before any runs; in EmbedSaid itself): that Iridium judges by its own rules,
	// this one does it (docs/link.md "会话接口" :219, :220; "记录和停", #4276). The record's calls
	// carry no one.
	if sessions.PeerMay[m.M] || m.M == "EmbedSaid" {
		return p, nil
	}
	if m.Holders != nil {
		var firstErr error
		var cands []linkHolderGrant
		for _, who := range *m.Holders {
			node, login, ok := parseHolderID(who, p.s.self)
			if !ok {
				continue
			}
			lim := m.Limited && login == gate.HostID
			id := gate.Identity{Node: true, App: node, Login: login, Self: p.s.self, Limited: lim}
			grant := p.s.linkGrant(l, id, hasDefault(login, lim))
			if allowsPeerCall(l, m.M, grant) {
				cands = append(cands, linkHolderGrant{grant: grant, admin: grant.Admin || grant.Bash})
				continue
			}
			if firstErr == nil {
				firstErr = p.s.deny(caller{Identity: id}, p.peerCallDenied(l, m.M))
			}
		}
		if len(cands) > 0 {
			p.candidates = cands
			return p, nil
		}
		if firstErr != nil {
			return nil, firstErr
		}
	} else if m.Who == "" {
		// A peer predating login-aware calls acts under the migrated wildcard.
		a, err := p.s.st.AccessList("link:" + l.ID)
		if err != nil {
			return nil, err
		}
		if !m.Limited {
			grant := a.Users[l.App+"/*"]
			if allowsPeerCall(l, m.M, grant) {
				p.candidates = []linkHolderGrant{{grant: grant, admin: grant.Admin || grant.Bash}}
				return p, nil
			}
		}
	} else if node, login, ok := parseHolderID(m.Who, p.s.self); ok {
		id := gate.Identity{Node: true, App: node, Login: login, Self: p.s.self, Limited: m.Limited}
		grant := p.s.linkGrant(l, id, hasDefault(login, m.Limited))
		if allowsPeerCall(l, m.M, grant) {
			p.candidates = []linkHolderGrant{{grant: grant, admin: grant.Admin || grant.Bash}}
			return p, nil
		}
		return nil, p.s.deny(caller{Identity: id}, p.peerCallDenied(l, m.M))
	}
	if node, _, ok := ident.Login(m.Who); ok && node == p.s.self {
		return nil, p.s.deny(caller{Identity: gate.Identity{App: l.App, Login: ident.AgentPrefix + "link", Self: p.s.self, Limited: m.Limited}, linkFor: m.Who}, p.peerCallDenied(l, m.M))
	}
	return nil, p.s.deny(caller{Identity: gate.Identity{App: l.App, Self: p.s.self, Limited: m.Limited}}, p.peerCallDenied(l, m.M))
}

// A return visit follows an active offer in the opposite direction and
// exists only while an agent from the caller's node is in this channel.
func (s *Server) returnChannel(c caller, id string) bool {
	if c.Limited || s.ch == nil || s.far == nil {
		return false
	}
	v, ok := s.receivedAccess.Load(c.App)
	if !ok || !v.(api.LinkAccess).On {
		return false
	}
	return slices.ContainsFunc(s.ch.Agents(id), func(sid string) bool { return s.far.Far(sid) == c.App })
}

func (s *Server) offersTo(app string) bool {
	l, ok := s.linkOfWhose(app)
	return ok && l.On
}

// Another Iridium sees the face of an agent of a channel it enters: one its link shares, or one
// on a return visit, whose members it reads too. The face alone, not the agent's session.
func (s *Server) seesAgentFace(c caller, id string) bool {
	if l, ok := s.linkOf(c); ok {
		return slices.ContainsFunc(s.ch.Of(id), func(ch string) bool {
			g, found := s.guildOf(ch)
			return found && s.sharedChannel(c, l, g) || s.returnChannel(c, ch)
		})
	}
	return s.seesUser(c, s.agentID(id))
}

func (s *Server) sharedChannel(c caller, l serverlink.Link, g int64) bool {
	if c.Login == "" {
		return s.linkHasGroup(l, g)
	}
	return l.Shares(g) && s.anyLinkHolder(c, func(a store.Access) bool { return a.Allows(g) })
}

func (b satoriBackend) PeerAudience(c satori.Caller, id string) *satori.Audience {
	l, ok := b.s.linkOf(b.s.callerAs(c))
	if !ok {
		return nil
	}
	g, _ := b.s.guildOf(id)
	if !b.s.linkHasGroup(l, g) {
		g = 0
	}
	// Snapshot the peer, independent of the login requesting this page.
	peer := caller{Identity: gate.Identity{App: l.App}}
	var bots []string
	if b.s.ch != nil {
		for _, p := range b.s.ch.People(id) {
			if node, _, ok := ident.BotLogin(p); ok && node == l.App {
				bots = append(bots, p)
			}
		}
		slices.Sort(bots)
	}
	return &satori.Audience{Guild: g, Return: b.s.returnChannel(peer, id), Bots: bots}
}

func (s *Server) seesRemote(c caller, app string, a satori.Audience) bool {
	offers := a.Return && s.offersTo(app)
	for _, p := range s.peerActors(c) {
		if offers && (p.Host() || (p.Web() && s.hasAll(p))) {
			return true
		}
		if a.Guild == 0 {
			continue
		}
		grant, known, _ := s.peerGrant(p, app)
		if !known {
			if (p.Host() || p.Web()) && s.hasAll(p) {
				return true
			}
			continue
		}
		if grant.Allows(a.Guild) {
			return true
		}
	}
	return false
}

// Live events carry the provider's scope at emission. Cached rows must
// instead be checked against the most recent scope received from the peer.
func (s *Server) cachedGuild(app string, group int64) int64 {
	if v, ok := s.receivedAccess.Load(app); ok {
		a := v.(api.LinkAccess)
		if !a.Shares(group) {
			return 0
		}
	}
	return group
}

// Only roster managers receive other logins' grants. A connection manager
// may still disconnect a peer without seeing or using its capabilities.
// Merging multiple holders here is for UI and tool-list display only; actual
// requests are still authorized per individual holder on the target node.
func (s *Server) receivedView(c caller, a *api.App) {
	v, ok := s.receivedAccess.Load(a.ID)
	if !ok {
		return
	}
	peers := s.peerActors(c)
	if len(peers) == 0 {
		return
	}
	la := v.(api.LinkAccess)
	grant := s.grantOf(peers, a.ID)
	g := api.MachineGrant{Admin: grant.Admin, Bash: grant.Bash, All: grant.All && la.All, Harness: grant.Harness}
	if la.All {
		g.Guilds = grant.Guilds
	} else if grant.All {
		g.Guilds = slices.Clone(la.Groups)
	} else {
		for _, id := range grant.Guilds {
			if la.Shares(id) {
				g.Guilds = append(g.Guilds, id)
			}
		}
	}
	a.LinkGrant = &g
	shares := receivedShares(store.Access(grant), la.Offered)
	if len(shares) == 0 {
		if a.Far {
			a.Far, a.Why = false, fault.NotShared.Code
		}
		a.Shares = nil
	} else {
		a.Shares = shares
	}
	if !c.Web() && !c.Host() {
		return
	}
	full := s.panel(c) || grant.Admin
	if !full && !grant.All && len(grant.Guilds) == 0 && len(shares) == 0 {
		return
	}
	// The groups' faces are the sharing node's: fetched through it here (nodeFaceURL).
	la.Folders = slices.Clone(la.Folders)
	for i := range la.Folders {
		la.Folders[i].Avatar = nodeFaceURL(a.ID, la.Folders[i].Avatar)
	}
	if !full {
		prev := la
		sg := store.Access(grant)
		la.Users = []api.MachineMember{accessMember(c.ID(), sg)}
		if len(shares) == 0 {
			la.Offered = nil
		} else {
			la.Offered = shares
		}
		if !grant.All {
			la.All = false
			la.Groups = nil
			for _, id := range grant.Guilds {
				if prev.Shares(id) {
					la.Groups = append(la.Groups, id)
				}
			}
			la.Folders = slices.DeleteFunc(slices.Clone(la.Folders), func(g api.LinkGroup) bool { return !sg.Allows(g.ID) })
		}
	}
	a.Received = &la
}
