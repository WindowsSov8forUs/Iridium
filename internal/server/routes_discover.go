package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// discoverRoutes are the workspaces, what lies over a session, and the folder picker
// (docs/api.md "工作区和目录"). Only when the server has a discovery index; the folder picker always
// (another machine's folders need none).
func (s *Server) discoverRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/folders", s.folders)
	mux.HandleFunc("POST /v1/internal/folders", s.makeFolder)
	if s.Discover == nil {
		return
	}
	// Folder groups here are made as sessions go in them, or by hand; one of a folder at a
	// computer joined here by hand alone (kumo, 2026-12-08). Their names, order: the panels'. A
	// session's place (Satori's channel.update), a folder's marks (channel.update of
	// folder:<path>) are Satori's.
	mux.HandleFunc("POST /v1/internal/guilds", s.createGuild)
	mux.HandleFunc("PATCH /v1/internal/guilds/{id}", s.nonGuestOnly(s.patchGuild))
	mux.HandleFunc("GET /v1/internal/guilds/{id}/avatar", s.guildAvatar)
	mux.HandleFunc("PUT /v1/internal/guilds/{id}/avatar", s.nonGuestOnly(s.guildAvatar))
	mux.HandleFunc("DELETE /v1/internal/guilds/{id}/avatar", s.nonGuestOnly(s.guildAvatar))
	mux.HandleFunc("PUT /v1/internal/guilds/order", s.nonGuestOnly(s.putGuildOrder))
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
	g, err := s.Discover.CreateWorkspace(path, req.Name, req.Color)
	if err != nil {
		s.discoverError(w, err)
		return
	}
	if path != "" {
		s.adoptInto(r.Context(), g.ID)
	}
	reply(w, http.StatusOK, g)
}

// guildPath validates the same place on creation and rebinding. A group on this
// Iridium is either unbound ("") or bound to a folder on this host.
func (s *Server) guildPath(w http.ResponseWriter, r *http.Request, path string) (string, bool) {
	c := callerOf(r)
	if path == "" {
		if err := s.needNonGuest(c); err != nil {
			s.error(w, err)
			return "", false
		}
		return "", true
	}
	if strings.TrimSpace(path) == "" {
		fail(w, http.StatusBadRequest, "no folder path")
		return "", false
	}
	at, _, err := s.placeOf(c, path)
	if err == nil && at.Kind != placeHere {
		if at.Kind == placeNode || at.Kind == placeCaller {
			refuse(w, http.StatusForbidden, "outside", "another Iridium's folders are grouped there")
			return "", false
		}
		refuse(w, http.StatusForbidden, "outside", "a group can only bind to a folder on this computer")
		return "", false
	}
	if err == nil {
		err = s.needNonGuest(c)
	}
	if err != nil {
		s.error(w, err)
		return "", false
	}
	fold, err := s.folder(r.Context(), caller{}, localAt(""))
	if err != nil {
		s.error(w, err)
		return "", false
	}
	p, err := s.pathAt(c, fold, path)
	if err != nil {
		s.error(w, err)
		return "", false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	st, err := fold.Stat(ctx, p)
	switch {
	case err != nil && folder.IsComputer(err):
		s.remoteError(w, err)
		return "", false
	case errors.Is(err, fs.ErrNotExist):
		refuse(w, http.StatusUnprocessableEntity, "no_such_path", err.Error())
		return "", false
	case err != nil:
		s.fileError(w, err)
		return "", false
	case st.Type != "dir":
		fail(w, http.StatusBadRequest, "not a folder: "+p)
		return "", false
	}
	return place.Key(place.Place{Path: p}), true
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
		if row.Workspace != 0 || row.Cwd == "" || row.Subagent || s.Discover.HolderOf(place.Key(place.Place{App: row.Computer, Path: row.Cwd})) != ws {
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
		fail(w, http.StatusBadRequest, "bad workspace id")
		return 0, false
	}
	return id, true
}

// patchGuild edits a group without moving the channels assigned to it.
func (s *Server) patchGuild(w http.ResponseWriter, r *http.Request) {
	id, ok := workspaceID(w, r)
	if !ok {
		return
	}
	var req api.GuildPatch
	if !readJSON(w, r, &req) {
		return
	}
	var err error
	if req.Path != nil {
		if _, e := s.st.Workspace(id); e != nil {
			s.discoverError(w, e)
			return
		}
		path, ok := s.guildPath(w, r, *req.Path)
		if !ok {
			return
		}
		req.Path = &path
	}
	if req.Name != nil || req.Path != nil {
		err = s.Discover.UpdateWorkspace(id, req.Name, req.Path)
		if err == nil && req.Path != nil && *req.Path != "" {
			s.adoptInto(r.Context(), id)
		}
	}
	if err == nil && req.Color != nil {
		err = s.Discover.SetWorkspaceColor(id, *req.Color)
	}
	if err == nil && req.Position != nil {
		err = s.Discover.MoveGroup(id, *req.Position)
	}
	s.discoverDone(w, err)
}

func (s *Server) guildAvatar(w http.ResponseWriter, r *http.Request) {
	id, ok := workspaceID(w, r)
	if !ok {
		return
	}
	if !s.seesGuild(callerOf(r), id) {
		refuse(w, http.StatusUnprocessableEntity, "no_such_guild", "no such group")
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
			s.fault(w, e)
			return
		}
		if !ok {
			refuse(w, http.StatusNotFound, "not_found", "no avatar")
			return
		}
		serveFace(w, r, img, v)
		return
	}
	if err != nil {
		s.fault(w, err)
		return
	}
	s.Discover.Changed()
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// putGuildOrder persists the sidebar's group order (local and linked node folder groups).
func (s *Server) putGuildOrder(w http.ResponseWriter, r *http.Request) {
	var req api.GuildOrder
	if !readJSON(w, r, &req) {
		return
	}
	if s.Discover == nil {
		s.discoverDone(w, errNotIndexed)
		return
	}
	s.discoverDone(w, s.Discover.SetGroupOrder(req.Keys))
}

// errNotIndexed: no discovery index here (the session manager alone, in tests).
var errNotIndexed = errors.New("sessions are not indexed here")

// errPatchManager wraps an error of the session manager's in patch (the rest are Discover's).
var errPatchManager = errors.New("session")

type managerErr struct{ err error }

func (e managerErr) Error() string        { return e.err.Error() }
func (e managerErr) Unwrap() error        { return e.err }
func (e managerErr) Is(target error) bool { return target == errPatchManager }

// patchAs changes session or channel id as p says, for cl (channel.update, channel.delete,
// PATCH internal/sessions/{id}).
func (s *Server) patchAs(ctx context.Context, cl caller, id string, p api.SessionPatch) error {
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
	if ch, is := s.ch.Channel(id); is && p.Name != nil && *p.Name == ch.Name && (p == api.SessionPatch{Name: p.Name}) {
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
		p.By = ident.AgentOf(s.self, cl.session)
	}
	// Its colour: where it runs (Sessions.PatchAgent: another Iridium's kept there), once the
	// rest is done.
	color := p.Color
	p.Color = nil
	err := s.patch(ctx, id, p)
	if errors.Is(err, errPatchManager) {
		return errors.Unwrap(err)
	}
	if err == nil && color != nil {
		err = s.ss.PatchAgent(ctx, id, sessions.AgentPatch{Color: color})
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
		if err := s.ss.Archive(ctx, id, *req.Archived); err != nil {
			return managerErr{err}
		}
		req.Archived = nil
	}
	if req.Detach != nil && *req.Detach {
		if err := s.m.Detach(ctx, id); err != nil {
			return managerErr{err}
		}
	}
	req.Detach = nil
	if ch, is := s.ch.Channel(id); is && (req.Name != nil || req.Cwd != nil) {
		// An agent's title for it, as a session's is taken: one line, without the quotes around it.
		if req.ByAgent && req.Name != nil {
			*req.Name = transcript.CleanName(*req.Name)
		}
		ids := []string{id}
		if req.Cwd != nil {
			// Only agents started here that still follow this channel's directory
			// move with it. Attached sessions and explicit overrides stay put.
			for _, sid := range s.ch.Agents(id) {
				if sp := s.spawnedOf(sid); sp == nil || sp.Channel != id {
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
		if err := s.ch.Update(id, req.Name, req.By, req.Cwd); err != nil {
			return managerErr{err}
		}
		req.Name, req.Cwd = nil, nil
		s.m.Refresh(ids)
	} else if req.Cwd != nil {
		if err := s.m.SetCwd(ctx, id, *req.Cwd); err != nil {
			return managerErr{err}
		}
		req.Cwd = nil
		s.m.Refresh([]string{id})
	}
	if req == (api.SessionPatch{ByAgent: req.ByAgent, By: req.By}) {
		return nil // nothing more to change
	}
	if s.Discover == nil {
		return managerErr{errNotIndexed}
	}
	return s.Discover.Patch(id, req)
}

func (s *Server) discoverDone(w http.ResponseWriter, err error) {
	if err != nil {
		s.discoverError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) discoverError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNoWorkspace):
		refuse(w, http.StatusUnprocessableEntity, "no_such_workspace", err.Error())
	case errors.Is(err, fs.ErrNotExist):
		refuse(w, http.StatusUnprocessableEntity, "no_such_path", err.Error())
	case errors.Is(err, store.ErrWorkspacePath), errors.Is(err, fs.ErrExist), errors.Is(err, store.ErrUserNamed):
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, fs.ErrPermission):
		refuse(w, http.StatusForbidden, "outside", err.Error())
	default:
		// The rest are what was asked: not a folder, not a folder name, no name.
		fail(w, http.StatusBadRequest, err.Error())
	}
}
