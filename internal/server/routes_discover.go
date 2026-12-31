package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// discoverRoutes are the workspaces, what lies over a session, and the folder picker
// (docs/api.md "文件夹组和目录").
func (s *Server) discoverRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/folders", s.folders)
	mux.HandleFunc("POST /v1/internal/folders", s.makeFolder)
	// Folder groups here are made as sessions go in them, or by hand; one of a folder at a
	// computer joined here by hand alone (kumo, 2026-12-08). Their names, order: the panels'. A
	// session's place (Satori's channel.update), a folder's marks (channel.update of
	// folder:<path>) are Satori's.
	mux.HandleFunc("GET /v1/internal/guilds", s.admin(s.guildsGet))
	mux.HandleFunc("POST /v1/internal/guilds", s.createGuild)
	mux.HandleFunc("PATCH /v1/internal/guilds/{id}", s.approverOr(s.ownsGuild, s.patchGuild))
	mux.HandleFunc("DELETE /v1/internal/guilds/{id}", s.approverOr(s.ownsGuild, s.deleteGuild))
	mux.HandleFunc("GET /v1/internal/guilds/{id}/avatar", s.guildAvatar)
	mux.HandleFunc("PUT /v1/internal/guilds/{id}/avatar", s.approverOr(s.ownsGuild, s.guildAvatar))
	mux.HandleFunc("DELETE /v1/internal/guilds/{id}/avatar", s.approverOr(s.ownsGuild, s.guildAvatar))
	mux.HandleFunc("PUT /v1/internal/guilds/order", s.admin(s.putGuildOrder))
}

// A group may have no folder. Only a bound group adopts ungrouped rows.
func (s *Server) createGuild(w http.ResponseWriter, r *http.Request) {
	var req api.NewGuild
	if !readJSON(w, r, &req) {
		return
	}
	path, ok := s.guildPath(w, r, req.Path)
	if !ok {
		return
	}
	g, err := s.m.CreateWorkspace(path, req.Name, req.Color)
	if err != nil {
		s.discoverError(w, r, err)
		return
	}
	// One not given every group is given the one it made, or would not see it.
	if c := callerOf(r); c.Web() && !s.hasAll(c) {
		if err := s.grantOwnGuild(c.ID(), g.ID); err != nil {
			s.error(w, r, err)
			return
		}
	}
	if path != "" {
		s.adoptInto(r.Context(), g.ID)
	}
	reply(w, http.StatusOK, g)
}

func (s *Server) grantOwnGuild(who string, gid int64) error {
	if who == "" || s.st == nil {
		return nil
	}
	s.accessMu.Lock()
	list, err := s.st.AccessList(store.Host)
	if err != nil {
		s.accessMu.Unlock()
		return err
	}
	if list.Master == who {
		s.accessMu.Unlock()
		return nil
	}
	row, exists := list.Users[who]
	if row.All || slices.Contains(row.Guilds, gid) {
		s.accessMu.Unlock()
		return nil
	}
	if !exists {
		row.Harness = []string{}
	} else {
		// Preserve existing harness and bash without re-triggering store.ChangeAccess's Bash derivation.
		row.Harness = nil
	}
	row.Guilds = append(slices.Clone(row.Guilds), gid)
	err = s.st.ChangeAccess(store.Host, who, list.Master, &row)
	s.accessMu.Unlock()
	if err != nil {
		return err
	}
	s.accessUpdated(store.Host, who)
	return nil
}

// guildPath validates the same place on creation and rebinding. A group on this
// Iridium may be unbound (""), or bound to a folder on this host, a connected
// computer the caller may use, or a linked Iridium sharing that folder (kumo, 2026-12-14).
func (s *Server) guildPath(w http.ResponseWriter, r *http.Request, path string) (string, bool) {
	c := callerOf(r)
	if path == "" {
		if err := s.needNonGuest(c); err != nil {
			s.error(w, r, err)
			return "", false
		}
		return "", true
	}
	if strings.TrimSpace(path) == "" {
		refuse(w, fault.BadRequest, "no folder path")
		return "", false
	}
	at, _, err := s.placeOf(c, path)
	if err != nil {
		s.error(w, r, err)
		return "", false
	}
	var targetApp string
	switch at.Kind {
	case placeHere:
		if err := s.needNonGuest(c); err != nil {
			s.error(w, r, err)
			return "", false
		}
		at = localAt("")
	case placeComputer:
		computer, err := s.computerRef(at.ID)
		if err != nil {
			s.error(w, r, err)
			return "", false
		}
		if err := s.usesComputer(c, computer); err != nil {
			s.error(w, r, err)
			return "", false
		}
		if !s.ownComputer(c, computer) {
			s.forbid(w, r, errNotOwner)
			return "", false
		}
		targetApp = computer
		at = localAt(computer)
	case placeNode:
		if err := s.readsShared(c, at.ID); err != nil {
			s.forbid(w, r, err)
			return "", false
		}
		targetApp = at.ID
	default:
		refuse(w, fault.Outside, "another Iridium's folders are grouped on that Iridium, not on "+s.ownName())
		return "", false
	}
	fold, err := s.folder(r.Context(), c, at)
	if err != nil {
		s.folderFault(w, r, err)
		return "", false
	}
	p, err := s.pathAt(c, fold, path)
	if err != nil {
		s.error(w, r, err)
		return "", false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	st, err := fold.Stat(ctx, p)
	switch {
	case err != nil && folder.IsComputer(err):
		s.error(w, r, err)
		return "", false
	case errors.Is(err, fs.ErrNotExist):
		refuse(w, fault.NoSuchPath, err.Error())
		return "", false
	case err != nil:
		s.folderError(w, r, err)
		return "", false
	case st.Type != "dir":
		refuse(w, fault.BadRequest, "not a folder: "+p)
		return "", false
	}
	return place.Key(place.Place{App: targetApp, Path: p}), true
}

// adoptInto puts in group ws the rows in none, not put there by hand, whose folder it is the
// deepest group of: those made there before it (a channel at a computer, which no group took).
func (s *Server) adoptInto(ctx context.Context, ws int64) {
	l, err := s.m.List(ctx)
	if err != nil {
		s.logf("server: group %d: %v", ws, err)
		return
	}
	var ids []string
	for _, row := range l {
		if row.Workspace != 0 || row.Cwd == "" || row.Subagent || s.m.HolderOf(place.Key(place.Place{App: row.Computer, Path: row.Cwd})) != ws {
			continue
		}
		ok, err := s.st.AssignAuto(row.ID, ws)
		if err != nil {
			s.logf("server: group %d: %v", ws, err)
			return
		}
		if ok {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) > 0 {
		s.m.Refresh(ids)
	}
}

func workspaceID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		refuse(w, fault.BadRequest, "bad workspace id")
		return 0, false
	}
	return id, true
}

// ownsGuild: folder group {id} is at a computer the caller owns: its name, colour and picture are
// the owner's to change, and it the owner's to remove (kumo, 2026-12-23). Where it is and what
// it is in stay an admin's.
func (s *Server) ownsGuild(c caller, r *http.Request) bool {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || s.st == nil {
		return false
	}
	g, err := s.st.Workspace(id)
	return err == nil && s.ownComputer(c, place.FromKey(g.Path).App)
}

// Removing a group leaves its channels ungrouped and the folder on disk.
func (s *Server) deleteGuild(w http.ResponseWriter, r *http.Request) {
	id, ok := workspaceID(w, r)
	if !ok {
		return
	}
	c := callerOf(r)
	if !s.seesGuild(c, id) {
		refuse(w, fault.NoSuchGuild, "no such group")
		return
	}
	// One not given every group saw its channels by the group alone: named in them, it still does.
	if c.Web() && !s.hasAll(c) {
		if err := s.nameInGuild(c, id); err != nil {
			s.error(w, r, err)
			return
		}
	}
	s.discoverDone(w, r, s.m.DeleteWorkspace(id))
}

// nameInGuild names c in each channel of group id it is not named in.
func (s *Server) nameInGuild(c caller, id int64) error {
	assigned, err := s.st.Assignments()
	if err != nil {
		return err
	}
	for ch, a := range assigned {
		if a.Workspace != id || !s.grantable(ch) || s.named(c, ch) {
			continue
		}
		if err := s.ch.SetPeople(ch, append(s.ch.People(ch), s.memberOf(c))); err != nil {
			return err
		}
	}
	return nil
}

// patchGuild edits a group without moving the channels assigned to it.
func (s *Server) patchGuild(w http.ResponseWriter, r *http.Request) {
	id, ok := workspaceID(w, r)
	if !ok {
		return
	}
	c := callerOf(r)
	if !s.seesGuild(c, id) {
		refuse(w, fault.NoSuchGuild, "no such group")
		return
	}
	var req api.GuildPatch
	if !readJSON(w, r, &req) {
		return
	}
	if (req.Path != nil || req.Position != nil || req.Parent != nil) && !s.panel(c) {
		s.forbid(w, r, errManageApps)
		return
	}
	if req.Parent != nil && *req.Parent > 0 && !s.seesGuild(c, *req.Parent) {
		refuse(w, fault.NoSuchGuild, "no such group")
		return
	}
	var err error
	if req.Path != nil {
		if !s.nonGuest(c) {
			s.forbid(w, r, errNonGuestOnly)
			return
		}
		if _, e := s.st.Workspace(id); e != nil {
			s.discoverError(w, r, e)
			return
		}
		path, ok := s.guildPath(w, r, *req.Path)
		if !ok {
			return
		}
		req.Path = &path
	}
	if req.Name != nil || req.Path != nil {
		err = s.m.UpdateWorkspace(id, req.Name, req.Path)
		if err == nil && req.Path != nil && *req.Path != "" {
			s.adoptInto(r.Context(), id)
		}
	}
	if err == nil && req.Color != nil {
		err = s.m.SetWorkspaceColor(id, *req.Color)
	}
	if err == nil && req.Parent != nil {
		err = s.m.SetWorkspaceParent(id, *req.Parent)
	}
	if err == nil && req.Position != nil {
		err = s.m.MoveGroup(id, *req.Position)
	}
	s.discoverDone(w, r, err)
}

func (s *Server) guildAvatar(w http.ResponseWriter, r *http.Request) {
	id, ok := workspaceID(w, r)
	if !ok {
		return
	}
	if !s.seesGuild(callerOf(r), id) {
		refuse(w, fault.NoSuchGuild, "no such group")
		return
	}
	key := store.GuildAvatarKey(id)
	var err error
	switch r.Method {
	case http.MethodPut:
		image, v, ok := avatarBody(w, r)
		if !ok {
			return
		}
		err = s.st.PutAvatar(key, image, v)
	case http.MethodDelete:
		err = s.st.DeleteAvatar(key)
	default:
		img, v, ok, e := s.st.Avatar(key)
		if e != nil {
			s.error(w, r, e)
			return
		}
		if !ok {
			refuse(w, fault.NotFound, "no avatar")
			return
		}
		serveFace(w, r, img, v)
		return
	}
	if err != nil {
		s.error(w, r, err)
		return
	}
	s.m.PublishGuilds()
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// putGuildOrder persists the sidebar's group order (local and linked node folder groups).
func (s *Server) putGuildOrder(w http.ResponseWriter, r *http.Request) {
	var req api.GuildOrder
	if !readJSON(w, r, &req) {
		return
	}
	s.discoverDone(w, r, s.m.SetGroupOrder(req.Keys))
}

// errPatchManager wraps an error of the session manager's in patch.
var errPatchManager = errors.New("session") // internal: a branch of the patch

type managerErr struct{ err error }

func (e managerErr) Error() string        { return e.err.Error() }
func (e managerErr) Unwrap() error        { return e.err }
func (e managerErr) Is(target error) bool { return target == errPatchManager }

// patchAs changes session or channel id as p says, for cl (channel.update, channel.delete,
// PATCH internal/sessions/{id}).
func (s *Server) patchAs(ctx context.Context, cl caller, id string, p api.SessionPatch) error {
	ch, isChannel := s.ch.Channel(id)
	if !isChannel && p.Color != nil {
		return fmt.Errorf("%w: color is read-only for agents", session.ErrBadRequest)
	}
	// A guest: of a channel it acts in, or an agent there, what a member changes (guestPatch);
	// an agent of its turn names its own session.
	guest := !s.nonGuest(cl) && (cl.session == "" || cl.session != id)
	if !guest || !s.guestSteers(cl, id) {
		if _, err := s.using(cl, id); err != nil {
			return err
		}
	}
	if guest {
		if err := s.guestPatch(cl, id, p); err != nil {
			return err
		}
	}
	// A channel named as it is already (channel.create's data.name, given as it was made):
	// nothing to change.
	if isChannel && p.Name != nil && *p.Name == ch.Name && (p == api.SessionPatch{Name: p.Name}) {
		return nil
	}
	// A channel: whoever manages it, an agent not in it too (managesChannel); a session: inChannel.
	if err := s.managesChannel(cl, id); err != nil {
		return err
	}
	if p.Cwd != nil {
		if err := s.needNonGuest(cl); err != nil {
			return err
		}
		cwd, err := s.localDir(ctx, cl, *p.Cwd)
		if err != nil {
			return err
		}
		p.Cwd = &cwd
	}
	// An agent's name: cleaned as a title line is. A channel takes it whoever named it before
	// (kumo, 2026-12-06), and keeps who did (Channel.NamedBy); a session's name a person gave stays.
	if p.Name != nil && (cl.agent || cl.session != "") {
		p.ByAgent = true
	}
	p.By = cl.ID()
	if cl.session != "" {
		p.By = s.agentID(cl.session)
	}
	if isChannel && p.Archived != nil {
		if err := s.archiveChannelSet(ctx, cl, []string{id}, *p.Archived); err != nil {
			return err
		}
		p.Archived = nil
	}
	err := s.patch(ctx, id, p)
	if errors.Is(err, errPatchManager) {
		return errors.Unwrap(err)
	}
	return err
}

// localDir resolves a local directory for a working session. Clearing the
// override selects this node's scratch folder, regardless of the caller's cwd.
func (s *Server) localDir(ctx context.Context, c caller, path string) (string, error) {
	if path == "" {
		return s.scratchAt(ctx, "")
	}
	dir, err := s.hostPath(c, path)
	if err != nil {
		return "", err
	}
	dir = filepath.Clean(dir)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() || !filepath.IsAbs(dir) {
		return "", fmt.Errorf("%w: not a directory: %q", session.ErrBadRequest, path)
	}
	return dir, nil
}

// patch changes session or channel id as req says (patchAs).
func (s *Server) patch(ctx context.Context, id string, req api.SessionPatch) error {
	// Archiving is the shown marker's, and stops a hosted agent: the sessions' (Archive, of
	// wherever it runs); the sessions hung under it go with it (ir archive too).
	if req.Archived != nil {
		before := s.st.NameRevision()
		if err := s.ss.Archive(ctx, id, *req.Archived); err != nil {
			return managerErr{err}
		}
		if *req.Archived {
			s.drainPendingUnseats(ctx)
		}
		if !*req.Archived && s.st.NameRevision() != before {
			s.membersChanged()
		}
		req.Archived = nil
	}
	if req.Detach != nil && *req.Detach {
		if err := s.m.Detach(ctx, id); err != nil {
			return managerErr{err}
		}
	}
	req.Detach = nil
	ch, isChannel := s.ch.Channel(id)
	movedTo := req.Workspace
	explicitCwd := req.Cwd != nil
	if isChannel && (req.Name != nil || req.Cwd != nil) {
		// An agent's title for it, as a session's is taken: one line, without the quotes around it.
		if req.ByAgent && req.Name != nil {
			*req.Name = transcript.CleanName(*req.Name)
		}
		ids := []string{id}
		if req.Cwd != nil {
			// Only agents started here that still follow this channel's directory
			// move with it. Attached sessions and explicit overrides stay put.
			for _, sid := range s.ch.Agents(id) {
				if s.own != nil {
					if s.own.HomeOf(sid) != s.ownFullChannel(id) {
						continue
					}
				} else if sp := s.spawnedOf(sid); sp == nil || sp.Channel != id {
					continue
				}
				st, ok := s.m.Where(sid)
				if !ok || st.Computer != "" || ch.Machine != "" || st.Cwd != ch.Cwd {
					continue
				}
				if err := s.m.SetCwd(ctx, sid, *req.Cwd); err != nil {
					return managerErr{err}
				}
				ids = append(ids, sid)
			}
		}
		renamed := req.Name != nil
		if err := s.ch.Update(id, req.Name, req.By, req.Cwd); err != nil {
			return managerErr{err}
		}
		if renamed && s.own != nil {
			s.own.OnChannelRenamed(ctx, id)
		}
		req.Name, req.Cwd = nil, nil
		s.m.Refresh(ids)
	} else if req.Cwd != nil {
		if s.own != nil {
			if archOnly, _ := s.own.IsArchivedOnly(id); archOnly {
				return &access.Denied{What: "changing this agent's folder", Rule: "all channels this agent is in are archived"}
			}
		}
		if err := s.m.SetCwd(ctx, id, *req.Cwd); err != nil {
			return managerErr{err}
		}
		req.Cwd = nil
		s.m.Refresh([]string{id})
	}
	if req == (api.SessionPatch{ByAgent: req.ByAgent, By: req.By}) {
		return nil // nothing more to change
	}
	if err := s.m.Patch(id, req); err != nil {
		return err
	}
	// Moving a local channel into another group updates the channel's own default directory for
	// newly added local agents, while leaving all existing agents in the channel untouched (kumo,
	// 2026-12-14).
	if isChannel && movedTo != nil && *movedTo > 0 && !explicitCwd && ch.Machine == "" {
		if ws, err := s.st.Workspace(*movedTo); err == nil {
			dir := place.FromKey(ws.Path)
			var nextCwd string
			if dir.App == "" && dir.Path != "" {
				nextCwd = dir.Path
			} else {
				nextCwd, _ = s.scratchAt(ctx, "")
			}
			if nextCwd != "" && nextCwd != ch.Cwd {
				if err := s.ch.Update(id, nil, "", &nextCwd); err != nil {
					s.logf("server: channel %s move cwd: %v", id, err)
				} else {
					s.m.Refresh([]string{id})
				}
			}
		}
	}
	return nil
}

func (s *Server) discoverDone(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.discoverError(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) discoverError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case fault.Of(err) != nil:
		s.error(w, r, err)
	case errors.Is(err, fs.ErrNotExist):
		refuse(w, fault.NoSuchPath, err.Error())
	case errors.Is(err, fs.ErrExist):
		refuse(w, fault.Exists, err.Error())
	case errors.Is(err, fs.ErrPermission):
		refuse(w, fault.SystemDenied, err.Error())
	default:
		// The rest are what was asked: not a folder, not a folder name, no name.
		refuse(w, fault.BadRequest, err.Error())
	}
}
