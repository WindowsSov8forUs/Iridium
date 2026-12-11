package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// What a computer turned down, and a person widening it (docs/exec.md "放开"): an agent's request
// that met a path outside the computer's folders, or command lines off there, becomes a card in
// its session (a computer_grant need) and a line at that computer's terminal. Allowed on the page,
// the computer asks the person at its terminal (wire's grant); only a yes there widens it.

// grantWait is how long a grant waits for the person at the computer's terminal: within what a
// proxy lets a request take (Cloudflare's 100 s), longer than the executor asks for.
const grantWait = 90 * time.Second

// callerAt is the caller a request's context carries (callerOf's).
func callerAt(ctx context.Context) caller {
	if c, ok := ctx.Value(callerKey{}).(caller); ok {
		return c
	}
	id, _ := gate.FromContext(ctx)
	c := caller{Identity: id, agent: id.Session != "", session: id.Session}
	if id.Web() {
		c.web = webapp.SessionOf(ctx)
	}
	return c
}

// watchDenials: what the executors turn down (remote.Hub.Denied) is told as machineDenied does;
// the agent reads the computer's own answer (a person may allow more), whoever's turn it is.
func (s *Server) watchDenials() {
	if s.Remote == nil {
		return
	}
	s.Remote.Denied = func(ctx context.Context, machine, method, p string) error {
		dir := p
		if method != "fs.list" && method != "fs.mkdir" {
			dir = parentOf(p)
		}
		s.machineDenied(ctx, machine, false, dir)
		return nil
	}
}

// parentOf is p's folder, by either separator (a path at a Windows computer has \).
func parentOf(p string) string {
	i := strings.LastIndexAny(p, `/\`)
	switch {
	case i < 0:
		return p
	case i == 0:
		return p[:1]
	case i == 2 && p[1] == ':':
		return p[:3]
	}
	return p[:i]
}

// machineDenied: machine turned down an agent's request in a session, for command lines (shell)
// or for folder dir: its session gets a card to allow it, unless one waits already. A computer is
// its owner's (kumo, 2026-12-08: 谁叫的给谁): whoever's turn it is, the host's too, the card is
// for its owner alone to see and answer (seesGrant; kumo #1894, 2026-12-06: 弹出给我审批就行). Command
// lines are told at the computer's terminal too (paths it tells by itself).
func (s *Server) machineDenied(ctx context.Context, machine string, shell bool, dir string) bool {
	c := callerAt(ctx)
	name := s.computerName(machine)
	if shell && s.Remote != nil {
		if mc := s.Remote.Find(machine); mc != nil && mc.Has(wire.CapGrant) {
			by := c.Name
			if c.session != "" {
				by = "agent「" + s.agentShown(c.session) + "」"
			}
			nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = mc.Notify(nctx, wire.EventDenied, wire.DeniedEvent{What: "shell", By: by})
			cancel()
		}
	}
	if c.session == "" || (!shell && dir == "") {
		return false
	}
	for _, n := range s.asks.pending().Pending {
		if n.Kind == api.NeedComputerGrant && n.Session == c.session && n.Computer == machine && n.Shell == shell && n.Path == dir {
			return true
		}
	}
	n := s.asks.addNeed(api.Need{Kind: api.NeedComputerGrant, Name: name, Asker: c.Name, Session: c.session, Computer: machine, Shell: shell, Path: dir})
	s.logf("server: %s was turned down at %s (shell %v, %q): need %s", c.Name, name, shell, dir, n.ID)
	return true
}

// computerName is computer id's name, its id if none.
func (s *Server) computerName(id string) string {
	if info, ok := s.gate().Endpoint(id); ok && info.Name != "" {
		return info.Name
	}
	return id
}

// computerOwner is computer id's owner (a login of this node), "" none.
func (s *Server) computerOwner(id string) string {
	if info, ok := s.gate().Endpoint(id); ok && s.isComputer(info) {
		return info.Owner
	}
	return ""
}

// seesGrant: c sees and answers computer_grant need n: its computer's owner in person; for one
// nobody owns, nobody (none is asked: nobody uses it, kumo #4755, #4790).
func (s *Server) seesGrant(c caller, n api.Need) bool {
	owner := s.computerOwner(n.Computer)
	return owner != "" && webPerson(c) && c.Login == owner
}

// errGrantOwner: what a computer turned down is its owner's to allow (seesGrant).
var errGrantOwner = &access.Denied{Reason: "what a computer turned down is allowed by its owner, in person"}

// answersOwn: the need the request names is a computer_grant c sees (seesGrant): its owner
// answers it, a guest too.
func (s *Server) answersOwn(c caller, r *http.Request) bool {
	n, ok := s.asks.peek(r.PathValue("id"))
	return ok && n.Kind == api.NeedComputerGrant && s.seesGrant(c, n)
}

// agentShown is session id's agent as a person reads it (channel.Service.Shown): its name, else
// its model's; its id's start without channels.
func (s *Server) agentShown(id string) string {
	if s.ch != nil {
		return s.ch.Shown(id)
	}
	return id[:min(8, len(id))]
}

// grantNeed allows a computer_grant need: the computer asks the person at its terminal.
func (s *Server) grantNeed(ctx context.Context, n api.Need, by string) error {
	p := wire.GrantParams{By: by}
	if n.Shell {
		on := true
		p.Shell = &on
	}
	if n.Path != "" {
		p.Roots = []string{n.Path}
	}
	_, err := s.grantAt(ctx, n.Computer, p)
	return err
}

// errGrantDeclined: the person at the computer said no, or was not there to say.
var errGrantDeclined = errors.New("not allowed at that computer: declined, or no one answered there")

// grantAt asks machine for p, waiting up to grantWait for the person there.
func (s *Server) grantAt(ctx context.Context, machine string, p wire.GrantParams) (wire.Grant, error) {
	if s.Remote == nil {
		return wire.Grant{}, wire.ErrOffline
	}
	mc := s.Remote.Find(machine)
	if mc == nil {
		return wire.Grant{}, wire.ErrOffline
	}
	ctx, cancel := context.WithTimeout(ctx, grantWait)
	defer cancel()
	g, err := mc.Grant(ctx, p)
	if wire.IsCode(err, wire.CodeDenied) || errors.Is(err, context.DeadlineExceeded) {
		err = errGrantDeclined
	}
	if err == nil {
		s.logf("server: %s: granted shell %v, roots %s", machine, g.Shell, strings.Join(g.Roots, ", "))
	}
	return g, err
}

// postGrant is POST /v1/internal/computers/{id}/grant: a person widens (asked at that computer) or
// narrows what a computer lets this Iridium do (api.ComputerGrant); its answer is the computer as
// listed after.
func (s *Server) postGrant(w http.ResponseWriter, r *http.Request) {
	var req api.ComputerGrant
	if !readJSON(w, r, &req) {
		return
	}
	id, err := s.computerRef(r.PathValue("id"))
	if err == nil && id == "" {
		err = fmt.Errorf("%w: this Iridium's own computer takes no grant", errNoComputer)
	}
	if err != nil {
		s.error(w, err)
		return
	}
	for _, root := range req.Roots {
		if root == "" || !remote.IsAbs(sepOf(root), root) {
			refuse(w, http.StatusUnprocessableEntity, "bad_path", "a whole path there: "+root)
			return
		}
	}
	c := callerOf(r)
	p := wire.GrantParams{Shell: req.Shell, Roots: req.Roots, Only: req.Only, By: c.Name}
	if p.Only && s.Remote != nil {
		p, err = onlyAsAdded(s.Remote.Find(id), p)
	}
	if err == nil {
		_, err = s.grantAt(r.Context(), id, p)
	}
	switch {
	case errors.Is(err, errGrantDeclined):
		refuse(w, http.StatusForbidden, "declined", err.Error())
		return
	case errors.Is(err, remote.ErrNoGrant):
		refuse(w, http.StatusUnprocessableEntity, "no_grant", err.Error())
		return
	case errors.Is(err, wire.ErrOffline):
		refuse(w, http.StatusConflict, "offline", s.offlineText(id))
		return
	case err != nil:
		s.remoteError(w, err)
		return
	}
	m := s.computerOf(id)
	if m == nil {
		s.error(w, fmt.Errorf("%w: %s", errNoComputer, id))
		return
	}
	reply(w, http.StatusOK, m)
}

// onlyAsAdded is p (Only) for executor mc: as it is where it takes Only (wire.CapGrantOnly); to
// an older one, folders added to those it has, if that is what p asks; else remote.ErrNoGrant.
func onlyAsAdded(mc *remote.Machine, p wire.GrantParams) (wire.GrantParams, error) {
	if mc == nil || mc.Has(wire.CapGrantOnly) {
		return p, nil // not connected: grantAt says so
	}
	hi, ok := mc.Hello()
	if !ok || hi == nil || len(hi.Roots) == 0 || len(p.Roots) == 0 {
		return p, remote.ErrNoGrant
	}
	var more []string
	for _, r := range hi.Roots {
		if !slices.Contains(p.Roots, r) {
			return p, remote.ErrNoGrant // narrower
		}
	}
	for _, r := range p.Roots {
		if !slices.Contains(hi.Roots, r) {
			more = append(more, r)
		}
	}
	p.Only, p.Roots = false, more
	return p, nil
}

// sepOf is the separator a whole path p is written with.
func sepOf(p string) string {
	if strings.HasPrefix(p, "/") {
		return "/"
	}
	return `\`
}

// noShellText is what an agent reads when command lines are off at machine (name): a card in its
// session asks a person (asked).
func noShellText(name string, asked bool) string {
	t := fmt.Sprintf("command lines do not run on %s: its owner turned them off", name)
	if asked {
		t += "; a card in this session asks a person to allow them (confirmed at that computer): tell the user, and try again once allowed"
	}
	return t
}
