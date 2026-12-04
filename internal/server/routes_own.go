package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// ownRehearsal is POST /v1/internal/rehearsal/own (docs/relay.md "旧会话"): the move of the
// sessions that are their own channel, run on a copy of the database (iridium.rehearsal.db in
// the state folder, in place of the last one) and told of: how many were moved, the checks that
// did not hold, the report as text (kept beside the copy, iridium.rehearsal.txt). The database
// itself is only read. One who manages: a person, or an agent in a turn of one's (it writes nothing
// that is used, and the agent that works on the move is the one that reads the report).
func (s *Server) ownRehearsal(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.manager(c) {
		forbid(w, errors.New("only one who manages rehearses a move"))
		return
	}
	if !s.rehearsing.CompareAndSwap(false, true) {
		refuse(w, http.StatusConflict, "busy", "a rehearsal is running")
		return
	}
	defer s.rehearsing.Store(false)
	dir := s.cfg.StatePath()
	d := store.OwnDefaults{Everyone: channel.Everyone, PersonRow: channel.PersonRow, AgentOn: channel.EncodeTriggers(channel.EveryoneOn)}
	rep, err := s.st.RehearseOwn(filepath.Join(dir, "iridium.rehearsal.db"), d, session.NewChannelID, func(id string) store.OwnInfo {
		st, err := s.m.State(id)
		if err != nil {
			return store.OwnInfo{}
		}
		return store.OwnInfo{Name: st.Title, Cwd: st.Cwd, Machine: st.Machine}
	})
	if err != nil {
		s.fault(w, err)
		return
	}
	text := rep.Text()
	if err := os.WriteFile(filepath.Join(dir, "iridium.rehearsal.txt"), []byte(text), 0o600); err != nil {
		s.logf("server: the rehearsal's report: %v", err)
	}
	s.logf("server: rehearsal by %s: %d sessions moved in the copy, %d checks failed (%d ms)", c.ID(), len(rep.Moved), len(rep.Failed), rep.Ms)
	reply(w, http.StatusOK, map[string]any{"moved": len(rep.Moved), "failed": len(rep.Failed), "ms": rep.Ms, "copy": rep.Copy, "text": text})
}
