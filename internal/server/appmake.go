package server

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/secrets"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Apps made by hand (kumo, 2026-12-02): a Bot (Koishi and the like) connects the standard Satori
// way, an address and a TOKEN filled in there, besides pairing (ir pair, the dsh plugin, ir join).
// A non-guest person in person, or the host, makes one and renews its TOKEN; each TOKEN is
// shown once. An agent asks for either as it asks for a credential: a need a non-guest person
// allows, the TOKEN then stored as a credential (ir run --secret), never shown to the agent. A
// new app is as a paired one, its one login approved with it, so that
// its READY lists one to speak as.

func (s *Server) appMakeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/internal/apps", s.makeApp)
	mux.HandleFunc("POST /v1/internal/apps/{id}/token", s.renewAppToken)
}

// madeBy: who may make or renew at once (a non-guest person in person, the host), or ask for it
// (an agent's ir); anyone else is refused here.
func (s *Server) madeBy(w http.ResponseWriter, c caller) (agent, ok bool) {
	switch {
	case c.agent:
		return true, true
	case s.bashUser(c):
		return false, true
	}
	forbid(w, errApprove)
	return false, false
}

// makeApp is POST /v1/internal/apps {name, secret?}: the app and its TOKEN, once; an agent's, a
// need (app_make).
func (s *Server) makeApp(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	agent, ok := s.madeBy(w, c)
	if !ok {
		return
	}
	var req api.NewApp
	if !readJSON(w, r, &req) {
		return
	}
	if agent {
		if _, err := s.gate().CheckName(req.Name, ""); err != nil {
			s.appNameDone(w, err)
			return
		}
		s.askForToken(w, c, api.Need{Kind: api.NeedAppMake, Name: strings.TrimSpace(req.Name)}, req.Secret)
		return
	}
	info, tok, login, err := s.newApp(req.Name)
	if err != nil {
		s.appNameDone(w, err)
		return
	}
	s.logf("server: %s made the app %s by hand", c.Name, info.Name)
	app := s.appOf(info)
	reply(w, http.StatusOK, api.Token{App: app, Token: tok, Login: login})
}

// newApp makes app name with its TOKEN, as a paired one is, and its one login (its
// ID, the last).
func (s *Server) newApp(name string) (gate.EndpointInfo, string, string, error) {
	info, tok, err := s.gate().CreateApp(name, "")
	if err != nil {
		return info, "", "", err
	}
	// Its one login: its ID Iridium's (newLoginID), its name the app's. The app is one bot (kumo,
	// 2026-12-02): Satori says the login by the app's name and face.
	login := newLoginID()
	added, err := s.st.AddApprovedLogin(info.ID, login, info.Name, time.Now())
	if err != nil {
		return info, "", "", err
	}
	if added {
		for _, l := range (satoriBackend{s}).Logins(info.ID) {
			s.sat.LoginEvent(info.ID, "login-added", l)
		}
	}
	s.terminalsChanged()
	return info, tok, login, nil
}

// renewAppToken is POST /v1/internal/apps/{id}/token: a new TOKEN for app {id}, once; the old one
// void and its connections closed now; an agent's, a need (app_token). Not the host, this node's
// app or a computer (its TOKEN is its executor's: it pairs again).
func (s *Server) renewAppToken(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	agent, ok := s.madeBy(w, c)
	if !ok {
		return
	}
	info, found := s.appRef(r.PathValue("id"))
	if !found || info.Kind != gate.KindChannel || info.Host() || s.isComputer(info) {
		refuse(w, http.StatusUnprocessableEntity, "no_such_app", "no such app")
		return
	}
	if agent {
		var req api.RenewAppToken
		if r.ContentLength != 0 && !readJSON(w, r, &req) {
			return
		}
		app := s.appOf(info)
		s.askForToken(w, c, api.Need{Kind: api.NeedAppToken, Name: info.Name, App: &app}, req.Secret)
		return
	}
	info, tok, err := s.gate().RenewToken(info.ID)
	if err != nil {
		s.gateDone(w, err)
		return
	}
	s.logf("server: %s renewed %s's TOKEN", c.Name, info.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, api.AppToken{Token: tok})
}

// askForToken makes need nd of agent c, its TOKEN to be stored as the credential secret (none:
// <NAME>_TOKEN): 202 and the need, as a credential asked for is.
func (s *Server) askForToken(w http.ResponseWriter, c caller, nd api.Need, secret string) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		secret = tokenSecretName(nd.Name)
	}
	if !secrets.ValidName(secret) {
		fail(w, http.StatusBadRequest, "a secret's name is capitals, digits and _, a letter first, at most 64")
		return
	}
	_, err := s.st.Secret(secret)
	if err != nil && !errors.Is(err, store.ErrNoSecret) {
		s.error(w, err)
		return
	}
	nd.Secrets, nd.Replace, nd.Asker, nd.Session = []string{secret}, err == nil, c.Name, c.session
	cf := s.asks.addNeed(nd)
	s.logf("server: %s asks a person for %s %s (its TOKEN as %s), need %s", c.Name, nd.Kind, nd.Name, secret, cf.ID)
	reply(w, http.StatusAccepted, api.Pending{Need: cf})
}

// tokenAllowed does what an allowed app_make or app_token need nd asks, as person c allowing it:
// the app made or its TOKEN renewed, the TOKEN stored as the credential, c's as a credential c
// stored is. st, the need's state, says the app, the credential and the address; never the TOKEN.
func (s *Server) tokenAllowed(nd api.Need, c caller, st *api.NeedState) error {
	var info gate.EndpointInfo
	var tok string
	var err error
	if nd.Kind == api.NeedAppMake {
		info, tok, _, err = s.newApp(nd.Name)
	} else {
		if nd.App == nil {
			return errors.New("no app")
		}
		info, tok, err = s.gate().RenewToken(nd.App.ID)
		s.terminalsChanged()
	}
	if err != nil {
		return err
	}
	name := nd.Secrets[0]
	sec, err := s.st.Secret(name)
	if errors.Is(err, store.ErrNoSecret) {
		sec, err = store.Secret{Name: name, Scope: string(api.ScopeAll)}, nil
	}
	if err != nil {
		return err
	}
	sec.Note, sec.By = "Satori TOKEN · "+info.Name, c.ID()
	if err := s.st.PutSecret(sec, tok); err != nil {
		return err
	}
	s.reloadSecrets()
	s.logf("server: %s allowed %s %s for %s, its TOKEN stored as %s", c.Name, nd.Kind, info.Name, nd.Asker, name)
	st.Name, st.App, st.Secret, st.Endpoint = info.Name, info.ID, name, s.satoriEndpoint()
	return nil
}

// tokenSecretName is the credential an app's TOKEN is stored as when the agent names none:
// <NAME>_TOKEN, its name in capitals, digits and _ (APP_TOKEN when nothing of it is left).
func tokenSecretName(app string) string {
	var b strings.Builder
	under := false
	for _, r := range strings.ToUpper(app) {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			under = false
		} else if !under && b.Len() > 0 {
			b.WriteByte('_')
			under = true
		}
	}
	n := strings.TrimRight(b.String(), "_")
	if n == "" || n[0] >= '0' && n[0] <= '9' {
		n = "APP_" + n
	}
	n = strings.TrimRight(n, "_")
	if len(n) > 58 {
		n = strings.TrimRight(n[:58], "_")
	}
	return n + "_TOKEN"
}

// satoriEndpoint is the address an app connects at: the public origin, else this machine's
// listening address (a loopback one for an unspecified host).
func (s *Server) satoriEndpoint() string {
	if o := s.origin(); o != "" {
		return o
	}
	host, port, err := net.SplitHostPort(s.cfg.Listen)
	if err != nil {
		return "http://" + s.cfg.Listen
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// appNameDone answers a name the gate turned down: taken 409, else as gateDone (bad_name 422).
func (s *Server) appNameDone(w http.ResponseWriter, err error) {
	if errors.Is(err, gate.ErrNameTaken) {
		refuse(w, http.StatusConflict, "name_taken", err.Error())
		return
	}
	s.gateDone(w, err)
}

type botFaceKey struct{ app, login string }
type botFaceData struct{ version, url string }

func (s *Server) forgetBotFaces(app string) {
	s.botFaces.Range(func(key, _ any) bool {
		if key.(botFaceKey).app == app {
			s.botFaces.Delete(key)
		}
		return true
	})
}

// botFace is login of app's face as its bot shows it (a data: URL): the login's own, else the
// app's; "" none.
func (s *Server) botFace(app, login string) string {
	img, v, ok, err := s.st.Avatar(s.loginAvatarKey(app, login))
	key := botFaceKey{app, login}
	if err != nil || !ok || len(img) == 0 {
		s.botFaces.Delete(key)
		img, v = s.gate().AvatarOf(app)
		key = botFaceKey{app: app}
	}
	if len(img) == 0 {
		s.botFaces.Delete(key)
		return ""
	}
	if u, ok := s.botFaces.Load(key); ok && u.(botFaceData).version == v {
		return u.(botFaceData).url
	}
	u := "data:" + http.DetectContentType(img) + ";base64," + base64.StdEncoding.EncodeToString(img)
	s.botFaces.Store(key, botFaceData{v, u})
	return u
}

// App-wide changes also tell linked peers to refresh the server face.
func (s *Server) botChanged(id string) { s.tellLogins(id, "") }

func (s *Server) tellLogins(id, only string) {
	info, ok := s.gate().Endpoint(id)
	// A computer renamed: its folder groups say its name (api.Workspace.ComputerName).
	if ok && s.isComputer(info) && s.Discover != nil {
		s.Discover.Changed()
	}
	if !ok || info.Kind != gate.KindChannel || info.Host() || s.isComputer(info) || s.sat == nil {
		return
	}
	for _, l := range (satoriBackend{s}).appLogins(id, only) {
		s.sat.LoginEvent(id, "login-updated", l)
	}
}

// An omitted face keeps the old one. Agent metadata changes the roster, but
// is not part of a Satori login. Only a changed name or face warrants an event.
type loginChange struct {
	name         string
	avatar       []byte
	version      string
	removeAvatar bool
	setAgent     bool
	agent, runs  string
}

func (s *Server) changeLogin(app, login string, change loginChange) error {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	old, found, err := s.st.Login(app, login)
	if err != nil || !found {
		return err
	}
	renamed := change.name != "" && change.name != old.Name
	metadata := change.setAgent && (old.Agent != change.agent || old.Runs != change.runs)
	if renamed {
		if _, err := s.st.RenameLogin(app, login, change.name); err != nil {
			return err
		}
	}
	if metadata {
		if _, err := s.st.SetLoginAgent(app, login, change.agent, change.runs); err != nil {
			return err
		}
	}
	face := false
	if change.removeAvatar || len(change.avatar) > 0 {
		key := s.loginAvatarKey(app, login)
		img, _, ok, err := s.st.Avatar(key)
		if err != nil {
			return err
		}
		if change.removeAvatar && ok {
			err = s.st.DeleteAvatar(key)
			face = true
		} else if !change.removeAvatar && !bytes.Equal(img, change.avatar) {
			err = s.st.PutAvatar(key, change.avatar, change.version)
			face = true
		}
		if err != nil {
			return err
		}
		if face {
			s.botFaces.Delete(botFaceKey{app, login})
		}
	}
	if renamed || face || metadata {
		s.terminalsChanged()
	}
	if renamed || face {
		s.tellLogins(app, login)
	}
	return nil
}

// A bot is its app to the people too (kumo #270, 2026-12-02: several bots read as one when each
// was its login "bot"): an app's login is the user "<app>/<login>" wherever a person or another
// app sees it (a message's author, @, a reaction, a card), its own app alone seeing its own id
// (Satori's self_id); an app's one login goes by the app's name and face.

// botUser is the Satori user id of login of app: its ID (loginID: "<self>/<app>/<login>" a
// bot's, "<node>/<login>" a node's person); the host's its login.
func (s *Server) botUser(app, login string) string {
	if login == "" || app == gate.HostID {
		return login
	}
	return s.loginID(app, login)
}

// shownNames are, by "<app>/<login>", the names apps' logins go by where it is not their own:
// the app's name for an app's one approved login. Not another Iridium's (docs/link.md): its
// logins are the agents it offers and its people who spoke, each by its own name from the first
// (by the app's name, "@claude" called nobody till the app had a second login; 2026-12-05).
func (s *Server) shownNames() map[string]string {
	out := map[string]string{}
	ls, err := s.st.Logins()
	if err != nil {
		return out
	}
	n := map[string]int{}
	for _, l := range ls {
		if !l.ApprovedAt.IsZero() {
			n[l.App]++
		}
	}
	for _, l := range ls {
		if l.ApprovedAt.IsZero() || n[l.App] != 1 {
			continue
		}
		if info, ok := s.gate().Endpoint(l.App); ok && info.Type != linkAppType {
			out[l.App+"/"+l.ID] = info.Name
		}
	}
	return out
}

// shownName is the name login of app goes by (shownNames), else name.
func (s *Server) shownName(app, login, name string) string {
	if n, ok := s.shownNames()[app+"/"+login]; ok {
		return n
	}
	return name
}
