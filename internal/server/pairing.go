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
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/joinscript"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Pairing (docs/api.md "配对"): the one way an app comes in, a computer (Lite Bash)
// or any other (ir bot). POST /v1/internal/pair, past the gate without a login, always taken (kumo,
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

// pairBack is what an allowed Iridium is owed a link back by: its address and pending state.
type pairBack struct {
	who     string
	name    string // who's
	member  bool   // who gets Member here
	receive bool
	pending *api.LinkScope
	url     string
	at      time.Time
}

type pairReq struct {
	v2     *linkRequest
	master *api.PairLogin
	need   string
	source string
	at     time.Time
	token  string         // once allowed, till the app takes it
	bot    *api.PairState // once allowed, a program's: the Bot it connects as, where, its channel
	taken  bool
	direct bool            // paired by a join code (joincode.go): no need was asked, allowed from the first
	back   []api.PairLogin // once allowed, the logins this Iridium offers the asker in turn
	linked bool            // once allowed, this Iridium links back to the asker
	name   string          // once allowed, what this Iridium is called at the asker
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
			refuse(w, fault.BadRequest, "invalid return address")
			return
		}
	case 2:
		node, _, ok := ident.Login(request.By.ID)
		if !ok || m.Type != linkAppType || m.OS != "" || !ident.ValidNode(m.Node) || node != m.Node || node == s.self || m.JoinCode != "" {
			refuse(w, fault.BadRequest, "invalid Link initiator")
			return
		}
		v2 = &linkRequest{by: request.By, code: randHex(16)}
		if request.Back != nil && json.Unmarshal(request.Back, &v2.back) != nil {
			refuse(w, fault.BadRequest, "invalid return scope")
			return
		}
		m.Back = request.Origin
	default:
		refuse(w, fault.BadRequest, "unknown pairing version")
		return
	}
	now := time.Now()
	if len(m.Logins) > 20 || slices.ContainsFunc(m.Logins, func(l api.PairLogin) bool { return !validLogin(l.ID) }) {
		refuse(w, fault.BadLogin, "logins: at most 20, each ID 1 to 64 characters, no / and no control characters")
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
	program := forBot(m)
	if c := callerOf(r); program && (s.panel(c) || !m.Make && s.ownBot(c, m.Name)) {
		s.pairHere(w, r, c, m, now)
		return
	}
	if program {
		// Its name is its own, to know it by on the card: the Bot it connects as has another.
		if _, err := gate.NormalizeName(m.Name); err != nil {
			s.nameRefused(w, r, m.Name, err)
			return
		}
	} else if !again && !s.pairName(w, r, m.Name, m.Type) {
		return
	}
	if m.JoinCode != "" {
		s.pairByCode(w, r, m, s.gate().ClientKey(r), now)
		return
	}
	source := s.gate().ClientKey(r)
	ps := s.pairs
	ps.mu.Lock()
	s.prunePairsLocked(now)
	pending, mine := 0, 0
	var supersede []string
	var supersedeNeeds []string
	for id, q := range ps.reqs {
		nd, ok := s.asks.lookup(q.need, true)
		if !ok && q.v2 == nil {
			continue
		}
		var pName, pType, pNode string
		if q.v2 != nil {
			pName, pType, pNode = q.v2.pair.Name, q.v2.pair.Type, q.v2.pair.Node
		} else if nd.Pair != nil {
			pName, pType, pNode = nd.Pair.Name, nd.Pair.Type, nd.Pair.Node
		} else {
			pName = nd.Name
		}
		same := pName != "" && pairNameClass(pType) == pairNameClass(m.Type) && gate.NameKey(pName) == gate.NameKey(m.Name)
		// The same node, or program, retrying before confirmation: replace its earlier waiting request
		// so the inbox never accumulates duplicates of it.
		if m.Node != "" && pNode == m.Node && (q.v2 == nil || !q.v2.busy) || program && same && q.source == source {
			supersede = append(supersede, id)
			supersedeNeeds = append(supersedeNeeds, q.need)
			continue
		}
		// Another requester already waiting for the same name in the same class: refuse now rather
		// than letting two conflicting cards into the inbox to fail at confirmation time.
		if !again && !program && same {
			ps.mu.Unlock()
			s.nameRefused(w, r, m.Name, gate.ErrNameTaken)
			return
		}
		pending++
		if q.source == source {
			mine++
		}
	}
	if mine >= pairPendingSource || pending >= pairPending {
		ps.mu.Unlock()
		refuse(w, fault.TooManyPending, "too many pairing requests waiting: try again later")
		return
	}
	for _, id := range supersede {
		delete(ps.reqs, id)
	}
	for _, nid := range supersedeNeeds {
		s.asks.take(nid)
	}
	if v2 != nil {
		v2.pair = m
		key := randHex(16)
		// Neither the private confirmation code nor the polling key belongs in the inbox.
		nd := s.asks.addNeed(api.Need{Kind: api.NeedLinkConfirm, Name: m.Name, Asker: v2.by.ID,
			Pair: &api.PairRequest{Name: m.Name, Type: m.Type, Node: m.Node, Back: m.Back, Login: &api.PairLogin{ID: v2.by.ID, Name: v2.by.Name}}, ReturnScope: v2.back})
		ps.reqs[key] = &pairReq{v2: v2, need: nd.ID, source: source, at: now}
		ps.mu.Unlock()
		reply(w, 200, api.Pairing{Request: key, Code: v2.code, Confirm: requestOrigin(r) + "/_ir/link?code=" + v2.code})
		return
	}
	code := pairCode()
	nd := s.asks.addNeed(api.Need{Kind: api.NeedAppJoin, Name: m.Name, Code: code, Pair: &m, Asker: m.Name, Session: callerOf(r).session})
	req := randHex(16)
	ps.reqs[req] = &pairReq{need: nd.ID, source: source, at: now}
	ps.mu.Unlock()
	s.logf("server: %s (%s, %s) asks to pair, need %s", m.Name, cmp.Or(m.OS, m.Program), source, nd.ID)
	reply(w, http.StatusOK, api.Pairing{Code: code, Request: req})
}

// pairHere connects program m at once as the Bot it names, or one made by that name: c may itself
// (who manages, a Bot's creator; an agent in a turn of theirs), so nobody is asked. The TOKEN goes
// to the request's asker alone, as any pairing's.
func (s *Server) pairHere(w http.ResponseWriter, r *http.Request, c caller, m api.PairRequest, now time.Time) {
	a := api.NeedAnswer{Allow: true, Bot: m.Name}
	if m.Channel != "" {
		a.Channels = []string{m.Channel}
	}
	if m.Make {
		a.Bot, a.Make = "", m.Name
	}
	err := s.checkBotAnswer(c, a)
	var st *api.PairState
	if err == nil {
		st, err = s.botPaired(c, cmp.Or(m.Program, m.Type, m.Name), a)
	}
	if err != nil {
		s.appNameDone(w, r, err)
		return
	}
	req := randHex(16)
	ps := s.pairs
	ps.mu.Lock()
	s.prunePairsLocked(now)
	ps.reqs[req] = &pairReq{at: now, token: st.Token, bot: st, direct: true}
	ps.mu.Unlock()
	reply(w, http.StatusOK, api.Pairing{Request: req})
}

// forBot: m is a program's (ir bot, Koishi and the like), which connects as a Bot of this node: no
// computer, no Iridium.
func forBot(m api.PairRequest) bool { return m.Type != api.TypeComputer && m.Type != linkAppType }

// pairNameClass mirrors gate.nameClass for pending pairing requests: computers unique among
// computers, nodes among nodes; programs apart.
func pairNameClass(typ string) string {
	if typ == api.TypeComputer || typ == linkAppType {
		return typ
	}
	return ""
}

// pairName: name may be a new app's of type typ here (a computer's unique among computers, a
// node's among nodes: gate nameClass). Else the asker is answered at once: taken, 409
// name_taken (it asks again by another name); not one, 422 bad_name, as the gate says.
func (s *Server) pairName(w http.ResponseWriter, r *http.Request, name, typ string) bool {
	_, err := s.gate().CheckName(name, typ)
	if err == nil {
		return true
	}
	s.nameRefused(w, r, name, err)
	return false
}

// nameRefused answers a pairing by name the gate refused with err: taken, 409 name_taken; else
// as the gate's errors are.
func (s *Server) nameRefused(w http.ResponseWriter, r *http.Request, name string, err error) {
	if errors.Is(err, gate.ErrNameTaken) {
		reply(w, http.StatusConflict, api.Error{Code: fault.NameTaken.Code, Message: "the name " + strconv.Quote(name) + " is taken here: ask by another", NameError: "taken"})
		return
	}
	s.gateDone(w, r, err)
}

// pairState is how a pairing request stands; allowed, the TOKEN, given once.
func (s *Server) pairState(w http.ResponseWriter, r *http.Request) {
	ps := s.pairs
	ps.mu.Lock()
	defer ps.mu.Unlock()
	s.prunePairsLocked(time.Now())
	q := ps.reqs[r.PathValue("request")]
	if q == nil || q.taken {
		refuse(w, fault.NoSuchRequest, "no such pairing request")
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
		out := api.PairState{Status: "allowed", Token: q.token}
		if q.bot != nil {
			out = *q.bot
		}
		q.token, q.bot, q.taken = "", nil, true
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
	case st.State == "allowed" && q.bot != nil:
		out = *q.bot
		q.token, q.bot, q.taken = "", nil, true
	case st.State == "allowed" && q.token != "":
		out.Status, out.Token, out.Back, out.LinkBack, out.Name = "allowed", q.token, q.back, q.linked, q.name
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
// "连接"; M3). None (false) where the asker is no Iridium.
func (s *Server) backOffer(nd api.Need, _ api.NeedAnswer) (serverlink.Link, bool, error) {
	if nd.Pair == nil || nd.Pair.Type != linkAppType {
		return serverlink.Link{}, false, nil
	}
	l, err := serverlink.CheckBack(serverlink.NewLink{Name: nd.Pair.Name, URL: nd.Pair.Back, Token: "-"})
	return l, err == nil, err
}

// pairBacked keeps what an allowed Iridium, app here from now, is owed a link back by, and has
// its request say the installed agent logins: it hands over a TOKEN for them (pairBack).
func (s *Server) pairBacked(nd api.Need, a api.NeedAnswer, app, by string) {
	l, ok, _ := s.backOffer(nd, a)
	if !ok {
		return
	}
	b := pairBack{url: l.URL, receive: l.URL == "" && !a.Back && !a.All, at: time.Now()}
	var logins []api.PairLogin
	if !b.receive {
		for _, o := range s.installedOffers() {
			logins = append(logins, api.PairLogin{ID: o.Login, Name: o.Login})
		}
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
		s.forbid(w, r, errLinkToken)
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
		refuse(w, fault.NoLinkBack, "no link back is owed this Iridium (or not any more)")
		return
	}
	l, err := serverlink.CheckBack(serverlink.NewLink{Name: info.Name, URL: b.url, Token: req.Token})
	if err != nil {
		refuse(w, fault.BadRequest, err.Error())
		return
	}
	l.App = info.ID
	l.ReceiveOnly = b.receive
	added, err := s.links.Add(l)
	if err != nil {
		s.error(w, r, err)
		return
	}
	if b.member && !b.receive && b.who != "" {
		if err := s.giveLinkMember(added.ID, b.who); err != nil {
			s.error(w, r, err)
			return
		}
		s.publishLinkAccess(added.ID)
	}
	if b.pending != nil && !added.On {
		s.asks.addNeed(api.Need{Kind: api.NeedAppJoin, Name: info.Name, Asker: info.Name, ReturnLink: added.ID, ReturnScope: b.pending, ReturnWho: b.who, Pair: &api.PairRequest{Name: info.Name, Node: info.ID, Type: linkAppType, Back: b.url, Login: &api.PairLogin{ID: b.who, Name: b.name}}})
	}
	s.logf("server: linked back to %s (%s) as %d logins", info.Name, l.URL, len(l.Offered))
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// pairToken keeps tok for the request of pairing need nd; a program's with its Bot (bot, else nil).
func (s *Server) pairToken(nd, tok string, bot *api.PairState) {
	ps := s.pairs
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, q := range ps.reqs {
		if q.need == nd {
			q.token, q.bot = tok, bot
		}
	}
}

// checkBackOffer checks what an answer offers the asker in turn, before it is taken.
func (s *Server) checkBackOffer(w http.ResponseWriter, nd api.Need, a api.NeedAnswer) bool {
	if _, _, err := s.backOffer(nd, a); err != nil {
		refuse(w, fault.BadRequest, err.Error())
		return false
	}
	return true
}

// botToPair is the Bot answer a gives a program: one of this node that no program has connected to
// yet.
func (s *Server) botToPair(a api.NeedAnswer) (gate.EndpointInfo, error) {
	info, ok := s.appRef(a.Bot)
	switch {
	case a.Bot == "":
		return info, fault.New(fault.NoSuchApp, "say which Bot it connects as")
	case !ok || !isBot(info):
		return info, fault.New(fault.NoSuchApp, "no such Bot: "+a.Bot)
	case info.Token && !info.LastSeenAt.IsZero():
		return info, fault.New(fault.BotConnected, info.Name+" has a program connected already: disconnect it first (ir bot disconnect), or name another Bot")
	}
	return info, nil
}

// checkBotAnswer checks what answer a, c's, gives a program before any of it is done: its Bot, or
// a new one's name, and the channels that Bot joins, each one c may change the people of.
func (s *Server) checkBotAnswer(c caller, a api.NeedAnswer) error {
	var err error
	if a.Make != "" {
		_, err = s.gate().CheckBotName(a.Make)
	} else {
		_, err = s.botToPair(a)
	}
	for _, ch := range a.Channels {
		if err == nil {
			_, err = s.peopleOwnChannel(c, ch)
		}
	}
	return err
}

// peopleOwnChannel is the channel ref names whose people c may change.
func (s *Server) peopleOwnChannel(c caller, ref string) (string, error) {
	ch, _, err := s.seeingChannel(c, ref)
	if errors.Is(err, session.ErrNotFound) {
		return "", fault.New(fault.NoSuchChannel, "no such channel: "+ref+" (its ID, or the start of it)")
	}
	if err == nil {
		err = s.inChannel(c, ch)
	}
	return ch, err
}

// botPaired connects program as the Bot answer a, c's, gives it (checkBotAnswer), one made now c's
// own; the Bot joins a's channels.
func (s *Server) botPaired(c caller, program string, a api.NeedAnswer) (*api.PairState, error) {
	info, tok, err := s.botGiven(c, a)
	if err != nil {
		return nil, err
	}
	s.logf("server: %s connected %s as the Bot %s", c.Name, program, info.Name)
	s.terminalsChanged()
	st := &api.PairState{Status: "allowed", Token: tok, Login: s.personID(info.ID), Name: info.Name, Endpoint: s.satoriEndpoint()}
	for _, ref := range a.Channels {
		ch, err := s.peopleOwnChannel(c, ref)
		if err == nil && !s.botIn(ch, st.Login) {
			err = s.changePeople(c, ch, append(slices.Clone(s.ch.People(ch)), st.Login))
		}
		if err != nil {
			// Connected all the same: the asker is told the channels it is in.
			s.logf("server: the Bot %s joining channel %s: %v", info.Name, ref, err)
		}
	}
	for _, ch := range s.botJoinedChannels(c, info.ID) {
		st.Channels = append(st.Channels, api.BotChannel{ID: ch.ID, Name: ch.Name})
	}
	return st, nil
}

// botGiven is the Bot answer a gives, or makes, and its new TOKEN.
func (s *Server) botGiven(c caller, a api.NeedAnswer) (gate.EndpointInfo, string, error) {
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	var bot gate.EndpointInfo
	var err error
	if a.Make != "" {
		bot, err = s.gate().CreateBot(a.Make, s.appOwnerLogin(c))
	} else {
		bot, err = s.botToPair(a)
	}
	if err != nil {
		return gate.EndpointInfo{}, "", err
	}
	return s.newToken(c, bot.ID)
}

// paired is what a pairing allowed gives the app alone: its TOKEN.
type paired struct {
	app   gate.EndpointInfo
	token string
}

// pairAllowed makes what an allowed pairing need nd, no program's (botPaired), gives: a new app by
// the name it asked by. pairer: the login of this node that allowed it ("" the host's ir), a
// computer's owner from now, and another Iridium's.
func (s *Server) pairAllowed(nd api.Need, pairer string) (paired, error) {
	typ := nd.Pair.Type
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
	if err == nil && pairer != "" {
		info, err = s.gate().SetOwner(info.ID, pairer)
	}
	if err == nil {
		err = s.pairLogins(info.ID, nd)
	}
	if err != nil {
		return paired{}, err
	}
	s.terminalsChanged()
	return paired{info, tok}, nil
}

// pairLogins approves the logins pairing need nd offered (another Iridium's, PairRequest.Logins),
// each by the ID it said; one there stays as it is.
func (s *Server) pairLogins(app string, nd api.Need) error {
	if nd.Pair == nil {
		return nil
	}
	now := time.Now()
	for _, l := range nd.Pair.Logins {
		if !api.Agent(l.ID).Known() {
			continue // one of before 0.2.114, named apart from its kind (withLogin)
		}
		added, err := s.st.AddApprovedLogin(app, l.ID, cmp.Or(l.Name, l.ID), now)
		if err != nil {
			return err
		}
		if !added {
			continue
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

// cleanPair keeps what a pairing request says within bounds: its name as given (the gate judges
// it), a known system, short strings, a few agents.
func cleanPair(m api.PairRequest) api.PairRequest {
	switch m.OS {
	case "windows", "darwin", "linux":
	default:
		m.OS = ""
	}
	m.Name = strings.TrimSpace(m.Name)
	// A computer or an app, by what it says (docs/node.md "四样东西"): one that says its system is a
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
	m.Login = nil // not taken: a program connects as the Bot a person chooses
	m.Channel = truncRunes(strings.TrimSpace(m.Channel), 128)
	if !forBot(m) {
		m.Make, m.Channel = false, ""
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
