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
// too), and the kind of agent that answers to it here (never a role: kumo, 2026-12-06). A member
// of B's channel is a session of it here, made as B adds it (docs/link.md "会话接口").
type Offer struct {
	Login string    `json:"login"`
	Agent api.Agent `json:"agent,omitempty"`
	// Cwd: where its sessions work; "" this computer's scratch folder.
	Cwd string `json:"cwd,omitempty"`
}

// Pair is a link's pairing at B (B's POST internal/pair, docs/link.md "建立"), while it has no
// TOKEN: Request, what it asks after (who holds it takes the TOKEN: never given out); Code, what
// both sides show; State: "" a person at B has not answered yet, else how it ended: denied,
// expired, or refused (B took no request: Error says why). Ended, it stays so till asked again.
type Pair struct {
	Confirm string `json:"confirm,omitempty"`
	Request string `json:"request,omitempty"`
	Code    string `json:"code,omitempty"`
	State   string `json:"state,omitempty"`
	Error   string `json:"error,omitempty"`
	Refusal string `json:"refusal,omitempty"` // B's code, refused
}

// Link is one server connection as kept: B's address and TOKEN, what is offered there, and how
// far it has got: SN, B's last event (IDENTIFY's, to resume); App, B as an app here. Token "": not paired yet, it asks B to
// pair as As (this Iridium's name there), Pair how that stands.
type Link struct {
	By          *api.PairLogin `json:"by,omitempty"`
	Requested   *api.LinkScope `json:"requested,omitempty"`
	ReceiveOnly bool           `json:"receiveOnly,omitempty"`

	On         bool    `json:"on"`
	All        bool    `json:"all,omitempty"`
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	URL        string  `json:"url"`
	Token      string  `json:"token"`
	As         string  `json:"as,omitempty"`
	Pair       *Pair   `json:"pair,omitempty"`
	Offered    []Offer `json:"offered"`
	SN         int64   `json:"sn,omitempty"`
	App        string  `json:"app,omitempty"`
	// BackOwed: B links back, and is still owed its TOKEN here for it; Back: the logins B offers
	// here in turn (none: linked all the same).
	BackOwed bool            `json:"backOwed,omitempty"`
	Back     []api.PairLogin `json:"back,omitempty"`
	// BackToken is the issued credential, kept until the handoff gets a definitive answer.
	BackToken string `json:"backToken,omitempty"`
	// Named: Name was given as the link was made (what B is called here), not B's host: pairing
	// keeps it.
	Named bool `json:"named,omitempty"`
	// Groups: the folder groups shared with B (docs/link.md "共享"): B may list the channels in
	// them, read them and speak in them, nothing more; none at first. Held to here (the server's linkPeer).
	Groups []int64 `json:"groups,omitempty"`
}

// View is a link as a route gives it: never its TOKEN. OfferState, an offer and how its login
// stands at B.
type (
	View       = api.ServerLink
	OfferState = api.ServerLinkOffer
)

// NewLink is what POST internal/serverlinks takes.
type NewLink = api.NewServerLink

// ErrBad is a link not right as given; ErrNoLink one not there.
var (
	ErrBad    = errors.New("link")
	ErrNoLink = errors.New("no such link")
	// ErrNameTaken: B's name here is another app's (Local.Peer's).
	ErrNameTaken = errors.New("its name here is another app's")
)

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBad, fmt.Sprintf(format, a...))
}

// Check makes n a Link: its address cleaned, its name (none: B's host), a new ID. The offers'
// roles and agents are the caller's to check (it knows what this Iridium has).
func Check(n NewLink) (Link, error) { return check(n, false) }

// CheckBack is Check of a link back to an Iridium that paired here: one with no address of its
// own (its pairing said none) has none, and dials in (their connection, peer.go; addr).
func CheckBack(n NewLink) (Link, error) { return check(n, strings.TrimSpace(n.URL) == "") }

func check(n NewLink, dialsIn bool) (Link, error) {
	u, err := url.Parse(strings.TrimSpace(n.URL))
	if !dialsIn && (err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.User != nil) {
		return Link{}, bad("url: B's address, https://host[:port]")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.Path = strings.TrimSuffix(u.Path, "/v1")
	tok := strings.TrimSpace(n.Token)
	if strings.ContainsFunc(tok, unicode.IsSpace) {
		return Link{}, bad("token: the TOKEN of this Iridium's app at B, or none (it pairs there)")
	}
	offered, err := CheckOffers(n.Offered)
	if err != nil {
		return Link{}, err
	}
	name := strings.TrimSpace(n.Name)
	named := name != ""
	if !named {
		name = u.Hostname()
	}
	groups, err := CheckGroups(n.Groups)
	if err != nil {
		return Link{}, err
	}
	if n.All {
		groups = nil
	}
	return Link{On: true, All: n.All, ID: newID(), Name: name, Named: named, URL: u.String(), Token: tok, As: strings.TrimSpace(n.As), Offered: offered, Groups: groups}, nil
}

// peerHost marks a synthetic address used only on the peer transport.
const peerHost = ".peer.invalid"

// addr gives this Link its own HTTP connection pool, independent of its public dial address.
func (l Link) addr() string { return "http://" + l.ID + peerHost }

// CheckGroups are folder groups gs as a link keeps them: each once, in order. Whether each is
// there is the caller's to check.
func CheckGroups(gs []int64) ([]int64, error) {
	var out []int64
	for _, g := range gs {
		if g <= 0 {
			return nil, bad("groups: %d is no folder group", g)
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, nil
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

// load reads the links kept at path; none there, none. It also captures any legacy
// master fields once for the 0.3.0-drop-link-master upgrade before any save rewrites the file.
func load(path string) ([]Link, map[string]string, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, nil, false, fmt.Errorf("%s: %w", path, err)
	}
	masters, dirty := readLegacyMasters(b)
	return f.Links, masters, dirty, nil
}

func readLegacyMasters(b []byte) (map[string]string, bool) {
	var raw struct {
		Links []struct {
			ID         string `json:"id"`
			Master     string `json:"master"`
			MasterName string `json:"masterName"`
		} `json:"links"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return nil, false
	}
	var masters map[string]string
	dirty := false
	for _, l := range raw.Links {
		if l.Master != "" || l.MasterName != "" {
			dirty = true
		}
		if who := strings.TrimSpace(l.Master); l.ID != "" && who != "" {
			if masters == nil {
				masters = map[string]string{}
			}
			masters[l.ID] = who
		}
	}
	return masters, dirty
}

// UpgradeOffers makes the offers kept before 0.2.114 as Check makes them (byKind) and keeps them
// so (server upgrade 0.2.121-link-offers; read as they are since): the links changed.
func (m *Manager) UpgradeOffers() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for i, l := range m.links {
		if o := byKind(l.Offered); !slices.Equal(o, l.Offered) {
			m.links[i].Offered = o
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, save(m.path, m.links)
}

// byKind are offers as Check makes them: a role's (no kind of agent) offered no more; each kind's
// login the kind, once (the first's folder).
func byKind(os []Offer) []Offer {
	seen := map[api.Agent]bool{}
	var out []Offer
	for _, o := range os {
		if !o.Agent.Known() || seen[o.Agent] {
			continue
		}
		seen[o.Agent] = true
		o.Login = string(o.Agent)
		out = append(out, o)
	}
	return out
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
	// Offered is a list where nothing is offered too: never null to a page (v0.2.98: a link with
	// none drew its page blank).
	v := View{On: l.On, All: l.All, ID: l.ID, Name: l.Name, URL: l.URL, App: l.App, As: l.As, Offered: []OfferState{}, Groups: append([]int64{}, l.Groups...)}
	if l.Token == "" {
		v.Pairing = "asking"
		if p := l.Pair; p != nil {
			v.Confirm = l.Pair.Confirm
			v.Pairing, v.Code = cmp.Or(p.State, "pending"), p.Code
			if p.State != "" {
				v.Code, v.Error, v.Refusal = "", p.Error, p.Refusal
			}
		}
	}
	for _, o := range l.Offered {
		v.Offered = append(v.Offered, OfferState{Login: o.Login, Agent: o.Agent, Cwd: o.Cwd})
	}
	return v
}

// Shares: l shares folder group g with B.
func (l Link) Shares(g int64) bool { return l.On && g != 0 && (l.All || slices.Contains(l.Groups, g)) }

// offer is l's offer of login, if any.
func (l Link) offer(login string) (Offer, bool) {
	i := slices.IndexFunc(l.Offered, func(o Offer) bool { return o.Login == login })
	if i < 0 {
		return Offer{}, false
	}
	return l.Offered[i], true
}

func CheckOffers(entries []api.ServerLinkOffer) ([]Offer, error) {
	seen := map[string]bool{}
	var offered []Offer
	for _, x := range entries {
		// The login is the kind: one each (kumo, 2026-12-07: logins named apart, Fable or a
		// role's name, were the same claude twice or more at B).
		o := Offer{Login: string(x.Agent), Agent: x.Agent, Cwd: x.Cwd}
		if !o.Agent.Known() {
			return nil, bad("offered %q: a kind of agent (claude, codex, pi, dsh, agy); roles are not offered", cmp.Or(string(x.Agent), x.Login))
		}
		if seen[o.Login] {
			return nil, bad("offered agent %s twice", o.Login)
		}
		seen[o.Login] = true
		offered = append(offered, o)
	}
	return offered, nil
}
