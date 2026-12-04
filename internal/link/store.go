// Package link is a server connection (服务端连接, docs/link.md): this Iridium (A) dials out to
// another one (B) over Satori, as an app there with B's TOKEN, and offers agents of its own as
// logins of that app. Someone in a channel of B who names such a login wakes the agent here: B's
// channel is kept here as a channel of its own (its mirror) with that agent in it, B an app here
// whose logins are the people who speak there; what the agent says in the mirror goes back to B's
// channel as the login. The agent, its session, its usage and its approvals stay here.
package link

import (
	"cmp"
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

// Pair is a link's pairing at B (B's POST internal/pair, docs/link.md "建立"), while it has no
// TOKEN: Request, what it asks after (who holds it takes the TOKEN: never given out); Code, what
// both sides show; State: "" a person at B has not answered yet, else how it ended: denied,
// expired, or refused (B took no request: Error says why). Ended, it stays so till asked again.
type Pair struct {
	Request string `json:"request,omitempty"`
	Code    string `json:"code,omitempty"`
	State   string `json:"state,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Link is one server connection as kept: B's address and TOKEN, what is offered there, and how
// far it has got: SN, B's last event (IDENTIFY's, to resume); Local, this Iridium's last event
// looked at (satori.Service.Follow); App, B as an app here. Token "": not paired yet, it asks B to
// pair as As (this Iridium's name there), Pair how that stands.
type Link struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Token   string   `json:"token"`
	As      string   `json:"as,omitempty"`
	Pair    *Pair    `json:"pair,omitempty"`
	Offered []Offer  `json:"offered"`
	SN      int64    `json:"sn,omitempty"`
	Local   int64    `json:"local,omitempty"`
	App     string   `json:"app,omitempty"`
	Mirrors []Mirror `json:"mirrors,omitempty"`
	// Back: the logins B offers here in turn, for which B is still owed its TOKEN here.
	Back []api.PairLogin `json:"back,omitempty"`
}

// View is a link as a route gives it: never its TOKEN. OfferState, an offer and how its login
// stands at B; MirrorView, a mirror as listed.
type (
	View       = api.ServerLink
	OfferState = api.ServerLinkOffer
	MirrorView = api.ServerLinkMirror
)

// NewLink is what POST internal/serverlinks takes.
type NewLink = api.NewServerLink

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
	if strings.ContainsFunc(tok, unicode.IsSpace) {
		return Link{}, bad("token: the TOKEN of this Iridium's app at B, or none (it pairs there)")
	}
	if len(n.Offered) == 0 {
		return Link{}, bad("offered: at least one {login, role | agent}")
	}
	seen := map[string]bool{}
	var offered []Offer
	for _, x := range n.Offered {
		o := Offer{Login: x.Login, Role: x.Role, Agent: x.Agent, Cwd: x.Cwd}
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
	return Link{ID: newID(), Name: name, URL: u.String(), Token: tok, As: strings.TrimSpace(n.As), Offered: offered}, nil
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
	if l.Token == "" {
		v.Pairing = "asking"
		if p := l.Pair; p != nil {
			v.Pairing, v.Code = cmp.Or(p.State, "pending"), p.Code
			if p.State != "" {
				v.Code, v.Error = "", p.Error
			}
		}
	}
	for _, o := range l.Offered {
		v.Offered = append(v.Offered, OfferState{Login: o.Login, Role: o.Role, Agent: o.Agent, Cwd: o.Cwd})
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
