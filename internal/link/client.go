package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Remote channels (docs/link.md "重新设计"): this Iridium is an app at B; its agents and people
// are logins of that app there, one each, made as they first speak (B approves them at once:
// gate.ApprovesLogin there). A channel B shares is read and spoken in by B's own Satori HTTP, as
// such a login; its events come by the link's event stream.

// Login is one of this Iridium's agents or people as a login of its app at B: its ID there (an
// agent's "agent:<session>", a person's login ID here), its own name and face (FaceVersion says
// when Face, called only then, is new); an agent's kind and what it runs as ("Opus 5.5 High"): its
// profile there, with its name and face. For, ForName: the person here the call is made for (its
// whole ID), told B with each call (_data.for).
type Login struct {
	ID, Name    string
	Agent       api.Agent
	Runs        string
	FaceVersion string
	Face        func() []byte
	For         string
	ForName     string
}

// Client is a link as the server's remote channels use it.
type Client interface {
	// Of is the link to the Iridium that is app here (its app's ID): the link's ID.
	Of(app string) (id string, ok bool)
	// Online: link id's Iridium is reached: their connection is up (or, from one without it, the
	// event stream).
	Online(id string) bool
	// Call makes Satori call method with body at link id's Iridium as login as, made there first
	// (Register) where it is not yet or changed: B's answer, or its refusal (*satori.Error).
	Call(ctx context.Context, id string, as Login, method string, body []byte) (json.RawMessage, error)
	// Register makes as a login of this Iridium's app at link id's Iridium, its profile (name,
	// face, an agent's kind and what it runs as).
	Register(ctx context.Context, id string, as Login) error
	// OnEvent: f is told each event of each link's stream (B as an app here, the event).
	OnEvent(f func(app string, ev satori.Event))
	// Image is the image at ref, a path of link id's Iridium (asked with the TOKEN) or a data:
	// URL: nil, none there.
	Image(ctx context.Context, id, ref string) ([]byte, error)
	// Fetch asks path (with its query) of link id's Iridium with the TOKEN, h's headers that ask for
	// a part or a version (Range, If-*) carried: its answer whatever its status, the body the
	// caller's to close; not reached, ErrOffline.
	Fetch(ctx context.Context, id, path string, h http.Header) (*http.Response, error)
	// Send makes req (its URL a path of link id's Iridium, with its query) there with the TOKEN,
	// as login as there (made first, as Call's) where as is given: its answer whatever its status,
	// the body the caller's to close; not reached, ErrOffline.
	Send(ctx context.Context, id string, as *Login, req *http.Request) (*http.Response, error)
}

var _ Client = (*Manager)(nil)

// ErrOffline: the link's Iridium was not reached.
var ErrOffline = errors.New("not connected")

// Of is the link whose Iridium is app here.
func (m *Manager) Of(app string) (string, bool) {
	if app == "" {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if l.App == app && l.Token != "" {
			return l.ID, true
		}
	}
	return "", false
}

// ByApp is the link whose Iridium is app here, as kept now (its TOKEN with it: never given out).
func (m *Manager) ByApp(app string) (Link, bool) {
	id, ok := m.Of(app)
	if !ok {
		return Link{}, false
	}
	return m.get(id)
}

func (m *Manager) Online(id string) bool {
	m.mu.Lock()
	st := m.status[id]
	app := ""
	for _, l := range m.links {
		if l.ID == id {
			app = l.App
		}
	}
	m.mu.Unlock()
	// Their connection, the one way to tell (peer.go); before every Iridium has it, the event
	// stream (dialed directly) too.
	return app != "" && m.PeerUp(app) || st != nil && st.connected
}

func (m *Manager) OnEvent(f func(app string, ev satori.Event)) {
	m.mu.Lock()
	m.onEvent = f
	m.mu.Unlock()
}

// event tells f (OnEvent) event ev of link id's stream.
func (m *Manager) event(id string, ev satori.Event) {
	m.mu.Lock()
	f := m.onEvent
	app := ""
	for _, l := range m.links {
		if l.ID == id {
			app = l.App
		}
	}
	m.mu.Unlock()
	if f != nil && app != "" {
		f(app, ev)
	}
}

// loginSig is what of as was last carried to B: its profile, its face by its version.
func loginSig(as Login) string {
	sum := sha256.Sum256([]byte(as.Name + "\x00" + as.FaceVersion + "\x00" + string(as.Agent) + "\x00" + as.Runs))
	return hex.EncodeToString(sum[:8])
}

func (m *Manager) Call(ctx context.Context, id string, as Login, method string, body []byte) (json.RawMessage, error) {
	l, ok := m.get(id)
	if !ok || l.Token == "" {
		return nil, ErrNoLink
	}
	m.mu.Lock()
	st := m.status[id]
	known := st != nil && st.made[as.ID] == loginSig(as)
	m.mu.Unlock()
	if !known {
		if err := m.Register(ctx, id, as); err != nil {
			return nil, err
		}
	}
	// Whom the call is for, told B: _data.for beside what _data has.
	var obj map[string]json.RawMessage
	if len(bytes.TrimSpace(body)) == 0 {
		obj = map[string]json.RawMessage{}
	} else if json.Unmarshal(body, &obj) != nil || obj == nil {
		return nil, &satori.Error{Status: http.StatusBadRequest, Code: "bad_request", Message: "the body: a JSON object"}
	}
	if as.For != "" {
		var d map[string]json.RawMessage
		if raw, ok := obj["_data"]; ok && json.Unmarshal(raw, &d) != nil {
			d = nil
		}
		if d == nil {
			d = map[string]json.RawMessage{}
		}
		d["for"], _ = json.Marshal(map[string]string{"id": as.For, "name": as.ForName})
		obj["_data"], _ = json.Marshal(d)
	}
	b, _ := json.Marshal(obj)
	return m.satori(ctx, l, as.ID, method, b)
}

func (m *Manager) Register(ctx context.Context, id string, as Login) error {
	l, ok := m.get(id)
	if !ok || l.Token == "" {
		return ErrNoLink
	}
	if !validLogin(as.ID) {
		return &satori.Error{Status: http.StatusBadRequest, Code: "bad_login", Message: "no login for " + as.ID + " at the other Iridium"}
	}
	// Spoken as the first time: a login there, approved at once (B's gate.ApprovesLogin).
	if _, err := m.satori(ctx, l, as.ID, "login.get", []byte("{}")); err != nil {
		return err
	}
	prof := map[string]string{"name": as.Name}
	if as.Agent != "" {
		prof["agent"], prof["runs"] = string(as.Agent), as.Runs
	}
	if as.Face != nil {
		if img := as.Face(); len(img) > 0 {
			prof["avatar"] = base64.StdEncoding.EncodeToString(img)
		}
	}
	body, _ := json.Marshal(prof)
	if err := m.sendB(ctx, l, http.MethodPut, "/v1/internal/me/logins/"+url.PathEscape(as.ID)+"/profile", "application/json", body); err != nil {
		return err
	}
	m.mu.Lock()
	if st := m.status[id]; st != nil {
		if st.made == nil || len(st.made) > 4096 {
			st.made = map[string]string{}
		}
		st.made[as.ID] = loginSig(as)
	}
	m.mu.Unlock()
	return nil
}

// validLogin: id may be a login's ID at B (B's withLogin: 1 to 64 bytes, no /).
func validLogin(id string) bool {
	return id != "" && len(id) <= 64 && !slices.Contains([]byte(id), '/')
}

// satori calls B's Satori method as login of link l, body as it is: B's answer whole, or its
// refusal as a *satori.Error; B not reached, ErrOffline.
func (m *Manager) satori(ctx context.Context, l Link, login, method string, body []byte) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.addr()+"/v1/"+method, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+l.Token)
	req.Header.Set(satori.HeaderPlatform, satori.Platform)
	req.Header.Set(satori.HeaderUser, login)
	resp, err := m.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		return nil, &satori.Error{Status: resp.StatusCode, Code: e.Code, Message: e.Message}
	}
	return raw, nil
}

// carried are the headers of a request Fetch carries: those that ask for a part of a file or a
// version of it.
var carried = []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"}

func (m *Manager) Fetch(ctx context.Context, id, path string, h http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	for _, k := range carried {
		if v := h.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	return m.Send(ctx, id, nil, req)
}

func (m *Manager) Send(ctx context.Context, id string, as *Login, req *http.Request) (*http.Response, error) {
	l, ok := m.get(id)
	if !ok || l.Token == "" {
		return nil, ErrNoLink
	}
	path := req.URL.RequestURI()
	if req.URL.IsAbs() || req.URL.Host != "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, errors.New("not an address of B's own")
	}
	u, err := url.Parse(l.addr() + path)
	if err != nil {
		return nil, err
	}
	if as != nil {
		m.mu.Lock()
		st := m.status[id]
		known := st != nil && st.made[as.ID] == loginSig(*as)
		m.mu.Unlock()
		if !known {
			if err := m.Register(ctx, id, *as); err != nil {
				return nil, err
			}
		}
	}
	out := req.Clone(ctx)
	out.URL, out.Host, out.RequestURI = u, "", ""
	out.Header.Set("Authorization", "Bearer "+l.Token)
	if as != nil {
		out.Header.Set(satori.HeaderPlatform, satori.Platform)
		out.Header.Set(satori.HeaderUser, as.ID)
	}
	// No timeout of its own (a file may take long): ctx's.
	resp, err := (&http.Client{Transport: m.hc.Transport}).Do(out)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	return resp, nil
}
