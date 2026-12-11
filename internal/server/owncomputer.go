package server

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/gate"

	"github.com/kumoSleeping/iridium/internal/api"
)

// A person's own computers (kumo, 2026-12-02): a login of this node, a guest or not, has computers
// of its own (api.App.Owner). A guest adds one (it allows a computer's pairing,
// which is its own then) and keeps its own: what it opens there (grant), its
// folders, its name and face, its owner (none), removing it. Never another's, nor by an agent;
// the agents' settings there stay a non-guest's.

// webPerson: c is a person (a login of this node), not an agent in its turn.
func webPerson(c caller) bool { return c.Web() && !c.byAgent() }

// ownComputer: c, a person (a login of this node), owns computer ref (its ID or name).
func (s *Server) ownComputer(c caller, ref string) bool {
	if !webPerson(c) || ref == "" {
		return false
	}
	info, ok := s.computerInfo(ref)
	return ok && info.Owner == c.Login
}

// errNotOwner: a computer is its users' alone to use (computerUsers); usesComputer says why not
// to one.
var errNotOwner = &access.Denied{Reason: "a computer is used by its owner and the logins it is shared with"}

// computerUsers are who may use computer info, each a login of this node: its owner and the
// logins it is shared with (PUT internal/apps/{id}/users; kumo #4728), none while it has no owner
// (till one claims it: PUT internal/apps/{id}/owner).
func computerUsers(info gate.EndpointInfo) []string {
	if info.Owner == "" {
		return nil
	}
	return append([]string{info.Owner}, info.Users...)
}

// mayUseComputer: c is one of computer info's users (computerUsers), in person or an agent of a
// turn of theirs.
func mayUseComputer(c caller, info gate.EndpointInfo) bool {
	return c.Web() && slices.Contains(computerUsers(info), c.Login)
}

// errComputerPerson: this machine's own ir, logged in nowhere, speaks as no one: a computer is
// its person's (kumo #4790).
var errComputerPerson = &access.Denied{Reason: "a computer is used as one of its people: log in first (ir login)"}

// usesComputer: c may use computer ref (its ID or name): its files and folders, a command line
// there. A computer has one rule (kumo #4726, #4755, #4790): it is used in a turn of one of its
// users alone (computerUsers), a person on that login or an agent of a turn of its, a guest's too
// (kumo, 2026-12-07: a guest's agent on the guest's own Mac); this machine's own ir and page as
// the person they are logged in as, none while logged in nowhere. The host, which runs this
// Iridium, is no person's: this machine's own way in, and an agent this Iridium runs, whoever's
// turn, as it runs there already (its shell reaches it; not one whose ir came by an app, c.via: a
// computer's executor, or another Iridium that runs it, the person's its turn is for; #4334).
// What ref names that is no computer: who is no guest, for what comes after to say.
func (s *Server) usesComputer(c caller, ref string) error {
	if ref == gate.HostID && (c.Host() || s.agentHere(c, nil)) {
		return nil
	}
	info, ok := s.computerInfo(ref)
	if !ok {
		return s.needNonGuest(c)
	}
	if mayUseComputer(c, info) {
		return nil
	}
	if c.bare() {
		return errComputerPerson
	}
	if info.Owner == "" {
		return fmt.Errorf("%w: %s has none, and is used by nobody till one claims it", errNotOwner, info.Name)
	}
	if c.Login == unknownOrigin {
		return fmt.Errorf("%w: this turn is no one's", errNotOwner)
	}
	// Its owner by name to one who sees them.
	who := cmp.Or(c.Name, c.ID())
	if o, ok := s.gate().Endpoint(info.Owner); ok && s.seesUser(c, s.personID(o.ID)) {
		return fmt.Errorf("%w: %s is %s's, not shared with %s", errNotOwner, info.Name, o.Name, who)
	}
	return fmt.Errorf("%w: %s is not shared with %s", errNotOwner, info.Name, who)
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
// sees and allows, the computer its own then.
func computerJoin(n api.Need) bool {
	return n.Kind == api.NeedAppJoin && n.Pair != nil && n.Pair.OS != ""
}

// pairsOwn: the need the request names asks to pair a new computer, and c is a person.
func (s *Server) pairsOwn(c caller, r *http.Request) bool {
	if !webPerson(c) {
		return false
	}
	n, ok := s.asks.peek(r.PathValue("id"))
	return ok && computerJoin(n)
}
