// Package link is a server connection (服务端连接, docs/link.md): this Iridium (A) dials out to
// another one (B) over Satori, as an app there with B's TOKEN, and offers agents of its own as
// logins of that app. Someone in a channel of B who names such a login wakes the agent here: B's
// channel is kept here as a channel of its own (its mirror) with that agent in it, B an app here
// whose logins are the people who speak there; what the agent says in the mirror goes back to B's
// channel as the login. The agent, its session, its usage and its approvals stay here.
package link

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/api"
)

// FileName is where the links are kept in the state directory: B's TOKEN with each, so 0600 and
// never given out (View has none).
const FileName = "links.json"

// Offer is one agent offered to B: a login of this Iridium's app there (its ID there, its name
// too), and what answers to it here: a kept role (its ID or name), or else a kind of agent. A
// member of B's channel outlives any one session here: each mirror starts a session of it.
type Offer struct {
	Login string    `json:"login"`
	Role  string    `json:"role,omitempty"`
	Agent api.Agent `json:"agent,omitempty"`
	// Cwd: where its sessions work; "" the mirror's folder (this computer's scratch folder).
	Cwd string `json:"cwd,omitempty"`
}

// Mirror is B's channel Channel as login Login hears it, kept here as channel Here. Heard: the
// number of B's last message written here; Sent: the number of the last message here said back
// in B's channel. Both only go up: a message heard or said again (a resume, a restart) is not
// written twice.
type Mirror struct {
	Channel string `json:"channel"`
	Login   string `json:"login"`
	Here    string `json:"here"`
	Heard   int64  `json:"heard,omitempty"`
	Sent    int64  `json:"sent,omitempty"`
	// Asks: the asks of the agent here that are open at B: by their message's number here, B's
	// message of each.
	Asks map[int64]string `json:"asks,omitempty"`
}

// Link is one server connection as kept: B's address and TOKEN, what is offered there, and how
// far it has got: SN, B's last event (IDENTIFY's, to resume); Local, this Iridium's last event
// looked at (satori.Service.Follow); App, B as an app here.
type Link struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Token   string   `json:"token"`
	Offered []Offer  `json:"offered"`
	SN      int64    `json:"sn,omitempty"`
	Local   int64    `json:"local,omitempty"`
	App     string   `json:"app,omitempty"`
	Mirrors []Mirror `json:"mirrors,omitempty"`
}

// View is a link as a route gives it: never its TOKEN.
type View struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	URL     string       `json:"url"`
	Offered []OfferState `json:"offered"`
	// App: B as an app here (its logins: who spoke there); "" none yet.
	App string `json:"app,omitempty"`
	// Connected: its event stream to B is up now; Error: why the last try failed.
	Connected bool         `json:"connected"`
	Error     string       `json:"error,omitempty"`
	Mirrors   []MirrorView `json:"mirrors,omitempty"`
}

// OfferState is an offer and how its login stands at B: "ok" approved, "pending" waiting for a
// person there, "" not asked yet, else why it failed.
type OfferState struct {
	Offer
	State string `json:"state,omitempty"`
}

// MirrorView is a mirror as listed.
type MirrorView struct {
	Channel string `json:"channel"`
	Login   string `json:"login"`
	Here    string `json:"here"`
}

// NewLink is what POST internal/serverlinks takes.
type NewLink struct {
	Name    string  `json:"name,omitempty"`
	URL     string  `json:"url"`
	Token   string  `json:"token"`
	Offered []Offer `json:"offered"`
}

// ErrBad is a link not right as given; ErrNoLink one not there.
var (
	ErrBad    = errors.New("link")
	ErrNoLink = errors.New("no such link")
)

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBad, fmt.Sprintf(format, a...))
}

// Check makes n a Link: its address cleaned, its name (none: B's host), a new ID. The offers'
// roles and agents are the caller's to check (it knows what this Iridium has).
func Check(n NewLink) (Link, error) {
	u, err := url.Parse(strings.TrimSpace(n.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.User != nil {
		return Link{}, bad("url: B's address, https://host[:port]")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.Path = strings.TrimSuffix(u.Path, "/v1")
	tok := strings.TrimSpace(n.Token)
	if tok == "" || strings.ContainsFunc(tok, unicode.IsSpace) {
		return Link{}, bad("token: the TOKEN of this Iridium's app at B")
	}
	if len(n.Offered) == 0 {
		return Link{}, bad("offered: at least one {login, role | agent}")
	}
	seen := map[string]bool{}
	var offered []Offer
	for _, o := range n.Offered {
		o.Login = strings.TrimSpace(o.Login)
		if o.Login == "" {
			o.Login = strings.TrimSpace(o.Role)
		}
		if o.Login == "" {
			o.Login = string(o.Agent)
		}
		if !ValidLogin(o.Login) {
			return Link{}, bad("offered login %q: 1 to 64 characters, no / and no control characters", o.Login)
		}
		if o.Role == "" && o.Agent == "" {
			return Link{}, bad("offered login %s: a role or an agent", o.Login)
		}
		if seen[o.Login] {
			return Link{}, bad("offered login %s twice", o.Login)
		}
		seen[o.Login] = true
		offered = append(offered, o)
	}
	name := strings.TrimSpace(n.Name)
	if name == "" {
		name = u.Hostname()
	}
	return Link{ID: newID(), Name: name, URL: u.String(), Token: tok, Offered: offered}, nil
}

// ValidLogin: id may be a login's ID at B (as B's own check).
func ValidLogin(id string) bool {
	if id == "" || len(id) > 64 || !utf8.ValidString(id) || strings.Contains(id, "/") {
		return false
	}
	return !strings.ContainsFunc(id, unicode.IsControl)
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// file is the links' file.
type file struct {
	Links []Link `json:"links"`
}

// load reads the links kept at path; none there, none.
func load(path string) ([]Link, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f.Links, nil
}

// save writes ls to path whole (0600, by a rename: never half written).
func save(path string, ls []Link) error {
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(file{Links: ls}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// view is l as given out.
func (l Link) view() View {
	v := View{ID: l.ID, Name: l.Name, URL: l.URL, App: l.App}
	for _, o := range l.Offered {
		v.Offered = append(v.Offered, OfferState{Offer: o})
	}
	for _, m := range l.Mirrors {
		v.Mirrors = append(v.Mirrors, MirrorView{Channel: m.Channel, Login: m.Login, Here: m.Here})
	}
	return v
}

// offer is l's offer of login, if any.
func (l Link) offer(login string) (Offer, bool) {
	i := slices.IndexFunc(l.Offered, func(o Offer) bool { return o.Login == login })
	if i < 0 {
		return Offer{}, false
	}
	return l.Offered[i], true
}

// mirror is l's mirror of B's channel ch as login hears it, if any.
func (l *Link) mirror(ch, login string) *Mirror {
	for i := range l.Mirrors {
		if l.Mirrors[i].Channel == ch && l.Mirrors[i].Login == login {
			return &l.Mirrors[i]
		}
	}
	return nil
}

// mirrorHere is l's mirror kept here as channel here, if any.
func (l *Link) mirrorHere(here string) *Mirror {
	for i := range l.Mirrors {
		if l.Mirrors[i].Here == here {
			return &l.Mirrors[i]
		}
	}
	return nil
}
