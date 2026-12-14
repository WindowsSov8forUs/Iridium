package server

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/connectscript"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/joinscript"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Pairing (draft 二「接入」, decisions 6-11): the one way an app comes in, an executor (ir join)
// or any other (ir pair). POST /v1/internal/pair, past the gate without a login, always taken (kumo,
// 2026-12-02: no switch; the limits below and a person's allowing keep it): a code to show and a request to ask after. A
// person sees an app_join need with the same code. The name is the asker's (kumo, 2026-12-06): one
// an app or login has already is refused at once (409 name_taken), nothing asked, no name made up,
// none taken over; each pairing allowed is a new app. Allowed, the TOKEN waits for the asker's GET
// /v1/internal/pair/{request}, once.

// Pairing limits: pending requests per source (an IP, an IPv6 /64) and in all; the body.
const (
	pairPendingSource = 4
	pairPending       = 20
	pairBody          = 16 << 10
)

type pairs struct {
	mu   sync.Mutex
	reqs map[string]*pairReq // by request
	// backs: by app (another Iridium, allowed): where it is and what this Iridium offers there
	// in turn, till it hands over the TOKEN to link back with (pairBack).
	backs map[string]pairBack
}

// pairBack is what an allowed Iridium is owed a link back by: its address, what is offered there.
type pairBack struct {
	who          string
	receive, all bool
	pending      *api.LinkScope
	url          string
	offered      []api.ServerLinkOffer
	groups       []int64
	at           time.Time
}

type pairReq struct {
	v2     *linkRequest
	master *api.PairLogin
	need   string
	source string
	at     time.Time
	token  string // once allowed, till the app takes it
	login  string // once allowed, the ID of the login it was given
	taken  bool
	direct bool            // paired by a join code (joincode.go): no need was asked, allowed from the first
	back   []api.PairLogin // once allowed, the logins this Iridium offers the asker in turn
	linked bool            // once allowed, this Iridium links back to the asker
	name   string          // once allowed, who allowed it: what this Iridium is called at the asker
}

func newPairs() *pairs { return &pairs{reqs: map[string]*pairReq{}, backs: map[string]pairBack{}} }

// openPath reports whether r is a pairing request, Satori's event stream (its IDENTIFY carries the
// TOKEN), or the app's icons and manifest: the gate lets these through without a login. A browser
// fetches the manifest without cookies, and the login page is what a phone adds to its home screen
// first.
func openPath(r *http.Request) bool {
	switch {
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		(r.URL.Path == "/favicon.svg" || r.URL.Path == "/manifest.webmanifest" || strings.HasPrefix(r.URL.Path, "/icons/") && path.Clean(r.URL.Path) == r.URL.Path):
		return true
	case r.Method == http.MethodPost && r.URL.Path == "/v1/internal/pair":
		return true
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/internal/pair/"):
		return true
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && (joinscript.Path(r.URL.Path) || joinscript.BinaryPath(r.URL.Path) || connectscript.Path(r.URL.Path)):
		return true // the connect/install scripts and release files through here: nothing secret in them
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/v1/internal/face":
		return true // this Iridium's face: the desktop app shows it before logging in (serverface.go)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/events":
		return true // Satori's IDENTIFY carries the TOKEN (package satori checks it)
	}
	return false
}

func (s *Server) pairRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/link/confirm", s.confirmLink)
	mux.HandleFunc("POST /v1/internal/link/confirm", s.confirmLink)
	mux.HandleFunc("POST /v1/internal/pair", s.pairAsk)
	mux.HandleFunc("POST /v1/internal/pair/back", s.pairBack)
	mux.HandleFunc("GET /v1/internal/pair/{request}", s.pairState)
	mux.HandleFunc("POST /v1/internal/computers/code", s.joinCodeMake)
	for _, p := range joinscript.Paths {
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) { joinscript.Serve(w, r, requestOrigin(r)) })
	}
	for _, p := range connectscript.Paths {
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) { connectscript.Serve(w, r, requestOrigin(r)) })
	}
	mux.HandleFunc("GET "+joinscript.BinaryPrefix+"{file}", s.binaries().Serve)
}

// requestOrigin is the address a request came to, as the page there shows it: https when it came
// so, or through a proxy that says so (cloudflared).
func requestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + strings.ToLower(r.Host)
}

// pairAsk takes an app's request to pair: a code to show, and the request to ask after.
func (s *Server) pairAsk(w http.ResponseWriter, r *http.Request) {
	var request struct {
		api.PairRequest
		V      int             `json:"v"`
		By     api.PairLogin   `json:"by"`
		Origin string          `json:"origin"`
		Back   json.RawMessage `json:"back"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, pairBody)
	if !readJSON(w, r, &request) {
		return
	}
	m := request.PairRequest
	var v2 *linkRequest
	switch request.V {
	case 0, 1:
		if request.Back != nil && json.Unmarshal(request.Back, &m.Back) != nil {
			fail(w, 400, "invalid return address")
			return
		}
	case 2:
		node, _, ok := ident.Login(request.By.ID)
		if !ok || m.Type != linkAppType || m.OS != "" || !ident.ValidNode(m.Node) || node != m.Node || node == s.self || m.JoinCode != "" {
			fail(w, 400, "invalid Link initiator")
			return
		}
		v2 = &linkRequest{by: request.By, code: randHex(16)}
		if request.Back != nil && json.Unmarshal(request.Back, &v2.back) != nil {
			fail(w, 400, "invalid return scope")
			return
		}
		m.Back = request.Origin
	default:
		fail(w, 400, "unknown pairing version")
		return
	}
	now := time.Now()
	if m.Login != nil && !validLogin(m.Login.ID) {
		refuse(w, http.StatusUnprocessableEntity, "bad_login", "a login's ID: 1 to 64 characters, no / and no control characters")
		return
	}
	if len(m.Logins) > loginsPending || slices.ContainsFunc(m.Logins, func(l api.PairLogin) bool { return !validLogin(l.ID) }) {
		refuse(w, http.StatusUnprocessableEntity, "bad_login", "logins: at most 20, each ID 1 to 64 characters, no / and no control characters")
		return
	}
	m = cleanPair(m)
	// Another Iridium an app here by its node ID already asks again: that app, renewed once allowed
	// (pairAllowed), its name its own.
	again := false
	if m.Node != "" {
		info, ok := s.gate().Endpoint(m.Node)
		again = ok && isNode(info)
	}
	if !again && !s.pairName(w, m.Name, m.Type) {
		return
	}
	if m.JoinCode != "" {
		s.pairByCode(w, m, s.gate().ClientKey(r), now)
		return
	}
	source := s.gate().ClientKey(r)
	ps := s.pairs
	ps.mu.Lock()
	s.prunePairsLocked(now)
	pending, mine := 0, 0
	for _, q := range ps.reqs {
		if _, ok := s.asks.lookup(q.need, true); ok || q.v2 != nil {
			pending++
			if q.source == source {
				mine++
			}
		}
	}
	if mine >= pairPendingSource || pending >= pairPending {
		ps.mu.Unlock()
		refuse(w, http.StatusForbidden, "too_many_pending", "too many pairing requests waiting: try again later")
		return
	}
	if v2 != nil {
		v2.pair = m
		key := randHex(16)
		ps.reqs[key] = &pairReq{v2: v2, source: source, at: now}
		ps.mu.Unlock()
		reply(w, 200, api.Pairing{Request: key, Code: v2.code, Confirm: requestOrigin(r) + "/_ir/link?code=" + v2.code})
		return
	}
	code := pairCode()
	nd := s.asks.addNeed(api.Need{Kind: api.NeedAppJoin, Name: m.Name, Code: code, Pair: &m, Asker: m.Name})
	req := randHex(16)
	ps.reqs[req] = &pairReq{need: nd.ID, source: source, at: now}
	ps.mu.Unlock()
	s.logf("server: %s (%s, %s) asks to pair, need %s", m.Name, cmp.Or(m.OS, m.Program), source, nd.ID)
	reply(w, http.StatusOK, api.Pairing{Code: code, Request: req})
}

// pairName: name may be a new app's of type typ here (a computer's unique among computers, a
// node's among nodes: gate nameClass). Else the asker is answered at once: taken, 409
// name_taken (it asks again by another name); not one, 422 bad_name, as the gate says.
func (s *Server) pairName(w http.ResponseWriter, name, typ string) bool {
	_, err := s.gate().CheckName(name, typ)
	if err == nil {
		return true
	}
	s.nameRefused(w, name, err)
	return false
}

// nameRefused answers a pairing by name the gate refused with err: taken, 409 name_taken; else
// as the gate's errors are.
func (s *Server) nameRefused(w http.ResponseWriter, name string, err error) {
	if errors.Is(err, gate.ErrNameTaken) {
		reply(w, http.StatusConflict, api.Error{Code: "name_taken", Message: "the name " + strconv.Quote(name) + " is taken here: ask by another", NameError: "taken"})
		return
	}
	s.gateDone(w, err)
}

// pairState is how a pairing request stands; allowed, the TOKEN, given once.
func (s *Server) pairState(w http.ResponseWriter, r *http.Request) {
	ps := s.pairs
	ps.mu.Lock()
	defer ps.mu.Unlock()
	s.prunePairsLocked(time.Now())
	q := ps.reqs[r.PathValue("request")]
	if q == nil || q.taken {
		refuse(w, http.StatusUnprocessableEntity, "no_such_request", "no such pairing request")
		return
	}
	if q.v2 != nil {
		reply(w, 200, api.PairState{Status: "pending"})
		return
	}
	if q.master != nil {
		reply(w, 200, api.PairState{Status: "allowed", Token: q.token, Node: s.self, Name: q.name, Back: q.back, LinkBack: q.linked, Master: q.master})
		q.token, q.taken = "", true
		return
	}
	if q.direct {
		out := api.PairState{Status: "allowed", Token: q.token, Login: q.login}
		q.token, q.taken = "", true
		reply(w, http.StatusOK, out)
		return
	}
	st, ok := s.asks.wait(r.Context(), q.need, 0)
	out := api.PairState{Status: "pending"}
	switch {
	case !ok, st.State == "expired", st.State == "failed":
		out.Status = "expired"
	case st.State == "denied":
		out.Status = "denied"
	case st.State == "allowed" && q.token != "":
		out.Status, out.Token, out.Login, out.Back, out.LinkBack, out.Name = "allowed", q.token, q.login, q.back, q.linked, q.name
		out.Node = s.self
		q.token, q.taken = "", true
	case st.State == "allowed":
		out.Status = "expired"
	}
	reply(w, http.StatusOK, out)
}

// prunePairsLocked forgets requests past their need's life and the answer's keeping.
func (s *Server) prunePairsLocked(now time.Time) {
	for id, q := range s.pairs.reqs {
		if now.Sub(q.at) > NeedTTL+KeepAnswered || q.v2 != nil && !q.v2.busy && now.Sub(q.at) > NeedTTL {
			delete(s.pairs.reqs, id)
		}
	}
	for app, b := range s.pairs.backs {
		if now.Sub(b.at) > NeedTTL {
			delete(s.pairs.backs, app)
		}
	}
}

// backOffer is the link back that answer a to pairing need nd makes: to the asker's address, or
// for one that said none, a link with none, which it dials in on (their connection, docs/link.md
// "连接"; M3), offering what the answer says (nothing: linked all the same, kumo 2026-12-05: two
// Iridiums paired are linked both ways, whatever each offers). None (false) where the asker is no
// Iridium.
func (s *Server) backOffer(nd api.Need, a api.NeedAnswer) (serverlink.Link, bool, error) {
	if nd.Pair == nil || nd.Pair.Type != linkAppType {
		return serverlink.Link{}, false, nil
	}
	l, err := serverlink.CheckBack(serverlink.NewLink{Name: nd.Pair.Name, URL: nd.Pair.Back, Token: "-", Offered: a.Offered, Groups: a.Groups, All: a.All})
	if err == nil {
		err = s.checkOffers(l.Offered)
	}
	if err == nil {
		err = s.checkGroups(l.Groups)
	}
	return l, err == nil, err
}

// pairBacked keeps what an allowed Iridium, app here from now, is owed a link back by, and has
// its request say the logins: it hands over a TOKEN for them (pairBack).
func (s *Server) pairBacked(nd api.Need, a api.NeedAnswer, app, by string) {
	l, ok, _ := s.backOffer(nd, a)
	if !ok {
		return
	}
	b := pairBack{url: l.URL, groups: l.Groups, at: time.Now()}
	var logins []api.PairLogin
	for _, o := range l.Offered {
		b.offered = append(b.offered, api.ServerLinkOffer{Login: o.Login, Agent: o.Agent, Cwd: o.Cwd})
		logins = append(logins, api.PairLogin{ID: o.Login, Name: o.Login})
	}
	ps := s.pairs
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.backs[app] = b
	for _, q := range ps.reqs {
		if q.need == nd.ID {
			q.back, q.linked, q.name = logins, true, by
		}
	}
}

// pairBack: an Iridium allowed here hands over the TOKEN this one links back to it with (POST
// /v1/internal/pair/back {token}, by its own TOKEN here): the link is made, to the address its
// pairing said, offering what the person who allowed it chose. A link there was to it is replaced.
func (s *Server) pairBack(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.App)
	if c.agent || c.Host() || !ok || info.Kind != gate.KindChannel || info.Type != linkAppType {
		forbid(w, errors.New("another Iridium's own TOKEN only"))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ps := s.pairs
	ps.mu.Lock()
	s.prunePairsLocked(time.Now())
	b, owed := ps.backs[info.ID]
	delete(ps.backs, info.ID)
	ps.mu.Unlock()
	if !owed || strings.TrimSpace(req.Token) == "" {
		refuse(w, http.StatusUnprocessableEntity, "no_link_back", "no link back is owed this Iridium (or not any more)")
		return
	}
	l, err := serverlink.CheckBack(serverlink.NewLink{Name: info.Name, URL: b.url, Token: req.Token, Offered: b.offered, Groups: b.groups, All: b.all})
	if err != nil {
		refuse(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	l.App = info.ID
	l.ReceiveOnly = b.receive
	// One to the same address is replaced as it is added (its mirrors kept); one to another
	// address for the same app (that Iridium moved) goes.
	for _, old := range s.links.List() {
		if old.App == info.ID && old.URL != l.URL && !b.receive {
			if transport, ok := s.links.Get(old.ID); ok && transport.ReceiveOnly {
				continue
			}
			if err := s.removeLink(old.ID); err != nil {
				s.error(w, err)
				return
			}
		}
	}
	added, err := s.links.Add(l)
	if err != nil {
		s.error(w, err)
		return
	}
	if !b.receive && b.who != "" {
		if err := s.st.ChangeAccess("link:"+added.ID, b.who, "", &store.Access{Bash: true}); err != nil {
			s.error(w, err)
			return
		}
		s.publishLinkAccess(added.ID)
	}
	if b.pending != nil && !added.On {
		s.asks.addNeed(api.Need{Kind: api.NeedAppJoin, Name: info.Name, Asker: info.Name, ReturnLink: added.ID, ReturnScope: b.pending, ReturnWho: b.who, Pair: &api.PairRequest{Name: info.Name, Node: info.ID, Type: linkAppType, Back: b.url}})
	}
	s.logf("server: linked back to %s (%s) as %d logins", info.Name, l.URL, len(l.Offered))
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// pairToken keeps tok and the login's ID for the request of pairing need nd.
func (s *Server) pairToken(nd, tok, login string) {
	ps := s.pairs
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, q := range ps.reqs {
		if q.need == nd {
			q.token, q.login = tok, login
		}
	}
}

// checkBackOffer checks what an answer offers the asker in turn, before it is taken.
func (s *Server) checkBackOffer(w http.ResponseWriter, nd api.Need, a api.NeedAnswer) bool {
	if _, _, err := s.backOffer(nd, a); err != nil {
		refuse(w, http.StatusBadRequest, "bad_request", err.Error())
		return false
	}
	return true
}

// pairAllowed makes what an allowed pairing need nd gives: a new app by the name it asked by.
// pairer: the login of this node that allowed it ("" the host's ir), a computer's owner from now,
// and another Iridium's.
func (s *Server) pairAllowed(nd api.Need, pairer string) (*api.Token, error) {
	computer := nd.Pair != nil && nd.Pair.OS != ""
	typ := ""
	if nd.Pair != nil {
		typ = nd.Pair.Type
	}
	if computer {
		typ = api.TypeComputer // as cleanPair says: its name is unique among computers
	}
	// Another Iridium that says its node ID is an app here by that ID (docs/node.md "身份"): paired
	// again, the same app, its TOKEN renewed, its logins kept.
	var info gate.EndpointInfo
	var tok string
	var err error
	if typ == linkAppType && nd.Pair.Node != "" {
		info, tok, err = s.gate().CreateAppID(nd.Pair.Node, nd.Name, typ)
	} else {
		info, tok, err = s.gate().CreateApp(nd.Name, typ)
	}
	if err != nil {
		return nil, err
	}
	if (computer || typ == linkAppType) && pairer != "" {
		if info, err = s.gate().SetOwner(info.ID, pairer); err != nil {
			return nil, err
		}
	}
	login, err := s.pairLogin(info.ID, nd)
	if err == nil {
		err = s.pairLogins(info.ID, nd)
	}
	if err != nil {
		return nil, err
	}
	s.terminalsChanged()
	return &api.Token{App: s.appOf(info), Token: tok, Login: login}, nil
}

// pairLogin approves the login pairing need nd asked for, as the person allowed the app with it,
// and says its ID. Its ID is Iridium's, never what the app asked for (kumo, 2026-12-04: the bots
// of two Iridiums were all "bot", and Koishi took them for one): what it asked is its name.
func (s *Server) pairLogin(app string, nd api.Need) (string, error) {
	if nd.Pair == nil || nd.Pair.Login == nil {
		return "", nil
	}
	l := nd.Pair.Login
	name := cmp.Or(l.Name, l.ID)
	id := newLoginID()
	if _, err := s.st.AddApprovedLogin(app, id, name, time.Now()); err != nil {
		return "", err
	}
	s.sat.LoginEvent(app, "login-added", satori.LoginInfo{ID: id, Name: name})
	return id, nil
}

// pairLogins approves the logins pairing need nd offered (another Iridium's, PairRequest.Logins),
// each by the ID it said: one waiting from before is approved, one approved stays as it is.
func (s *Server) pairLogins(app string, nd api.Need) error {
	if nd.Pair == nil {
		return nil
	}
	now := time.Now()
	for _, l := range nd.Pair.Logins {
		if !api.Agent(l.ID).Known() {
			continue // one of before 0.2.114, named apart from its kind (withLogin)
		}
		x, there, err := s.st.Login(app, l.ID)
		if err != nil {
			return err
		}
		switch {
		case there && !x.ApprovedAt.IsZero():
			continue
		case there:
			_, err = s.st.ApproveLogin(app, l.ID, now)
		default:
			_, err = s.st.AddApprovedLogin(app, l.ID, cmp.Or(l.Name, l.ID), now)
		}
		if err != nil {
			return err
		}
		s.sat.LoginEvent(app, "login-added", satori.LoginInfo{ID: l.ID, Name: cmp.Or(l.Name, l.ID)})
	}
	// What another Iridium brings is what it shares here (far.go).
	if info, ok := s.gate().Endpoint(app); ok && info.Type == linkAppType {
		ids := make([]string, 0, len(nd.Pair.Logins))
		for _, l := range nd.Pair.Logins {
			ids = append(ids, l.ID)
		}
		s.shared(app, ids)
	}
	return nil
}

// newLoginID is the ID of a login Iridium makes for an app: random, as this node's are.
func newLoginID() string { return gate.NewID(10) }

// cleanPair keeps what a pairing request says within bounds: its name as given (the gate judges
// it), a known system, short strings, a few agents.
func cleanPair(m api.PairRequest) api.PairRequest {
	switch m.OS {
	case "windows", "darwin", "linux":
	default:
		m.OS = ""
	}
	m.Name = strings.TrimSpace(m.Name)
	// A computer or an app, by what it says (k_glossary "电脑"): one that says its system is a
	// computer, whatever its type says; no other is.
	m.Type = truncRunes(strings.TrimSpace(m.Type), 16)
	if m.OS != "" {
		m.Type = api.TypeComputer
	} else if m.Type == api.TypeComputer {
		m.Type = ""
	}
	m.Arch, m.Program = truncRunes(m.Arch, 16), truncRunes(m.Program, 64)
	m.Home, m.MachineID = truncRunes(strings.TrimSpace(m.Home), 1024), truncRunes(m.MachineID, 128)
	if m.Shell == nil {
		on := m.AgentShell && !m.NoShell // the dsh plugin's two
		m.Shell = &on
	}
	m.JoinCode = truncRunes(strings.TrimSpace(m.JoinCode), 64)
	m.Back = truncRunes(strings.TrimSpace(m.Back), 512)
	if m.OS != "" || m.Type != linkAppType {
		m.Back = ""
	} else if _, err := serverlink.Check(serverlink.NewLink{URL: m.Back, Token: "-"}); err != nil {
		m.Back = "" // no address to link back to
	}
	if m.OS != "" || m.Type != linkAppType || !ident.ValidNode(m.Node) {
		m.Node = "" // another Iridium's alone, written as one is
	}
	m.NoShell, m.AgentShell = false, false
	m.MachineID = "" // no same-machine detection (docs/node.md "名字"): not kept
	// What agents the dsh plugin says it has: not taken, a computer is its files and command lines
	// (kumo, 2026-12-04).
	m.Agents = nil
	if m.Login != nil {
		l := api.PairLogin{ID: m.Login.ID, Name: truncRunes(strings.TrimSpace(m.Login.Name), loginMaxLen)}
		l.Name = cmp.Or(l.Name, l.ID)
		m.Login = &l
	}
	var ls []api.PairLogin
	for _, l := range m.Logins {
		if m.OS == "" && !slices.ContainsFunc(ls, func(x api.PairLogin) bool { return x.ID == l.ID }) {
			ls = append(ls, api.PairLogin{ID: l.ID, Name: cmp.Or(truncRunes(strings.TrimSpace(l.Name), loginMaxLen), l.ID)})
		}
	}
	m.Logins = ls
	return m
}

func truncRunes(s string, n int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// pairCode is four random digits.
func pairCode() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(10000))
	return fmt.Sprintf("%04d", n.Int64())
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// binaries are the release's files as this Iridium passes them on (joinscript.Binaries, the
// script's proxy), each fetched when first asked, kept under its state.
func (s *Server) binaries() *joinscript.Binaries {
	s.binOnce.Do(func() {
		s.bin = &joinscript.Binaries{Dir: filepath.Join(s.cfg.StatePath(), "install")}
	})
	return s.bin
}

// PrefetchBinaries no longer fetches anything ahead (2026-11-22: a computer downloads from GitHub,
// through here only when asked): it drops what the earlier ways kept, the archives of every
// system (state/join) and ir-computer's (state/ir-computer). To be removed once those are gone.
func (s *Server) PrefetchBinaries() {
	for _, d := range []string{"join", "ir-computer"} {
		_ = os.RemoveAll(filepath.Join(s.cfg.StatePath(), d))
	}
}
