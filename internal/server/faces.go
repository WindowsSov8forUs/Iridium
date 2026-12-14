package server

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// The carried state "faces": the version of each face a page draws under a session's or channel's
// id, by "<id>" (its face, avatarOf) and "c:<id>" (as a channel, ?of=channel); "" for one with
// none, which the page draws as its logo without asking. The page asks for
// a face under its own version (?v=), so the answer is kept for good (serveFace), and one face
// changed is the only one asked for again (it was every face, under the count "avatars": the
// sidebar's faces blinked; kumo, 2026-11-23). The sessions the Discovery found that Iridium does
// not host are left out (their state is their transcript, read): the page asks for those under
// the count, as before.
const facesKey = "faces"

// facesChanged tells the pages a face changed: the count "avatars", and the faces' versions.
func (s *Server) facesChanged() {
	s.hub.Set("avatars", s.avatarsSeq.Add(1))
	s.facesSoon()
	// What other Iridiums show of this one (its own face, an offered role's): carried over again.
	if s.links != nil {
		s.links.Faces()
	}
}

// facesSoon works the faces out again shortly: several changes at once, once.
func (s *Server) facesSoon() {
	s.faceMu.Lock()
	defer s.faceMu.Unlock()
	if s.faceDue {
		return
	}
	s.faceDue = true
	time.AfterFunc(100*time.Millisecond, func() {
		s.faceMu.Lock()
		s.faceDue = false
		s.faceMu.Unlock()
		s.facesSetMu.Lock()
		defer s.facesSetMu.Unlock()
		s.hub.Set(facesKey, s.facesNow())
	})
}

// facesOnList works the faces out again as the list has other channels in it than before
// (one made, one taken over): theirs are new to the state.
func (s *Server) facesOnList(l []api.Session) {
	var b strings.Builder
	for _, x := range l {
		if x.Hosted || x.Channel {
			b.WriteString(x.ID)
			b.WriteByte(' ')
		}
	}
	s.faceMu.Lock()
	same := s.faceIDs == b.String()
	s.faceIDs = b.String()
	s.faceMu.Unlock()
	if !same {
		s.facesSoon()
	}
}

// facesNow is the state "faces" as it is now: every hosted session or channel in the list, plus
// every local agent member of any channel (which may not have entered the throttled list yet).
func (s *Server) facesNow() map[string]string {
	out := map[string]string{}
	var l []api.Session
	_ = json.Unmarshal(s.hub.Get("list"), &l)
	ids := make(map[string]bool, len(l))
	for _, x := range l {
		if x.Hosted || x.Channel {
			ids[x.ID] = true
		}
	}
	if s.ch != nil {
		for _, id := range s.ch.AgentSessions() {
			if !strings.Contains(id, "/") {
				ids[id] = true
			}
		}
	}
	if len(ids) == 0 {
		return out
	}
	src := s.knownFaces()
	for id := range ids {
		st, err := s.ss.State(id)
		if err != nil {
			continue
		}
		// An agent's, as its state says where it runs; a channel's, here.
		v := st.Face
		if st.Channel {
			_, v, _ = avatarIn(src, id, st)
		}
		out[id] = v
		if st.Channel {
			_, cv, _ := s.channelFaceIn(src, id)
			out["c:"+id] = cv
		}
	}
	return out
}

// facesFor is the state "faces" as caller c sees it: the faces of the channels it sees, as
// avatarGet serves them.
func (s *Server) facesFor(c caller, v []byte) []byte {
	if s.nonGuest(c) {
		return v
	}
	var m map[string]string
	if json.Unmarshal(v, &m) != nil {
		return v
	}
	seen := map[string]bool{}
	for k := range m {
		id := strings.TrimPrefix(k, "c:")
		ok, known := seen[id]
		if !known {
			st, err := s.ss.State(id)
			ok = err == nil && s.seenBy(c, st.Session)
			seen[id] = ok
		}
		if !ok {
			delete(m, k)
		}
	}
	b, _ := json.Marshal(m)
	return b
}
