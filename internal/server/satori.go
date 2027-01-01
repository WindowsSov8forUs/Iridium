package server

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Satori with ir (package satori, docs/satori.md): /v1/ on the TCP address, behind the gate and the
// login check (withLogin), and on the socket and for an agent's ir at another machine (irCaller);
// this file is the server as its Backend.

// withSatori serves /v1/ by package satori, the rest by next.
func (s *Server) withSatori(next http.Handler) http.Handler {
	var self http.Handler
	self = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A first screen asks its parts of this handler, as its caller (first.go).
		if r.Method == http.MethodGet && (strings.HasSuffix(r.URL.Path, "/first") || (strings.HasPrefix(r.URL.Path, "/v1/internal/channels/") && strings.HasSuffix(r.URL.Path, "/work"))) {
			r = r.WithContext(context.WithValue(r.Context(), firstKey{}, self))
		}
		// An agent's ir about itself in a turn another Iridium called (its card, its nick, its
		// turn's end), a channel there (its members: it leaves, adds one), or its computers and
		// terminals there (ir sh): answered there, where its channels are, its ids that Iridium's
		// (agentir.go).
		if callerSelf(r) && s.toCaller(w, r) {
			return
		}
		r, done := s.farRoute(w, r)
		if done {
			return
		}
		// A session by its id's start or self (resolve.go).
		resolved, err := s.withSessionArg(r)
		if err != nil {
			refuse(w, fault.BadRequest, err.Error())
			return
		}
		// A resolved local prefix, name or explicit self ID stays here,
		// even when the caller has a session of the same name.
		if resolved.URL.Path == r.URL.Path && s.callerTarget(w, r) {
			return
		}
		r = resolved
		// /v1/internal/<path>: Iridium's own API (Satori's "internal" routes, spec advanced/internal),
		// served by next. Satori-Platform and Satori-User-ID, if given, must be the caller's.
		// (button and the records' blocks are the Satori package's own.)
		if rest, ok := strings.CutPrefix(r.URL.Path, "/v1/internal/"); ok && rest != "button" && rest != "block.list" && rest != "block.get" && rest != "block.outline" {
			if c, ok := (satoriBackend{s}).Who(r); ok && !c.Direct {
				if p := r.Header.Get(satori.HeaderPlatform); p != "" && p != c.App && p != satori.Platform {
					refuse(w, fault.LoginMismatch, satori.HeaderPlatform+" does not match this caller on "+s.ownName())
					return
				}
				if u := r.Header.Get(satori.HeaderUser); u != "" && c.Login != "" && u != c.Login && u != s.loginID(c.App, c.Login) {
					refuse(w, fault.LoginMismatch, satori.HeaderUser+" does not match this caller on "+s.ownName())
					return
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		if s.sat != nil && (r.URL.Path == "/v1" || strings.HasPrefix(r.URL.Path, "/v1/")) {
			// The node that owns the turn resolves its links (agentir.go).
			s.embedBody(r)
			if s.routeSatori(w, r) {
				return
			}
			// Another Iridium's login: whom it calls for; the records it and a Bot read (linkremote.go).
			var ok bool
			if r, ok = s.satoriEntry(w, r, strings.TrimPrefix(r.URL.Path, "/v1/")); !ok {
				return
			}
			s.sat.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
	return self
}

type satoriBackend struct{ s *Server }

// callerAs is c as the server's caller: its app, speaking as its login. Until S2 a login counts as
// its app (gate.Identity.ID): its permissions, its usage.
func (s *Server) callerAs(c satori.Caller) caller {
	if cl, ok := c.Self.(caller); ok {
		return cl
	}
	return caller{Identity: s.identity(c.App, c.Login, cmp.Or(c.LoginName, c.AppName))}
}

// irCaller is ir's caller in Satori: the host's ir on the socket (as no one, or the person of
// its local login), an agent's (as the login its session's turn is for, socketHandler), or an
// agent's at another machine (its session's TOKEN: as that turn's login too, within its
// machine's permissions). What it may do is cl's own (Self), the same as on /v1/internal; it
// speaks as that login. ok false: not ir.
func (b satoriBackend) irCaller(cl caller) (satori.Caller, bool) {
	if !cl.socket && cl.session == "" {
		return satori.Caller{}, false
	}
	id := cl.Identity
	if !cl.socket {
		// Its turn's login; none known (or an Own/link turn with no person login), the host's.
		// Either way only the name it speaks by: what it may do is cl's own (Self).
		id = gate.HostIdentity
		if o, ok := b.s.originOf(cl.session); ok && (o.App == gate.HostID || o.Login != "") {
			id = o
		}
	} else if cl.session != "" && id.App != gate.HostID && id.Login == "" {
		// Same fallback for a local socket agent in an Own/link turn with no person login:
		// only the Satori speaker name falls back to the host; permissions stay cl's own (Self).
		id = gate.HostIdentity
	}
	if id.Login == unknownOrigin {
		// The internal sentinel is not a Satori login. Self still carries the
		// restricted caller, so the transport's speaker grants no permissions.
		id = gate.HostIdentity
	}
	sc := satori.Caller{App: id.App, AppName: b.s.Tag(id.App), Login: id.Login, LoginName: id.Name, Only: true, Direct: true, Self: cl}
	if cl.byAgent() && cl.session != "" {
		sc.AgentSession = cl.session
	}
	switch {
	case id.App == gate.HostID:
		sc.AppName, sc.Login, sc.LoginName = b.s.Tag(gate.HostID), gate.HostID, b.s.Tag(gate.HostID)
	case id.Web():
		sc.AppName = b.s.Tag(b.s.self)
	case id.Login == "":
		return satori.Caller{}, false
	}
	return sc, true
}

// Who: an app by its TOKEN (and the login it named); a login of this node likewise, by the web
// layer's TOKEN (package webapp forwards a browser so); this machine's own page as the person of
// its local login, the host's rights kept (Self), else as the host, no one ("local"). Every app
// alike (draft 一): the web layer speaks Satori as any other, one login a connection.
func (b satoriBackend) Who(r *http.Request) (satori.Caller, bool) {
	if cl, ok := r.Context().Value(callerKey{}).(caller); ok && (cl.socket || cl.session != "") {
		return b.irCaller(cl)
	}
	id, ok := gate.FromContext(r.Context())
	switch {
	case !ok || id.Session != "":
		return satori.Caller{}, false
	case id.App == gate.HostID:
		name := b.s.Tag(gate.HostID)
		return satori.Caller{App: gate.HostID, AppName: name, Login: gate.HostID, LoginName: name, Only: true, Self: caller{Identity: id}}, true
	case id.Host():
		return satori.Caller{App: b.s.self, AppName: b.s.Tag(b.s.self), Login: id.Login, LoginName: id.Name, Only: true, Self: callerOf(r)}, true
	case id.Web():
		return satori.Caller{App: b.s.self, AppName: b.s.Tag(b.s.self), Login: id.Login, LoginName: id.Name, Only: true}, true
	case id.App == "" || id.App == b.s.self:
		return satori.Caller{}, false
	}
	sc := satori.Caller{App: id.App, AppName: id.Name, Login: id.Login}
	if id.Node && id.Login != "" {
		sc.Self = callerOf(r)
	}
	// Another Iridium's login or a Bot reading the record of an agent of a channel it is in
	// (satoriEntry).
	if sid, ok := r.Context().Value(recordKey{}).(string); ok {
		cl := callerOf(r)
		cl.record = sid
		sc.Self = cl
	}
	return sc, true
}

func (b satoriBackend) AppByToken(r *http.Request, tok string) (satori.Caller, bool) {
	info, ok := b.s.gate().ByTokenFrom(r, tok)
	if !ok || !isBot(info) && !isNode(info) {
		return satori.Caller{}, false
	}
	id := b.s.gate().IdentityOf(info)
	return satori.Caller{App: id.App, AppName: info.Name, Login: id.Login}, true
}

func (b satoriBackend) Logins(app string) []satori.LoginInfo {
	switch app {
	case gate.HostID:
		return []satori.LoginInfo{{ID: gate.HostID, Name: b.s.Tag(gate.HostID)}}
	case b.s.self:
		var out []satori.LoginInfo
		for _, e := range b.s.gate().Access().Endpoints {
			if e.Kind == gate.KindPanel {
				out = append(out, satori.LoginInfo{ID: e.ID, Name: e.Name})
			}
		}
		return out
	}
	if ident.IsBotLogin(app) {
		info, ok := b.s.gate().Endpoint(app)
		if !ok {
			return nil
		}
		return []satori.LoginInfo{{ID: info.ID, Name: info.Name, Avatar: b.s.botFace(info.ID)}}
	}
	l, err := b.s.st.Logins()
	if err != nil {
		b.s.logf("server: logins: %v", err)
		return nil
	}
	var out []satori.LoginInfo
	for _, x := range l {
		if x.App == app {
			out = append(out, satori.LoginInfo{ID: x.ID, Name: x.Name})
		}
	}
	return out
}

func (b satoriBackend) LoginsIn(app, ch string) []satori.LoginInfo {
	link := b.s.isNodeApp(app)
	g, _ := b.s.guildOf(ch)
	var loginHas func(string) bool
	if link {
		_, loginHas = b.s.linkGroupOf(app, g)
	}
	among := b.s.amongPeople(ch, app, link, loginHas)
	return slices.DeleteFunc(b.Logins(app), func(l satori.LoginInfo) bool { return !among(l.ID) })
}

func (b satoriBackend) Track(r *http.Request, app string, closeFn func()) func() {
	// A login's own connection ends as it is removed; a browser's also as it logs out (package
	// webapp ends the request it forwarded).
	if id, ok := gate.FromContext(r.Context()); ok && id.App == app {
		return b.s.gate().Track(r, closeFn)
	}
	return b.s.gate().Track(r.WithContext(gate.NewContext(r.Context(), gate.Identity{App: app})), closeFn)
}

// Watch sends the states keys name (and the drafts) to a connection of a person or the host, as
// the page's event stream had them (Iridium's own, op STATE).
func (b satoriBackend) Watch(ctx context.Context, r *http.Request, c satori.Caller, changes <-chan satori.Watch, emit func(kind string, data []byte) error) error {
	cl := callerOf(r)
	if cl.App != c.App {
		cl = b.s.callerAs(c)
	}
	return b.s.watchStates(ctx, cl, changes, emit)
}

func (b satoriBackend) User(id string) (satori.User, bool) {
	info, ok := b.s.gate().Endpoint(id)
	if !ok {
		return satori.User{}, false
	}
	return satori.User{ID: info.ID, Name: info.Name, Avatar: info.Avatar}, true
}

func (b satoriBackend) Sessions(ctx context.Context, c satori.Caller) ([]api.Session, error) {
	return b.s.sessionRows(ctx, b.s.callerAs(c))
}

func (b satoriBackend) Session(id string) (*api.SessionState, error) { return b.s.saidState(id) }

// KnownModels are the models kept for agent a at machine, for a session that says none.
func (b satoriBackend) KnownModels(a api.Agent, machine string) []api.Model {
	return b.s.knownModels(a, machine)
}

func (b satoriBackend) Patch(ctx context.Context, c satori.Caller, id string, p api.SessionPatch) error {
	return b.s.patchAs(ctx, b.s.callerAs(c), id, p)
}

// satoriKeeper keeps Satori's events in the store's outbox (plugin "satori").
type satoriKeeper struct{ st *store.Store }

func (k satoriKeeper) Keep(session, typ string, data []byte) error {
	_, err := k.st.Post("satori", session, typ, string(data))
	return err
}

func (k satoriKeeper) Kept(since time.Time, visit func([]byte) bool) error {
	return k.st.VisitOutbox("satori", since, visit)
}

func (k satoriKeeper) Drop(before time.Time) error {
	return k.st.PruneOutboxCap("satori", time.Since(before), satori.KeepMax)
}

// watchList gives Satori the session list and the folder groups as they change, for its channel
// and guild events, till ctx ends.
func (s *Server) watchList(ctx context.Context) {
	sub := s.hub.Subscribe([]string{"list", "guilds"})
	defer sub.Close()
	_ = sub.Run(ctx, func(event string, data []byte) error {
		var st struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		if event != "state" || json.Unmarshal(data, &st) != nil {
			return nil
		}
		switch st.Key {
		case "list":
			var l []api.Session
			if json.Unmarshal(st.Value, &l) == nil {
				s.sat.Sessions(l)
				s.facesOnList(l)
			}
		case "guilds":
			var g api.Guilds
			if json.Unmarshal(st.Value, &g) == nil {
				s.sat.Guilds(g)
			}
		}
		return nil
	}, func() error { return nil }, func() {})
}

// satoriUser is the caller as Satori's user of a message it wrote.
func (s *Server) satoriUser(c caller) satori.User {
	switch {
	case c.Login != "" && !c.Web():
		// Another Iridium's person: by their own name, not the node's they came by (c.Name is
		// the app's): every one of otae's was "otae" among those looking (kumo, 2026-12-18).
		name, avatar, _ := s.loginNow(c.App, c.Login)
		u := satori.User{ID: s.loginID(c.App, c.Login), Name: cmp.Or(name, c.Name)}
		if ident.IsBotLogin(c.Login) {
			u.IsBot, u.Avatar = true, avatar
		}
		return u
	case c.Login != "":
		return satori.User{ID: s.personID(c.Login), Name: c.Name}
	}
	return satori.User{ID: c.App, Name: s.Tag(c.App)}
}

func (b satoriBackend) SeesGuild(c satori.Caller, w api.Workspace) bool {
	return b.s.guildSeen(b.s.callerAs(c), w)
}

func (b satoriBackend) Workspaces() ([]api.Workspace, error) {
	return b.s.m.Workspaces()
}

// Peer: app is another Iridium linked to this one (satori.Peers): one of Iridium's own, told a
// channel's events as its messages.
func (b satoriBackend) Peer(app string) bool {
	info, ok := b.s.gate().Endpoint(app)
	return ok && isNode(info)
}

// Sees: the caller sees the session (seenBy).
func (b satoriBackend) Sees(c satori.Caller, id string) bool {
	// Another Iridium's channel (linkremote.go): one who reads what it shares.
	if app, _, ok := b.s.remoteID(id); ok {
		return b.s.remoteVisible(b.s.callerAs(c), app, id)
	}
	// Where it is alone, not its whole state: asked for every event of every connection.
	at, ok := b.s.ss.Where(id)
	return ok && b.s.seenBy(b.s.callerAs(c), at)
}

// SeesListed: Sees, of a row of the list.
func (b satoriBackend) SeesListed(c satori.Caller, ss api.Session) bool {
	return b.s.seenBy(b.s.callerAs(c), ss)
}

// Guest: c is a login of this node in 访客模式, or a Bot one made.
func (b satoriBackend) Guest(c satori.Caller) bool {
	id := b.s.callerAs(c).Identity
	if owner, ok := b.s.botOwnerIdentity(id.App); ok {
		id = owner
	}
	return id.Web() && b.s.guestLogin(id.Login)
}

func (b satoriBackend) Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error) {
	return b.s.ss.Messages(id, before, after, view)
}

func (b satoriBackend) Full(id, at string) (string, error) { return b.s.ss.Full(id, at) }

// sourceTag is what the agent sees a login's message as from: "<app>·<login>".
func sourceTag(c satori.Caller) string {
	clean := func(t string) string {
		t = strings.Map(func(r rune) rune {
			if strings.ContainsRune("[]/:·", r) || !unicode.IsPrint(r) {
				return -1
			}
			return r
		}, t)
		t = strings.Join(strings.Fields(t), " ")
		if r := []rune(t); len(r) > 24 {
			t = string(r[:24])
		}
		return t
	}
	if l := clean(c.LoginName); l != "" && l != clean(c.AppName) {
		return clean(c.AppName) + "·" + l
	}
	return clean(c.AppName)
}

func (b satoriBackend) Post(ctx context.Context, c satori.Caller, id, text string, refs []string, o satori.SendOpts) (satori.SendResult, error) {
	s, cl := b.s, b.s.callerAs(c)
	// Files by their path here: ir on the socket only, as POST …/attach is.
	if len(o.Paths) > 0 && !cl.socket {
		return satori.SendResult{}, fmt.Errorf("%w: _data.paths is for ir on the host's socket; an agent shows a file by its path in the words, ![caption](<path>)", session.ErrBadRequest)
	}
	for _, p := range o.Paths {
		p, err := s.hostPath(cl, p)
		if err != nil {
			return satori.SendResult{}, err
		}
		f, err := s.files.Attach(id, p)
		if err != nil {
			return satori.SendResult{}, fmt.Errorf("%s: %w", p, err)
		}
		refs = append(refs, f.Ref)
	}
	// Another Iridium's person or agent, in a channel shared with it (linkremote.go): its words;
	// agents brought in with them by a person alone, as a guest of the channel brings them in
	// (bringIn; docs/link.md "对方 agent 的操作"). Validate _data.members upfront, then write the
	// message first and invite the agents right after so the message arrives before the join line
	// and still wakes the newly invited agents (kumo, 2026-12-13).
	var beforeWake func()
	if o.Members != nil {
		st, err := s.validateBringIn(ctx, cl, id, o.Members)
		if err != nil {
			return satori.SendResult{}, err
		}
		if st != nil {
			setup := *o.Members
			beforeWake = func() { s.doBringIn(ctx, cl, id, st, setup, o.ID) }
		}
	}
	if l, ok := s.linkOf(cl); ok {
		return s.linkPost(ctx, cl, l, id, text, refs, o, beforeWake)
	}
	req := api.Send{Text: text, Attachments: refs, Caller: o.Caller, ID: o.ID, Quote: o.Quote, Choice: o.Choice}
	if _, ok := c.Self.(caller); ok {
		return s.sendAs(ctx, cl, s.fromOf(cl, o.Caller), id, req, beforeWake)
	}
	from := s.loginFrom(c.App, c.Login, sourceTag(c))
	if cl.Host() || cl.Web() {
		from = s.fromOf(cl, o.Caller)
	}
	return s.sendAs(ctx, cl, from, id, req, beforeWake)
}

func (b satoriBackend) Answer(ctx context.Context, c satori.Caller, a api.CardAnswer) error {
	rest, _ := strings.CutPrefix(a.Card, "ask:")
	id, request, _ := strings.Cut(rest, ":")
	cl := b.s.callerAs(c)
	if err := b.s.mayAnswerAsk(cl, id, request); err != nil {
		return err
	}
	if cl.byAgent() {
		if len(a.Choices) > 0 || (a.Option != session.OptionAllow && a.Option != session.OptionDeny && a.Option != session.OptionEscalate) {
			return &access.Denied{What: "this answer", Rule: "an agent approver chooses allow, deny or escalate"}
		}
		if a.Option == session.OptionEscalate {
			return b.s.escalateAsk(cl, id, request, a.Message)
		}
	} else if a.Option == session.OptionEscalate {
		return fmt.Errorf("%w: only an agent approver may escalate", session.ErrBadRequest)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return b.s.ss.AnswerCard(ctx, a)
}

// SeesAsk: c answers session id's asks in a channel its agent is in (mayAnswer), or is an agent
// designated in id's approvers list.
func (b satoriBackend) SeesAsk(c satori.Caller, id string) bool {
	cl := b.s.callerAs(c)
	if cl.byAgent() && cl.session != "" {
		return b.s.isAgentApprover(cl.session, id)
	}
	return b.s.answersIn(cl, id)
}

func (b satoriBackend) Press(ctx context.Context, c satori.Caller, sid, from, id string) (string, error) {
	if _, err := b.s.using(b.s.callerAs(c), sid); err != nil {
		return "", err
	}
	// A key pressed changes a session's settings: a non-guest's (guest.go).
	if err := b.s.needNonGuest(b.s.callerAs(c)); err != nil {
		return "", err
	}
	if err := b.s.inChannel(b.s.callerAs(c), sid); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return b.s.ss.Press(ctx, sid, from, id, session.PressUser{ID: c.Login, Name: c.LoginName})
}

func (b satoriBackend) Upload(c satori.Caller, id, name string, size int64, body io.Reader) (string, error) {
	s := b.s
	if _, err := s.using(s.callerAs(c), id); err != nil {
		return "", err
	}
	if err := s.inChannel(s.callerAs(c), id); err != nil {
		return "", err
	}
	u, err := s.files.CreateUpload(id, api.NewUpload{Name: name, Size: size})
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := s.files.Put(u.ID, 0, io.TeeReader(body, h), size); err != nil {
		_ = s.files.Cancel(u.ID)
		return "", err
	}
	u, err = s.files.Complete(u.ID, hex.EncodeToString(h.Sum(nil)))
	if err != nil {
		return "", err
	}
	if u.File == nil {
		return "", errors.New("the upload gave no file")
	}
	return u.File.Ref, nil
}

func (b satoriBackend) File(c satori.Caller, id, ref string) (string, error) {
	return b.s.lookupAs(b.s.callerAs(c), id, ref)
}

func (b satoriBackend) ServeFile(w http.ResponseWriter, r *http.Request, path string) {
	b.s.files.ServeFile(w, r, path)
}

// MayReadRecord: whoever sees a session reads its record, an agent too (docs/channels.md
// "读记录"): read only, its secrets masked as everywhere. Not a guest: an
// agent's record is its work in every channel it is in (guest.go).
func (b satoriBackend) MayReadRecord(c satori.Caller, id string) bool {
	cl := b.s.callerAs(c)
	return b.s.nonGuest(cl) || cl.byAgent() || cl.record != "" && cl.record == id
}

// SeesUser: c may know of user id (guest.go seesUser).
func (b satoriBackend) SeesUser(c satori.Caller, id string) bool {
	return b.s.seesUser(b.s.callerAs(c), id)
}

// TellIn: an ask or error of session's agent is told in channel ch (guest.go tellIn).
func (b satoriBackend) TellIn(session, ch string) bool { return b.s.tellIn(session, ch) }

func (b satoriBackend) AgentAvatar(id string) string { return b.s.AgentAvatar(id) }

// SessionNow is the session id goes on as now, cleared (store.Now).
func (b satoriBackend) SessionNow(id string) string { return b.s.st.Now(id) }

func (b satoriBackend) Mask(text string) string { return b.s.MaskText(text) }

func (b satoriBackend) LinkFiles(text string) []api.FileRef { return b.s.files.LinkFiles(text) }

func (b satoriBackend) LinkKinds(text string) []api.FileKind { return b.s.files.LinkKinds(text) }

func (b satoriBackend) VisualizationText(id, text string) string {
	return b.s.files.VisualizationText(id, text)
}

func (b satoriBackend) Relay(session string, blk api.Block) (satori.Relay, bool) {
	return b.s.relay.RelayOf(session, blk)
}

// Fault: err's registered cause; the few that Satori's callers know by another.
func (b satoriBackend) Fault(err error) *fault.Kind {
	switch k := fault.Of(err); {
	case errors.Is(err, store.ErrNoInput):
		return fault.NoSuchMessage
	case errors.Is(err, store.ErrNoWorkspace):
		return fault.NoSuchGuild
	case k == nil && errors.Is(err, fs.ErrNotExist):
		return fault.NoSuchFile
	case k == nil && errors.As(err, new(*createError)):
		return fault.BadRequest
	case k == nil:
		return fault.Internal
	default:
		return k
	}
}

func (b satoriBackend) Create(ctx context.Context, c satori.Caller, req api.NewSession) (string, error) {
	return b.s.create(ctx, b.s.callerAs(c), req)
}

func (b satoriBackend) Marks() []api.FolderMark {
	m, err := b.s.m.Marks()
	if err != nil {
		b.s.logf("server: folder marks: %v", err)
	}
	return m
}

// MarkFolder: the panels' and the host's, as a group's name.
func (b satoriBackend) MarkFolder(c satori.Caller, path string, p api.FolderPatch) error {
	if !b.s.nonGuest(b.s.callerAs(c)) {
		return errNonGuestOnly
	}
	return b.s.m.MarkFolder(path, p)
}

// Member: c, an app's login, is one of channel id's people (its own name or its app's; everyone
// does not count): its message events are of those channels alone (satori.MemberSeer).
func (b satoriBackend) Member(c satori.Caller, id string) bool {
	cl := b.s.callerAs(c)
	if _, ok := b.s.linkOf(cl); ok {
		return b.s.entersHere(cl, id) // another Iridium: what its link shares
	}
	if app, _, ok := b.s.remoteID(id); ok {
		return b.s.remoteVisible(cl, app, id)
	}
	return b.s.named(cl, id)
}

// Named are the names words may call in session id (satori.Namer): its agents by their names
// there (channel.Member.Shown), the logins that see it by their names (ats.go persons).
func (b satoriBackend) Named(id string) []satori.Mention {
	var out []satori.Mention
	if b.s.ch != nil {
		ms, _ := b.s.ch.Named(id)
		for _, m := range ms {
			if m.Agent() {
				out = append(out, satori.Mention{Name: m.Shown(), ID: m.Member, Platform: b.s.relay.Platform(m.Member)})
			}
		}
	}
	at, ok := b.s.ss.Where(id)
	if !ok {
		return out
	}
	for _, p := range b.s.persons() {
		if sees, _ := b.s.personSees(p, at); sees && p.name != "" {
			out = append(out, satori.Mention{Name: p.name, ID: p.id, Platform: b.s.relay.Platform(p.member)})
		}
	}
	return out
}

// FarNode returns the running node ID for a mounted remote session ("" if local or unknown).
func (b satoriBackend) FarNode(session string) string { return b.s.farNode(session) }

// UserOf is who login id ("<node>/<login>") is now (satori.Users): a Bot of this node by its name
// and face; another Iridium's (a node's app) as it told with its profile (link.Client.Register):
// its name and face, its node, a Bot, or an agent of its a bot of the kind and model it said. This
// node's people and agents are not asked for.
func (b satoriBackend) UserOf(id string) (satori.User, bool) {
	app, login, ok := b.s.appLoginOf(id)
	if ok && app == b.s.self && login != "" {
		// This node's person: asked for only as one of a bound pair, the pair's name and face.
		if p, bound := b.s.boundOf(id); bound {
			name, avatar := b.s.bindShown(p)
			return satori.User{ID: id, Name: name, Avatar: avatar}, true
		}
		return satori.User{}, false
	}
	if !ok || login == "" || b.s.gate() == nil {
		return satori.User{}, false
	}
	if ident.IsBotLogin(app) {
		name, face, there := b.s.loginNow(app, login)
		return satori.User{ID: id, Name: name, Avatar: face, IsBot: true}, there
	}
	if info, found := b.s.gate().Endpoint(app); !found || !isNode(info) {
		return satori.User{}, false
	}
	u := satori.User{ID: id, XData: &satori.UserData{Node: app}}
	l, there, err := b.s.st.Login(app, login)
	if err == nil && there {
		u.Name, u.Avatar = l.Name, b.s.loginAvatarURL(app, login)
	}
	// One of a bound pair: the one person here, by its name and face (docs/link.md "账号绑定").
	if p, bound := b.s.boundOf(id); bound {
		u.Name, u.Avatar = b.s.bindShown(p)
		u.XData = nil
		return u, true
	}
	if strings.HasPrefix(login, "agent:") {
		u.IsBot = true
		u.XData.Agent, u.XData.Runs = l.Agent, l.Runs
	} else if ident.IsBotLogin(login) {
		u.IsBot = true
	}
	return u, true
}

// validateBringIn checks setup and permissions for message.create's _data.members before the
// message is written; returns the channel state when there are agents to invite (nil if empty).
func (s *Server) validateBringIn(ctx context.Context, c caller, ch string, setup *api.ChannelSetup) (*api.SessionState, error) {
	if len(setup.People) > 0 || setup.Nick != "" || len(setup.On) > 0 {
		return nil, fmt.Errorf("%w: message.create's _data.members takes agents only; people: PUT internal/channels/{id}/people", session.ErrBadRequest)
	}
	if len(setup.Agents) == 0 {
		return nil, nil
	}
	st, err := s.ss.State(ch)
	if err != nil {
		return nil, err
	}
	if _, is := s.ch.Channel(ch); !is {
		return nil, fmt.Errorf("%w: %s is no channel", session.ErrBadRequest, ch)
	}
	if err := s.managesChannel(c, ch); err != nil {
		return nil, err
	}
	if !s.nonGuestAt(c, ch) {
		if !s.guestActs(c, ch) {
			return nil, errGuest
		}
		for _, a := range setup.Agents {
			if err := s.guestMember(c, ch, a); err != nil {
				return nil, err
			}
		}
	}
	if err := s.validateHand(ch, setup.Agents); err != nil {
		return nil, err
	}
	for i := range setup.Agents {
		if err := s.prepareAgent(ctx, c, ch, &setup.Agents[i]); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// doBringIn puts setup's agents into channel ch right after the words sent with them are written
// (message.create's _data.members; kumo, 2026-12-13): each as POST …/members adds one, its line
// said and guild-member-added told; one that cannot be started is said not to be in it, as a
// channel made with it says (addOthers), and the words still go. What wakes one not said (on):
// the words of the one who brought it in (makerOn). The words are never changed to call one
// (kumo, 2026-12-08: "@pi 你好" for "你好"): each hears them by its on. The words' input id sent
// again (the page trying again) brings none in twice.
func (s *Server) doBringIn(ctx context.Context, c caller, ch string, st *api.SessionState, setup api.ChannelSetup, input string) {
	if input != "" {
		if _, again := s.broughtIn.LoadOrStore(input, true); again {
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for _, a := range setup.Agents {
		_, _, err := s.inviteAgent(ctx, c, ch, st, a)
		if err != nil {
			s.notIn(c, ch, a, err)
		}
	}
	s.membersChanged()
}
