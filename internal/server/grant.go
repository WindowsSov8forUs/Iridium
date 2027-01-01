package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/fault"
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
	var turn, input string
	if s.route != nil {
		if call, ok := s.route.WorkChannel(c.session); ok && call.Turn != "" {
			if calls, err := s.st.TurnCalls(c.session, call.Turn); err == nil && len(calls) > 0 && calls[0].Channel == call.Channel && calls[0].Ir == call.Ir {
				turn, input = call.Turn, calls[0].Input
			}
		}
	}
	n, created := s.asks.addUnless(func(n api.Need) bool {
		return n.Kind == api.NeedComputerGrant && n.Session == c.session && n.GrantInput == input && n.GrantTurn == turn && n.Computer == machine && n.Shell == shell && n.Path == dir
	}, api.Need{Kind: api.NeedComputerGrant, GrantInput: input, GrantTurn: turn, Name: name, Asker: c.Name, Session: c.session, Computer: machine, Shell: shell, Path: dir})
	if !created {
		return true
	}
	s.logf("server: %s was turned down at %s (shell %v, %q): need %s", c.Name, name, shell, dir, n.ID)
	return true
}

// Recheck the initiator and device after a successful grant. If its device
// disconnected after the grant, keep the continuation until it reconnects.
func (s *Server) mayResumeGrant(id string, b ledger.Back) (ready, waiting bool) {
	o, ok := (relayHost{s}).OriginOfInput(id, b.Input, b.Turn)
	if !ok || !s.isRealInitiator(o) || !s.can(o, b.Computer).Bash {
		return false, false
	}
	if _, exists := s.gate().Endpoint(b.Computer); !exists {
		return false, false
	}
	if s.Remote == nil {
		return false, true
	}
	m := s.Remote.Find(b.Computer)
	if m == nil {
		return false, true
	}
	hi, online := m.Hello()
	if !online {
		return false, true
	}
	if b.GrantShell {
		return hi != nil && hi.ShellOn(), false
	}
	if b.GrantPath != "" {
		ctx, cancel := context.WithTimeout(context.Background(), remoteWait)
		defer cancel()
		_, err := m.Stat(ctx, b.GrantPath)
		return err == nil || wire.IsCode(err, wire.CodeNotFound),
			errors.Is(err, wire.ErrOffline) || errors.Is(err, context.DeadlineExceeded)
	}
	return false, false
}

func (s *Server) cancelTaskApprovals(id, turn, channel string, seq int64) {
	s.asks.cancelGrants(id, func(n api.Need) bool {
		if turn == "" || turn == n.GrantTurn {
			return true
		}
		if seq <= 0 {
			return false
		}
		c, ok := s.st.InputCall(id, n.GrantInput)
		return ok && c.Channel == channel && c.Seq == seq
	})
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
	return owner != "" && webPerson(c) && s.loginHere(c) == owner
}

// agentShown is the agent's name, or its ID prefix before channels load.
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
	g, err := s.grantAt(ctx, n.Computer, p)
	if err == nil && n.Shell && !g.Shell {
		return remote.ErrNoGrant
	}
	return err
}

// errGrantDeclined: the person at the computer said no, or was not there to say.
var errGrantDeclined = fault.New(fault.Declined, "not allowed at that computer: declined, or no one answered there")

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
	if wire.IsCode(err, wire.CodeDenied) {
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
		s.error(w, r, err)
		return
	}
	for _, root := range req.Roots {
		if root == "" || !remote.IsAbs(sepOf(root), root) {
			refuse(w, fault.BadPath, "a whole path there: "+root)
			return
		}
	}
	c := callerOf(r)
	p := wire.GrantParams{Shell: req.Shell, Files: req.Files, CU: req.CU, Roots: req.Roots, Only: req.Only, By: c.Name}
	if p.Files != nil && s.Remote != nil {
		if mc := s.Remote.Find(id); mc != nil {
			if _, online := mc.Hello(); online && !mc.Has(wire.CapGrantFiles) {
				err = remote.ErrNoGrant
			}
		}
	}
	if err == nil && p.Only && s.Remote != nil {
		p, err = onlyAsAdded(s.Remote.Find(id), p)
	}
	if err == nil {
		_, err = s.grantAt(r.Context(), id, p)
	}
	switch {
	case errors.Is(err, errGrantDeclined):
		refuse(w, fault.Declined, err.Error())
		return
	case errors.Is(err, remote.ErrNoGrant):
		refuse(w, fault.NoGrant, err.Error())
		return
	case errors.Is(err, wire.ErrOffline):
		refuse(w, fault.Offline, s.offlineText(id))
		return
	case err != nil:
		s.error(w, r, err)
		return
	}
	m := s.computerOf(id)
	if m == nil {
		s.error(w, r, fmt.Errorf("%w: %s", errNoComputer, id))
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
