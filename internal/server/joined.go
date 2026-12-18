package server

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/computer/join"
)

// This computer as a computer of other Iridiums (docs/exec.md "接到别的 Iridium"; kumo,
// 2026-12-04). A person joins it to one by the line that Iridium's page gives (ir computer
// <address> <code>, run here); the desktop app, by logging in there. Here: what it is joined to
// (GET /v1/internal/joined), taking it out of one (DELETE /v1/internal/joined/{host}), and an
// agent's way to either: it asks (POST, DELETE: 202 and a need, computer_join or computer_leave),
// a person here not a guest allows it, and the join then pairs there by a card with a code, which
// a person there allows too. An agent never runs the line and never holds a join code.

// Joins is this computer's joins to other Iridiums: the settings the runtime follows
// (internal/desktop).
type Joins interface {
	// List: the Iridiums joined; an error when nothing follows the settings here.
	List() ([]api.Joined, error)
	// Join: address joined, pairing there by a card a person there allows.
	Join(address string) (api.Joined, error)
	// Leave: address joined no more.
	Leave(address string) error
}

// ErrNotJoined: this computer is not joined to that Iridium.
var ErrNotJoined = errors.New("not joined to it")

func (s *Server) joinedRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/joined", s.joinedList)
	mux.HandleFunc("POST /v1/internal/joined", s.joinedAdd)
	mux.HandleFunc("DELETE /v1/internal/joined/{host}", s.joinedRemove)
}

// joinsFor is the joins, for one who may manage (the host, a login not a guest, their agents);
// ok false: refused, answered.
func (s *Server) joinsFor(w http.ResponseWriter, r *http.Request, c caller) (Joins, bool) {
	if !s.nonGuest(c) {
		s.forbid(w, r, errNonGuestOnly)
		return nil, false
	}
	if s.Joins == nil {
		refuse(w, http.StatusUnprocessableEntity, "no_runtime", "this Iridium does not join others (it runs alone: ir start)")
		return nil, false
	}
	return s.Joins, true
}

func (s *Server) joinedList(w http.ResponseWriter, r *http.Request) {
	j, ok := s.joinsFor(w, r, callerOf(r))
	if !ok {
		return
	}
	list, err := j.List()
	if err != nil {
		// Nothing follows the settings: nothing is joined, whatever they say.
		list = nil
	}
	if list == nil {
		list = []api.Joined{}
	}
	reply(w, http.StatusOK, list)
}

// joinedAdd is POST /v1/internal/joined {address}: a person in person, at once; an agent, a need.
func (s *Server) joinedAdd(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	j, ok := s.joinsFor(w, r, c)
	if !ok {
		return
	}
	var req api.NewJoined
	if !readJSON(w, r, &req) {
		return
	}
	address, err := joinAddress(req.Address)
	if err != nil {
		refuse(w, http.StatusBadRequest, "bad_address", err.Error())
		return
	}
	if !s.inPerson(c) {
		s.askJoined(w, c, api.NeedComputerJoin, address)
		return
	}
	out, err := j.Join(address)
	if err != nil {
		refuse(w, http.StatusUnprocessableEntity, "not_joined", err.Error())
		return
	}
	s.logf("server: %s joined this computer to %s", c.Name, address)
	s.terminalsChanged()
	reply(w, http.StatusOK, out)
}

// joinedRemove is DELETE /v1/internal/joined/{host}: a person in person, at once; an agent, a need.
func (s *Server) joinedRemove(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	j, ok := s.joinsFor(w, r, c)
	if !ok {
		return
	}
	list, _ := j.List()
	address := ""
	for _, x := range list {
		if strings.EqualFold(x.Host, r.PathValue("host")) {
			address = x.URL
		}
	}
	if address == "" {
		refuse(w, http.StatusUnprocessableEntity, "not_joined", ErrNotJoined.Error())
		return
	}
	if !s.inPerson(c) {
		s.askJoined(w, c, api.NeedComputerLeave, address)
		return
	}
	if err := j.Leave(address); err != nil {
		refuse(w, http.StatusUnprocessableEntity, "not_joined", err.Error())
		return
	}
	s.logf("server: %s took this computer out of %s", c.Name, address)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// askJoined makes agent c's need of kind for address (one waiting for the same is given again).
func (s *Server) askJoined(w http.ResponseWriter, c caller, kind api.NeedKind, address string) {
	for _, n := range s.asks.pending().Pending {
		if n.Kind == kind && n.Name == address && n.Session == c.session {
			reply(w, http.StatusAccepted, api.Pending{Need: n})
			return
		}
	}
	nd := s.asks.addNeed(api.Need{Kind: kind, Name: address, Asker: c.Name, Session: c.session})
	s.logf("server: %s asks a person for %s %s, need %s", c.Name, kind, address, nd.ID)
	reply(w, http.StatusAccepted, api.Pending{Need: nd})
}

// joinedAllowed does what an allowed computer_join or computer_leave need asks.
func (s *Server) joinedAllowed(nd api.Need, c caller) error {
	if s.Joins == nil {
		return errors.New("this Iridium does not join others")
	}
	var err error
	if nd.Kind == api.NeedComputerJoin {
		_, err = s.Joins.Join(nd.Name)
	} else {
		err = s.Joins.Leave(nd.Name)
	}
	if err == nil {
		s.logf("server: %s allowed %s %s for %s", c.Name, nd.Kind, nd.Name, nd.Asker)
		s.terminalsChanged()
	}
	return err
}

// joinAddress is an Iridium's address as typed, whole (join.Address): https://host[:port], http
// for a loopback host; nothing after it.
func joinAddress(s string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	bad := errors.New("an Iridium's address: https://host")
	if s == "" || len(s) > 300 || strings.ContainsAny(s, " \t\r\n?#") {
		return "", bad
	}
	a, err := join.Address(s)
	if err != nil {
		return "", bad
	}
	if u, err := url.Parse(a); err != nil || u.Scheme == "http" && !loopbackHost(u.Hostname()) {
		return "", bad
	}
	if rest := strings.TrimPrefix(strings.ToLower(s), a); rest != "" && strings.Contains(s, "://") {
		return "", bad // a path after it
	}
	return a, nil
}

func loopbackHost(h string) bool {
	ip := net.ParseIP(h)
	return h == "localhost" || ip != nil && ip.IsLoopback()
}
