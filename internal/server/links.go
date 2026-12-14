package server

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/computer/join"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Server connections (服务端连接, docs/link.md): this Iridium dials out to another one over Satori
// and offers agents of its own there (package link). Here: their routes (a person in person,
// as the public address's), and the server as what a link needs of it (serverlink.Local).

// linkRoutes are the links' routes: a person not a guest, in person (admin): never an agent's ir,
// never an app. The TOKEN goes in and never out.
func (s *Server) linkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/link/access", s.getLinkAccess)
	mux.HandleFunc("GET /v1/internal/serverlinks", s.admin(func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, s.linkViews(callerOf(r)))
	}))
	mux.HandleFunc("POST /v1/internal/serverlinks", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var req serverlink.NewLink
		if !readJSON(w, r, &req) {
			return
		}
		l, err := serverlink.Check(req)
		if err == nil {
			err = s.checkOffers(l.Offered)
		}
		if err == nil {
			err = s.checkGroups(l.Groups)
		}
		if err != nil {
			refuse(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		// A name given is what that Iridium is called here (its app's): refused as the gate
		// refuses an app's name, before anything is made.
		if l.Named {
			if l.Name, err = s.peerName(l.Name, l.URL); err != nil {
				s.gateDone(w, err)
				return
			}
		}
		if l.Token == "" {
			// It pairs at B, by this Iridium's name there: the one given, else its own.
			// Its own: who makes the link (kumo, 2026-12-05: an Iridium is named as a person is,
			// never by its address); nobody named (the host's ir), its address's host.
			l.As = appName(cmp.Or(l.As, s.ownName()))
		}
		if req.V == 2 {
			c := callerOf(r)
			if !webPerson(c) || req.Token != "" {
				forbid(w, errApprove)
				return
			}
			l.By = &api.PairLogin{ID: c.ID(), Name: c.Name}
			l.Requested = req.Back
		} else if req.V > 1 || req.Back != nil {
			fail(w, 400, "unsupported pairing version")
			return
		}
		v, err := s.links.Add(l)
		if err != nil {
			s.error(w, err)
			return
		}
		// Linked again to the same address: that Iridium's app here, kept, takes the name given.
		if info, ok := s.gate().Endpoint(v.App); l.Named && v.App != "" && ok && info.Name != l.Name {
			if _, err := s.gate().UpdateProfile(v.App, gate.Profile{Name: &l.Name}); err != nil {
				s.logf("server: link %s: its app's name: %v", v.ID, err)
			} else {
				s.terminalsChanged()
			}
		}
		s.logf("server: %s linked this Iridium to %s (%s)", callerOf(r).Name, l.URL, l.ID)
		reply(w, http.StatusOK, v)
	}))
	// What a link shares, changed: its folder groups (linkshared.go).
	mux.HandleFunc("PATCH /v1/internal/serverlinks/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var req api.ServerLinkPatch
		if !readJSON(w, r, &req) {
			return
		}
		id := r.PathValue("id")
		if req.Groups != nil && (req.All == nil || !*req.All) {
			gs, err := serverlink.CheckGroups(*req.Groups)
			if err == nil {
				err = s.checkGroups(gs)
			}
			if err != nil {
				refuse(w, http.StatusBadRequest, "bad_request", err.Error())
				return
			}
			req.Groups = &gs
		}
		if req.Groups != nil || req.All != nil || req.On != nil || req.Offered != nil {
			if _, ok := s.links.Outgoing(id); !ok {
				refuse(w, 422, "no_such_link", serverlink.ErrNoLink.Error())
				return
			}
			if err := s.links.SetScope(id, req); err != nil {
				if errors.Is(err, serverlink.ErrBad) {
					fail(w, 400, err.Error())
					return
				}
				if errors.Is(err, serverlink.ErrNoLink) {
					refuse(w, http.StatusUnprocessableEntity, "no_such_link", err.Error())
					return
				}
				s.error(w, err)
				return
			}

			s.accessUpdated("link:"+id, "")
		}
		vs := s.linkViews(callerOf(r))
		i := slices.IndexFunc(vs, func(v serverlink.View) bool { return v.ID == id })
		if i < 0 {
			refuse(w, http.StatusUnprocessableEntity, "no_such_link", serverlink.ErrNoLink.Error())
			return
		}
		reply(w, http.StatusOK, vs[i])
	}))
	// A pairing that ended (denied, expired, refused) asked of B again: by the name given (as),
	// else the one it asked by.
	mux.HandleFunc("POST /v1/internal/serverlinks/{id}/pair", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			As string `json:"as,omitempty"`
		}
		if r.ContentLength != 0 && !readJSON(w, r, &req) {
			return
		}
		as := ""
		if strings.TrimSpace(req.As) != "" {
			as = appName(req.As)
		}
		switch err := s.links.Pair(r.PathValue("id"), as); {
		case errors.Is(err, serverlink.ErrNoLink):
			refuse(w, http.StatusUnprocessableEntity, "no_such_link", err.Error())
		case errors.Is(err, serverlink.ErrBad):
			refuse(w, http.StatusBadRequest, "bad_request", err.Error())
		case err != nil:
			s.error(w, err)
		default:
			reply(w, http.StatusOK, map[string]any{"ok": true})
		}
	}))
	// B's app here goes with it (its TOKEN void, so B's link back ends too), unless another link
	// is B's still: an app a link left would hold B's name here, and B is never taken back by it.
	mux.HandleFunc("DELETE /v1/internal/serverlinks/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		app := ""
		if i := slices.IndexFunc(s.links.List(), func(v serverlink.View) bool { return v.ID == id }); i >= 0 {
			app = s.links.List()[i].App
		}
		if err := s.removeLink(id); err != nil {
			if errors.Is(err, serverlink.ErrNoLink) {
				refuse(w, http.StatusUnprocessableEntity, "no_such_link", err.Error())
				return
			}
			s.error(w, err)
			return
		}
		if info, ok := s.gate().Endpoint(app); app != "" && ok && info.Type == linkAppType &&
			!slices.ContainsFunc(s.links.List(), func(v serverlink.View) bool { return v.App == app }) {
			if err := s.gate().Revoke(app); err != nil {
				s.logf("server: link %s: its app %s: %v", id, app, err)
			} else {
				s.logf("server: link %s removed, and %s with it (%s)", id, info.Name, app)
				s.terminalsChanged()
			}
		}
		reply(w, http.StatusOK, map[string]any{"ok": true})
	}))
}

func (s *Server) removeLink(id string) error {
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	l, _ := s.links.Get(id)
	if err := s.links.Remove(id); err != nil {
		return err
	}
	s.enforce(accessChange{machine: "link:" + l.App})
	s.receivedAccess.Delete(l.App)
	return s.st.DropAccess("link:" + id)
}

// linkViews are the links as listed: each by the name of its Iridium's app here, once it is one
// (renamed here, docs/link.md "名字").
func (s *Server) linkViews(c caller) []serverlink.View {
	vs := slices.DeleteFunc(s.links.List(), func(v serverlink.View) bool { _, ok := s.links.Outgoing(v.ID); return !ok })
	g := s.gate()
	for i, v := range vs {
		if v.Pairing != "" {
			if l, ok := s.links.Get(v.ID); ok && l.By != nil && l.By.ID != c.ID() {
				vs[i].Code, vs[i].Confirm = "", ""
			}
		}
		if info, ok := g.Endpoint(v.App); v.App != "" && ok {
			vs[i].Name = info.Name
		}
	}
	return vs
}

// peerName is name, given as a link to url is made, as what that Iridium is called here: one no
// app has, or the one its own app here has (a link to url there already, made again). Else the
// gate's error: an app left by a link taken away is not taken back by its name.
func (s *Server) peerName(name, url string) (string, error) {
	g := s.gate()
	n, err := g.CheckName(name, linkAppType)
	if !errors.Is(err, gate.ErrNameTaken) {
		return n, err
	}
	if info, ok := g.FindAppWhere(name, isNode); ok &&
		slices.ContainsFunc(s.links.List(), func(v serverlink.View) bool { return v.App == info.ID && v.URL == url }) {
		return info.Name, nil
	}
	return "", err
}

// serverNameKey keeps this Iridium's own name, if it was given one.
const serverNameKey = "server:name"

// ownName is what this Iridium is called at another: its own name, else this machine's. Never
// its address, nor the name of the person who linked it: two Iridiums of one person were both
// that person (kumo, 2026-12-05).
func (s *Server) ownName() string {
	return cmp.Or(strings.TrimSpace(s.st.Kept(serverNameKey)), join.MachineName())
}

// checkOffers: each offer is a kind of agent this Iridium runs (never a role).
func (s *Server) checkOffers(os []serverlink.Offer) error {
	for _, o := range os {
		if !slices.ContainsFunc(agents.Describe(), func(a api.AgentInfo) bool { return a.Agent == o.Agent }) {
			return errors.New("offered " + o.Login + ": no agent " + string(o.Agent) + " (GET internal/agents)")
		}
	}
	return nil
}

// openLinks makes the links kept in the state directory (not run yet: startLinks).
func (s *Server) openLinks() {
	path := ""
	if dir := s.cfg.StatePath(); dir != "" {
		path = filepath.Join(dir, serverlink.FileName)
	}
	m, err := serverlink.New(path, linkLocal{s}, s.logf)
	if err != nil {
		s.logf("server: links: %v", err)
	}
	m.OnTokens = s.reloadSecrets
	m.OnChange = s.terminalsChanged
	m.InitAccess = func(l serverlink.Link, who string) error {
		if who != "" {
			return s.st.ChangeAccess("link:"+l.ID, who, "", &store.Access{Bash: true})
		}
		cur, err := s.st.AccessList("link:" + l.ID)
		if err != nil || len(cur.Users) > 0 {
			return err
		}
		return s.st.ChangeAccess("link:"+l.ID, l.App+"/*", "", &store.Access{Bash: true})
	}
	m.OnAccess = s.publishLinkAccess
	s.links = m
	if s.linkc == nil {
		s.linkc = m
	}
	s.linkc.OnEvent(s.remoteEvent)
}

// linkLocal is the server as a link's Local.
type linkLocal struct{ s *Server }

// linkAppType is the type B is shown as here: an Iridium.
const linkAppType = gate.TypeIridium

func (x linkLocal) Peer(app, name string) (string, error) {
	g := x.s.gate()
	if app != "" {
		if info, ok := g.Endpoint(app); ok && info.Kind == gate.KindChannel {
			return app, nil
		}
	}
	// A new app by B's name here, by B's node ID where it is known (pairAfter: app). A name taken
	// is refused, never taken over nor numbered (kumo, 2026-12-06): the link's name is changed
	// here, and B is made again by it; an ID another kind of app has, refused.
	var info gate.EndpointInfo
	var err error
	if app != "" {
		info, _, err = g.CreateAppID(app, appName(name), linkAppType)
	} else {
		info, _, err = g.CreateApp(appName(name), linkAppType)
	}
	if errors.Is(err, gate.ErrNameTaken) {
		return "", fmt.Errorf("%w: %w", serverlink.ErrNameTaken, err)
	}
	if err != nil {
		return "", err
	}
	x.s.logf("server: %s is an app here as %s (%s)", name, info.Name, info.ID)
	return info.ID, nil
}

// appName is name as an app's may be (gate.NormalizeName): what may not be in one left out, at
// most gate.MaxNameLen-1 characters (a digit may follow); nothing left, "linked".
func appName(name string) string {
	var out []rune
	for _, r := range strings.TrimSpace(name) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '-' || r == '_' || r == '.' || r == ' ' {
			out = append(out, r)
		}
	}
	if len(out) >= gate.MaxNameLen {
		out = out[:gate.MaxNameLen-1]
	}
	n, err := gate.NormalizeName(string(out))
	if err != nil {
		return "linked"
	}
	return n
}

// Node is this Iridium's node ID (docs/node.md "身份"), told B as it pairs.
func (x linkLocal) Node() string { return x.s.self }

// Origin: public.origin, or (a test's) linkOrigin, the address another Iridium links back to.
func (x linkLocal) Origin() string { return cmp.Or(x.s.origin(), x.s.linkOrigin) }

// Back: B as an app here with a TOKEN of its own (a new one: the one it had, if any, is void),
// its offered logins approved here as the person who made the link allowed B with them.
func (x linkLocal) Back(app, name string, logins []api.PairLogin) (string, string, error) {
	s := x.s
	app, err := x.Peer(app, name)
	if err != nil {
		return "", "", err
	}
	_, tok, err := s.gate().RenewToken(app)
	if err != nil {
		return "", "", err
	}
	if err := s.pairLogins(app, api.Need{Pair: &api.PairRequest{Logins: cleanPair(api.PairRequest{Logins: logins}).Logins}}); err != nil {
		return "", "", err
	}
	s.terminalsChanged()
	return app, tok, nil
}

func (x linkLocal) Face() []byte {
	img, _, ok, err := x.s.st.Avatar(serverFaceKey)
	if err != nil || !ok {
		return nil
	}
	return img
}

func (x linkLocal) PeerFace(app string, img []byte) error {
	if _, err := x.s.gate().UpdateProfile(app, gate.Profile{Avatar: img}); err != nil {
		return err
	}
	x.s.terminalsChanged()
	return nil
}
