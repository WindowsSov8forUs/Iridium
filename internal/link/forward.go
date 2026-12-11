package link

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/kumoSleeping/iridium/internal/satori"
)

// HeaderSession names, on a request this Iridium sends on to B (Forward), the session B's agent
// it is of, by B's ID for it: the header the local ir names its session by (server.HeaderSession).
const HeaderSession = "X-Iridium-Session"

// Forward serves r at B of link id, as B's session's agent (session: B's ID for it): r's method,
// path, query and body, with this Iridium's TOKEN for B and HeaderSession alone, B's answer
// into w. False: no such link (nothing written).
func (m *Manager) Forward(w http.ResponseWriter, r *http.Request, id, session string) bool {
	l, ok := m.get(id)
	if !ok {
		return false
	}
	to, err := url.Parse(l.addr())
	if err != nil || to.Host == "" {
		return false
	}
	began := time.Now()
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(to)
			// Nothing of the caller here but the body's kind and the login it speaks as (B's, as
			// B's meta told it): B's own TOKEN, and whose agent.
			h := http.Header{}
			for _, k := range []string{"Content-Type", "Accept", "Accept-Encoding", satori.HeaderPlatform, satori.HeaderUser} {
				if v := pr.In.Header.Values(k); len(v) > 0 {
					h[k] = v
				}
			}
			h.Set("Authorization", "Bearer "+l.Token)
			h.Set(HeaderSession, session)
			pr.Out.Header = h
		},
		Transport: m.hc.Transport,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			m.logf("link %s: an agent's ir sent on (%s %s, session %s, after %s): %v", id, r.Method, r.URL.Path, session, time.Since(began).Round(time.Millisecond), err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"code":"unreachable","message":"the Iridium this turn was called from is not reached"}`))
		},
	}
	p.ServeHTTP(w, r)
	return true
}
