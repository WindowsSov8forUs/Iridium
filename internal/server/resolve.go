package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Session ids as the caller writes them (docs/api.md "会话 ID"): whole, or a unique start of
// one. ir passes what it is given (ir api); the server takes it here, for the routes under
// /v1/internal/sessions/ and Satori's channel_id alike.

// fullID: an id this long is taken as it is (the page always sends whole ids).
const fullID = 32

// publishedSessions shares the publisher's work, including a publication already
// requested by a completed write. Before the first list, build one for this reader.
func (s *Server) publishedSessions(ctx context.Context) ([]api.Session, error) {
	if s.listPending() || s.Discover != nil && s.Discover.ListPending() {
		return s.m.List(ctx)
	}
	s.m.SettleList()
	if rows := s.m.Listed(); rows != nil {
		return rows, nil
	}
	return s.m.List(ctx)
}

// sessionRows returns read-only rows. For group grants the workspace in each
// row participates in access control; read those assignments with the list.
func (s *Server) sessionRows(ctx context.Context, c caller) ([]api.Session, error) {
	if s.isLinkCaller(c) || c.Web() && len(s.loginAccessOf(c.Login).guilds) != 0 {
		return s.m.List(ctx)
	}
	return s.publishedSessions(ctx)
}

// sessionArg is the session arg names for c: the one whose id it is or starts, else arg as it
// is (the route says it is not there). Two ids starting so: an error.
func (s *Server) sessionArg(ctx context.Context, c caller, arg string) (string, error) {
	if at, local := s.idAtOf(arg, nil); at == idHere && local != arg {
		arg = local
	} else if at == idNode {
		return arg, nil
	}
	if arg == "" || len(arg) >= fullID {
		return arg, nil
	}
	list, err := s.publishedSessions(ctx)
	if err != nil {
		return arg, nil
	}
	var hits []string
	nonGuest := s.nonGuest(c)
	for _, ss := range list {
		if !strings.HasPrefix(ss.ID, arg) {
			continue
		}
		// The prefix comes from the list, visibility from the current channel and group.
		if !nonGuest && !s.seenBy(c, api.Session{ID: ss.ID}) {
			continue
		}
		if ss.ID == arg {
			return arg, nil
		}
		hits = append(hits, ss.ID)
	}
	// A session driven for the calling node has no row here. Include the agent's own
	// session in its prefix matches so that ambiguity is checked as usual.
	if strings.HasPrefix(c.session, arg) && !slices.Contains(hits, c.session) && s.calledAt(c) != "" {
		hits = append(hits, c.session)
	}
	switch len(hits) {
	case 0:
		// An agent naming another of a channel it is in by what calls it (an interrupt; kumo,
		// 2026-11-26: no id to look up first, in a hurry).
		if id := s.peerByNick(c, arg); id != "" {
			return id, nil
		}
		return arg, nil
	case 1:
		return hits[0], nil
	}
	return "", fmt.Errorf("%w: %s is the start of %d sessions' ids; give more of it", session.ErrBadRequest, arg, len(hits))
}

// withSessionArg rewrites /v1/internal/sessions/<arg>/… to the whole id sessionArg gives.
func (s *Server) withSessionArg(r *http.Request) (*http.Request, error) {
	const prefix = "/v1/internal/sessions/"
	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	if !ok {
		return r, nil
	}
	esc, tail, hasTail := strings.Cut(rest, "/")
	arg, err := url.PathUnescape(esc)
	if err != nil {
		return r, nil
	}
	id, err := s.sessionArg(r.Context(), callerOf(r), arg)
	if err != nil || id == arg {
		return r, err
	}
	rawPath := prefix + url.PathEscape(id)
	if hasTail {
		rawPath += "/" + tail
	}
	unesc, err := url.PathUnescape(rawPath)
	if err != nil {
		return r, nil
	}
	r2 := r.Clone(r.Context())
	u := *r.URL
	u.Path = unesc
	if rawPath != unesc {
		u.RawPath = rawPath
	} else {
		u.RawPath = ""
	}
	r2.URL = &u
	return r2, nil
}

// Resolve: satori.Resolver, an id as sessionArg takes it (a row of the list: a session or a
// channel).
func (b satoriBackend) Resolve(ctx context.Context, c satori.Caller, id string) (string, error) {
	return b.s.sessionArg(ctx, b.s.callerAs(c), id)
}

// peerByNick is the session of the agent called nick (an @ before it or not: what calls it in
// a channel: its name there, channel.Member.Shown) in a channel the caller's agent is a member
// of; "" if none is.
func (s *Server) peerByNick(c caller, nick string) string {
	nick = strings.TrimPrefix(nick, "@")
	if c.session == "" || nick == "" {
		return ""
	}
	for _, ch := range s.ch.Of(c.session) {
		ms, _ := s.ch.Named(ch)
		for _, m := range ms {
			if m.Agent() && m.Session != c.session && strings.EqualFold(m.Shown(), nick) {
				return m.Session
			}
		}
	}
	return ""
}

// peers: sessions a and b are agents of one channel.
func (s *Server) peers(a, b string) bool {
	if a == "" || b == "" || a == b {
		return false
	}
	for _, ch := range s.ch.Of(a) {
		if s.ch.In(ch, b) {
			return true
		}
	}
	return false
}
