package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

func (s *Server) linkRights(c caller) store.Access {
	l, p, ok := s.turnLink(c)
	if !ok || !l.On {
		return store.Access{}
	}
	if strings.HasPrefix(p.Login, ident.AgentPrefix) {
		if node, login, ok := ident.Login(c.linkFor); ok && node == l.App {
			p.Login = login
		} else {
			p.Login = gate.HostID
		}
	}
	return s.linkGrant(l, p.Identity, !c.Limited)
}

func (s *Server) linkGrant(l serverlink.Link, id gate.Identity, wildcard bool) store.Access {
	if !l.On || !id.Node || id.App != l.App || !ident.IsPerson(id.ID()) {
		return store.Access{}
	}
	m, err := s.st.AccessList("link:" + l.ID)
	if err != nil {
		return store.Access{}
	}
	if a, ok := m.Users[id.ID()]; ok {
		return a
	}
	if wildcard {
		return m.Users[ident.People(id.App)]
	}
	return store.Access{}
}

// The receiving node may hide entries but the provider still checks each request.
func (s *Server) receivedGrant(c caller, app string) (store.Access, bool) {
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
		g := store.Access{Admin: u.Admin, Bash: u.Bash, Guilds: u.Guilds}
		if u.Who == c.ID() {
			return g, true
		}
		if u.Who == ident.People(s.self) && s.nonGuest(c) {
			wildcard = g
		}
	}
	return wildcard, true
}

func (s *Server) linkAccess(l serverlink.Link) (api.LinkAccess, error) {
	a, err := s.st.AccessList("link:" + l.ID)
	if err != nil {
		return api.LinkAccess{}, err
	}
	out := api.LinkAccess{On: l.On, All: l.All, Groups: l.Groups, Users: []api.MachineMember{}}
	out.Offered = []string{}
	for _, o := range l.Offered {
		out.Offered = append(out.Offered, o.Login)
	}
	if l.All || len(l.Groups) > 0 {
		ws, err := s.st.Workspaces()
		if err != nil {
			return api.LinkAccess{}, err
		}
		for _, w := range ws {
			if l.All || slices.Contains(l.Groups, w.ID) {
				out.Folders = append(out.Folders, api.LinkGroup{ID: w.ID, Name: w.Name})
			}
		}
	}
	for who, g := range a.Users {
		out.Users = append(out.Users, accessMember(who, g))
	}
	slices.SortFunc(out.Users, func(a, b api.MachineMember) int { return strings.Compare(a.Who, b.Who) })
	return out, nil
}
func (s *Server) getLinkAccess(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	l, ok := s.linkOf(c)
	if !ok || !s.ownLinkToken(c) {
		forbid(w, access.ErrManage)
		return
	}
	out, err := s.linkAccess(l)
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, 200, out)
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
}

// Push the same snapshot on the private sessions connection, outside the public watch keys.
func (p linkPeer) WatchAccess(ctx context.Context, c sessions.Conn) {
	id := p.l.ID
	sub := p.s.linkFeed.Subscribe([]string{id})
	// Do not hold a grant behind the UI coalescing interval while channel events flow.
	sub.MinInterval = 0
	defer sub.Close()
	p.s.publishLinkAccess(id)
	_ = sub.Run(ctx, func(event string, b []byte) error {
		if event != "state" {
			return nil
		}
		var ev struct{ Value json.RawMessage }
		if err := json.Unmarshal(b, &ev); err != nil {
			return err
		}
		return c.Write(ctx, sessions.Msg{Access: ev.Value})
	}, func() error { return nil }, func() {})
}

func (s *Server) linkActor(ctx context.Context) (string, bool) {
	id, ok := gate.FromContext(ctx)
	if !ok {
		return "", false
	}
	return s.linkPerson(id)
}

func (s *Server) linkPerson(id gate.Identity) (string, bool) {
	if id.Host() {
		if id.Login == "" {
			return "", false
		}
		return s.personID(id.Login), false
	}
	if id.Node && !id.Web() && !id.Limited && s.linkRights(caller{Identity: id}).Bash {
		// A linked turn can act for this node only on the routes that explicitly
		// allow it (e.g. joining a teammate). Ordinary forwarding stops at one hop.
		return s.personID(gate.HostID), false
	}
	return id.ID(), !s.nonGuestID(id)
}

func (p linkPeer) CheckCall(m sessions.Msg) error {
	// PeerUsage only reads rows already counted to the calling peer (p.whose()), so a peer can
	// always read its own usage even when this Link is off or scoped to specific callers.
	if m.M == "PeerUsage" {
		return nil
	}
	l := p.now()
	if !l.On {
		return access.ErrManage
	}
	switch m.M {
	case "SendAs", "Answer", "AnswerCard", "State", "Where", "AskKind", "InTurn", "RunsItself", "IsCommand":
		return nil
	}
	if m.Who == "" {
		// A peer predating login-aware calls acts under the migrated wildcard.
		a, err := p.s.st.AccessList("link:" + l.ID)
		if err != nil {
			return err
		}
		if !m.Limited && a.Users[l.App+"/*"].Bash {
			return nil
		}
	} else if node, login, ok := ident.Login(m.Who); ok && node == l.App {
		if p.s.linkGrant(l, gate.Identity{Node: true, App: node, Login: login, Self: p.s.self}, !m.Limited).Bash {
			return nil
		}
	}
	return access.ErrManage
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

// Looking up a session's face requires a shared channel. A return visit
// only conveys the messages and mentions inside the channel itself.
func (s *Server) seesAgentFace(c caller, id string) bool {
	if l, ok := s.linkOf(c); ok {
		return slices.ContainsFunc(s.ch.Of(id), func(ch string) bool {
			g, found := s.guildOf(ch)
			return found && s.sharedChannel(c, l, g)
		})
	}
	return s.seesUser(c, ident.AgentOf(s.self, id))
}

func (s *Server) sharedChannel(c caller, l serverlink.Link, g int64) bool {
	return l.Shares(g) && (c.Login == "" || s.linkRights(c).Allows(g))
}

func (b satoriBackend) PeerAudience(c satori.Caller, id string) *satori.Audience {
	l, ok := b.s.linkOf(b.s.callerAs(c))
	if !ok {
		return nil
	}
	g, _ := b.s.guildOf(id)
	if !l.Shares(g) {
		g = 0
	}
	// Snapshot the peer, independent of the login requesting this page.
	peer := caller{Identity: gate.Identity{App: l.App}}
	return &satori.Audience{Guild: g, Return: b.s.returnChannel(peer, id)}
}

func (s *Server) seesRemote(c caller, app string, a satori.Audience) bool {
	if !c.Web() && !c.Host() {
		return false
	}
	if a.Return && s.nonGuest(c) && s.offersTo(app) {
		return true
	}
	if a.Guild == 0 {
		return false
	}
	grant, known := s.receivedGrant(c, app)
	if !known {
		return s.nonGuest(c)
	}
	return grant.Allows(a.Guild)
}

// Live events carry the provider's scope at emission. Cached rows must
// instead be checked against the most recent scope received from the peer.
func (s *Server) cachedGuild(app string, group int64) int64 {
	if v, ok := s.receivedAccess.Load(app); ok {
		a := v.(api.LinkAccess)
		if !a.On || !a.All && !slices.Contains(a.Groups, group) {
			return 0
		}
	}
	return group
}

// Only roster managers receive other logins' grants. A connection manager
// may still disconnect a peer without seeing or using its capabilities.
func (s *Server) receivedView(c caller, a *api.App) {
	v, ok := s.receivedAccess.Load(a.ID)
	if !ok {
		return
	}
	access := v.(api.LinkAccess)
	grant, _ := s.receivedGrant(c, a.ID)
	a.LinkGrant = (*api.MachineGrant)(&grant)
	if !grant.Bash {
		a.Far = false
		a.Shares = nil
	} else if access.Offered != nil {
		a.Shares = access.Offered
	}
	if !c.Web() && !c.Host() {
		return
	}
	full := s.panel(c) || grant.Admin
	if !full && !grant.Bash && len(grant.Guilds) == 0 {
		return
	}
	if !full {
		access.Users = []api.MachineMember{accessMember(c.ID(), grant)}
		if !grant.Bash {
			access.Offered = nil
			access.All = false
			access.Groups = grant.Guilds
			access.Folders = slices.DeleteFunc(slices.Clone(access.Folders), func(g api.LinkGroup) bool { return !grant.Allows(g.ID) })
		}
	}
	a.Received = &access
}
