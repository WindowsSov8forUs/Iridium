package server

import (
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// Logins of apps (draft 二「接入」, decision 12): an app names the login it speaks as by
// HeaderLogin, its ID within the app. One it speaks as the first time waits for a person: the
// request is refused (403 login_pending, nothing kept) and a login_join need asks. Allowed, its
// row is approved and its requests go through as it; denied or removed, it asks again as it next
// speaks. An app has at most loginsPending waiting.

// HeaderLogin is the header naming the login an app speaks as (Satori's).
const HeaderLogin = "Satori-User-ID"

const (
	loginsPending = 20
	loginMaxLen   = 64
)

// withLogin puts the login an app speaks as into the caller, once approved; else refuses. A
// computer's own TOKEN is its executor's: it connects (/v1/internal/exec) and nothing more
// (kumo, 2026-12-04: it speaks for nobody; clichat.go).
func (s *Server) withLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		login := r.Header.Get(HeaderLogin)
		id, ok := gate.FromContext(r.Context())
		if ok && id.Session == "" && s.computerToken(id) && r.URL.Path != execPath {
			refuse(w, http.StatusForbidden, "no_permission", "a computer's TOKEN is its executor's alone ("+execPath+"): a person's ir there logs in (ir login)")
			return
		}
		if ok && id.App == gate.WebApp && id.Session == "" {
			// ir_web speaks only for its logins, which joined by invites (approved as they did).
			info, there := s.gate().Seen(login)
			if login == "" || !there {
				refuse(w, http.StatusForbidden, "no_such_login", "ir_web speaks for one of its logins")
				return
			}
			id.Login, id.Name = info.ID, info.Name
			next.ServeHTTP(w, r.WithContext(gate.NewContext(r.Context(), id)))
			return
		}
		if login == "" || !ok || id.App == "" || id.Host() || id.Session != "" {
			next.ServeHTTP(w, r)
			return
		}
		if !validLogin(login) {
			refuse(w, http.StatusUnprocessableEntity, "bad_login", "a login's ID: 1 to 64 characters, no / and no control characters")
			return
		}
		now := time.Now()
		l, there, err := s.st.Login(id.App, login)
		if err != nil {
			s.error(w, err)
			return
		}
		if there && !l.ApprovedAt.IsZero() {
			if now.Sub(l.LastActive) > time.Minute {
				_ = s.st.TouchLogin(id.App, login, now)
			}
			id.Login = login
			next.ServeHTTP(w, r.WithContext(gate.NewContext(r.Context(), id)))
			return
		}
		if !there {
			added, err := s.st.AddLogin(id.App, login, login, loginsPending, now)
			if err != nil {
				s.error(w, err)
				return
			}
			if !added {
				refuse(w, http.StatusForbidden, "too_many_pending", "too many logins of this app wait to be approved")
				return
			}
		}
		info, _ := s.gate().Endpoint(id.App)
		app := s.appOf(info)
		nd, added := s.asks.addUnless(func(n api.Need) bool {
			return n.Kind == api.NeedLoginJoin && n.App != nil && n.App.ID == id.App && n.Login == login
		}, api.Need{Kind: api.NeedLoginJoin, Name: login, Login: login, Asker: info.Name, App: &app})
		if added {
			s.logf("server: %s speaks as a new login %s, need %s", info.Name, login, nd.ID)
			s.terminalsChanged()
		}
		refuse(w, http.StatusForbidden, "login_pending", "this login waits to be approved")
	})
}

// validLogin: id may be a login's ID.
func validLogin(id string) bool {
	if id == "" || len(id) > loginMaxLen || !utf8.ValidString(id) || strings.Contains(id, "/") {
		return false
	}
	return !strings.ContainsFunc(id, unicode.IsControl)
}

// execPath is where an executor connects.
const execPath = "/v1/internal/exec"

// computerToken reports whether id is a computer's own TOKEN (an app that is a computer).
func (s *Server) computerToken(id gate.Identity) bool {
	if id.App == "" || id.Host() || id.App == gate.WebApp {
		return false
	}
	info, ok := s.gate().Endpoint(id.App)
	return ok && s.isComputer(info)
}
