package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Server connections (服务端连接, docs/link.md): this Iridium dials out to another one over Satori
// and offers agents of its own there (package link). Here: their routes (a person in person,
// as the public address's), and the server as what a link needs of it (serverlink.Local).

// linkRoutes are the links' routes: a person not a guest, in person (admin): never an agent's ir,
// never an app. The TOKEN goes in and never out.
func (s *Server) linkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/serverlinks", s.admin(func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, s.links.List())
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
		if err != nil {
			refuse(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if l.Token == "" {
			// It pairs at B, by this Iridium's name there: the one given, else its own.
			l.As = appName(cmp.Or(l.As, s.ownName()))
		}
		v, err := s.links.Add(l)
		if err != nil {
			s.error(w, err)
			return
		}
		s.logf("server: %s linked this Iridium to %s (%s)", callerOf(r).Name, l.URL, l.ID)
		reply(w, http.StatusOK, v)
	}))
	// A pairing that ended (denied, expired, refused) asked of B again.
	mux.HandleFunc("POST /v1/internal/serverlinks/{id}/pair", s.admin(func(w http.ResponseWriter, r *http.Request) {
		switch err := s.links.Pair(r.PathValue("id")); {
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
	mux.HandleFunc("DELETE /v1/internal/serverlinks/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		if err := s.links.Remove(r.PathValue("id")); err != nil {
			if errors.Is(err, serverlink.ErrNoLink) {
				refuse(w, http.StatusUnprocessableEntity, "no_such_link", err.Error())
				return
			}
			s.error(w, err)
			return
		}
		reply(w, http.StatusOK, map[string]any{"ok": true})
	}))
}

// ownName is what this Iridium is called at another: its public address's host, else this
// machine's name.
func (s *Server) ownName() string {
	if u, err := url.Parse(s.origin()); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	h, _ := os.Hostname()
	return cmp.Or(h, "Iridium")
}

// checkOffers: each offer is a kept role here, or a kind of agent this Iridium runs.
func (s *Server) checkOffers(os []serverlink.Offer) error {
	for _, o := range os {
		if o.Role != "" {
			r, ok := s.roleBy(o.Role)
			if !ok {
				return errors.New("offered " + o.Login + ": no role " + o.Role + " (GET internal/roles)")
			}
			if o.Agent != "" && string(o.Agent) != r.Agent {
				return errors.New("offered " + o.Login + ": role " + r.Name + " is " + r.Agent + ", not " + string(o.Agent))
			}
			continue
		}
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
	s.links = m
}

// linkLocal is the server as a link's Local.
type linkLocal struct{ s *Server }

// linkAppType is the type B is shown as here: an Iridium.
const linkAppType = "iridium"

func (x linkLocal) Peer(app, name string) (string, error) {
	g := x.s.gate()
	if app != "" {
		if info, ok := g.Endpoint(app); ok && info.Kind == gate.KindChannel {
			return app, nil
		}
	}
	base := appName(name)
	var err error
	for i := 1; i < 10; i++ {
		n := base
		if i > 1 {
			n = base + strconv.Itoa(i)
		}
		var info gate.EndpointInfo
		// Its TOKEN is nobody's: B speaks here only through the link.
		info, _, err = g.CreateApp(n, linkAppType)
		if err == nil {
			x.s.logf("server: %s is an app here as %s (%s)", name, info.Name, info.ID)
			return info.ID, nil
		}
		if !errors.Is(err, gate.ErrNameTaken) && !errors.Is(err, gate.ErrNameReserved) {
			break
		}
		if errors.Is(err, gate.ErrNameReserved) {
			base = "linked"
		}
	}
	return "", err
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

func (x linkLocal) Exists(here string) bool {
	st, err := x.s.m.State(here)
	return err == nil && !st.Archived
}

func (x linkLocal) Mirror(ctx context.Context, app, name string, o serverlink.Offer) (string, error) {
	s := x.s
	host := caller{Identity: gate.HostIdentity}
	people := append(slices.Clone(DefaultPeople), channel.AppMember(app))
	member := api.NewMember{Role: o.Role, Agent: o.Agent, Cwd: o.Cwd, On: []api.Trigger{}}
	id, err := s.createAs(ctx, host, api.NewSession{Name: name, Members: &api.ChannelSetup{People: people, Agents: []api.NewMember{member}}})
	if id == "" {
		return "", err
	}
	if err != nil {
		s.logf("server: channel %s for a link: %v", id, err)
	}
	if strings.TrimSpace(name) != "" {
		if err := s.patch(ctx, id, api.SessionPatch{Name: &name}); err != nil {
			s.logf("server: channel %s for a link: its name: %v", id, err)
		}
	}
	return id, nil
}

func (x linkLocal) Origin() string { return x.s.origin() }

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

// OfferFace: an offered role's own face (not its model's mark: B draws a login with none by its
// app's face); a kind of agent has none.
func (x linkLocal) OfferFace(o serverlink.Offer) []byte {
	if o.Role == "" {
		return nil
	}
	r, ok := x.s.roleBy(o.Role)
	if !ok {
		return nil
	}
	img, _, ok := x.s.face(store.RoleProfileKey(r.ID), "")
	if !ok {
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

func (x linkLocal) UserFace(app, user string, img []byte) error {
	img, v, err := gate.MakeAvatar(img)
	if err != nil {
		return err
	}
	key := loginAvatarKey(app, loginOfB(user))
	if _, had, ok, err := x.s.st.Avatar(key); err == nil && ok && had == v {
		return nil
	}
	if err := x.s.st.PutAvatar(key, img, v); err != nil {
		return err
	}
	x.s.terminalsChanged()
	return nil
}

func (x linkLocal) Nick(here string) string {
	for _, a := range x.s.ch.Agents(here) {
		if n := x.s.ch.Nick(a); n != "" {
			return n
		}
	}
	return ""
}

func (x linkLocal) Speak(ctx context.Context, app, here, user, name, text, id string) error {
	s := x.s
	// B's people are logins of B's app here: B's own user IDs, but "/" (another app's login at
	// B, "<app>/<login>") is not in a login's ID here.
	login := loginOfB(user)
	if _, err := s.st.AddApprovedLogin(app, login, name, time.Now()); err != nil {
		return err
	}
	c := satori.Caller{App: app, AppName: s.Tag(app), Login: login, LoginName: name}
	sctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err := satoriBackend{s}.Send(sctx, c, here, text, nil, satori.SendOpts{ID: id})
	return err
}

// loginOfB is user, one of B's people, as a login's ID here: B's own user IDs, but "/" (another
// app's login at B, "<app>/<login>") is not in a login's ID here.
func loginOfB(user string) string {
	login := strings.ReplaceAll(user, "/", ":")
	if len(login) > loginMaxLen {
		login = login[:loginMaxLen]
	}
	return login
}

func (x linkLocal) Stop(ctx context.Context, app, here, user, name string) error {
	s := x.s
	c := caller{Identity: gate.Identity{App: app, Login: loginOfB(user), Name: name}}
	if err := s.inChannel(c, here); err != nil {
		return err
	}
	var first error
	for _, a := range s.ch.Agents(here) {
		// The one whose turn it is (kumo, 2026-12-04: whoever called it stops it), as origin.go
		// has it; another of B's people does not.
		if o, ok := s.originOf(a); !ok || o.App != c.App || o.Login != c.Login {
			first = cmp.Or(first, error(&access.Denied{Reason: "its turn is another's: the one who called it stops it"}))
			continue
		}
		s.logf("server: %s: interrupt asked by %s %s (a link)", a, app, name)
		marked := s.markStopped(c, a)
		if err := s.m.Interrupt(ctx, a); err != nil {
			if marked {
				s.stoppedBy.Delete(a)
			}
			first = cmp.Or(first, err)
		}
	}
	return first
}

// userOfB is loginOfB back: the user at B a login of its app here is (the first ":" of one was
// its app's "/": an app's ID has none).
func userOfB(login string) string { return strings.Replace(login, ":", "/", 1) }

// Answer: the ask's card, answered as B's person: a login of B's app here, so a guest's rules
// (mayAnswerAsk: the questions of the turns it began; a step's approval is this Iridium's own
// people's).
func (x linkLocal) Answer(ctx context.Context, app, here string, seq int64, user, name string, ans api.CardAnswer) error {
	s := x.s
	c := caller{Identity: gate.Identity{App: app, Login: loginOfB(user), Name: name}}
	if err := s.inChannel(c, here); err != nil {
		return err
	}
	msg, ok := s.ch.Get(here, seq)
	if !ok || msg.Kind != channel.KindAsk || msg.D.Card == "" {
		return errors.New("no ask " + here + "/" + strconv.FormatInt(seq, 10))
	}
	ans.Card = msg.D.Card
	return s.sat.AnswerAs(ctx, satori.Caller{App: app, AppName: s.Tag(app), Login: c.Login, LoginName: name}, ans)
}

func (x linkLocal) Follow(ctx context.Context, sn int64, f func(serverlink.Said)) {
	x.s.sat.Follow(ctx, sn, func(sn int64, session string, ev satori.Event, passing bool) {
		typ, ok := strings.CutPrefix(ev.Type, "message-")
		if !ok || ev.Message == nil {
			return
		}
		out := serverlink.Said{SN: sn, Channel: session, ID: ev.Message.ID, Content: ev.Message.Content, Type: typ, Passing: passing}
		if ev.User != nil {
			out.Author = ev.User.ID
		}
		if ev.XData != nil {
			out.Kind = ev.XData.Kind
		}
		if d, ok := ev.Message.Data.(satori.LogData); ok {
			out.Writing, out.Input = d.Writing, d.Input
			if out.Kind == channel.KindAsk {
				out.Ask = d.Ask
				if d.Asked != nil {
					out.Asked, _ = json.Marshal(d.Asked)
				}
				if d.Answer != nil {
					out.Answer, _ = json.Marshal(d.Answer)
				}
				// Whose turn raised it (origin.go), while it is open.
				if rest, isCard := strings.CutPrefix(d.Card, "ask:"); isCard && len(d.Ask) > 0 {
					id, request, _ := strings.Cut(rest, ":")
					if o, known := x.s.askOriginOf(id, request); known && o.Login != "" {
						out.ForApp, out.ForUser = o.App, userOfB(o.Login)
					}
				}
			}
		}
		f(out)
	})
}

func (x linkLocal) Last() int64 { return x.s.sat.LastSN() }
