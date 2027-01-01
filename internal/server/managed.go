package server

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The management window lists sessions by opener, including archived agents
// that are no longer members of any channel. A channel grant alone is not ownership.
type agentList struct {
	rows    []api.Session
	allowed map[string]bool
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
	a.rows = rows
	a.allowed = make(map[string]bool, len(rows))
	manager, who := s.nonGuest(c), c.ID()
	for _, row := range rows {
		if manager || who != "" && openers[row.ID] == who {
			a.allowed[row.ID] = true
		}
	}
	return a, nil
}

func (s *Server) managedAgents(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.actsInPerson(c) {
		s.forbid(w, r, errGuest)
		return
	}
	a, err := s.agentList(r.Context(), c)
	if err != nil {
		s.error(w, r, err)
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
		var st api.SessionState
		st.Session = row
		st.Model = s.m.AgentModel(row.ID)
		st.AgentName = s.ch.Name(row.ID)
		_, st.Face, _ = avatarIn(faces, row.ID, &st)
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
	if !s.actsInPerson(c) {
		s.forbid(w, r, errGuest)
		return
	}
	var req api.ArchiveAgents
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Sessions) == 0 || req.Archived == nil {
		refuse(w, fault.BadRequest, "sessions and archived are required")
		return
	}
	ctx := r.Context()
	a, err := s.agentList(ctx, c)
	if err != nil {
		s.error(w, r, err)
		return
	}
	ids := session.ArchiveIDs(a.rows, req.Sessions, *req.Archived)
	for _, id := range ids {
		if !a.allowed[id] {
			if s.nonGuest(c) {
				refuse(w, fault.NoSuchSession.At(http.StatusNotFound), session.ErrNotFound.Error())
			} else {
				s.forbid(w, r, &access.Denied{What: "archiving this session", Need: access.NeedBash, Rule: "without it, only its opener archives it"})
			}
			return
		}
	}
	var archivedChs []string
	if *req.Archived {
		archivedChs, err = s.removeAgents(ctx, c, ids, "", true)
	} else {
		err = s.archiveSessionsBatch(ctx, ids, false)
		s.membersChanged()
	}
	if err != nil {
		s.error(w, r, err)
		return
	}
	out := map[string]any{"ok": true}
	if len(archivedChs) > 0 {
		out["channels"] = archivedChs
	}
	reply(w, http.StatusOK, out)
}

// archiveChannels archives or restores a selection of channels in one batch.
func (s *Server) archiveChannels(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.actsInPerson(c) {
		s.forbid(w, r, errGuest)
		return
	}
	var req api.ArchiveChannels
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Channels) == 0 || req.Archived == nil {
		refuse(w, fault.BadRequest, "channels and archived are required")
		return
	}
	seen := make(map[string]bool, len(req.Channels))
	ids := make([]string, 0, len(req.Channels))
	for _, ch := range req.Channels {
		if ch == "" || seen[ch] {
			continue
		}
		if _, ok := s.ch.Channel(ch); !ok {
			refuse(w, fault.NoSuchSession.At(http.StatusNotFound), session.ErrNotFound.Error())
			return
		}
		if err := s.managesChannel(c, ch); err != nil {
			s.error(w, r, err)
			return
		}
		seen[ch] = true
		ids = append(ids, ch)
	}
	if len(ids) == 0 {
		refuse(w, fault.BadRequest, "channels and archived are required")
		return
	}
	if err := s.archiveChannelSet(r.Context(), c, ids, *req.Archived); err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// archiveChannelSet archives or restores channels via session.ArchiveBatch.
// Ownership updates happen inside store.OnShown (after the shown cache refreshes),
// and any local agents that lost their last unarchived home channel are queued
// and drained strictly after ArchiveBatch releases session locks (#3535/#3557).
func (s *Server) archiveChannelSet(ctx context.Context, _ caller, channels []string, on bool) error {
	defer s.membersChanged(channels...)
	if !on {
		return s.m.ArchiveBatch(ctx, channels, false)
	}
	s.inArchiveBatch.Add(1)
	err := s.m.ArchiveBatch(ctx, channels, true)
	s.inArchiveBatch.Add(-1)
	if err != nil {
		return err
	}
	if s.own != nil {
		s.own.DrainPendingArchives(ctx)
	}
	// Old running nodes do not support ownership pushes (design.md 5.2 #2):
	// archive any channel-owned far agent whose local channels are now all archived.
	s.archiveLegacyFarAfterChannels(ctx, channels)
	return nil
}

// archiveAgain archives those of agents, archived and out of their channels, that a message
// on its way as they left unarchived: once what was on its way is there, as nothing more is given
// to one that is no member.
func (s *Server) archiveAgain(ctx context.Context, agents []string) error {
	var woke []string
	for _, id := range agents {
		s.relay.Lock(id)()
		if st, err := s.ss.State(id); err == nil && !st.Archived {
			woke = append(woke, id)
		}
	}
	if len(woke) == 0 {
		return nil
	}
	return s.archiveSessionsBatch(ctx, woke, true)
}

// archiveSessionsBatch archives or restores local IDs in one store transaction
// and fans out any linked-node sessions concurrently.
func (s *Server) archiveSessionsBatch(ctx context.Context, ids []string, on bool) error {
	var local, far []string
	for _, id := range ids {
		if s.far.Far(id) != "" {
			far = append(far, id)
		} else {
			local = append(local, id)
		}
	}
	if len(local) > 0 {
		if err := s.m.ArchiveBatch(ctx, local, on); err != nil {
			return err
		}
	}
	if len(far) == 0 {
		return nil
	}
	const workers = 8
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error
	for _, id := range far {
		wg.Add(1)
		sem <- struct{}{}
		go func(id string) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := s.ss.Archive(ctx, id, on); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
			}
		}(id)
	}
	wg.Wait()
	return firstErr
}

// removeAgents archives before removing memberships. The member menu names
// one channel in only. The management window leaves it empty for all channels:
// channels left with no agents are archived directly without posting leave events.
func (s *Server) removeAgents(ctx context.Context, c caller, ids []string, only string, archive bool) ([]string, error) {
	seenID := make(map[string]bool, len(ids))
	uniq := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !seenID[id] {
			seenID[id] = true
			uniq = append(uniq, id)
		}
	}
	byID := make(map[string][]string, len(uniq))
	affectedCh := make(map[string]bool)
	alreadyArchivedCh := map[string]bool{}
	var vis store.Visibility
	if archive {
		vis, _ = s.st.Visibility()
	}
	for _, id := range uniq {
		chs := s.ch.Of(id)
		if only != "" {
			if !slices.Contains(chs, only) {
				return nil, channel.ErrNoMember
			}
			if archive {
				// Whole-archive from home removes the agent from ALL local channels
				// (announcing only in unarchived channels, design.md 8.2).
				for _, ch := range chs {
					if !vis.Shown("", ch) {
						alreadyArchivedCh[ch] = true
					}
				}
			} else {
				chs = []string{only}
			}
		}
		byID[id] = chs
		for _, ch := range chs {
			affectedCh[ch] = true
		}
	}
	// When batch-archiving from Agent Management, auto-archive any channel that
	// has no remaining agents (and skip posting a leave event into it or into
	// channels that are already archived).
	autoArchiveCh := map[string]bool{}
	var archivedChList []string
	if only == "" && archive && len(affectedCh) > 0 {
		canManage := s.nonGuest(c)
		for ch := range affectedCh {
			if !vis.Shown("", ch) {
				alreadyArchivedCh[ch] = true
				continue
			}
			if !canManage || s.managesChannel(c, ch) != nil {
				continue
			}
			agents := s.ch.Agents(ch)
			if len(agents) == 0 {
				continue
			}
			allLeaving := true
			for _, ag := range agents {
				if !seenID[ag] {
					allLeaving = false
					break
				}
			}
			if allLeaving {
				autoArchiveCh[ch] = true
				archivedChList = append(archivedChList, ch)
			}
		}
		slices.Sort(archivedChList)
	}
	// Archive agents (and emptied channels) in one batch before removing
	// memberships so the list never flashes an agent outside its channel.
	alreadyRefreshed := map[string]bool{}
	var agentIDs []string
	if archive {
		var localIDs []string
		for _, id := range uniq {
			if s.far.Far(id) == "" {
				localIDs = append(localIDs, id)
			}
		}
		defer s.bringingLocks.lockAll(localIDs)()
		agentIDs = uniq
		if only != "" {
			// Also archive channel-less, unshared sessions hung under the removed agent.
			if rows, err := s.m.AgentRows(ctx); err == nil {
				for i, row := range rows {
					if row.Launcher == "" || seenID[row.ID] {
						continue
					}
					if len(s.ch.Of(row.ID)) > 0 || (s.own != nil && func() bool { v, ok := s.own.Inspect(row.ID); return ok && len(v.RunsIn) > 0 }()) {
						rows[i].Launcher = ""
					}
				}
				agentIDs = session.ArchiveIDs(rows, uniq, true)
			}
		}
		toArchive := make([]string, 0, len(agentIDs)+len(archivedChList))
		toArchive = append(toArchive, agentIDs...)
		toArchive = append(toArchive, archivedChList...)
		s.inArchiveBatch.Add(1)
		defer s.inArchiveBatch.Add(-1)
		if err := s.archiveSessionsBatch(ctx, toArchive, true); err != nil {
			return nil, err
		}
		for _, id := range toArchive {
			if s.far.Far(id) == "" {
				alreadyRefreshed[id] = true
			}
		}
	}
	touched := map[string]bool{}
	defer func() {
		if len(touched) > 0 || len(alreadyRefreshed) > 0 {
			var refresh []string
			for id := range touched {
				if !alreadyRefreshed[id] && s.far.Far(id) == "" {
					refresh = append(refresh, id)
				}
			}
			s.membersChanged(refresh...)
		}
	}()
	for _, id := range uniq {
		touched[id] = true
		for _, ch := range byID[id] {
			if err := s.leaveAgent(c, ch, id, archive, !autoArchiveCh[ch] && !alreadyArchivedCh[ch]); err != nil {
				return nil, err
			}
			touched[ch] = true
		}
		s.farLeft(ctx, id)
	}
	if archive {
		if err := s.archiveAgain(ctx, agentIDs); err != nil {
			return nil, err
		}
	}
	return archivedChList, nil
}

func (s *Server) leaveAgent(c caller, ch, id string, archive, announce bool) error {
	member := s.agentID(id)
	was, ok := s.memberRow(ch, member)
	if !ok {
		return channel.ErrNoMember
	}
	if err := s.ch.Leave(ch, member); err != nil {
		return err
	}
	if s.relay != nil {
		s.relay.RefreshWaiting(id)
	}
	if app := s.far.Far(id); app != "" {
		s.sat.AgentLeft(ch, id, app)
	}
	if archive {
		s.keepArchived(ch, was)
		if s.far.Far(id) != "" && s.own != nil {
			if err := s.own.OnFarRecoverableChanged(context.Background(), id); err != nil {
				s.logf("ownership: recoverable %s in %s: %v", id, ch, err)
			}
		}
	}
	if announce {
		s.tellMembers(c, ch, fmt.Sprintf("@%s 离开了频道", was.Shown()), channel.Event{Type: "leave", Member: member, Nick: was.Shown()})
	}
	return nil
}
