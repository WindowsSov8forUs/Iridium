package server

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/joinscript"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Pairing (draft 二「接入」, decisions 6-11): the one way an app comes in, an executor (ir join)
// or any other (ir pair). POST /v1/internal/pair, past the gate without a login, only while the window is
// on (a switch in 应用管理, kept in the config till turned off): a code to show and a request to ask after. A
// person sees an app_join need with the same code, or app_update when an app has the name already
// (no other name is made up: the person updates that one, renames this one, or denies). Allowed,
// the TOKEN waits for the asker's GET /v1/internal/pair/{request}, once.

// Pairing limits: pending requests per source (an IP, an IPv6 /64) and in all; the body.
const (
	pairPendingSource = 4
	pairPending       = 20
	pairBody          = 16 << 10
)

type pairs struct {
	mu   sync.Mutex
	reqs map[string]*pairReq // by request
	open bool                // requests are taken (config.Pairing)
}

type pairReq struct {
	need   string
	source string
	at     time.Time
	token  string // once allowed, till the app takes it
	taken  bool
}

func newPairs() *pairs { return &pairs{reqs: map[string]*pairReq{}} }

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
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && (joinscript.Path(r.URL.Path) || joinscript.BinaryPath(r.URL.Path)):
		return true // the script that installs ir on another computer, and the release's files through here: nothing secret in them
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/v1/internal/face":
		return true // this Iridium's face: the desktop app shows it before logging in (serverface.go)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/events":
		return true // Satori's IDENTIFY carries the TOKEN (package satori checks it)
	}
	return false
}

func (s *Server) pairRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/internal/pair", s.pairAsk)
	mux.HandleFunc("GET /v1/internal/pair/{request}", s.pairState)
	for _, p := range joinscript.Paths {
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) { joinscript.Serve(w, r, requestOrigin(r)) })
	}
	mux.HandleFunc("GET "+joinscript.BinaryPrefix+"{file}", s.binaries().Serve)
	// The switch: whoever may approve (the host's ir, a login of ir_web that may).
	mux.HandleFunc("GET /v1/internal/pairing", s.approver(func(w http.ResponseWriter, r *http.Request) { reply(w, http.StatusOK, s.pairWindow()) }))
	mux.HandleFunc("PUT /v1/internal/pairing", s.approver(s.setPairing))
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

// pairWindow is how the switch stands now.
func (s *Server) pairWindow() api.PairWindow {
	ps := s.pairs
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return api.PairWindow{Open: ps.open}
}

func (s *Server) publishPairing() { s.hub.Set("pairing", s.pairWindow()) }

// SetPairing turns taking pairing requests on or off, kept in the config.
func (s *Server) SetPairing(open bool) (api.PairWindow, error) {
	if err := s.SaveConfig(func(c *config.Config) { c.Pairing = open }); err != nil {
		return s.pairWindow(), err
	}
	s.pairs.mu.Lock()
	s.pairs.open = open
	s.pairs.mu.Unlock()
	s.publishPairing()
	return s.pairWindow(), nil
}

func (s *Server) setPairing(w http.ResponseWriter, r *http.Request) {
	var req api.PairWindow
	if !readJSON(w, r, &req) {
		return
	}
	st, err := s.SetPairing(req.Open)
	if err != nil {
		s.error(w, err)
		return
	}
	s.logf("server: %s turned pairing %s", callerOf(r).Name, map[bool]string{true: "on", false: "off"}[st.Open])
	reply(w, http.StatusOK, st)
}

// pairAsk takes an app's request to pair: a code to show, and the request to ask after.
func (s *Server) pairAsk(w http.ResponseWriter, r *http.Request) {
	var m api.PairRequest
	r.Body = http.MaxBytesReader(w, r.Body, pairBody)
	if !readJSON(w, r, &m) {
		return
	}
	now := time.Now()
	// The window keeps strangers from asking; the host's own socket (ir pair here) asks with it
	// shut. Either way a person allows it.
	if !s.pairWindow().Open && !callerOf(r).socket {
		refuse(w, http.StatusForbidden, "pair_closed", "pairing is off: turn it on in 应用管理 on the host")
		return
	}
	if m.Login != nil && !validLogin(m.Login.ID) {
		refuse(w, http.StatusUnprocessableEntity, "bad_login", "a login's ID: 1 to 64 characters, no / and no control characters")
		return
	}
	m = cleanPair(m)
	if s.Remote != nil && s.Remote.Self != "" && m.MachineID == s.Remote.Self {
		m.Agents = nil // an app on the host: its agents are the host's (decision 22)
		m.OnHost = true
		home, err := os.UserHomeDir()
		m.HostHome = err == nil && m.Home != "" && filepath.Clean(m.Home) == filepath.Clean(home)
	}
	kind := api.NeedAppJoin
	var old *api.App
	if _, err := s.gate().CheckName(m.Name); errors.Is(err, gate.ErrNameTaken) {
		if info, ok := s.gate().Find(m.Name); ok && info.Kind == gate.KindChannel && !info.Host() {
			a := s.appOf(info)
			kind, old = api.NeedAppUpdate, &a
		} else {
			s.gateDone(w, err)
			return
		}
	} else if err != nil {
		s.gateDone(w, err)
		return
	}
	source := s.gate().ClientKey(r)
	ps := s.pairs
	ps.mu.Lock()
	s.prunePairsLocked(now)
	pending, mine := 0, 0
	for _, q := range ps.reqs {
		if _, ok := s.asks.peek(q.need); ok {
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
	code := pairCode()
	nd := s.asks.addNeed(api.Need{Kind: kind, Name: m.Name, Code: code, Pair: &m, Asker: m.Name, App: old})
	req := randHex(16)
	ps.reqs[req] = &pairReq{need: nd.ID, source: source, at: now}
	ps.mu.Unlock()
	s.logf("server: %s (%s, %s) asks to pair (%s), need %s", m.Name, cmp.Or(m.OS, m.Program), source, kind, nd.ID)
	reply(w, http.StatusOK, api.Pairing{Code: code, Request: req})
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
	st, ok := s.asks.wait(r.Context(), q.need, 0)
	out := api.PairState{Status: "pending"}
	switch {
	case !ok, st.State == "expired", st.State == "failed":
		out.Status = "expired"
	case st.State == "denied":
		out.Status = "denied"
	case st.State == "allowed" && q.token != "":
		out.Status, out.Token = "allowed", q.token
		q.token, q.taken = "", true
	case st.State == "allowed":
		out.Status = "expired"
	}
	reply(w, http.StatusOK, out)
}

// prunePairsLocked forgets requests past their need's life and the answer's keeping.
func (s *Server) prunePairsLocked(now time.Time) {
	for id, q := range s.pairs.reqs {
		if now.Sub(q.at) > NeedTTL+KeepAnswered {
			delete(s.pairs.reqs, id)
		}
	}
}

// pairToken keeps tok for the request of pairing need nd.
func (s *Server) pairToken(nd, tok string) {
	ps := s.pairs
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, q := range ps.reqs {
		if q.need == nd {
			q.token = tok
		}
	}
}

// checkPairAnswer checks an answer allowing pairing need nd before it is taken: the name it makes
// an app by is free, the app it updates is there.
func (s *Server) checkPairAnswer(w http.ResponseWriter, nd api.Need, a api.NeedAnswer) bool {
	if nd.Kind == api.NeedAppUpdate && a.Name == "" {
		if _, ok := s.gate().Endpoint(nd.App.ID); !ok {
			refuse(w, http.StatusUnprocessableEntity, "no_such_app", "the app it would update is gone: allow it by another name")
			return false
		}
		return true
	}
	if _, err := s.gate().CheckName(cmp.Or(a.Name, nd.Name)); err != nil {
		s.gateDone(w, err)
		return false
	}
	return true
}

// newAppTrusted: an app a trusted person allows to pair is trusted (kumo, 2026-11-30: as one was
// given all by default before; the pairing card says nothing of it yet). A computer never is.
const newAppTrusted = true

// pairAllowed makes what an allowed pairing need nd gives: a new app by its name (or the one
// the answer gave), or for app_update the app there with a new TOKEN, its old one void, its
// usage and trust as they were. pairer: the login of ir_web that allowed it ("" the host's ir), a
// computer's owner from now. A new app is trusted as newAppTrusted says; a computer is not (its
// TOKEN is its executor's alone, computerOnly).
func (s *Server) pairAllowed(nd api.Need, a api.NeedAnswer, pairer string) (*api.Token, error) {
	computer := nd.Pair != nil && nd.Pair.OS != ""
	if nd.Kind == api.NeedAppUpdate && a.Name == "" {
		info, tok, err := s.gate().RenewToken(nd.App.ID)
		if err != nil {
			return nil, err
		}
		if computer && pairer != "" {
			if info, err = s.gate().SetOwner(info.ID, pairer); err != nil {
				return nil, err
			}
		}
		if s.Remote != nil {
			s.Remote.Drop(info.ID)
		}
		if err := s.pairLogin(info.ID, nd); err != nil {
			return nil, err
		}
		s.terminalsChanged()
		return &api.Token{App: s.appOf(info), Token: tok}, nil
	}
	typ := ""
	if nd.Pair != nil {
		typ = nd.Pair.Type
	}
	info, tok, err := s.gate().CreateApp(cmp.Or(a.Name, nd.Name), typ)
	if err != nil {
		return nil, err
	}
	if computer && pairer != "" {
		if info, err = s.gate().SetOwner(info.ID, pairer); err != nil {
			return nil, err
		}
	}
	if newAppTrusted && !computer {
		if _, err := s.st.SetAppTrusted(info.ID, true); err != nil {
			return nil, err
		}
		s.trustChanged(info.ID)
	}
	if off := cleanAgents(a.AgentsOff); len(off) > 0 {
		if _, err := s.st.SetAgentsOff(info.ID, off); err != nil {
			return nil, err
		}
	}
	if err := s.pairLogin(info.ID, nd); err != nil {
		return nil, err
	}
	s.terminalsChanged()
	return &api.Token{App: s.appOf(info), Token: tok}, nil
}

// pairLogin approves the login pairing need nd asked for, as the person allowed the app with it:
// a new one approved; one the app had already stays as it is (waiting, it waits for its own need).
func (s *Server) pairLogin(app string, nd api.Need) error {
	if nd.Pair == nil || nd.Pair.Login == nil {
		return nil
	}
	l := nd.Pair.Login
	added, err := s.st.AddApprovedLogin(app, l.ID, l.Name, time.Now())
	if err == nil && added {
		s.sat.LoginEvent(app, "login-added", satori.LoginInfo{ID: l.ID, Name: l.Name})
	}
	return err
}

// cleanPair keeps what a pairing request says within bounds: its name as given (the gate judges
// it), a known system, short strings, a few agents; what it wants (from before) dropped.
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
		on := m.AgentShell && !m.NoShell // an older executor's two
		m.Shell = &on
	}
	m.NoShell, m.AgentShell = false, false
	m.OnHost, m.HostHome = false, false // Iridium's to say (pairAsk)
	if len(m.Agents) > 8 {
		m.Agents = m.Agents[:8]
	}
	for i := range m.Agents {
		m.Agents[i].Agent, m.Agents[i].Version = truncRunes(m.Agents[i].Agent, 32), truncRunes(m.Agents[i].Version, 32)
	}
	m.Wants = nil
	if m.Login != nil {
		l := api.PairLogin{ID: m.Login.ID, Name: truncRunes(strings.TrimSpace(m.Login.Name), loginMaxLen)}
		l.Name = cmp.Or(l.Name, l.ID)
		m.Login = &l
	}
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
