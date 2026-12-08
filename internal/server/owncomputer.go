package server

import (
	"net/http"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/gate"

	"github.com/kumoSleeping/iridium/internal/api"
)

// A person's own computers (kumo, 2026-12-02): a login of ir_web, a guest or not, has computers
// of its own (api.App.Owner). A guest adds one (it allows a computer's pairing,
// which is its own then) and keeps its own: what it opens there (grant), its
// folders, its name and face, its owner (none), removing it. Never another's, nor by an agent;
// the agents' settings there stay a non-guest's.

// webPerson: c is a person on a login of ir_web, not an agent in its turn.
func webPerson(c caller) bool { return c.Web() && !c.byAgent() }

// ownComputer: c, a person on a login of ir_web, owns computer ref (its ID or name).
func (s *Server) ownComputer(c caller, ref string) bool {
	if !webPerson(c) || ref == "" {
		return false
	}
	info, ok := s.gate().Find(ref)
	return ok && s.isComputer(info) && info.Owner == c.Login
}

// errNotOwner: a computer is its owner's alone to use.
var errNotOwner = &access.Denied{Reason: "a computer is used by its owner only"}

// usesComputer: c may use computer ref (its ID or name): its files and folders, a command line
// there (kumo, 2026-12-04: a computer is a person's own, handed over as the system user it runs
// as, and nobody else's). Its owner: a person on that login, or an agent of a turn of its, a
// guest's too (kumo, 2026-12-07: a guest's agent on the guest's own Mac). The host, which runs
// this Iridium, any; and an agent this Iridium runs, whoever's turn, as it runs there already
// (its shell reaches it; not one another Iridium runs, c.far). One nobody owns (paired at the
// host, or before computers had owners): who is no guest, as before, till a login takes it (PUT
// internal/apps/{id}/owner); so what ref names that is no computer, for what comes after to say.
func (s *Server) usesComputer(c caller, ref string) error {
	if c.Host() || ref == gate.HostID && c.byAgent() && c.far == "" {
		return nil
	}
	info, ok := s.gate().Find(ref)
	if !ok || !s.isComputer(info) || info.Owner == "" {
		return s.needNonGuest(c)
	}
	if c.Web() && c.Login == info.Owner {
		return nil
	}
	return errNotOwner
}

// owns: the request's path value param names a computer c owns.
func (s *Server) owns(param string) func(c caller, r *http.Request) bool {
	return func(c caller, r *http.Request) bool { return s.ownComputer(c, r.PathValue(param)) }
}

// approverOr lets h through for one who may approve, or one ok says may.
func (s *Server) approverOr(ok func(c caller, r *http.Request) bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c := callerOf(r); !s.mayApprove(c) && !ok(c, r) {
			forbid(w, errApprove)
			return
		}
		h(w, r)
	}
}

// computerJoin: need n asks to pair a new computer (not to renew an app there): one any person
// on ir_web sees and allows, the computer its own then.
func computerJoin(n api.Need) bool {
	return n.Kind == api.NeedAppJoin && n.Pair != nil && n.Pair.OS != ""
}

// pairsOwn: the need the request names asks to pair a new computer, and c is a person on ir_web.
func (s *Server) pairsOwn(c caller, r *http.Request) bool {
	if !webPerson(c) {
		return false
	}
	n, ok := s.asks.peek(r.PathValue("id"))
	return ok && computerJoin(n)
}
