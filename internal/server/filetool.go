package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/passthrough"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// fileTool uses the same place resolution and authority as an agent's ir cp.
// The executing computer, not this handler, checks the baseline on a write.
func (s *Server) fileTool(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.session == "" {
		forbid(w, errors.New("a session is required"))
		return
	}
	var req passthrough.FileRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6<<20)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	path, err := passthrough.Place(req.Path)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if name, p, ok := place.Split(path); ok && !strings.Contains(name, "@") {
		path = place.Join(place.At(name, s.ownName()), p)
	}
	fold, p := s.folderPlace(w, r, path)
	if fold == nil {
		return
	}
	if req.Base != "" {
		if s.commitFile(w, r, fold, p, req.Base, req.Data) {
			reply(w, http.StatusOK, passthrough.FileReply{})
		}
		return
	}
	data, err := readAll(r.Context(), fold, p, passthrough.MaxFile)
	if folder.IsNotExist(err) {
		reply(w, http.StatusOK, passthrough.FileReply{Missing: true})
		return
	}
	if err != nil {
		s.folderFault(w, err)
		return
	}
	if len(data) > passthrough.MaxFile {
		fail(w, http.StatusRequestEntityTooLarge, passthrough.ErrLarge.Error())
		return
	}
	reply(w, http.StatusOK, passthrough.FileReply{Data: data})
}

func (s *Server) commitFile(w http.ResponseWriter, r *http.Request, fold folder.Folder, path, base string, data []byte) bool {
	if len(data) > passthrough.MaxFile {
		fail(w, http.StatusRequestEntityTooLarge, passthrough.ErrLarge.Error())
		return false
	}
	err := fold.Commit(r.Context(), path, base, data)
	switch {
	case err == nil:
		return true
	case errors.Is(err, passthrough.ErrChanged), errors.Is(err, fs.ErrExist), wire.IsCode(err, wire.CodeExists):
		fail(w, http.StatusConflict, passthrough.ErrChanged.Error())
	default:
		s.folderFault(w, err)
	}
	return false
}
