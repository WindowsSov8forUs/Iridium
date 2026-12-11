package server

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/place"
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
	mux.HandleFunc("PATCH /v1/internal/guilds/{id}", s.manages(s.patchGuild))
}

// createGuild is POST /v1/internal/guilds {path, name?}: the folder group of a folder there now;
// here by a manager, at a computer joined here by its owner (not one it is shared with); an agent
// as the person whose turn it is. Another
// Iridium's folders are grouped there (its shared groups show here as its own). The rows in none whose folder it is the deepest group
// of go in it (none put there by hand). It answers the group (api.Workspace).
func (s *Server) createGuild(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	var req api.NewGuild
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		fail(w, http.StatusBadRequest, "no folder path")
		return
	}
	at, _, err := s.placeOf(c, req.Path)
	computer := at.ID
	if err == nil && computer != "" {
		if at.Kind == placeNode {
			refuse(w, http.StatusForbidden, "outside", "another Iridium's folders are grouped there")
			return
		}
		computer, err = s.computerRef(computer)
	}
	if err == nil {
		err = s.groupsAt(c, computer)
	}
	if err != nil {
		s.error(w, err)
		return
	}
	fold, err := s.folder(r.Context(), caller{}, localAt(computer))
	if err != nil {
		s.error(w, err)
		return
	}
	p, err := s.pathAt(c, fold, req.Path)
	if err != nil {
		s.error(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	st, err := fold.Stat(ctx, p)
	switch {
	case err != nil && folder.IsComputer(err):
		s.remoteError(w, err)
		return
	case errors.Is(err, fs.ErrNotExist):
		refuse(w, http.StatusUnprocessableEntity, "no_such_path", err.Error())
		return
	case err != nil:
		s.fileError(w, err)
		return
	case st.Type != "dir":
		fail(w, http.StatusBadRequest, "not a folder: "+p)
		return
	}
	g, err := s.Discover.CreateWorkspace(place.Key(place.Place{App: computer, Path: p}), req.Name)
	if err != nil {
		s.discoverError(w, err)
		return
	}
	s.adoptInto(r.Context(), g.ID)
	reply(w, http.StatusOK, g)
}

// groupsAt: c may make a folder group at computer ("" here) (createGuild).
func (s *Server) groupsAt(c caller, computer string) error {
	if computer == "" {
		if !s.manager(c) {
			return access.ErrManage
		}
		return nil
	}
	info, ok := s.computerInfo(computer)
	if !ok {
		return s.needNonGuest(c)
	}
	if c.Web() && c.Login == info.Owner {
		return nil
	}
	return &access.Denied{Reason: "a folder group at a computer is made by its owner"}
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

// patchGuild renames a folder group, moves it among the groups, or splits it at its folder.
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
	if req.Name != nil {
		err = s.Discover.RenameWorkspace(id, *req.Name)
	}
	if err == nil && req.Position != nil {
		err = s.Discover.MoveGroup(id, *req.Position)
	}
	s.discoverDone(w, err)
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
	// A channel is named in its row (the channels table).
	if _, is := s.ch.Channel(id); is && req.Name != nil {
		// An agent's title for it, as a session's is taken: one line, without the quotes around it.
		if req.ByAgent {
			*req.Name = transcript.CleanName(*req.Name)
		}
		if err := s.ch.Rename(id, *req.Name, req.By); err != nil {
			return managerErr{err}
		}
		req.Name = nil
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
