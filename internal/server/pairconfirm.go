package server

import (
	"net/http"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The private code identifies a single confirmation. Only the initiator
// knows the independent polling key that collects the credential.
type linkRequest struct {
	code string
	by   api.PairLogin
	pair api.PairRequest
	back *api.LinkScope
	busy bool
}

func (s *Server) confirmLink(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !webPerson(c) {
		forbid(w, errApprove)
		return
	}
	req := api.ConfirmLink{Code: r.URL.Query().Get("code")}
	submit := r.Method == http.MethodPost
	if submit && !readJSON(w, r, &req) {
		return
	}
	ps := s.pairs
	ps.mu.Lock()
	var q *pairReq
	for _, it := range ps.reqs {
		if it.v2 != nil && it.v2.code == req.Code && !it.v2.busy && !it.taken && time.Since(it.at) < NeedTTL {
			q = it
			break
		}
	}
	if q == nil {
		ps.mu.Unlock()
		refuse(w, 422, "no_such_request", "no active Link confirmation")
		return
	}
	v := q.v2
	if submit {
		v.busy = true
	}
	ps.mu.Unlock()
	if !submit {
		view := api.LinkConfirmation{Name: v.pair.Name, By: v.by, Back: v.back, Admin: s.panel(c), Login: c.Name}
		if view.Admin && (view.Back != nil || v.pair.Back != "") {
			groups, err := s.st.Workspaces()
			if err != nil {
				s.error(w, err)
				return
			}
			for _, g := range groups {
				view.Groups = append(view.Groups, api.LinkGroup{ID: g.ID, Name: g.Name})
			}
			for _, agent := range agents.Describe() {
				view.Agents = append(view.Agents, agent.Agent)
			}
		}
		reply(w, 200, view)
		return
	}
	defer func() { ps.mu.Lock(); v.busy = false; ps.mu.Unlock() }()
	if req.Back != nil && (!s.panel(c) || (v.back == nil && v.pair.Back == "")) {
		forbid(w, errApprove)
		return
	}
	scope := v.back
	if req.Back != nil {
		scope = req.Back
	}
	nd := api.Need{Kind: api.NeedAppJoin, Name: v.pair.Name, Pair: &v.pair}
	back := pairBack{url: v.pair.Back, at: time.Now(), receive: true}
	var logins []api.PairLogin
	if scope != nil {
		back.who = v.by.ID
		if s.panel(c) && !req.Later {
			a := api.NeedAnswer{Offered: scope.Offered, Groups: scope.Groups, All: scope.All}
			l, _, err := s.backOffer(nd, a)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			back.receive = false
			back.all, back.groups, back.offered = l.All, l.Groups, scope.Offered
			for _, o := range l.Offered {
				logins = append(logins, api.PairLogin{ID: o.Login, Name: o.Login})
			}
		} else {
			back.pending = scope
		}
	}
	// Replacing an existing node credential requires connection management.
	if _, exists := s.gate().Endpoint(v.pair.Node); exists && !s.panel(c) {
		forbid(w, errApprove)
		return
	}
	tok, err := s.pairAllowed(nd, c.Login)
	if err != nil {
		s.gateDone(w, err)
		return
	}
	name := s.ownName()
	ps.mu.Lock()
	ps.backs[tok.App.ID] = back
	q.master, q.token, q.name, q.linked, q.back = &api.PairLogin{ID: c.ID(), Name: c.Name}, tok.Token, name, true, logins
	q.v2 = nil
	ps.mu.Unlock()
	reply(w, 200, map[string]bool{"ok": true})
}

func (s *Server) allowReturn(n api.Need, a api.NeedAnswer) error {
	scope, ok, err := s.backOffer(n, a)
	if err != nil {
		return err
	}
	if !ok {
		return serverlink.ErrBad
	}
	if err := s.links.AllowReturn(n.ReturnLink, scope); err != nil {
		return err
	}
	if n.ReturnWho != "" {
		if err := s.st.ChangeAccess("link:"+n.ReturnLink, n.ReturnWho, "", &store.Access{Bash: true}); err != nil {
			return err
		}
	}
	s.publishLinkAccess(n.ReturnLink)
	return nil
}
