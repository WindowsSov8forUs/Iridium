package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The needs queue beyond the applications (docs/api.md "需要"): every session's
// open asks (questions, approvals, plans) for the logins that may use the session. The carried
// state "needs" holds them all; each stream and GET /v1/internal/needs gets what its caller may see
// (needsFor): the applications for a person or the host, as before; an ask for
// whoever may use its session.

// moreNeeds are the needs kept beside the applications: when each ask was first seen.
type moreNeeds struct {
	mu      sync.Mutex
	askSeen map[string]int64 // an ask's card: when it was first seen (ms)
}

// wireNeeds carries the sessions' asks in "needs", published again as asks open and close.
func (s *Server) wireNeeds() {
	s.asks.restoreGrants(s.st, s.logf)
	s.asks.restoreApprovals(s.relay.RestoreApproval)
	s.more = &moreNeeds{askSeen: map[string]int64{}}
	s.asks.more = func() []api.Need {
		return append(append(append(s.askNeeds(), s.bindNeeds()...), s.linkAccessNeeds()...), append(s.linkOfferNeeds(), s.computerNodeNeeds()...)...)
	}
	s.asks.applied = func() ([]api.Need, bool) { return s.connectNeeds(), s.connects.open() }
	s.asks.escalatedAt = s.escAt.Load
	s.ss.Watch(func(n session.Notice) {
		switch n.Kind {
		case session.NoticeAskDone:
			s.clearEscalated(n.Session, n.RequestID)
			s.asks.poke()
		case session.NoticeEnded:
			s.clearEscalatedSession(n.Session)
			s.clearTrackedSessionTurn(n.Session)
			s.asks.poke()
		case session.NoticeTurnEnd, session.NoticeError:
			s.clearTrackedSessionTurn(n.Session)
			s.asks.poke()
		case session.NoticeAsk, session.NoticeStatus:
			s.asks.poke()
		}
	})
	s.asks.poke()
	s.publishBinds()
}

// askNeeds are the sessions' open asks as needs, each by its card's ID.
func (s *Server) askNeeds() []api.Need {
	if s.m == nil {
		return nil
	}
	open := s.m.Asking()
	now := time.Now().UnixMilli()
	s.more.mu.Lock()
	defer s.more.mu.Unlock()
	seen := make(map[string]int64, len(open))
	var out []api.Need
	for _, a := range open {
		for _, ask := range a.Asks {
			c := ask.Card
			at := cmp.Or(s.more.askSeen[c.ID], now)
			seen[c.ID] = at
			origin := a.From
			if o, ok := s.askOriginOf(a.Session.ID, ask.RequestID); ok && s.isRealInitiator(o) {
				switch {
				case o.Host():
					origin = gate.HostID
				case o.Login != "":
					origin = s.loginID(o.App, o.Login)
				case o.App != "":
					origin = o.App
				}
			} else if inits := s.turnInitiators(a.Session.ID); len(inits) > 0 {
				o := inits[0]
				switch {
				case o.Host():
					origin = gate.HostID
				case o.Login != "":
					origin = s.loginID(o.App, o.Login)
				case o.App != "":
					origin = o.App
				}
			}
			out = append(out, api.Need{
				ID: c.ID, Kind: api.NeedAsk, Name: s.askerName(a.Session), Asker: string(a.Session.Agent),
				Session: a.Session.ID, CreatedAt: at, Card: c, Origin: origin,
			})
		}
	}
	s.more.askSeen = seen
	return out
}

// mayUse reports whether c may use session st (answer it, send to it): using's checks.
func (s *Server) mayUse(c caller, st api.Session) bool {
	return c.Host() || s.seenBy(c, st)
}

// Use the same audience for the list, events, status and decisions.
// Session questions and tools go through the session's own answer checks.
func needRefusal(c caller, n api.Need) error {
	if c.byAgent() {
		return &access.Denied{Need: access.NeedPerson, Rule: "open the request in Iridium"}
	}
	switch n.Kind {
	case api.NeedComputerGrant, api.NeedComputerNode:
		return errNotOwner.Doing("handling a computer access request")
	case api.NeedComputerConnect:
		return &access.Denied{Need: access.NeedPerson, Rule: "use the login receiving this computer connection request"}
	case api.NeedSecretSet, api.NeedSecretUse:
		return &access.Denied{Need: access.NeedRule, Rule: "the credential's Master or an Admin of its roster, or for a new one an administrator with Bash, in person"}
	case api.NeedAppMake, api.NeedAppToken, api.NeedComputerJoin, api.NeedComputerLeave:
		return &access.Denied{Need: access.NeedBash, Rule: "ask a qualified administrator to handle this request in person"}
	case api.NeedLinkBind:
		return &access.Denied{Need: access.NeedPerson, Rule: "use the login receiving this binding request"}
	case api.NeedLinkAccess, api.NeedLinkOffer, api.NeedConnect:
		return errApprove
	}
	return errApprove
}

func (s *Server) mayHandleNeed(c caller, n api.Need) bool {
	if c.byAgent() {
		return false
	}
	switch n.Kind {
	case api.NeedComputerGrant:
		return s.seesGrant(c, n)
	case api.NeedComputerConnect:
		return webPerson(c) && n.Login != "" && s.loginHere(c) == n.Login
	case api.NeedComputerNode:
		return s.answersComputerNode(c, n.ID)
	case api.NeedLinkConfirm:
		return c.person() && s.panel(c)
	case api.NeedAppJoin:
		return s.panel(c) || webPerson(c) && computerJoin(n)
	case api.NeedInvite:
		return c.person() && s.panel(c)
	case api.NeedLinkBind:
		return webPerson(c) && n.Bind != nil && c.ID() == n.Bind.Here
	case api.NeedLinkAccess, api.NeedLinkOffer, api.NeedConnect:
		return s.panel(c)
	case api.NeedSecretSet:
		return s.mayAnswerSecretSet(c, n.Name) || s.mayStoreForTask(c, n)
	case api.NeedSecretUse:
		return s.mayAnswerSecretUse(c, n)
	case api.NeedAppMake, api.NeedAppToken, api.NeedComputerJoin, api.NeedComputerLeave:
		return s.bashUser(c)
	case "":
		return s.panel(c) || s.bashUser(c)
	}
	return false
}

func (s *Server) needsFor(c caller, l []api.Need) []api.Need {
	out := make([]api.Need, 0, len(l))
	for _, n := range l {
		switch n.Kind {
		case api.NeedAsk:
			if s.theirsThere(n) {
				continue
			}
			if c.Host() {
				out = append(out, n)
				continue
			}
			if !s.nonGuest(c) {
				// A guest: the questions of turns it started (guest.go).
				if s.mayAnswerAsGuest(c, n.Session, strings.TrimPrefix(n.ID, "ask:"+n.Session+":")) == nil {
					out = append(out, n)
				}
				continue
			}
			if st, err := s.ss.State(n.Session); err == nil && s.mayUse(c, st.Session) {
				out = append(out, n)
			}
		default:
			if s.mayHandleNeed(c, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// theirsThere: ask n is of a session run for another Iridium, raised in a turn that one's person
// woke (linkOrigin): it goes to them there (linkPeer.AskFor), needs no one here (kumo,
// 2026-12-08: never the host's for another's turn).
func (s *Server) theirsThere(n api.Need) bool {
	o, ok := s.askOriginOf(n.Session, strings.TrimPrefix(n.ID, "ask:"+n.Session+":"))
	return ok && s.peerDrives(o.App, n.Session)
}

// streamFilter is an event stream's hub.Filter: "needs" as the caller sees it (needsFor), the
// rest as stateFilter has it.
func (s *Server) streamFilter(c caller) func(key string, v []byte) []byte {
	f := s.stateFilter(c)
	return func(key string, v []byte) []byte {
		if key == "needs" {
			var n api.Needs
			if json.Unmarshal(v, &n) != nil {
				return v
			}
			n.Pending, n.Applied = s.needsFor(c, n.Pending), s.needsFor(c, n.Applied)
			b, _ := json.Marshal(n)
			return b
		}
		if key == "ats" {
			return s.atsFor(c, v) // its own marks alone (ats.go)
		}
		if key == "unread" {
			return s.unreadFor(c, v) // its own alone (unread.go)
		}
		if key == sideKey {
			return s.sideFor(c, v) // its own alone (side.go)
		}
		if key == bindsKey {
			return s.bindsFor(c, v) // the bound pairs, its own ask (binds.go)
		}
		if key == nodeRowsKey {
			return s.nodeRowsFor(c)
		}
		if key == facesKey {
			return s.facesFor(c, v) // the faces of the channels it sees (faces.go)
		}
		if key == packsKey {
			return s.packsFor(c, v) // those it may know of (packs.go)
		}
		if f == nil {
			return v
		}
		return f(key, v)
	}
}

// listNeeds is GET /v1/internal/needs: what waits that the caller sees. Not an agent's ir.
func (s *Server) listNeeds(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.agent {
		s.forbid(w, r, &access.Denied{What: "reading what waits", Need: access.NeedPerson})
		return
	}
	n := s.asks.everything()
	n.Pending, n.Applied = s.needsFor(c, n.Pending), s.needsFor(c, n.Applied)
	reply(w, http.StatusOK, n)
}

// mayAnswerSecretSet: c, a person, may store credential name as asked: one there, who manages it;
// a new one, one not a guest (its Master then).
func (s *Server) mayAnswerSecretSet(c caller, name string) bool {
	if c.byAgent() {
		return false
	}
	_, err := s.st.Secret(name)
	if err == nil {
		_, manage := s.secretRights(c, name)
		return manage
	}
	return errors.Is(err, store.ErrNoSecret) && s.bashUser(c)
}

// The person who started the task can supply a new credential in its
// channel, just as they can store one directly. Replacements use the roster.
func (s *Server) mayStoreForTask(c caller, n api.Need) bool {
	if !webPerson(c) || n.Origin == "" || n.Origin != c.ID() || n.Replace {
		return false
	}
	if _, err := s.st.Secret(n.Name); !errors.Is(err, store.ErrNoSecret) {
		return false
	}
	call, ok := s.st.InputCall(n.Session, n.GrantInput)
	return ok && call.Ir == "" && s.inChannel(c, call.Channel) == nil
}

// mayAnswerSecretUse: c, a person, may allow secret-use need n: for each credential, who manages
// it; one not a guest on its roster too when the turn's login (n.Origin) is on it.
func (s *Server) mayAnswerSecretUse(c caller, n api.Need) bool {
	if c.byAgent() {
		return false
	}
	for _, name := range n.Secrets {
		use, manage := s.secretRights(c, name)
		if !manage && !(use && s.bashUser(c) && s.originUses(n.Origin, name)) {
			return false
		}
	}
	return true
}

// originUses: the turn's login origin (an ID) is on credential name's roster.
func (s *Server) originUses(origin, name string) bool {
	if origin == gate.HostID {
		return true
	}
	app, login, ok := ident.Login(origin)
	return ok && s.can(s.identity(app, login, ""), store.SecretMachine(name)).Bash
}
