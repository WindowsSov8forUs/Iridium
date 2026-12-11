package gate

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/place"
)

// Admin errors.
var (
	ErrNotFound      = errors.New("gate: no such app or login")
	ErrComputerOwner = errors.New("gate: a computer is shared by the one who owns it now; one with no owner by nobody")
	ErrLocal         = errors.New("gate: the host is built in and has no profile")
	ErrBuiltIn       = errors.New("gate: this node's own app is built in")
	// ErrIDTaken: an app of another kind has the ID asked for (CreateAppID).
	ErrIDTaken = errors.New("gate: the ID is another app's")
)

// EndpointInfo is an app or a login of this node as listed: no secrets, no avatar bytes.
type EndpointInfo struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`             // KindPanel (a login of this node) or KindChannel (an app)
	Type        string    `json:"type,omitempty"`   // an app's type, display only
	Avatar      string    `json:"avatar,omitempty"` // URL with a version, for <img src>
	Owner       string    `json:"owner,omitempty"`  // an app's owner, a login of this node (Endpoint.Owner)
	OwnerManual bool      `json:"-"`
	Users       []string  `json:"-"`                 // a computer's: whom it is shared with (Endpoint.Users); listed by the server as the caller sees them
	Aliases     []string  `json:"aliases,omitempty"` // an app's old names (Endpoint.Aliases)
	Online      int       `json:"online,omitempty"`  // tracked live connections
	CreatedAt   time.Time `json:"createdAt"`
	LastSeenAt  time.Time `json:"lastSeenAt,omitzero"`
	ApprovedAt  time.Time `json:"approvedAt,omitzero"`
}

// Host: the host's own (HostID).
func (e EndpointInfo) Host() bool { return e.ID == HostID }

// IdentityOf is the identity of a request from e.
func (g *Gate) IdentityOf(e EndpointInfo) Identity {
	switch {
	case e.ID == HostID:
		return g.Host()
	case e.Kind == KindPanel:
		return Identity{App: g.cfg.Self, Login: e.ID, Name: e.Name, Self: g.cfg.Self, Node: true}
	}
	return Identity{App: e.ID, Name: e.Name, Self: g.cfg.Self, Node: e.ID == g.cfg.Self || e.Type == TypeIridium}
}

// Access is what `ir apps` shows of the core: the apps and this node's logins.
type Access struct {
	Endpoints []EndpointInfo `json:"endpoints"`
}

// Profile is an update to an endpoint's name and avatar. Zero fields change nothing.
type Profile struct {
	Name         *string // new name; same rules and uniqueness as at creation
	Avatar       []byte  // PNG, JPEG or WebP up to MaxAvatarBytes; stored as AvatarSize²
	RemoveAvatar bool
}

func infoOf(e Endpoint) EndpointInfo {
	info := EndpointInfo{ID: e.ID, Name: e.Name, Kind: e.Kind, Type: e.Type, Owner: e.Owner, OwnerManual: e.OwnerManual, Users: slices.Clone(e.Users), Aliases: slices.Clone(e.Aliases),
		CreatedAt: e.CreatedAt, LastSeenAt: e.LastSeenAt, ApprovedAt: e.ApprovedAt}
	if e.AvatarVersion != "" {
		info.Avatar = "/_ir/avatar/" + e.ID + "?v=" + e.AvatarVersion
	}
	return info
}

// CreateWebLogin registers a new login of this node named name (unique among them), approved now: a
// browser joined through an invite (package webapp keeps its passkey).
func (g *Gate) CreateWebLogin(name string) (EndpointInfo, error) {
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	n, err := g.checkNameLocked(name, KindPanel, "", "")
	if err != nil {
		return EndpointInfo{}, err
	}
	e := Endpoint{ID: g.newEndpointIDLocked(), Name: n, Kind: KindPanel, CreatedAt: now, LastSeenAt: now, ApprovedAt: now}
	if err := g.commitLocked(Change{Endpoints: []Endpoint{e}}); err != nil {
		return EndpointInfo{}, err
	}
	g.log.Info("gate: person added", "endpoint", e.ID, "name", e.Name)
	return infoOf(e), nil
}

// HasWebLogin: this node has a login (a person).
func (g *Gate) HasWebLogin() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hasWebLoginLocked()
}

// Seen is login id of this node, which just spoke (its last-seen time kept, once a minute).
func (g *Gate) Seen(id string) (EndpointInfo, bool) {
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.st.endpoints[id]
	if !ok || e.Kind != KindPanel {
		return EndpointInfo{}, false
	}
	if now.Sub(e.LastSeenAt) >= touchEvery {
		e.LastSeenAt = now
		g.commitLocked(Change{Endpoints: []Endpoint{e}})
	}
	return infoOf(e), true
}

// SetAppToken makes token the TOKEN of the built-in app id (this node's), adding its row if missing.
// It is never listed, found by name, renamed or removed.
func (g *Gate) SetAppToken(id, token string) error {
	if !wellFormedChannel(token) {
		return errors.New("gate: not a TOKEN")
	}
	h := hashToken(token)
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.st.endpoints[id]
	if ok && e.Kind == KindChannel && hashEqual(e.TokenHash, h) {
		return nil
	}
	if !ok {
		e = Endpoint{ID: id, Name: id, Kind: KindChannel, CreatedAt: g.now()}
	}
	e.TokenHash = h
	return g.commitLocked(Change{Endpoints: []Endpoint{e}})
}

// CreateToken makes a new app by name and gives its TOKEN: ErrNameTaken if an app has name. Each
// pairing is a new app: none is found again by its name (docs/node.md "名字").
func (g *Gate) CreateToken(name string) (EndpointInfo, string, error) {
	return g.createToken("", name, "")
}

// CreateNewToken is CreateToken.
func (g *Gate) CreateNewToken(name string) (EndpointInfo, string, error) {
	return g.createToken("", name, "")
}

// CreateApp makes a new app by name, shown as typ (display only), and gives its TOKEN: a pairing
// allowed. ErrNameTaken if an app has name.
func (g *Gate) CreateApp(name, typ string) (EndpointInfo, string, error) {
	return g.createToken("", name, typ)
}

// CreateAppID is CreateApp of an app whose ID is given (another Iridium's: its node ID, docs/node.md
// "身份"). An app of that ID and type there already is kept, its TOKEN renewed (paired again);
// one of another kind, or a login of this node with it: ErrIDTaken.
func (g *Gate) CreateAppID(id, name, typ string) (EndpointInfo, string, error) {
	if id == "" || id == HostID || id == g.cfg.Self || strings.ContainsAny(id, "/ :") {
		return EndpointInfo{}, "", ErrIDTaken
	}
	g.mu.Lock()
	e, ok := g.st.endpoints[id]
	g.mu.Unlock()
	if ok {
		if e.Kind != KindChannel || e.Type != typ {
			return EndpointInfo{}, "", ErrIDTaken
		}
		return g.RenewToken(id)
	}
	return g.createToken(id, name, typ)
}

// SetType sets app id's type (shown, and which names it is unique among: nameClass).
func (g *Gate) SetType(id, typ string) (EndpointInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.st.endpoints[id]
	if !ok || e.Kind != KindChannel {
		return EndpointInfo{}, ErrNotFound
	}
	if e.Type == typ {
		return infoOf(e), nil
	}
	e.Type = typ
	if err := g.commitLocked(Change{Endpoints: []Endpoint{e}}); err != nil {
		return EndpointInfo{}, err
	}
	return infoOf(e), nil
}

type ownerSource int

const (
	ownerPairing ownerSource = iota
	ownerManual
	ownerDesktop
)

// SetOwner sets the owner at pairing. An empty login clears the owner.
func (g *Gate) SetOwner(id, login string) (EndpointInfo, error) {
	info, _, err := g.setOwner(id, login, ownerPairing)
	return info, err
}

// SetManualOwner keeps login (including no owner) across desktop logins and reconnects.
func (g *Gate) SetManualOwner(id, login string) (EndpointInfo, error) {
	info, _, err := g.setOwner(id, login, ownerManual)
	return info, err
}

// SetAutoOwner assigns the desktop login unless the owner was set manually. It reports a change.
func (g *Gate) SetAutoOwner(id, login string) (EndpointInfo, bool, error) {
	return g.setOwner(id, login, ownerDesktop)
}

func (g *Gate) setOwner(id, login string, source ownerSource) (EndpointInfo, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.st.endpoints[id]
	if !ok || e.Kind != KindChannel {
		return EndpointInfo{}, false, ErrNotFound
	}
	if source == ownerDesktop && e.OwnerManual {
		return infoOf(e), false, nil
	}
	if login != "" {
		if o, ok := g.st.endpoints[login]; !ok || o.Kind != KindPanel {
			return EndpointInfo{}, false, ErrNotFound
		}
	}
	if e.Owner != login {
		e.Owner, e.Users = login, nil
	} else if source != ownerManual || e.OwnerManual {
		return infoOf(e), false, nil
	}
	if source == ownerManual {
		e.OwnerManual = true
	}
	if err := g.commitLocked(Change{Endpoints: []Endpoint{e}}); err != nil {
		return EndpointInfo{}, false, err
	}
	return infoOf(e), true, nil
}

// SetComputerUsers makes users (logins of this node, by ID) whom computer id is shared with, the
// whole list: while owner, the one the caller was let through as, owns it still.
func (g *Gate) SetComputerUsers(id, owner string, users []string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.st.endpoints[id]
	if !ok || e.Kind != KindChannel || e.Type != TypeComputer {
		return ErrNotFound
	}
	if owner == "" || e.Owner != owner {
		return ErrComputerOwner
	}
	shared := make([]string, 0, len(users))
	for _, u := range users {
		if login, ok := g.st.endpoints[u]; !ok || login.Kind != KindPanel {
			return ErrNotFound
		}
		if u != owner {
			shared = append(shared, u)
		}
	}
	slices.Sort(shared)
	shared = slices.Compact(shared)
	if slices.Equal(e.Users, shared) {
		return nil
	}
	e.Users = shared
	return g.commitLocked(Change{Endpoints: []Endpoint{e}})
}

// RenewToken gives app id a new TOKEN (an update pairing allowed): the old one stops working and
// its connections are closed; its name, usage and permissions stay.
func (g *Gate) RenewToken(id string) (EndpointInfo, string, error) {
	token := newChannelToken()
	g.mu.Lock()
	e, ok := g.st.endpoints[id]
	if !ok || e.Kind != KindChannel {
		g.mu.Unlock()
		return EndpointInfo{}, "", ErrNotFound
	}
	e.TokenHash = hashToken(token)
	err := g.commitLocked(Change{Endpoints: []Endpoint{e}})
	g.mu.Unlock()
	if err != nil {
		return EndpointInfo{}, "", err
	}
	g.closeConns(func(c *conn) bool { return c.of(e.ID) })
	g.log.Info("gate: app TOKEN renewed", "endpoint", e.ID, "name", e.Name)
	return infoOf(e), token, nil
}

func (g *Gate) createToken(id, name, typ string) (EndpointInfo, string, error) {
	token := newChannelToken()
	g.mu.Lock()
	n, err := g.checkNameLocked(name, KindChannel, typ, "")
	if err != nil {
		g.mu.Unlock()
		return EndpointInfo{}, "", err
	}
	if id == "" {
		id = g.newEndpointIDLocked()
	} else if _, taken := g.st.endpoints[id]; taken {
		g.mu.Unlock()
		return EndpointInfo{}, "", ErrIDTaken
	}
	e := Endpoint{ID: id, Name: n, Kind: KindChannel, Type: typ, CreatedAt: g.now(), TokenHash: hashToken(token)}
	err = g.commitLocked(Change{Endpoints: append(g.unaliasLocked(n, e), e)})
	g.mu.Unlock()
	if err != nil {
		return EndpointInfo{}, "", err
	}
	g.log.Info("gate: app TOKEN issued", "endpoint", e.ID, "name", e.Name)
	return infoOf(e), token, nil
}

// unaliasLocked is the apps of of's type but of that had name as an old one, without it: of has taken it
// (docs/node.md "名字": an old name finds its app till another takes it).
func (g *Gate) unaliasLocked(name string, of Endpoint) []Endpoint {
	k := nameKey(name)
	var out []Endpoint
	for _, e := range g.st.endpoints {
		if e.ID == of.ID || e.Kind != KindChannel || nameClass(e.Type) != nameClass(of.Type) {
			continue
		}
		if i := slices.IndexFunc(e.Aliases, func(a string) bool { return nameKey(a) == k }); i >= 0 {
			e.Aliases = slices.Delete(slices.Clone(e.Aliases), i, i+1)
			out = append(out, e)
		}
	}
	return out
}

// renamedLocked is e's aliases once it is renamed to n: its name till now one more (the oldest
// dropped past maxAliases), n none of them.
func renamedLocked(e Endpoint, n string) []string {
	k := nameKey(n)
	out := slices.DeleteFunc(slices.Clone(e.Aliases), func(a string) bool { return nameKey(a) == k || nameKey(a) == nameKey(e.Name) })
	if e.Name != "" && nameKey(e.Name) != k {
		out = append(out, e.Name)
	}
	if len(out) > maxAliases {
		out = out[len(out)-maxAliases:]
	}
	return out
}

// maxAliases is how many old names an app keeps.
const maxAliases = 8

// Access lists every app and every login of this node: `ir apps`. (Not this node's own app row.)
func (g *Gate) Access() Access {
	online := map[string]int{}
	g.connMu.Lock()
	for c := range g.conns {
		online[c.endpoint]++
	}
	g.connMu.Unlock()

	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.st.state()
	out := Access{Endpoints: []EndpointInfo{}}
	for _, e := range st.Endpoints {
		if e.ID == g.cfg.Self {
			continue
		}
		info := infoOf(e)
		info.Online = online[e.ID]
		out.Endpoints = append(out.Endpoints, info)
	}
	return out
}

// Endpoint returns one app or login of this node by ID (a login's also by its whole ID,
// "<self>/<login>"), including the host.
func (g *Gate) Endpoint(id string) (EndpointInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id == HostID {
		return g.hostInfoLocked(), true
	}
	e, ok := g.endpointLocked(id)
	return infoOf(e), ok
}

// endpointLocked is the app or login id names: its key, or a login's whole ID.
func (g *Gate) endpointLocked(id string) (Endpoint, bool) {
	if e, ok := g.st.endpoints[id]; ok {
		return e, true
	}
	if rest, ok := strings.CutPrefix(id, g.cfg.Self+"/"); ok {
		if e, ok := g.st.endpoints[rest]; ok && e.Kind == KindPanel {
			return e, true // a person of this node
		}
	}
	return Endpoint{}, false
}

// ByToken returns the app whose TOKEN tok is, whatever it has been renamed to since.
// ByTokenFrom is ByToken for a TOKEN that came in a request's body (Satori's IDENTIFY): a bad one
// is logged with r's client, as a bad bearer token is.
func (g *Gate) ByTokenFrom(r *http.Request, tok string) (EndpointInfo, bool) {
	if info, ok := g.ByToken(tok); ok {
		return info, true
	}
	g.log.Info("gate: bad token in a stream", "client", ClientKey(r, g.ipHeader))
	return EndpointInfo{}, false
}

func (g *Gate) ByToken(tok string) (EndpointInfo, bool) {
	tok = strings.TrimSpace(tok)
	if !wellFormedChannel(tok) {
		return EndpointInfo{}, false
	}
	h := hashToken(tok)
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, e := range g.st.endpoints {
		if e.Kind == KindChannel && e.ID != g.cfg.Self && e.TokenHash != "" && hashEqual(e.TokenHash, h) {
			return infoOf(e), true
		}
	}
	return EndpointInfo{}, false
}

// TokenHash is the hash of endpoint id's TOKEN ("" for none), to know its holder by after it is
// revoked (SameToken).
func (g *Gate) TokenHash(id string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.st.endpoints[id].TokenHash
}

// SameToken: tok is the TOKEN whose hash TokenHash gave.
func SameToken(hash, tok string) bool {
	return hash != "" && hashEqual(hash, hashToken(strings.TrimSpace(tok)))
}

// IsHostRef: ref names the host (its ID, local, or one of its reserved names): place.IsHost, the
// one list of them.
func IsHostRef(ref string) bool { return place.IsHost(ref) }

// Find returns one app or login of this node by ID or name, including the host: an app by its
// name, a login as "<node>/名字" (or by its name alone when no app has it).
func (g *Gate) Find(ref string) (EndpointInfo, bool) {
	if IsHostRef(ref) {
		return g.Endpoint(HostID)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.isHostNameLocked(ref) {
		return g.hostInfoLocked(), true
	}
	e, ok := g.findLocked(ref)
	return infoOf(e), ok
}

// CheckName returns the stored form of name if a new app of type typ could take it.
func (g *Gate) CheckName(name, typ string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.checkNameLocked(name, KindChannel, typ, "")
}

// CheckLoginName returns the stored form of name if no login of this node has it (an invite's names
// are package webapp's to check).
func (g *Gate) CheckLoginName(name string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.checkNameLocked(name, KindPanel, "", "")
}

// UpdateProfile changes the name and/or avatar of the endpoint ref (ID or name):
// `ir profile`, and ServeProfile for the web and plugins.
func (g *Gate) UpdateProfile(ref string, p Profile) (EndpointInfo, error) {
	var avatar []byte
	var version string
	if p.Avatar != nil {
		var err error
		if avatar, version, err = makeAvatar(p.Avatar); err != nil {
			return EndpointInfo{}, err
		}
	}
	// A name an invite of this node holds, asked before the lock: the web layer calls in here
	// holding its own.
	held := false
	if n, err := NormalizeName(deref(p.Name)); p.Name != nil && err == nil && g.cfg.LoginNameTaken != nil {
		held = g.cfg.LoginNameTaken(n)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if IsHostRef(ref) || g.isHostNameLocked(ref) {
		return g.updateHostLocked(p, avatar, version, held)
	}
	e, ok := g.findLocked(ref)
	if !ok {
		return EndpointInfo{}, ErrNotFound
	}
	var others []Endpoint
	if p.Name != nil {
		n, err := g.checkNameLocked(*p.Name, e.Kind, e.Type, e.ID)
		if err != nil {
			return EndpointInfo{}, err
		}
		if held && e.Kind == KindPanel {
			return EndpointInfo{}, ErrNameTaken
		}
		if e.Kind == KindChannel {
			e.Aliases = renamedLocked(e, n)
			others = g.unaliasLocked(n, e)
		}
		e.Name = n
	}
	if p.RemoveAvatar {
		e.Avatar, e.AvatarVersion = nil, ""
	}
	if avatar != nil {
		e.Avatar, e.AvatarVersion = avatar, version
	}
	if err := g.commitLocked(Change{Endpoints: append(others, e)}); err != nil {
		return EndpointInfo{}, err
	}
	g.log.Info("gate: profile updated", "endpoint", e.ID, "name", e.Name, "avatar", e.AvatarVersion != "")
	if g.cfg.OnProfile != nil {
		go g.cfg.OnProfile(e.ID)
	}
	return infoOf(e), nil
}

// Revoke removes the app or login of this node ref (Find's), closing its tracked connections, then
// tells Config.OnRevoke (the web layer ends a login's web sessions there): `ir apps rm`. A login's
// apps are nobody's then, and the computers shared with it no longer are.
func (g *Gate) Revoke(ref string) error {
	if IsHostRef(ref) {
		return ErrLocal
	}
	if ref == g.cfg.Self {
		return ErrBuiltIn
	}
	g.mu.Lock()
	e, ok := g.findLocked(ref)
	if !ok {
		g.mu.Unlock()
		return ErrNotFound
	}
	change := Change{DeleteEndpoints: []string{e.ID}}
	if e.Kind == KindPanel {
		for _, app := range g.st.endpoints {
			switch {
			case app.Owner == e.ID:
				app.Owner, app.Users = "", nil
			case slices.Contains(app.Users, e.ID):
				app.Users = slices.DeleteFunc(slices.Clone(app.Users), func(id string) bool { return id == e.ID })
			default:
				continue
			}
			change.Endpoints = append(change.Endpoints, app)
		}
	}
	err := g.commitLocked(change)
	g.mu.Unlock()
	if err != nil {
		return err
	}
	g.closeConns(func(c *conn) bool { return c.of(e.ID) })
	g.log.Info("gate: endpoint revoked", "endpoint", e.ID, "name", e.Name)
	if g.cfg.OnRevoke != nil {
		g.cfg.OnRevoke(e.ID)
	}
	return nil
}

// findLocked resolves an app or a login of this node by ID or by name (Find's). IDs are longer than
// any name.
func (g *Gate) findLocked(ref string) (Endpoint, bool) {
	if ref == g.cfg.Self {
		return Endpoint{}, false
	}
	if e, ok := g.st.endpoints[ref]; ok {
		return e, true
	}
	// By its ID here: a person "<self>/<login>" (or its name).
	if rest, ok := strings.CutPrefix(ref, g.cfg.Self+"/"); ok {
		if e, ok := g.st.endpoints[rest]; ok && e.Kind == KindPanel {
			return e, true
		}
		return g.byNameLocked(rest, KindPanel)
	}
	if e, ok, done := g.appNamedLocked(ref); done {
		return e, ok
	}
	if e, ok := g.byNameLocked(ref, KindPanel); ok {
		return e, true
	}
	return g.byAliasLocked(ref)
}

// appNamedLocked is the app name names (done), when it settles it: a name more than one app has
// (a computer's and a node's: nameClass) none, never one of them at random; the one app that has
// it.
func (g *Gate) appNamedLocked(name string) (e Endpoint, ok, done bool) {
	switch ms := g.matchLocked(name); len(ms) {
	case 0:
		return Endpoint{}, false, false
	case 1:
		return ms[0], true, true
	}
	return Endpoint{}, false, true
}

// matchLocked are the apps whose name is name.
func (g *Gate) matchLocked(name string) []Endpoint {
	n, err := NormalizeName(name)
	if err != nil {
		return nil
	}
	k := nameKey(n)
	var out []Endpoint
	for _, e := range g.st.endpoints {
		if e.Kind == KindChannel && nameKey(e.Name) == k {
			out = append(out, e)
		}
	}
	return out
}

// byAliasLocked finds the app that had name before it was renamed (Endpoint.Aliases).
func (g *Gate) byAliasLocked(name string) (Endpoint, bool) {
	n, err := NormalizeName(name)
	if err != nil {
		return Endpoint{}, false
	}
	k := nameKey(n)
	for _, e := range g.st.endpoints {
		if e.Kind == KindChannel && slices.ContainsFunc(e.Aliases, func(a string) bool { return nameKey(a) == k }) {
			return e, true
		}
	}
	return Endpoint{}, false
}

// FindAppWhere is FindApp among the apps ok says (a computer, a node: its name is unique among
// its type's alone, nameClass).
func (g *Gate) FindAppWhere(ref string, ok func(EndpointInfo) bool) (EndpointInfo, bool) {
	// ok is asked outside the lock: what it asks may come back here.
	g.mu.Lock()
	apps := make([]Endpoint, 0, len(g.st.endpoints))
	for _, e := range g.st.endpoints {
		if e.Kind == KindChannel {
			apps = append(apps, e)
		}
	}
	g.mu.Unlock()
	k := ""
	if n, err := NormalizeName(ref); err == nil {
		k = nameKey(n)
	}
	var byName, byAlias *Endpoint
	for _, e := range apps {
		switch {
		case e.ID == ref:
		case k != "" && nameKey(e.Name) == k:
			if byName != nil {
				continue
			}
		case k != "" && byAlias == nil && slices.ContainsFunc(e.Aliases, func(a string) bool { return nameKey(a) == k }):
		default:
			continue
		}
		if !ok(infoOf(e)) {
			continue
		}
		switch {
		case e.ID == ref:
			return infoOf(e), true
		case nameKey(e.Name) == k:
			byName = &e
		default:
			byAlias = &e
		}
	}
	if byName != nil {
		return infoOf(*byName), true
	}
	if byAlias != nil {
		return infoOf(*byAlias), true
	}
	return EndpointInfo{}, false
}

// FindApp is the app ref names: its ID, its name, or a name it had (an alias); never a login.
func (g *Gate) FindApp(ref string) (EndpointInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if e, ok := g.st.endpoints[ref]; ok && e.Kind == KindChannel {
		return infoOf(e), true
	}
	if e, ok, done := g.appNamedLocked(ref); done {
		return infoOf(e), ok
	}
	if e, ok := g.byAliasLocked(ref); ok {
		return infoOf(e), true
	}
	return EndpointInfo{}, false
}

// byNameLocked finds the app (KindChannel) or login of this node (KindPanel) by name.
func (g *Gate) byNameLocked(name, kind string) (Endpoint, bool) {
	n, err := NormalizeName(name)
	if err != nil {
		return Endpoint{}, false
	}
	k := nameKey(n)
	for _, e := range g.st.endpoints {
		if e.Kind == kind && nameKey(e.Name) == k {
			return e, true
		}
	}
	return Endpoint{}, false
}

// checkNameLocked normalizes raw and checks that no other of its kind (but exceptEndpoint) holds
// it: names are unique among apps, and among this node's logins.
func (g *Gate) checkNameLocked(raw, kind, typ, exceptEndpoint string) (string, error) {
	n, err := NormalizeName(raw)
	if err != nil {
		return "", err
	}
	k := nameKey(n)
	class := nameClass(typ)
	for _, e := range g.st.endpoints {
		if e.Kind == kind && e.ID != exceptEndpoint && nameKey(e.Name) == k && (kind != KindChannel || nameClass(e.Type) == class) {
			return "", ErrNameTaken
		}
	}
	// A computer's is compared with computers' alone (a place names it apart: <computer>@<node>).
	if kind == KindChannel && class == TypeComputer {
		return n, nil
	}
	if g.isHostNameLocked(n) { // the host's own name (host.go)
		return "", ErrNameTaken
	}
	// This node's own name: a node's is unique among the nodes, this one too.
	if kind == KindChannel && g.cfg.NodeName != nil {
		if own := g.cfg.NodeName(); own != "" && nameKey(own) == k {
			return "", ErrNameTaken
		}
	}
	return n, nil
}

// The types of app whose names are places (kumo, 2026-12-09, #4310): a name is unique among its
// own type's, not in one table.
const (
	TypeComputer = "computer" // api.TypeComputer
	TypeIridium  = "iridium"  // another Iridium linked here, a node
)

// nameClass is which names an app of type typ's is compared with: a computer's with computers',
// a node's with nodes' (this node's own name and the host's among them), any other app's with
// the others'.
func nameClass(typ string) string {
	if typ == TypeComputer || typ == TypeIridium {
		return typ
	}
	return ""
}

// NameKey is the form names are compared in (case and width folded).
func NameKey(name string) string { return nameKey(name) }

func (g *Gate) newEndpointIDLocked() string {
	for {
		id := newID(10) // 16 characters: longer than any name
		if _, taken := g.st.endpoints[id]; !taken {
			return id
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
