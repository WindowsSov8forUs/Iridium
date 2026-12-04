package server

import (
	"cmp"
	"errors"
	"net/http"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Approvals (kumo, 2026-12-01; api.Approval): what waits on a person's yes or no, of the turns
// that person began (the caller's own: whose turn raised each, origin.go), in one list: the desktop app pops each up in turn, in the corner
// where the system's notifications are; a page shows the same as its session's card.

func (s *Server) approvalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/approvals", s.approvals)
	mux.HandleFunc("POST /v1/internal/sessions/{id}/approval", s.use(s.askApproval))
}

// askApproval: Claude, a step its auto mode denied, is put in manual mode for that one step
// (session.AskApproval); only the session's own agent asks it.
func (s *Server) askApproval(w http.ResponseWriter, r *http.Request) {
	c, id := callerOf(r), r.PathValue("id")
	if c.session != id {
		forbid(w, errors.New("only the session's own agent asks for its step (internal/sessions/<id>/approval)"))
		return
	}
	var req api.ApprovalAsk
	if !readJSON(w, r, &req) {
		return
	}
	st, err := s.m.AskApproval(r.Context(), id, req.Reason)
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, st)
}

// approvals lists what waits on the caller: the steps (and manual asks) its own turns raised, in
// the sessions it may answer, by sessions as the list has them.
func (s *Server) approvals(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		forbid(w, errors.New("a person's: what waits on them"))
		return
	}
	out := api.Approvals{Pending: []api.Approval{}}
	list, err := s.m.List(r.Context())
	if err != nil {
		s.error(w, err)
		return
	}
	for _, ss := range list {
		if ss.Status != api.StatusWaiting {
			continue
		}
		st, err := s.m.State(ss.ID)
		if err != nil {
			continue
		}
		for _, a := range st.Asks {
			if a.Kind != "permission" && a.Kind != session.AskManual {
				continue
			}
			if s.mayAnswerAsk(c, ss.ID, a.RequestID) != nil {
				break
			}
			// Told to the one whose turn raised it alone (origin.go; kumo, 2026-12-04: they
			// popped up at everyone who might answer): another who may answer it has its card
			// in the session.
			if o, ok := s.askOriginOf(ss.ID, a.RequestID); !ok || o.App != c.App || o.ID() != c.ID() {
				continue
			}
			if a.Card == nil {
				a.Card = session.CardOf(ss.ID, a)
			}
			ask := a
			out.Pending = append(out.Pending, api.Approval{ID: "step:" + ss.ID + ":" + a.RequestID, Kind: "step", Session: ss.ID, Name: cmp.Or(ss.Name, ss.Title), Agent: ss.Agent, Cwd: ss.Cwd, Ask: &ask})
		}
	}
	reply(w, http.StatusOK, out)
}
