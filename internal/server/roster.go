package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

func accessMember(who string, a store.Access) api.MachineMember {
	return api.MachineMember{Who: who, Admin: a.Admin, Bash: a.Bash, Guilds: a.Guilds}
}

// The roster is always edited on the node giving access. Links have no
// Master; the provider manages each outgoing Link's access roster directly.
type roster struct {
	store.MachineAccess
	machine, node string
	link          *serverlink.Link
}

func (s *Server) machineAccess(w http.ResponseWriter, r *http.Request) {
	c, m := callerOf(r), r.PathValue("m")
	writing := r.Method != http.MethodGet
	setMaster := strings.HasSuffix(r.Pattern, "/master")
	if writing && c.byAgent() {
		forbid(w, errApprove)
		return
	}
	// Keep authorization and the write together. Never hold the lock across a network hop.
	if writing {
		s.accessMu.Lock()
		defer s.accessMu.Unlock()
	}
	target := roster{machine: m, node: s.self}
	switch {
	case strings.HasPrefix(m, "link:"):
		if !s.panel(c) {
			forbid(w, access.ErrManage)
			return
		}
		if setMaster {
			fail(w, 400, "a Link has no Master")
			return
		}
		l, ok := s.links.Outgoing(strings.TrimPrefix(m, "link:"))
		if !ok || l.App == "" {
			refuse(w, 422, "no_such_link", "no paired Link")
			return
		}
		target.node, target.link = l.App, &l
	case !c.Host() && !c.Web():
		forbid(w, access.ErrManage)
		return
	case m != store.Host:
		if info, ok := s.gate().Endpoint(m); !ok || !s.isComputer(info) {
			refuse(w, 422, "no_such_computer", "no such computer")
			return
		}
	}
	list, err := s.st.AccessList(target.machine)
	if err != nil {
		s.error(w, err)
		return
	}
	target.MachineAccess = list
	if setMaster {
		s.setMaster(w, r, c, target)
		return
	}
	who := c.ID()
	own := target.Master != "" && who == target.Master
	grant, member := target.Users[who]
	if target.link != nil {
		own = c.Host() || s.hostMaster(who)
		grant = s.can(c.Identity, store.Host)
	} else {
		grant = s.can(c.Identity, m)
	}
	if !writing {
		if !own && !grant.Admin && !member {
			forbid(w, access.ErrManage)
			return
		}
		out := api.MachineAccess{Users: []api.MachineMember{}}
		if own || grant.Admin {
			out.Master = target.Master
		}
		for id, a := range target.Users {
			if own || grant.Admin || id == who {
				out.Users = append(out.Users, accessMember(id, a))
			}
		}
		slices.SortFunc(out.Users, func(a, b api.MachineMember) int { return strings.Compare(a.Who, b.Who) })
		reply(w, 200, out)
		return
	}
	user := r.PathValue("who")
	if user == target.Master || !own && (!grant.Admin || target.Users[user].Admin) {
		forbid(w, access.ErrManage)
		return
	}
	if !s.rosterLogin(target, user, true) {
		refuse(w, 422, "no_such_login", "not a login on this machine's node")
		return
	}
	var next *store.Access
	if r.Method == http.MethodPut {
		if target.link == nil && m != store.Host {
			fail(w, 400, "a personal computer is locked to its owner and cannot be shared")
			return
		}
		var a store.Access
		if !readJSON(w, r, &a) {
			return
		}
		if user == target.node+"/*" && a.Admin {
			forbid(w, access.ErrManage)
			return
		}
		if err := s.checkGrant(&a, grant, own, target.link); err != nil {
			s.error(w, err)
			return
		}
		next = &a
	}
	if err := s.st.ChangeAccess(target.machine, user, target.Master, next); err != nil {
		s.gateDone(w, err)
		return
	}
	s.accessUpdated(target.machine, user)
	if next == nil {
		reply(w, 200, map[string]bool{"ok": true})
		return
	}
	reply(w, 200, accessMember(user, *next))
}

// Only a Master appoints admins. A delegate can give at most its own rights.
func (s *Server) checkGrant(a *store.Access, by store.Access, master bool, l *serverlink.Link) error {
	if !master && (a.Admin || a.Bash && !by.Bash) {
		return access.ErrManage
	}
	if a.Bash {
		a.Guilds = nil
		return nil
	}
	gs, err := serverlink.CheckGroups(a.Guilds)
	if err != nil {
		return fmt.Errorf("%w: %v", session.ErrBadRequest, err)
	}
	for _, g := range gs {
		if !master && !by.Allows(g) || l != nil && !l.Shares(g) {
			return access.ErrManage
		}
	}
	if err := s.checkGroups(gs); err != nil {
		return fmt.Errorf("%w: %v", session.ErrBadRequest, err)
	}
	a.Guilds = gs
	return nil
}

func (s *Server) rosterLogin(t roster, who string, wildcard bool) bool {
	if wildcard && t.link != nil && who == t.node+"/*" {
		return true
	}
	node, id, ok := ident.Login(who)
	if !ok || node != t.node {
		return false
	}
	if t.link != nil {
		return serverlink.ValidLogin(id) && !api.Agent(id).Known()
	}
	e, ok := s.gate().Endpoint(id)
	return ok && e.Kind == gate.KindPanel
}

func (s *Server) setMaster(w http.ResponseWriter, r *http.Request, c caller, t roster) {
	if t.machine != store.Host {
		fail(w, 400, "a personal computer is locked to its owner")
		return
	}
	if !c.Host() {
		forbid(w, access.ErrManage)
		return
	}
	var req api.SetMaster
	if !readJSON(w, r, &req) {
		return
	}
	who := req.Who
	if t.machine == store.Host && !strings.Contains(who, "/") {
		if e, ok := s.gate().Find(who); ok && e.Kind == gate.KindPanel {
			who = s.personID(e.ID)
		}
	}
	if who != "" && !s.rosterLogin(t, who, false) {
		refuse(w, 422, "no_such_login", "name one login on the target node")
		return
	}
	if who == "" {
		fail(w, 400, "name a host login")
		return
	}
	if err := s.st.SetHostMaster(who); err != nil {
		s.error(w, err)
		return
	}
	if t.Master != "" {
		s.watching.again(strings.TrimPrefix(t.Master, s.self+"/"))
	}
	s.accessUpdated(t.machine, t.Master)
	reply(w, 200, map[string]bool{"ok": true})
}

func (s *Server) accessUpdated(machine, who string) {
	switch {
	case machine == store.Host:
		s.watching.again(strings.TrimPrefix(who, s.self+"/"))
		s.publishList()
	case strings.HasPrefix(machine, "link:"):
		id := strings.TrimPrefix(machine, "link:")
		s.publishLinkAccess(id)
		l, ok := s.links.Get(id)
		if !ok || l.App == "" {
			return
		}
		machine = "link:" + l.App
	}
	s.enforce(accessChange{machine: machine, who: who})
	s.terminalsChanged()
}
