package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// GitHub (docs/api.md "GitHub", kumo 2026-11-27): a person binds their own GitHub account to their
// login from a panel; an agent's git and gh (the helper and the shim Iridium puts in its
// environment, ir github) then act as the person whose message its turn runs for. The token goes
// only to the agent's ir, never out of the API otherwise, and is masked as the secrets are.

// githubAPI is where a token is checked (a test's server in tests).
var githubAPI = "https://api.github.com"

var (
	errGitHubPanel = &access.Denied{What: "binding a GitHub account", Need: access.NeedPerson, Rule: "a person binds their own"}
	errGitHubAgent = &access.Denied{What: "taking a GitHub token", Rule: "only an agent's git and gh (ir github) take one"}
)

func (s *Server) githubRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/github", s.listGitHub)
	mux.HandleFunc("PUT /v1/internal/github", s.bindGitHub)
	mux.HandleFunc("DELETE /v1/internal/github", s.unbindGitHub)
	mux.HandleFunc("DELETE /v1/internal/github/{member...}", s.unbindGitHub)
	mux.HandleFunc("GET /v1/internal/github/token", s.githubToken)
	mux.HandleFunc("POST /v1/internal/github/device", s.beginGitHubDevice)
	mux.HandleFunc("POST /v1/internal/github/device/{id}", s.pollGitHubDevice)
	mux.HandleFunc("GET /v1/internal/github/pull/{owner}/{repo}/{number}", s.githubPull)
	mux.HandleFunc("GET /v1/internal/link/github", s.peerGitHub)
}

type resolvedGitHub struct {
	api.GitHubBinding
	token string
	node  string
}

// githubMember is the binding a caller's own is kept under: its login's ID; "" for this machine's
// own way in as no one (docs/node.md "本机"), which keeps none. Of a settingsMember, the login here
// bound to it: a page of these settings elsewhere changes one's own here (kumo, 2026-12-22).
func (s *Server) githubMember(c caller) string {
	if c.member {
		b, _ := s.boundOf(c.ID())
		return b.Here
	}
	if c.App == gate.HostID {
		return ""
	}
	return c.ID()
}

// noGitHubMember refuses c, who has no login here to keep a GitHub account by.
func (s *Server) noGitHubMember(w http.ResponseWriter, r *http.Request, c caller) {
	if c.member {
		s.forbid(w, r, &access.Denied{What: "changing a GitHub account here", Need: access.NeedRule, Rule: "a login of this Iridium bound to yours (我的账号, on one's own page)"})
		return
	}
	s.error(w, r, errLoginNeeded)
}

// errPeerNoGitHub: the other Iridium does not tell this one that login's GitHub account.
var errPeerNoGitHub = errors.New("GitHub lookup refused") // internal: no choice asked for then

const peerActTTL = 2 * time.Hour

func (s *Server) recordPeerAct(peer, here string) {
	if s == nil || peer == "" || !ident.IsPerson(here) {
		return
	}
	s.peerActs.Store(peer+"\x00"+here, time.Now().Add(peerActTTL))
}

func (s *Server) forgetPeerActsOfPeer(peers ...string) {
	if s == nil || len(peers) == 0 {
		return
	}
	s.peerActs.Range(func(k, _ any) bool {
		key, ok := k.(string)
		if !ok {
			return true
		}
		p, _, ok := strings.Cut(key, "\x00")
		if ok && p != "" && slices.Contains(peers, p) {
			s.peerActs.Delete(k)
		}
		return true
	})
}

func (s *Server) forgetPeerActsWhere(peer, who string) {
	if s == nil {
		return
	}
	s.peerActs.Range(func(k, _ any) bool {
		key, ok := k.(string)
		if !ok {
			return true
		}
		p, here, ok := strings.Cut(key, "\x00")
		if !ok {
			return true
		}
		if (peer == "" || p == peer) && (who == "" || ident.Matches(who, here)) {
			s.peerActs.Delete(k)
		}
		return true
	})
}

func (s *Server) enforcePeerActs(change accessChange) {
	if s == nil {
		return
	}
	if peer, isLink := strings.CutPrefix(change.machine, "link:"); isLink && peer != "" {
		if change.who != "" {
			s.forgetPeerActsWhere(peer, change.who)
			return
		}
		if s.links == nil {
			s.forgetPeerActsOfPeer(peer)
			return
		}
		lid, linked := s.links.Of(peer)
		if !linked {
			s.forgetPeerActsOfPeer(peer)
			return
		}
		if l, ok := s.links.Get(lid); !ok || !l.On {
			s.forgetPeerActsOfPeer(peer)
			return
		}
		s.peerActs.Range(func(k, _ any) bool {
			key, ok := k.(string)
			if !ok {
				return true
			}
			p, here, ok := strings.Cut(key, "\x00")
			if !ok || p != peer {
				return true
			}
			_, login, isPerson := ident.Login(here)
			if !isPerson || s.readsShared(caller{Identity: s.webWho(login, "")}, peer) != nil {
				s.peerActs.Delete(k)
			}
			return true
		})
		return
	}
	if change.machine != store.Host {
		return
	}
	s.peerActs.Range(func(k, _ any) bool {
		key, ok := k.(string)
		if !ok {
			return true
		}
		peer, here, ok := strings.Cut(key, "\x00")
		if !ok {
			return true
		}
		if change.who != "" && change.who != ident.People(s.self) && !ident.Matches(change.who, here) {
			return true
		}
		_, login, isPerson := ident.Login(here)
		if !isPerson {
			s.peerActs.Delete(k)
			return true
		}
		_, exists := s.gate().Endpoint(login)
		c := caller{Identity: s.webWho(login, "")}
		if !exists || (change.who != "" && !s.hasAll(c)) || s.readsShared(c, peer) != nil {
			s.peerActs.Delete(k)
		}
		return true
	})
}

func (s *Server) sessionHasLiveTurn(sid string) bool {
	if s == nil || sid == "" {
		return false
	}
	s.turns.mu.Lock()
	live := s.turns.turn[sid] != nil
	s.turns.mu.Unlock()
	if live {
		return true
	}
	if _, ok := s.keptOriginOf(originKey(sid)); ok {
		in, known := s.inTurn(sid)
		return in || !known
	}
	return false
}

func (s *Server) peerHasLiveTurnFor(peer, here string) bool {
	if s == nil || peer == "" || !ident.IsPerson(here) {
		return false
	}
	var candidates []string
	seen := map[string]bool{}
	addCandidate := func(sid string) {
		if sid != "" && !seen[sid] {
			seen[sid] = true
			candidates = append(candidates, sid)
		}
	}

	s.mayState.mu.Lock()
	for k, e := range s.mayState.farTurns {
		if k.app != peer || !e.holdersSet {
			continue
		}
		for who := range strings.FieldsSeq(e.holders) {
			if who == here || s.samePerson(who, here) {
				s.mayState.mu.Unlock()
				return true
			}
		}
	}
	for sid, peers := range s.mayState.farSent {
		if _, ok := peers[peer]; ok {
			addCandidate(sid)
		}
	}
	s.mayState.mu.Unlock()

	if s.far != nil {
		s.turns.mu.Lock()
		for sid := range s.turns.turn {
			if s.far.Far(sid) == peer {
				addCandidate(sid)
			}
		}
		s.turns.mu.Unlock()
	}

	for _, sid := range candidates {
		if !s.sessionHasLiveTurn(sid) {
			continue
		}
		hs, allRev := s.holders(caller{agent: true, session: sid})
		if allRev {
			continue
		}
		for _, h := range hs {
			id, _ := s.turnIdentity(h)
			hid := id.ID()
			if hid == here || s.samePerson(hid, here) {
				return true
			}
		}
	}
	return false
}

// notePeerAct records that a local human login sent a write to peer over Link, allowing peer to
// make a single-hop lookup of that login's GitHub binding while serving a turn they joined.
func (s *Server) notePeerAct(peer string, c caller, as serverlink.Login) {
	if s == nil || peer == "" || c.byAgent() {
		return
	}
	var here string
	switch {
	case c.Web():
		here = s.personID(c.Login)
	case c.Host() && as.ID != "" && as.ID != gate.HostID && strings.HasPrefix(as.For, s.self+"/"):
		here = s.personID(as.ID)
	}
	if ident.IsPerson(here) {
		s.recordPeerAct(peer, here)
	}
}

func (s *Server) mayPeerReadGitHub(peer, here string) bool {
	if peer == "" || !ident.IsPerson(here) {
		return false
	}
	if b, ok := s.bindRow(here, peer); ok && b.State == store.BindBound {
		return true
	}
	if s.peerHasLiveTurnFor(peer, here) {
		return true
	}
	key := peer + "\x00" + here
	v, ok := s.peerActs.Load(key)
	if !ok {
		return false
	}
	exp, ok := v.(time.Time)
	if !ok || !time.Now().Before(exp) {
		s.peerActs.Delete(key)
		return false
	}
	return true
}

// lookupGitHubForPeer answers a single-hop GitHub lookup from peer for one local login (never
// recurses to another peer).
func (s *Server) lookupGitHubForPeer(peer, login string, withToken bool) (api.GitHubPeer, bool, int, error) {
	if login == "" || strings.Contains(login, "/") {
		return api.GitHubPeer{}, false, http.StatusBadRequest, errors.New("invalid login")
	}
	here := s.personID(login)
	if !ident.IsPerson(here) {
		return api.GitHubPeer{}, false, http.StatusBadRequest, errors.New("invalid login")
	}
	// Asked to be bound: which account it is, for the one asked to choose; never its token.
	b, asked := s.bindRow(here, peer)
	asked = asked && b.State == store.BindSent && !withToken
	if !asked && !s.mayPeerReadGitHub(peer, here) {
		return api.GitHubPeer{}, false, http.StatusForbidden, &access.Denied{What: "reading GitHub binding for " + login, Need: access.NeedRule, Rule: "peer may only read bindings of logins bound to it or active there"}
	}
	if s.st == nil {
		return api.GitHubPeer{}, false, http.StatusOK, nil
	}
	g, tok, ok, err := s.st.GitHubToken(here)
	if err != nil {
		return api.GitHubPeer{}, false, http.StatusInternalServerError, err
	}
	if !ok {
		return api.GitHubPeer{}, false, http.StatusOK, nil
	}
	if !withToken {
		tok = ""
	}
	return api.GitHubPeer{
		Member: here,
		Name:   cmp.Or(s.terminalName(here), login),
		Login:  g.Login,
		ID:     g.ID,
		Avatar: g.Avatar,
		At:     g.At,
		Token:  tok,
	}, true, http.StatusOK, nil
}

func (s *Server) peerGitHub(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.App)
	if c.byAgent() || c.Host() || c.Web() || c.Login != "" || c.App == "" || c.App == s.self || !ok || !isNode(info) {
		s.forbid(w, r, errLinkToken)
		return
	}
	login := strings.TrimSpace(r.URL.Query().Get("login"))
	withToken := r.URL.Query().Get("token") == "1"
	res, found, status, err := s.lookupGitHubForPeer(c.App, login, withToken)
	if err != nil {
		if status == http.StatusForbidden {
			s.forbid(w, r, err)
			return
		}
		if status == http.StatusBadRequest {
			err = fault.As(fault.BadRequest, err)
		}
		s.error(w, r, err)
		return
	}
	if !found {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	reply(w, http.StatusOK, res)
}

func (s *Server) peerGitHubLookup(ctx context.Context, peer, login string, withToken bool) (api.GitHubPeer, bool, error) {
	if s == nil || ctx == nil || peer == "" || peer == s.self || login == "" || strings.Contains(login, "/") {
		return api.GitHubPeer{}, false, nil
	}
	name := cmp.Or(s.nodeName(peer), peer)
	qctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var lastErr error
	sawOlder := false
	if s.linkc != nil {
		if id, ok := s.linkc.Of(peer); ok && s.linkc.Online(id) {
			tok := "0"
			if withToken {
				tok = "1"
			}
			req, err := http.NewRequestWithContext(qctx, http.MethodGet, "/v1/internal/link/github?login="+url.QueryEscape(login)+"&token="+tok, nil)
			if err == nil {
				resp, err := s.linkc.Send(qctx, id, nil, req)
				if err == nil {
					defer resp.Body.Close()
					switch resp.StatusCode {
					case http.StatusOK:
						var out api.GitHubPeer
						if decErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); decErr == nil && out.Login != "" {
							return out, true, nil
						}
						lastErr = fmt.Errorf("%s returned an invalid GitHub lookup response", name)
					case http.StatusNoContent:
						return api.GitHubPeer{}, false, nil
					case http.StatusNotFound:
						sawOlder = true
					case http.StatusForbidden:
						return api.GitHubPeer{}, false, fmt.Errorf("%w: %s", errPeerNoGitHub, name)
					case http.StatusBadRequest:
						return api.GitHubPeer{}, false, fmt.Errorf("%s rejected the GitHub lookup (HTTP 400)", name)
					default:
						lastErr = fmt.Errorf("%s returned HTTP %d for GitHub lookup", name, resp.StatusCode)
					}
				} else {
					lastErr = fmt.Errorf("%s did not answer GitHub lookup: %v", name, err)
				}
			}
		}
	}
	if s.far != nil {
		if rm := s.far.Remote(peer); rm.Online() {
			out, err := rm.PeerGitHub(qctx, login, withToken)
			if err == nil {
				if out.Login != "" {
					return out, true, nil
				}
				return api.GitHubPeer{}, false, nil
			}
			if errors.Is(err, sessions.ErrOlder) {
				if lastErr != nil {
					return api.GitHubPeer{}, false, lastErr
				}
				return api.GitHubPeer{}, false, nil
			}
			return api.GitHubPeer{}, false, fmt.Errorf("%s did not answer GitHub lookup: %v", name, err)
		}
	}
	if sawOlder && lastErr == nil {
		return api.GitHubPeer{}, false, nil
	}
	if lastErr != nil {
		return api.GitHubPeer{}, false, lastErr
	}
	return api.GitHubPeer{}, false, fmt.Errorf("%s is offline", name)
}

// chosenGitHub is the linked node, and the login there, whose GitHub account was chosen for the
// person here is (the last pair of it with a choice); "" where it is this node's, or none was.
func (s *Server) chosenGitHub(here string) (peer, login string) {
	if here == "" {
		return "", ""
	}
	rows := s.bindRows()
	for i := len(rows) - 1; i >= 0; i-- {
		if b := rows[i]; b.Here == here && b.State == store.BindBound && b.GitHubNode != "" {
			if b.GitHubNode == b.Peer {
				_, login, _ = ident.Login(b.There)
				return b.Peer, login
			}
			return "", ""
		}
	}
	return "", ""
}

func (s *Server) resolveHolderGitHub(ctx context.Context, h gate.Identity, withToken bool) (resolvedGitHub, bool, []string) {
	if s == nil || s.st == nil {
		return resolvedGitHub{}, false, nil
	}
	memberID := h.ID()
	var localID string
	if h.Web() {
		localID = s.personID(h.Login)
	} else if memberID != "" {
		if b, ok := s.boundOf(memberID); ok {
			localID = b.Here
		}
	}
	localName := ""
	if localID != "" {
		localName = s.terminalName(localID)
	}
	ask := func(peer, login string) (resolvedGitHub, bool, error) {
		res, ok, err := s.peerGitHubLookup(ctx, peer, login, withToken)
		if err != nil || !ok {
			return resolvedGitHub{}, false, err
		}
		if !withToken {
			res.Token = ""
		}
		who := ident.PersonOf(peer, login)
		return resolvedGitHub{
			GitHubBinding: api.GitHubBinding{
				Member: who,
				Name:   cmp.Or(localName, s.terminalName(who), res.Name, h.Name, login),
				Login:  res.Login,
				ID:     res.ID,
				Avatar: res.Avatar,
				At:     res.At,
				Node:   cmp.Or(s.nodeName(peer), peer),
			},
			token: res.Token,
			node:  peer,
		}, true, nil
	}
	// The account chosen for its pair, the other node's: that one, even where one is bound here.
	if peer, login := s.chosenGitHub(localID); peer != "" && ctx != nil {
		if out, ok, err := ask(peer, login); err != nil {
			return resolvedGitHub{}, false, []string{err.Error()}
		} else if ok {
			return out, true, nil
		}
	}
	if localID != "" {
		if g, tok, ok, err := s.st.GitHubToken(localID); err == nil && ok {
			if !withToken {
				tok = ""
			}
			return resolvedGitHub{
				GitHubBinding: api.GitHubBinding{
					Member: localID,
					Name:   cmp.Or(s.terminalName(localID), h.Name, localID),
					Login:  g.Login,
					ID:     g.ID,
					Avatar: g.Avatar,
					At:     g.At,
				},
				token: tok,
			}, true, nil
		}
	}
	if ctx == nil {
		return resolvedGitHub{}, false, nil
	}
	type target struct{ peer, login string }
	var targets []target
	seen := map[target]bool{}
	add := func(peer, login string) {
		if peer == "" || peer == s.self || login == "" || strings.Contains(login, "/") || strings.HasPrefix(login, ident.AgentPrefix) {
			return
		}
		t := target{peer, login}
		if !seen[t] {
			seen[t] = true
			targets = append(targets, t)
		}
	}
	if (h.Node || s.isNodeApp(h.App)) && !h.Web() {
		add(h.App, h.Login)
	}
	if localID != "" {
		for _, b := range s.bindRows() {
			if b.State == store.BindBound && b.Here == localID {
				if p, l, ok := ident.Login(b.There); ok {
					add(p, l)
				}
			}
		}
	}
	var errs []string
	for _, t := range targets {
		out, ok, err := ask(t.peer, t.login)
		if err != nil {
			errs = append(errs, err.Error())
		} else if ok {
			return out, true, nil
		}
	}
	return resolvedGitHub{}, false, errs
}

func (s *Server) resolveHoldersGitHub(ctx context.Context, holders []gate.Identity, withToken bool) ([]resolvedGitHub, []string) {
	if s == nil || len(holders) == 0 {
		return nil, nil
	}
	var out []resolvedGitHub
	var errs []string
	seen := map[string]bool{}
	for _, h := range holders {
		key := s.holderKey(h)
		if seen[key] {
			continue
		}
		seen[key] = true
		it, ok, hErrs := s.resolveHolderGitHub(ctx, h, withToken)
		if ok {
			out = append(out, it)
		} else if len(hErrs) > 0 {
			errs = append(errs, hErrs...)
		}
	}
	return out, errs
}

// turnGitHubs resolves the GitHub accounts available to c for session's active turn holders
// (kumo #649, #652): local binding first, then single-hop peer lookup over Link. No session
// resolves c's own login alone ("" for the host itself). errs lists peer lookups that failed
// (offline, timeout, refused, error) for any holder without a resolved binding.
func (s *Server) turnGitHubs(ctx context.Context, c caller, session string, withToken bool) ([]resolvedGitHub, bool, []string) {
	if session == "" {
		if s.githubMember(c) == "" {
			return nil, false, nil
		}
		items, errs := s.resolveHoldersGitHub(ctx, []gate.Identity{c.Identity}, withToken)
		return items, false, errs
	}
	holders, allRev := s.liveTurnHolders(session)
	if allRev {
		return nil, true, nil
	}
	if len(holders) == 0 {
		if o, ok := s.originOf(session); ok && s.isRealInitiator(o) {
			holders = []gate.Identity{o}
		}
	}
	items, errs := s.resolveHoldersGitHub(ctx, holders, withToken)
	return items, false, errs
}

func formatGitHubChoices(items []resolvedGitHub) string {
	if len(items) == 0 {
		return "none"
	}
	names := make([]string, 0, len(items))
	for _, it := range items {
		label := fmt.Sprintf("%s (@%s)", cmp.Or(it.Name, it.Member), it.Login)
		if it.Node != "" {
			label += " [" + it.Node + "]"
		}
		names = append(names, label)
	}
	return strings.Join(names, ", ")
}

func (s *Server) matchGitHub(items []resolvedGitHub, u string) []resolvedGitHub {
	wantLogin := strings.TrimPrefix(u, "@")
	bare := !strings.Contains(u, "/")
	var out []resolvedGitHub
	for _, it := range items {
		_, loginPart, hasSlash := ident.Login(it.Member)
		one := s.oneID(it.Member)
		_, oneLogin, oneSlash := ident.Login(one)
		if strings.EqualFold(u, it.Member) ||
			(one != "" && strings.EqualFold(u, one)) ||
			strings.EqualFold(u, it.Name) ||
			strings.EqualFold(wantLogin, it.Login) ||
			(bare && hasSlash && strings.EqualFold(wantLogin, loginPart)) ||
			(bare && oneSlash && strings.EqualFold(wantLogin, oneLogin)) {
			out = append(out, it)
		}
	}
	return out
}

func (s *Server) listGitHub(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	out := api.GitHubList{Bindings: []api.GitHubBinding{}}
	if c.byAgent() || c.session != "" {
		items, allRev, errs := s.turnGitHubs(r.Context(), c, c.session, false)
		out.Revoked = allRev
		for _, it := range items {
			out.Bindings = append(out.Bindings, it.GitHubBinding)
		}
		if len(errs) > 0 {
			out.Warnings = errs
		}
		if len(items) == 1 && len(errs) == 0 {
			out.Turn = items[0].Member
		} else if len(items) > 1 {
			out.Ambiguous = true
		}
		reply(w, http.StatusOK, out)
		return
	}
	all, err := s.st.GitHubs()
	if err != nil {
		s.error(w, r, err)
		return
	}
	mine := s.githubMember(c)
	out.Mine = mine
	listAll := s.nonGuest(c) || s.panel(c)
	for _, g := range all {
		if !listAll && g.Member != mine {
			continue // a guest: its own alone (guest.go)
		}
		out.Bindings = append(out.Bindings, api.GitHubBinding{Member: g.Member, Name: s.terminalName(g.Member), Login: g.Login, ID: g.ID, Avatar: g.Avatar, At: g.At})
		if mine != "" && g.Member == mine {
			out.Turn = g.Member
		}
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) bindGitHub(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		s.forbid(w, r, errGitHubPanel)
		return
	}
	if s.githubMember(c) == "" {
		s.noGitHubMember(w, r, c)
		return
	}
	var req api.SetGitHub
	if !readJSON(w, r, &req) {
		return
	}
	tok := strings.TrimSpace(req.Token)
	if tok == "" || len(tok) > 4096 {
		refuse(w, fault.BadToken, "no token")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	b, err := s.keepGitHub(ctx, s.githubMember(c), tok)
	if err != nil {
		refuse(w, fault.BadToken, err.Error())
		return
	}
	reply(w, http.StatusOK, b)
}

// unbindGitHub: one's own, in person; another's, one not a guest (docs/access.md "成员").
func (s *Server) unbindGitHub(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		s.forbid(w, r, errGitHubPanel)
		return
	}
	member := r.PathValue("member")
	if member == "" {
		if strings.HasSuffix(r.URL.Path, "/") { // an empty {member...} is not the self route
			http.NotFound(w, r)
			return
		}
		if member = s.githubMember(c); member == "" {
			s.noGitHubMember(w, r, c)
			return
		}
	}
	if member != s.githubMember(c) && !s.panel(c) {
		s.forbid(w, r, &access.Denied{What: "unbinding another's GitHub", Need: access.NeedAdmin})
		return
	}
	if err := s.st.DeleteGitHub(member); err != nil {
		s.error(w, r, err)
		return
	}
	s.reloadSecrets()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// githubToken returns the GitHub token for this turn's active permission holders (kumo #649, #652):
// all holders revoked -> 403; 0 bound -> 204 (machine default); 1 bound -> 200; >=2 bound without
// ?user -> 409 listing candidates. ?user only selects among the current turn's active holders.
func (s *Server) githubToken(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.session == "" && !c.machine() {
		s.forbid(w, r, errGitHubAgent)
		return
	}
	items, allRev, errs := s.turnGitHubs(r.Context(), c, c.session, true)
	if allRev {
		s.forbid(w, r, &access.Denied{What: "using GitHub on this turn", Need: access.NeedRule, Rule: "all permissions on this turn were revoked"})
		return
	}
	if u := strings.TrimSpace(r.URL.Query().Get("user")); u != "" {
		hits := s.matchGitHub(items, u)
		if len(hits) == 1 {
			reply(w, http.StatusOK, api.GitHubToken{Member: hits[0].Member, Login: hits[0].Login, Token: hits[0].token})
			return
		}
		if len(hits) > 1 {
			refuse(w, fault.MultipleGitHub, fmt.Sprintf("multiple GitHub accounts match %q: %s — pick by @login", u, formatGitHubChoices(hits)))
			return
		}
		if len(errs) > 0 {
			refuse(w, fault.GitHubLookupFailed, fmt.Sprintf("cannot resolve GitHub for %q (%s); available: %s", u, strings.Join(errs, "; "), formatGitHubChoices(items)))
			return
		}
		if s.st != nil {
			if all, err := s.st.GitHubs(); err == nil {
				wantLogin := strings.TrimPrefix(u, "@")
				for _, g := range all {
					name := s.terminalName(g.Member)
					if strings.EqualFold(u, g.Member) || strings.EqualFold(u, name) || strings.EqualFold(wantLogin, g.Login) {
						s.forbid(w, r, &access.Denied{
							What: "using GitHub of " + cmp.Or(name, g.Member),
							Need: access.NeedRule,
							Rule: fmt.Sprintf("%s does not hold permission on this turn; available: %s", cmp.Or(name, g.Member), formatGitHubChoices(items)),
						})
						return
					}
				}
			}
		}
		refuse(w, fault.NoGitHub, fmt.Sprintf("no GitHub bound for %q; available: %s", u, formatGitHubChoices(items)))
		return
	}
	if len(errs) > 0 {
		msg := "cannot check GitHub binding: " + strings.Join(errs, "; ")
		if len(items) > 0 {
			msg += fmt.Sprintf(" (available: %s — set IR_GITHUB_USER=<name or @login> to pick one)", formatGitHubChoices(items))
		}
		refuse(w, fault.GitHubLookupFailed, msg)
		return
	}
	switch len(items) {
	case 0:
		w.WriteHeader(http.StatusNoContent)
	case 1:
		reply(w, http.StatusOK, api.GitHubToken{Member: items[0].Member, Login: items[0].Login, Token: items[0].token})
	default:
		refuse(w, fault.MultipleGitHub, fmt.Sprintf("multiple GitHub accounts in this turn: %s — set IR_GITHUB_USER=<name or @login>", formatGitHubChoices(items)))
	}
}

type githubWho struct {
	Login  string `json:"login"`
	ID     int64  `json:"id"`
	Avatar string `json:"avatar_url"`
}

// githubUser is the account tok is of, as GitHub says.
func githubUser(ctx context.Context, tok string) (githubWho, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", githubAPI+"/user", nil)
	if err != nil {
		return githubWho{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return githubWho{}, fmt.Errorf("GitHub not reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return githubWho{}, errors.New("GitHub refused the token")
	}
	if resp.StatusCode != http.StatusOK {
		return githubWho{}, fmt.Errorf("GitHub: %s", resp.Status)
	}
	var who githubWho
	if err := json.NewDecoder(resp.Body).Decode(&who); err != nil || who.Login == "" {
		return githubWho{}, errors.New("GitHub gave no account")
	}
	return who, nil
}

// githubOwner is what a user's or an organisation's name may be on GitHub: letters, digits and
// hyphens, not first; githubRepo, a repository's: letters, digits, ".", "_", "-" (pullName says
// which of those GitHub does not take). Both go into a GitHub path sent with the viewer's token.
var (
	githubOwner = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	githubRepo  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
)

// pullName: owner/repo names a repository GitHub may have: not "." or ".." (a path's own, which
// would climb out of /repos/), not ending ".git" (GitHub takes it off).
func pullName(owner, repo string) bool {
	return githubOwner.MatchString(owner) && githubRepo.MatchString(repo) && repo != "." && repo != ".." && !strings.HasSuffix(strings.ToLower(repo), ".git")
}

// githubPull: a pull request named in a channel (owner/repo#n, its address), for its card on the
// page (kumo, 2026-12-01), read with the caller's own bound account, never another's; none bound:
// 204 (the page shows the number and the link out).
func (s *Server) githubPull(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		s.forbid(w, r, errGitHubPanel)
		return
	}
	owner, repo := r.PathValue("owner"), r.PathValue("repo")
	n, err := strconv.Atoi(r.PathValue("number"))
	if !pullName(owner, repo) || err != nil || n < 1 {
		refuse(w, fault.BadPull, "owner/repo#number")
		return
	}
	_, tok, ok, err := s.st.GitHubToken(s.githubMember(c))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	p, status, err := readPull(ctx, tok, owner, repo, n)
	if err != nil {
		refuse(w, fault.GitHub.At(status), err.Error())
		return
	}
	reply(w, http.StatusOK, p)
}

// readPull is pull request n of owner/repo as GitHub gives it to tok; the status to answer with
// when it does not (404 not there or not seen by that account, 502 GitHub not reached).
func readPull(ctx context.Context, tok, owner, repo string, n int) (api.GitHubPull, int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/repos/%s/%s/pulls/%d", githubAPI, owner, repo, n), nil)
	if err != nil {
		return api.GitHubPull{}, http.StatusInternalServerError, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return api.GitHubPull{}, http.StatusBadGateway, fmt.Errorf("GitHub not reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return api.GitHubPull{}, http.StatusNotFound, errors.New("no such pull request for this GitHub account")
	}
	if resp.StatusCode != http.StatusOK {
		return api.GitHubPull{}, http.StatusBadGateway, fmt.Errorf("GitHub: %s", resp.Status)
	}
	var g struct {
		Title    string               `json:"title"`
		State    string               `json:"state"`
		Draft    bool                 `json:"draft"`
		Merged   bool                 `json:"merged"`
		HTMLURL  string               `json:"html_url"`
		User     githubWho            `json:"user"`
		Head     struct{ Ref string } `json:"head"`
		Base     struct{ Ref string } `json:"base"`
		Add      int                  `json:"additions"`
		Del      int                  `json:"deletions"`
		Files    int                  `json:"changed_files"`
		Comments int                  `json:"comments"`
		Reviews  int                  `json:"review_comments"`
		Created  time.Time            `json:"created_at"`
		Updated  time.Time            `json:"updated_at"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&g); err != nil {
		return api.GitHubPull{}, http.StatusBadGateway, errors.New("GitHub gave no pull request")
	}
	state := g.State
	switch {
	case g.Merged:
		state = "merged"
	case g.State == "open" && g.Draft:
		state = "draft"
	}
	return api.GitHubPull{Owner: owner, Repo: repo, Number: n, Title: g.Title, State: state, Author: g.User.Login, Avatar: g.User.Avatar, Head: g.Head.Ref, Base: g.Base.Ref,
		Additions: g.Add, Deletions: g.Del, Files: g.Files, Comments: g.Comments + g.Reviews, Created: g.Created.UnixMilli(), Updated: g.Updated.UnixMilli(), URL: g.HTMLURL}, 0, nil
}

// UpdateGitHubTokens returns the bound GitHub tokens of this node's approved non-guest logins,
// earliest bound first, for the updater's GitHub API calls. Guest logins are never included.
func (s *Server) UpdateGitHubTokens() []string {
	if s.st == nil {
		return nil
	}
	all, err := s.st.GitHubs()
	if err != nil {
		return nil
	}
	var out []string
	for _, g := range all {
		app, login, ok := s.appLoginOf(g.Member)
		if !ok || app != s.self || login == "" || ident.IsAgent(g.Member) || s.guestLogin(login) {
			continue
		}
		if gt := s.gate(); gt != nil {
			info, ok := gt.Endpoint(login)
			if !ok || info.Kind != gate.KindPanel {
				continue
			}
		}
		if _, tok, ok, err := s.st.GitHubToken(g.Member); ok && err == nil && tok != "" {
			out = append(out, tok)
		}
	}
	return out
}
