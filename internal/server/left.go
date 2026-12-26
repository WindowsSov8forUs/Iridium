package server

import (
	"encoding/json"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Left is what a server closed for an update leaves the one started in its place (cmd/iridium,
// left.go), of what is slow to read on a disk whose cache does not hold it.
type Left struct {
	// Far are the last states of the sessions other Iridiums run, as they are kept (farStatePrefix).
	Far map[string]json.RawMessage `json:"far"`
	// Unread is every login's unread, by its member (the state "unread"). It is counted, not read:
	// told as it was till this server serves, then counted anew (ServeOn).
	Unread map[string]api.ChannelUnreads `json:"unread"`
}

// Left is what s, closed, leaves.
func (s *Server) Left() Left {
	l := Left{Far: map[string]json.RawMessage{}}
	for _, st := range s.far.FarStates() {
		if b, err := s.farStateKept(st); err == nil {
			l.Far[st.ID] = b
		}
	}
	s.unreadMu.Lock()
	defer s.unreadMu.Unlock()
	l.Unread = cloneAllUnreads(s.unread.cache)
	return l
}
