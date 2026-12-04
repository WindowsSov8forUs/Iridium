package server

import (
	"cmp"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// A join code (docs/exec.md "接入码"; kumo, 2026-12-04): how a computer comes in as a person's
// own with nobody to allow it. The person's own detail gives a line to run on that computer,
// with a code in it made for that person: POST /v1/internal/computers/code, a person in person
// (a login of ir_web, a guest too, or at the host), never an agent or an app. The computer
// pairs with it (PairRequest.JoinCode): no need is asked, it is that person's computer at once.
// A code is used once, lives JoinCodeTTL, and is kept in memory only.

// JoinCodeTTL is how long a join code may be used; joinCodesMax, how many wait at most.
const (
	JoinCodeTTL  = 10 * time.Minute
	joinCodesMax = 200
)

type joinCodes struct {
	mu    sync.Mutex
	codes map[string]joinCode
}

type joinCode struct {
	owner string // the login of ir_web it was made for; "": at the host (nobody's)
	at    time.Time
}

func newJoinCodes() *joinCodes { return &joinCodes{codes: map[string]joinCode{}} }

// make is a new code for owner.
func (j *joinCodes) make(owner string, now time.Time) (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for c, v := range j.codes {
		if now.Sub(v.at) > JoinCodeTTL {
			delete(j.codes, c)
		}
	}
	if len(j.codes) >= joinCodesMax {
		return "", false
	}
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
	j.codes[code] = joinCode{owner: owner, at: now}
	return code, true
}

// take uses code up: whose it was.
func (j *joinCodes) take(code string, now time.Time) (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	v, ok := j.codes[code]
	if !ok {
		return "", false
	}
	delete(j.codes, code)
	return v.owner, now.Sub(v.at) <= JoinCodeTTL
}

// joinCodeMake is POST /v1/internal/computers/code.
func (s *Server) joinCodeMake(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() || c.byAgent() {
		forbid(w, errors.New("a join code is made by a person, in person: a login of ir_web or at the host"))
		return
	}
	now := time.Now()
	code, ok := s.joins.make(pairerOf(c), now)
	if !ok {
		refuse(w, http.StatusForbidden, "too_many_pending", "too many join codes waiting: try again later")
		return
	}
	reply(w, http.StatusOK, api.JoinCode{Code: code, ExpiresAt: now.Add(JoinCodeTTL).UnixMilli()})
}

// pairByCode pairs computer m at once by its join code (taken out of m), with nobody asked: the
// code's owner's. The same machine joining again is the computer it was (its TOKEN renewed);
// a name another has, a name of its own. The request to ask after, as any pairing's.
func (s *Server) pairByCode(w http.ResponseWriter, m api.PairRequest, source string, now time.Time) {
	code := m.JoinCode
	m.JoinCode = ""
	if m.OS == "" {
		refuse(w, http.StatusUnprocessableEntity, "bad_code", "a join code is a computer's")
		return
	}
	owner, ok := s.joins.take(code, now)
	if !ok {
		refuse(w, http.StatusForbidden, "bad_code", "the join code is used, expired or not one: get a new line from the page")
		return
	}
	nd := api.Need{Kind: api.NeedAppJoin, Name: m.Name, Pair: &m}
	if was, ok := s.sameMachine(owner, m.MachineID); ok {
		a := s.appOf(was)
		nd.Kind, nd.Name, nd.App = api.NeedAppUpdate, was.Name, &a
	} else {
		name, err := s.freeName(m.Name)
		if err != nil {
			s.gateDone(w, err)
			return
		}
		nd.Name, m.Name = name, name
	}
	tok, err := s.pairAllowed(nd, api.NeedAnswer{Allow: true}, owner)
	if err != nil {
		s.gateDone(w, err)
		return
	}
	req := randHex(16)
	ps := s.pairs
	ps.mu.Lock()
	s.prunePairsLocked(now)
	ps.reqs[req] = &pairReq{source: source, at: now, token: tok.Token, login: tok.Login, direct: true}
	ps.mu.Unlock()
	s.logf("server: %s (%s, %s) joined by a code as %s's computer %s", m.Name, m.OS, source, cmp.Or(owner, "nobody"), tok.App.ID)
	reply(w, http.StatusOK, api.Pairing{Request: req})
}

// sameMachine is the computer owner has already that is machine (its hello's machine id), if any.
func (s *Server) sameMachine(owner, machine string) (gate.EndpointInfo, bool) {
	if machine == "" || s.st == nil {
		return gate.EndpointInfo{}, false
	}
	rows, err := s.st.Machines()
	if err != nil {
		return gate.EndpointInfo{}, false
	}
	for _, r := range rows {
		var k keptComputer
		if json.Unmarshal(r.Info, &k) != nil || k.MachineID != machine {
			continue
		}
		if info, ok := s.gate().Endpoint(r.Terminal); ok && s.isComputer(info) && info.Owner == owner {
			return info, true
		}
	}
	return gate.EndpointInfo{}, false
}

// freeName is name, or name with a number after it, as no app is called yet.
func (s *Server) freeName(name string) (string, error) {
	n := name
	for i := 2; ; i++ {
		_, err := s.gate().CheckName(n)
		if err == nil {
			return n, nil
		}
		if !errors.Is(err, gate.ErrNameTaken) || i > 50 {
			return "", err
		}
		base := []rune(name)
		tail := "-" + strconv.Itoa(i)
		if len(base)+len(tail) > gate.MaxNameLen {
			base = base[:gate.MaxNameLen-len(tail)]
		}
		n = string(base) + tail
	}
}
