package server

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
)

// The management window lists sessions by opener, including archived agents
// that are no longer members of any channel. A channel grant alone is not ownership.
type agentList struct {
	rows    []api.Session
	allowed map[string]bool
	far     map[string]api.SessionState
}

func (s *Server) agentList(ctx context.Context, c caller) (agentList, error) {
	var a agentList
	rows, err := s.m.AgentRows(ctx)
	if err != nil {
		return a, err
	}
	openers, err := s.st.Openers()
	if err != nil {
		return a, err
	}
	a.far = map[string]api.SessionState{}
	for _, st := range s.far.FarStates() {
		s.farHere(&st)
		st.Node = s.far.Far(st.ID)
		a.far[st.ID] = st
		rows = append(rows, st.Session)
	}
	a.rows = rows
	a.allowed = make(map[string]bool, len(rows))
	manager, who := s.manager(c), c.ID()
	for _, row := range rows {
		if manager || who != "" && openers[row.ID] == who {
			a.allowed[row.ID] = true
		}
	}
	return a, nil
}

func (s *Server) managedAgents(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		forbid(w, errGuest)
		return
	}
	a, err := s.agentList(r.Context(), c)
	if err != nil {
		s.error(w, err)
		return
	}
	faces := s.knownFaces()
	channels := make(map[string]api.ManagedChannel)
	for _, ch := range s.ch.Channels() {
		if s.seenBy(c, api.Session{ID: ch.ID, Channel: true}) {
			channels[ch.ID] = api.ManagedChannel{ID: ch.ID, Name: ch.Name}
		}
	}
	out := make([]api.ManagedAgent, 0, len(a.allowed))
	for _, row := range a.rows {
		if !a.allowed[row.ID] {
			continue
		}
		st, far := a.far[row.ID]
		if !far {
			st.Session = row
			st.Model = s.m.AgentModel(row.ID)
			st.AgentName = s.ch.Name(row.ID)
			_, st.Face, _ = avatarIn(faces, row.ID, &st)
		}
		model := agents.ModelName(st)
		item := api.ManagedAgent{
			ID: row.ID, Agent: row.Agent, Name: cmp.Or(st.AgentName, model),
			Model: model, Status: row.Status, Archived: row.Archived,
			UpdatedAt: row.UpdatedAt, Color: row.Color,
		}
		if row.Node != "" {
			item.Node = row.Node
		}
		if st.Face != "" {
			item.Avatar = agentFaceURL(row.ID, st.Face)
		}
		if !row.Own && a.allowed[row.Launcher] {
			item.Launcher = row.Launcher
		}
		for _, ch := range s.ch.Of(row.ID) {
			if ref, ok := channels[ch]; ok {
				item.In = append(item.In, ref)
			}
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b api.ManagedAgent) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	reply(w, http.StatusOK, out)
}

func (s *Server) archiveAgents(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		forbid(w, errGuest)
		return
	}
	var req api.ArchiveAgents
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Sessions) == 0 || req.Archived == nil {
		fail(w, http.StatusBadRequest, "sessions and archived are required")
		return
	}
	ctx := r.Context()
	a, err := s.agentList(ctx, c)
	if err != nil {
		s.error(w, err)
		return
	}
	ids := session.ArchiveIDs(a.rows, req.Sessions, *req.Archived)
	for _, id := range ids {
		if !a.allowed[id] {
			if s.manager(c) {
				refuse(w, http.StatusNotFound, "no_such_session", session.ErrNotFound.Error())
			} else {
				forbid(w, &access.Denied{Reason: "only a manager or the session's opener may archive it"})
			}
			return
		}
	}
	if *req.Archived {
		err = s.removeAgents(ctx, c, ids, "", true)
	} else {
		for _, id := range ids {
			if err = s.ss.Archive(ctx, id, false); err != nil {
				break
			}
		}
		s.membersChanged()
	}
	if err != nil {
		s.memberFault(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// removeAgents archives before removing memberships. The member menu names
// one channel in only. The management window leaves it empty for all channels.
func (s *Server) removeAgents(ctx context.Context, c caller, ids []string, only string, archive bool) error {
	touched := map[string]bool{}
	defer func() {
		if len(touched) > 0 {
			var refresh []string
			for id := range touched {
				refresh = append(refresh, id)
			}
			s.membersChanged(refresh...)
		}
	}()
	for _, id := range ids {
		member := ident.AgentOf(s.self, id)
		chs := s.ch.Of(id)
		if only != "" {
			if !slices.Contains(chs, only) {
				return channel.ErrNoMember
			}
			chs = []string{only}
		}
		if archive {
			if err := s.ss.Archive(ctx, id, true); err != nil {
				return err
			}
		}
		touched[id] = true
		for _, ch := range chs {
			was, ok := s.memberRow(ch, member)
			if !ok {
				return channel.ErrNoMember
			}
			if err := s.ch.Leave(ch, member); err != nil {
				return err
			}
			touched[ch] = true
			if archive {
				s.keepArchived(ch, was)
			}
			s.tellMembers(c, ch, fmt.Sprintf("@%s 离开了频道", was.Shown()), channel.Event{Type: "leave", Member: member, Nick: was.Shown()})
		}
		s.farLeft(ctx, id)
	}
	return nil
}
