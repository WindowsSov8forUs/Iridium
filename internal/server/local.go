package server

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// This machine's own ways in (docs/node.md "本机"; kumo, 2026-12-07: no owner): its window, the
// page with no public origin and ir on its socket are the host, the machine's own account with
// its rights (start, stop, settings, reading), and speak as no one. To speak as a person there,
// one logs in: the page by its own login (本机登录, webapp/locallogin.go), ir by ir login. Such a
// login is a device's of that person's, listed and removed among theirs; by it this machine's way
// in is that person with the host's rights kept (gate.Identity.Local).

// HeaderLocalLogin is ir's local login on the socket: its token, as ir login kept it.
const HeaderLocalLogin = "X-Iridium-Login"

// errLoginNeeded: this machine's own way in, as no one, would speak or act in a channel, or keep
// what is a person's (403 login_needed).
var errLoginNeeded = &access.Denied{Kind: fault.LoginNeeded, Need: access.NeedLogin, Rule: "this machine's ir and window speak as no one"}

// errSeveral: a local login asked for no one by name, where several people are (409 several).
type errSeveral struct{ names []string }

func (e errSeveral) Error() string {
	return "several people here: name one (" + strings.Join(e.names, ", ") + ")"
}

// bare: c is this machine's own way in as no one: its page or ir logged in nowhere, a person's or
// an agent's in no session (not a script's, nor an agent's in a session, whose turn is someone's).
func (c caller) bare() bool { return c.App == gate.HostID && c.session == "" && c.script == "" }

// localIdentity is login as this machine's own way in logged in as it.
func (s *Server) localIdentity(login string) (gate.Identity, bool) {
	info, ok := s.gate().Endpoint(login)
	if !ok || info.Kind != gate.KindPanel || info.ApprovedAt.IsZero() {
		return gate.Identity{}, false
	}
	id := s.webWho(info.ID, info.Name)
	id.Local = true
	return id, true
}

// withLocal makes this machine's own page, which the gate gives as the host, its local login when
// it has one (webapp.LocalLoginOf), before anything else looks at who it is.
func (s *Server) withLocal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := gate.FromContext(r.Context()); ok && id.App == gate.HostID && id.Session == "" {
			if l := webapp.LocalLoginOf(r.Context()); l != "" {
				if o, ok := s.localIdentity(l); ok {
					r = r.WithContext(gate.NewContext(r.Context(), o))
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// socketLogin is the local login ir names on the socket (HeaderLocalLogin), and its device's login.
func (s *Server) socketLogin(r *http.Request) (gate.Identity, string, bool) {
	tok := r.Header.Get(HeaderLocalLogin)
	if tok == "" || s.g == nil || s.web() == nil {
		return gate.Identity{}, "", false
	}
	sess, ok := s.web().LocalSession(tok)
	if !ok {
		return gate.Identity{}, "", false
	}
	id, ok := s.localIdentity(sess.Login)
	return id, sess.ID, ok
}

// systemAccount is this machine's account's names, as a person made for it with no name is
// called: its full name, then the login name (the desktop app's ownName alike). A var for tests.
var systemAccount = func() []string {
	u, err := user.Current()
	if err != nil {
		return []string{os.Getenv("USER")}
	}
	name := u.Username
	if i := strings.LastIndexAny(name, `\/`); i >= 0 { // Windows: DOMAIN\user
		name = name[i+1:]
	}
	return []string{strings.TrimSpace(strings.Split(u.Name, ",")[0]), name}
}

// newPerson makes a login of this node, not a guest, named the first of names it may take (with -2,
// -3… after it where another has it), else after the system account, else 用户.
func (s *Server) newPerson(names ...string) (gate.EndpointInfo, error) {
	base := ""
	for _, n := range append(names, systemAccount()...) {
		if v, err := gate.NormalizeName(n); err == nil && n != "" {
			if _, err := s.gate().CheckLoginName(v); err == nil || errors.Is(err, gate.ErrNameTaken) {
				base = v
				break
			}
		}
	}
	base = cmp.Or(base, "用户")
	name := base
	for i := 2; ; i++ {
		info, err := s.gate().CreateWebLogin(name)
		if errors.Is(err, gate.ErrNameTaken) && i <= 50 {
			name = numbered(base, i)
			continue
		}
		if err != nil {
			return info, err
		}
		if err := s.setHostAccess(info.ID, store.Access{Admin: true, Bash: true}); err != nil {
			return info, err
		}
		_ = s.st.SetWelcomePending(info.ID)
		return info, nil
	}
}

// numbered is base with -i after it, base cut short so that the whole is a name still (gate.
// MaxNameLen: an 11-letter host name with -2 after it was too long, and the upgrade stopped,
// 2026-12-08).
func numbered(base string, i int) string {
	suf, r := "-"+strconv.Itoa(i), []rune(base)
	if over := len(r) + len(suf) - gate.MaxNameLen; over > 0 {
		r = r[:len(r)-over]
	}
	return strings.TrimSpace(string(r)) + suf
}

// madeFrom: name is one newPerson makes for want where another has it (numbered).
func madeFrom(name, want string) bool {
	i := strings.LastIndexByte(name, '-')
	if i < 0 {
		return false
	}
	n, err := strconv.Atoi(name[i+1:])
	return err == nil && n >= 2 && strings.EqualFold(name, numbered(want, n))
}

// people are the approved logins of this node; not guests only, if so said.
func (s *Server) people(nonGuests bool) []gate.EndpointInfo {
	var out []gate.EndpointInfo
	for _, e := range s.gate().Access().Endpoints {
		if e.Kind == gate.KindPanel && !e.ApprovedAt.IsZero() && !(nonGuests && s.guestLogin(e.ID)) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b gate.EndpointInfo) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

// localPerson is whom a local login asked for is of (api.LocalLogin): made when so said.
func (s *Server) localPerson(req api.LocalLogin) (gate.EndpointInfo, error) {
	all := s.people(false)
	if req.Login != "" {
		for _, e := range all {
			if e.ID == req.Login || strings.EqualFold(e.Name, req.Login) {
				return e, nil
			}
		}
		return gate.EndpointInfo{}, gate.ErrNotFound
	}
	if req.Name == "" {
		switch ps := s.people(true); len(ps) {
		case 0:
			return s.newPerson()
		case 1:
			return ps[0], nil
		default:
			names := make([]string, len(ps))
			for i, e := range ps {
				names[i] = e.Name
			}
			return gate.EndpointInfo{}, errSeveral{names}
		}
	}
	n, err := gate.NormalizeName(req.Name)
	if err != nil {
		return gate.EndpointInfo{}, err
	}
	for _, e := range all {
		if strings.EqualFold(e.Name, n) {
			return e, nil
		}
	}
	// One made for that name before where another had it (newPerson: Tory-2 where this machine
	// is Tory): that one again, not one more each time the page logs in afresh (kumo, 2026-12-08).
	for _, e := range all {
		if madeFrom(e.Name, n) {
			return e, nil
		}
	}
	info, err := s.newPerson(n)
	if err != nil {
		return info, err
	}
	if _, b64, ok := strings.Cut(req.Avatar, ";base64,"); ok && strings.HasPrefix(req.Avatar, "data:image/") {
		if img, err := base64.StdEncoding.DecodeString(b64); err == nil {
			if p, err := s.gate().UpdateProfile(info.ID, gate.Profile{Avatar: img}); err == nil {
				info = p
			}
		}
	}
	return info, nil
}

// localLogin is POST /v1/internal/local/login: this machine's own window or ir, in person, logs in
// as a person (api.LocalLogin). On a gated instance with existing logins, ir on the socket gets a
// login only once its code is typed on a signed-in device and allowed there (StartLocalCLI / PollLocalCLI).
func (s *Server) localLogin(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.Host() || c.byAgent() || c.script != "" {
		s.forbid(w, r, &access.Denied{What: "logging in at this machine", Need: access.NeedHost, Rule: "in person"})
		return
	}
	if c.ownTerm {
		s.forbid(w, r, &access.Denied{What: "logging in at this machine", Need: access.NeedRule, Rule: ownTermRule})
		return
	}
	var req api.LocalLogin
	if !readJSON(w, r, &req) {
		return
	}
	if c.socket && !req.Window {
		if req.Login != "" {
			s.forbid(w, r, &access.Denied{What: "logging in at this machine", Need: access.NeedLogin, Rule: "approve ir login on a signed-in device, or issue a link with ir login link"})
			return
		}
		if web := s.web(); web != nil && web.Public() && len(s.people(false)) > 0 {
			s.localSocketGatedLogin(w, r, web, req)
			return
		}
	}
	info, err := s.localPerson(req)
	var several errSeveral
	var bad *gate.NameError
	switch {
	case errors.As(err, &several):
		refuse(w, fault.Several, err.Error())
		return
	case errors.Is(err, gate.ErrNotFound):
		refuse(w, fault.NoSuchLogin, "no such person of this node: "+req.Login)
		return
	case errors.As(err, &bad):
		reply(w, http.StatusUnprocessableEntity, api.Error{Code: fault.BadName.Code, Message: err.Error(), NameError: bad.Code})
		return
	case err != nil:
		s.error(w, r, err)
		return
	}
	platform := hostName
	if c.socket && !req.Window {
		platform += " · ir"
	}
	tok, sess, err := s.web().LocalDevice(info.ID, platform)
	if err != nil {
		s.error(w, r, err)
		return
	}
	s.logf("server: %s logged in at this machine (%s)", info.Name, platform)
	s.terminalsChanged()
	out := api.LocalLoginReply{Login: info.ID, Name: info.Name, Device: sess.ID}
	if c.socket {
		out.Token = tok
	} else {
		http.SetCookie(w, webapp.LocalLoginCookieOf(tok, sess.ExpiresAt))
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) localSocketGatedLogin(w http.ResponseWriter, r *http.Request, web *webapp.Web, req api.LocalLogin) {
	if req.Name != "" || (req.ID == "" && req.Verifier == "") {
		s.forbid(w, r, &access.Denied{What: "logging in at this machine", Need: access.NeedLogin, Rule: "approve ir login on a signed-in device, or issue a link with ir login link"})
		return
	}
	if req.ID != "" {
		status, loginID := web.PollLocalCLI(req.ID, req.Secret)
		switch status {
		case "expired":
			refuse(w, fault.Expired, "login request expired")
		case "pending":
			reply(w, http.StatusAccepted, api.LocalLoginReply{Pending: true, ID: req.ID})
		case "denied":
			refuse(w, fault.Declined, "login denied")
		case "allowed":
			info, ok := s.gate().Endpoint(loginID)
			if !ok || info.Kind != gate.KindPanel || info.ApprovedAt.IsZero() {
				refuse(w, fault.Expired, "login request expired")
				return
			}
			platform := hostName + " · ir"
			tok, sess, err := web.LocalDevice(info.ID, platform)
			if err != nil {
				s.error(w, r, err)
				return
			}
			s.logf("server: %s logged in at this machine (%s)", info.Name, platform)
			s.terminalsChanged()
			reply(w, http.StatusOK, api.LocalLoginReply{Login: info.ID, Name: info.Name, Device: sess.ID, Token: tok})
		}
		return
	}
	v, err := base64.RawURLEncoding.DecodeString(req.Verifier)
	if err != nil || len(v) != sha256.Size {
		refuse(w, fault.BadRequest, "invalid verifier")
		return
	}
	id, code, appURL, err := web.StartLocalCLI(hostName, v)
	if err != nil {
		s.error(w, r, err)
		return
	}
	if appURL == "" {
		appURL = s.localBase() + "/_ir/app"
	}
	reply(w, http.StatusAccepted, api.LocalLoginReply{
		Pending: true,
		ID:      id,
		Code:    code,
		URL:     appURL,
	})
}

// localLoginNow is GET /v1/internal/local/login: the local login this machine's own way in came
// by; 404 none.
func (s *Server) localLoginNow(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.Host() || c.byAgent() {
		s.forbid(w, r, &access.Denied{What: "reading this machine's login", Need: access.NeedHost, Rule: "in person"})
		return
	}
	if !c.Local || c.web == "" {
		refuse(w, fault.NotLoggedIn, "not logged in here")
		return
	}
	reply(w, http.StatusOK, api.LocalLoginReply{Login: c.Login, Name: c.Name, Device: c.web})
}

// localLogout is DELETE /v1/internal/local/login: the local login this machine's own way in came
// by goes (as removed among the person's devices); the page's cookie with it.
func (s *Server) localLogout(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.Host() || c.byAgent() || c.script != "" {
		s.forbid(w, r, &access.Denied{What: "logging out at this machine", Need: access.NeedHost, Rule: "in person"})
		return
	}
	if c.Local && c.web != "" {
		if err := s.web().LockDevice(c.Login, c.web); err != nil && !errors.Is(err, webapp.ErrNoDevice) {
			s.error(w, r, err)
			return
		}
		s.terminalsChanged()
	}
	if !c.socket {
		http.SetCookie(w, webapp.LocalLoginCookieOf("", time.Time{}))
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}
