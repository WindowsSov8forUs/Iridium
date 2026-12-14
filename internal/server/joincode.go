package server

import (
	"cmp"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A join code (docs/exec.md "接入码"; kumo, 2026-12-04): how a computer comes in as a person's
// own with nobody to allow it. The person's own detail gives a line to run on that computer,
// with a code in it made for that person: POST /v1/internal/computers/code, a person in person
// (a login of this node, a guest too, or at the host), never an agent or an app. The computer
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
	owner string // the login of this node it was made for; "": at the host (nobody's)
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

// take uses code up: whose it was (give puts it back).
func (j *joinCodes) take(code string, now time.Time) (joinCode, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	v, ok := j.codes[code]
	if !ok {
		return joinCode{}, false
	}
	delete(j.codes, code)
	return v, now.Sub(v.at) <= JoinCodeTTL
}

// give puts back code, taken for a pairing that made nothing.
func (j *joinCodes) give(code string, v joinCode) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.codes[code] = v
}

// joinCodeMake is POST /v1/internal/computers/code.
func (s *Server) joinCodeMake(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() || c.byAgent() {
		forbid(w, errors.New("a join code is made by a person, in person: a login of this node or at the host"))
		return
	}
	owner := pairerOf(c)
	if owner == "" && c.Host() && s.st != nil {
		if m, err := s.st.AccessList(store.Host); err == nil && m.Master != "" {
			owner = strings.TrimPrefix(m.Master, s.self+"/")
		}
	}
	if owner == "" {
		forbid(w, errors.New("log in as a user first: a personal computer must belong to one user"))
		return
	}
	now := time.Now()
	code, ok := s.joins.make(owner, now)
	if !ok {
		refuse(w, http.StatusForbidden, "too_many_pending", "too many join codes waiting: try again later")
		return
	}
	reply(w, http.StatusOK, api.JoinCode{Code: code, ExpiresAt: now.Add(JoinCodeTTL).UnixMilli()})
}

// pairByCode pairs computer m at once by its join code (taken out of m), with nobody asked: the
// code's owner's, a new app by the name it asked by (pairAsk found it free). The request to ask
// after, as any pairing's.
func (s *Server) pairByCode(w http.ResponseWriter, m api.PairRequest, source string, now time.Time) {
	code := m.JoinCode
	m.JoinCode = ""
	if m.OS == "" {
		refuse(w, http.StatusUnprocessableEntity, "bad_code", "a join code is a computer's")
		return
	}
	jc, ok := s.joins.take(code, now)
	if !ok {
		refuse(w, http.StatusForbidden, "bad_code", "the join code is used, expired or not one: get a new line from the page")
		return
	}
	owner := jc.owner
	tok, err := s.pairAllowed(api.Need{Kind: api.NeedAppJoin, Name: m.Name, Pair: &m}, owner)
	if err != nil {
		// Nothing made (its name taken meanwhile, as likely as not): the code is not spent.
		s.joins.give(code, jc)
		s.nameRefused(w, m.Name, err)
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
