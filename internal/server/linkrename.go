package server

import (
	"fmt"

	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// Another Iridium paired before 0.2.126 is an app here by an ID of its own; the first time the
// two connect, it is renamed to that Iridium's node ID (docs/node.md "身份"): each side's hello
// on the sessions connection says its node ID (sessions.Hello.Node), and the side told it renames
// its app of the other where it is not that ID yet. Each side does so, by whichever of the two
// sessions connections (the one it dialed, the one it serves) says it first.

// errNodeTaken: the node ID another Iridium says is another app's here: not renamed, the link
// refused.
var errNodeTaken = fault.New(fault.NameTaken, "its node ID is another app's here")

// peerNode takes node, the node ID another Iridium says in its hello, of app, its app here ("":
// none): that app renamed to it where it is not yet (renameApp: sessions.ErrRenamed, the
// connection made again by it); refused where it is no node ID, or another app's.
func (s *Server) peerNode(app, node string) error {
	if app == "" || app == node {
		return nil
	}
	if !ident.ValidNode(node) {
		return fmt.Errorf("%w (%q is no node ID)", sessions.ErrPeerOld, node)
	}
	return s.renameApp(app, node)
}

// renameApp makes app old, another Iridium linked here, the app next (its node ID) as a whole:
// every record of it (store.RenameApp), the gate's, the links' (links.json's app), and what is
// kept of it in memory thrown away to be read anew (forgetApp); its links dropped meanwhile and
// dialed again. sessions.ErrRenamed once done, or done already by its other connection; an
// error, not renamed: next is another app's here.
func (s *Server) renameApp(old, next string) error {
	s.renameMu.Lock()
	defer s.renameMu.Unlock()
	g := s.gate()
	_, had := g.Endpoint(old)
	info, taken := g.Endpoint(next)
	switch {
	case !had && taken && isNode(info):
		return sessions.ErrRenamed // by its other connection, just now
	case taken:
		s.logf("server: app %s says its node ID is %s, another app's here: not renamed, not linked", old, next)
		return fmt.Errorf("%w: %s", errNodeTaken, next)
	}
	if s.links != nil {
		s.links.Stop(old)
	}
	s.remotes.flush(old)
	rows, err := s.st.RenameApp(old, next)
	if err == nil {
		err = g.Reload()
	}
	if err != nil {
		s.logf("server: app %s not renamed to its node ID %s: %v", old, next, err)
		if s.links != nil {
			s.links.Resume(old)
		}
		return err
	}
	var n int64
	for _, c := range rows {
		n += c
	}
	s.logf("server: app %s renamed to its node ID %s (%d rows)", old, next, n)
	s.forgetApp(old, next)
	// An event of its old connection may have been saved by the old ID after the rows were renamed.
	if err := s.st.ForgetKept("remote:" + old); err != nil {
		s.logf("server: forgetting what app %s shared: %v", old, err)
	}
	if s.links != nil {
		if _, err := s.links.RenameApp(old, next); err != nil {
			s.logf("server: the links of app %s, now %s: %v", old, next, err)
		}
	}
	return sessions.ErrRenamed
}

// forgetApp throws away what is kept in memory of app old, renamed next (renameApp), for it to
// be read anew by next: the sessions it runs for this one (whose they are, their last states,
// those to ask it to carry on), what it shares (its channels, groups and the words said there),
// whose turns its people's are, the channels' members; the pages told to read them again.
func (s *Server) forgetApp(old, next string) {
	if s.far != nil {
		s.far.Forget(old)
		s.far.Forget(next)
		s.farPending.take(old)
		for _, id := range s.loadFarOf(next, nil) {
			if st, err := s.ss.State(id); err == nil {
				s.hub.Set("session:"+id, st)
			}
		}
	}
	s.forgetNodeFaces(old)
	s.forgetPeerActsOfPeer(old, next)
	s.remotes.forget(old, next)
	s.turns.forgetApp(old)
	if s.ch != nil {
		s.ch.Reread()
	}
	s.terminalsChanged()
	s.membersChanged()
	s.cardsChanged(true)
	s.listSoon()
	s.unreadSoon()
}

// forget throws away what is known of each of apps (read again from where it is kept).
func (r *remotes) forget(apps ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range apps {
		r.dropPendingLocked(a)
		delete(r.saved, a)
		delete(r.lastWrite, a)
		delete(r.nodes, a)
	}
}

// forgetApp throws away whose turns and inputs app's logins' are (read again from where they
// are kept).
func (o *origins) forgetApp(app string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for id, t := range o.turn {
		if t.base != nil && t.base.App == app {
			delete(o.turn, id)
		}
	}
	for id, n := range o.inputs {
		if n.o.App == app {
			delete(o.inputs, id)
		}
	}
	for _, m := range []map[string]gate.Identity{o.last, o.ended} {
		for id, x := range m {
			if x.App == app {
				delete(m, id)
			}
		}
	}
}
