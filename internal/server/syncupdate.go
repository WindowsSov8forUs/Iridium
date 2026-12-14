package server

// 同步更新 (kumo #765, #771, #798, 2026-12-11; docs/link.md "同步更新"): one switch on a Link's page
// turns updating with that Iridium on or off on both sides at once: each installs by itself the
// newer release the other runs (package update, Options.Follow). Turned here, it is asked of that
// one first, as this Iridium itself (its link's TOKEN), which sets its own half; turned on, that
// one not reached, neither changes (节点离线); turned off, this one's half goes all the same.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/version"
)

// errSyncOffline: the other Iridium is not reached; 同步更新 not turned on.
var errSyncOffline = errors.New("the other Iridium is not reached: 同步更新 not turned on")

const syncUpdatePath = "/v1/internal/link/update"
const syncNotifyTimeout = 5 * time.Second

type syncUpdateNotice struct {
	Version string `json:"version"`
}

func (s *Server) syncRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /v1/internal/apps/{id}/sync", s.syncPut)
	mux.HandleFunc("POST /v1/internal/link/update", s.syncUpdate)
}

// syncPut is PUT internal/apps/{id}/sync: 同步更新 with Iridium {id} (its app here) on or off. By one
// not a guest here (panel): asked of that one, then kept here; by that Iridium itself (its link's
// TOKEN, the app {id}): kept here alone.
func (s *Server) syncPut(w http.ResponseWriter, r *http.Request) {
	c, app := callerOf(r), r.PathValue("id")
	theirs := c.App == app && c.Login == "" && !c.byAgent()
	if !theirs && !s.bashUser(c) {
		s.error(w, errGuest)
		return
	}
	if info, ok := s.gate().Endpoint(app); !ok || info.Type != linkAppType {
		fail(w, http.StatusBadRequest, "no linked Iridium "+app)
		return
	}
	var req api.SyncSet
	if !readJSON(w, r, &req) {
		return
	}
	if !theirs {
		if err := s.syncThere(r, app, req); err != nil && (req.On || !errors.Is(err, errSyncOffline)) {
			switch {
			case errors.Is(err, errSyncOffline):
				refuse(w, http.StatusConflict, "node_offline", err.Error())
			case !answerNode(w, err):
				s.error(w, err)
			}
			return
		}
	}
	if err := s.SaveConfig(func(cf *config.Config) {
		cf.Update.Sync = slices.DeleteFunc(cf.Update.Sync, func(x string) bool { return x == app })
		if req.On {
			cf.Update.Sync = append(cf.Update.Sync, app)
		}
	}); err != nil {
		s.error(w, err)
		return
	}
	s.logf("server: 同步更新 with %s %s (%s)", app, map[bool]string{true: "on", false: "off"}[req.On], c.Name)
	if req.On && s.Updater != nil {
		s.Updater.Poke()
	}
	if !req.On {
		s.cmu.Lock()
		if !slices.Contains(s.cfg.Update.Sync, app) {
			delete(s.syncTargets, app)
		}
		s.cmu.Unlock()
	}
	reply(w, http.StatusOK, s.settings())
}

// syncThere asks Iridium app to set its half of 同步更新 with this one, as this Iridium itself.
func (s *Server) syncThere(r *http.Request, app string, req api.SyncSet) error {
	if s.linkc == nil {
		return errSyncOffline
	}
	id, linked := s.linkc.Of(app)
	if !linked || !s.linkc.Online(id) {
		return errSyncOffline
	}
	body := `{"on":false}`
	if req.On {
		body = `{"on":true}`
	}
	out, err := http.NewRequestWithContext(r.Context(), http.MethodPut, "/v1/internal/apps/"+url.PathEscape(s.self)+"/sync", strings.NewReader(body))
	if err != nil {
		return err
	}
	out.Header.Set("Content-Type", "application/json")
	resp, err := s.linkc.Send(r.Context(), id, nil, out)
	if errors.Is(err, serverlink.ErrOffline) {
		return errSyncOffline
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return &nodeAnswer{status: resp.StatusCode, body: raw}
	}
	return nil
}

// notifySyncUpdate tells each online Iridium this one syncs with what it is about to install.
func (s *Server) notifySyncUpdate(target string) {
	if s.linkc == nil {
		return
	}
	s.cmu.Lock()
	apps := slices.Clone(s.cfg.Update.Sync)
	s.cmu.Unlock()
	body, _ := json.Marshal(syncUpdateNotice{Version: target})
	for _, app := range apps {
		id, ok := s.linkc.Of(app)
		if !ok || !s.linkc.Online(id) {
			continue
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), syncNotifyTimeout)
			defer cancel()
			out, err := http.NewRequestWithContext(ctx, http.MethodPost, syncUpdatePath, bytes.NewReader(body))
			if err != nil {
				s.logf("server: update notice to %s: %v", app, err)
				return
			}
			out.Header.Set("Content-Type", "application/json")
			resp, err := s.linkc.Send(ctx, id, nil, out)
			if err != nil {
				s.logf("server: update notice to %s: %v", app, err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				s.logf("server: update notice to %s: HTTP %d", app, resp.StatusCode)
			}
		}()
	}
}

func (s *Server) syncUpdate(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.ownLinkToken(c) {
		forbid(w, errors.New("another Iridium's own TOKEN only"))
		return
	}
	var req syncUpdateNotice
	if !readJSON(w, r, &req) {
		return
	}
	if !version.IsTagged(req.Version) {
		fail(w, http.StatusBadRequest, "a release version is required")
		return
	}
	s.cmu.Lock()
	if !slices.Contains(s.cfg.Update.Sync, c.App) {
		s.cmu.Unlock()
		refuse(w, http.StatusConflict, "sync_off", "sync updates are disabled for this Iridium")
		return
	}
	if s.syncTargets == nil {
		s.syncTargets = make(map[string]string)
	}
	s.syncTargets[c.App] = req.Version
	s.cmu.Unlock()
	if s.Updater != nil {
		s.Updater.Poke()
	}
	w.WriteHeader(http.StatusNoContent)
}

// Follow supplies the updater with each synced Iridium's announced target and last hello version.
// The two can differ while the other Iridium is downloading or offline.
func (s *Server) Follow() []string {
	s.cmu.Lock()
	apps := slices.Clone(s.cfg.Update.Sync)
	targets := make([]string, len(apps))
	for i, app := range apps {
		targets[i] = s.syncTargets[app]
	}
	s.cmu.Unlock()
	var out []string
	for i, app := range apps {
		if info, ok := s.gate().Endpoint(app); !ok || !isNode(info) {
			continue
		}
		for _, v := range []string{targets[i], s.standOf(app).Version} {
			if v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}
