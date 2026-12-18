package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/computer/join"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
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
	mux.HandleFunc("POST /v1/internal/serverlinks", s.bashPerson(func(w http.ResponseWriter, r *http.Request) {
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
		if err := s.mayOffer(callerOf(r), offerKinds(l.Offered), nil); err != nil {
			s.forbid(w, r, err)
			return
		}
		if len(l.Users) > 0 {
			c := callerOf(r)
			by := s.can(c.Identity, store.Host)
			master := s.isMasterCaller(c)
			for i := range l.Users {
				u := &l.Users[i]
				u.Who = strings.TrimSpace(u.Who)
				login := u.Who
				if node, rest, cut := strings.Cut(u.Who, "/"); cut {
					if node == "" || rest == "" || strings.Contains(rest, "/") {
						refuse(w, http.StatusBadRequest, "bad_request", "users: invalid login "+u.Who)
						return
					}
					login = rest
				}
				if login != "*" && (!serverlink.ValidLogin(login) || api.Agent(login).Known() || strings.HasPrefix(login, ident.AgentPrefix)) {
					refuse(w, http.StatusBadRequest, "bad_request", "users: invalid login "+u.Who)
					return
				}
				if login == "*" && (u.Admin || u.Bash) {
					s.forbid(w, r, &access.Denied{What: "giving Member to all of an Iridium on " + s.ownName(), Rule: "a wildcard row on a Link grants Restricted access alone"})
					return
				}
				a := store.Access{Admin: u.Admin, Bash: u.Bash, All: u.All, Guilds: u.Guilds, Harness: u.Harness}
				if err := s.checkGrant(&a, by, master, &l, u.Harness != nil); err != nil {
					s.error(w, r, err)
					return
				}
				u.Admin, u.Bash, u.All, u.Guilds = a.Admin, a.Bash, a.All, a.Guilds
			}
		}
		// A name given is what that Iridium is called here (its app's): refused as the gate
		// refuses an app's name, before anything is made.
		if l.Named {
			if l.Name, err = s.peerName(l.Name, l.URL); err != nil {
				s.gateDone(w, r, err)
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
				s.forbid(w, r, errApprove)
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
			s.error(w, r, err)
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
	mux.HandleFunc("PATCH /v1/internal/serverlinks/{id}", s.bashPerson(func(w http.ResponseWriter, r *http.Request) {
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
		if req.Groups != nil || req.All != nil || req.On != nil || req.Offered != nil || req.Declined != nil {
			l, ok := s.links.Outgoing(id)
			if !ok {
				refuse(w, 422, "no_such_link", serverlink.ErrNoLink.Error())
				return
			}
			if req.Offered != nil {
				if err := s.mayOffer(callerOf(r), offerKinds(*req.Offered), offerKinds(l.Offered)); err != nil {
					s.forbid(w, r, err)
					return
				}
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
				s.error(w, r, err)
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
	mux.HandleFunc("POST /v1/internal/serverlinks/{id}/pair", s.bashPerson(func(w http.ResponseWriter, r *http.Request) {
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
			s.error(w, r, err)
		default:
			reply(w, http.StatusOK, map[string]any{"ok": true})
		}
	}))
	// B's app here goes with it (its TOKEN void, so B's link back ends too), unless another link
	// is B's still: an app a link left would hold B's name here, and B is never taken back by it.
	mux.HandleFunc("DELETE /v1/internal/serverlinks/{id}", s.bashPerson(func(w http.ResponseWriter, r *http.Request) {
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
			s.error(w, r, err)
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
	l, _ := s.links.Get(id)
	// Its pairs end (binds.go), told there while the Link is still up: before the lock, which
	// is never held across a network hop.
	if l.App != "" {
		for _, b := range s.bindRows() {
			if b.Peer == l.App && b.State != store.BindDrop {
				if err := s.st.EndBind(b.Here, b.There); err != nil {
					return err
				}
				s.bindsChanged(b.Here, b.There)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = s.tellDrops(ctx, l.App)
		cancel()
	}
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	if err := s.links.Remove(id); err != nil {
		return err
	}
	// What was not told goes with the Link: it does not come back to be told.
	if l.App != "" {
		for _, b := range s.bindRows() {
			if b.Peer == l.App && b.State == store.BindDrop {
				if _, err := s.st.DropBind(b.Here, b.There); err != nil {
					return err
				}
			}
		}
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

// serverNameKey keeps this Iridium's own name, if it was given one; serverNamesKey its earlier
// ones (JSON), still found as it till another node here takes one (docs/node.md "名字").
const (
	serverNameKey  = "server:name"
	serverNamesKey = "server:names"
)

// ownNamed: n is this node's name, or one it went by that no node here has now.
func (s *Server) ownNamed(n string) bool {
	k := gate.NameKey(n)
	if k == gate.NameKey(s.ownName()) {
		return true
	}
	var old []string
	_ = json.Unmarshal([]byte(s.st.Kept(serverNamesKey)), &old)
	if !slices.ContainsFunc(old, func(o string) bool { return gate.NameKey(o) == k }) {
		return false
	}
	_, taken := s.gate().FindAppWhere(n, isNode)
	return !taken
}

// setOwnName names this node (PUT internal/name): a name no other node here has (gate.CheckName,
// TypeIridium), the one it had kept as an earlier one. Places written with it, its name at the
// Iridiums it links to from now on (the next pairing's as) follow.
func (s *Server) setOwnName(name string) (string, error) {
	cur := s.ownName()
	n, err := gate.NormalizeName(name)
	if err != nil {
		return "", err
	}
	if gate.NameKey(n) != gate.NameKey(cur) {
		if n, err = s.gate().CheckName(n, gate.TypeIridium); err != nil {
			return "", err
		}
		var old []string
		_ = json.Unmarshal([]byte(s.st.Kept(serverNamesKey)), &old)
		old = slices.DeleteFunc(old, func(o string) bool { return gate.NameKey(o) == gate.NameKey(n) || gate.NameKey(o) == gate.NameKey(cur) })
		b, _ := json.Marshal(append(old, cur))
		if err := s.st.Keep(serverNamesKey, string(b)); err != nil {
			return "", err
		}
	}
	if err := s.st.Keep(serverNameKey, n); err != nil {
		return "", err
	}
	return n, nil
}

// ownName is what this Iridium is called at another: its own name, else this machine's. Never
// its address, nor the name of the person who linked it: two Iridiums of one person were both
// that person (kumo, 2026-12-05).
func (s *Server) ownName() string {
	return cmp.Or(strings.TrimSpace(s.st.Kept(serverNameKey)), join.MachineName())
}

// checkOffers: each offer is a kind of agent this Iridium runs (never a role).
// offerKinds are the kinds of agent offers offer.
func offerKinds[O serverlink.Offer | api.ServerLinkOffer](offers []O) []api.Agent {
	out := make([]api.Agent, 0, len(offers))
	for _, o := range offers {
		switch o := any(o).(type) {
		case serverlink.Offer:
			out = append(out, o.Agent)
		case api.ServerLinkOffer:
			out = append(out, o.Agent)
		}
	}
	return out
}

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
	m.OnChange = func() { s.terminalsChanged(); s.dropsSoon(); s.pairPlacesSoon() }
	m.InitAccess = func(l serverlink.Link, who string) error {
		confirmerListed := false
		for _, u := range l.Users {
			target := strings.TrimSpace(u.Who)
			if target == "" {
				continue
			}
			if !strings.Contains(target, "/") {
				target = l.App + "/" + target
			} else if node, login, ok := ident.Split(target); ok {
				if node != l.App && l.App != "" {
					if (l.Named && gate.NameKey(node) == gate.NameKey(l.Name)) || gate.NameKey(node) == gate.NameKey(s.nodeName(l.App)) {
						target = l.App + "/" + login
					} else if !ident.ValidNode(node) || node == s.self || login == "*" {
						continue
					}
				}
			} else {
				continue
			}
			if target == who {
				confirmerListed = true
			}
			a := store.Access{Admin: u.Admin, Bash: u.Bash, All: u.All, Guilds: u.Guilds}
			if strings.HasSuffix(target, "/*") {
				a.Admin, a.Bash = false, false
			}
			if err := s.st.ChangeAccess("link:"+l.ID, target, "", &a); err != nil {
				return err
			}
		}
		if who != "" && !confirmerListed {
			grant := store.Access{Admin: true, Bash: true, All: true}
			return s.st.ChangeAccess("link:"+l.ID, who, "", &grant)
		}
		if len(l.Users) > 0 || confirmerListed {
			return nil
		}
		cur, err := s.st.AccessList("link:" + l.ID)
		if err != nil || len(cur.Users) > 0 {
			return err
		}
		return s.st.ChangeAccess("link:"+l.ID, l.App+"/*", "", &store.Access{All: true})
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
	if errors.Is(err, gate.ErrOwnName) {
		return "", fmt.Errorf("%w (%w): %w", serverlink.ErrNameTaken, serverlink.ErrOwnName, err)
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
