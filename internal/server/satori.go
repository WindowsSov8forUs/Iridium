package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// Satori with ir (package satori, docs/satori.md): /v1/ on the TCP address, behind the gate and the
// login check (withLogin), and on the socket and for an agent's ir at another machine (irCaller);
// this file is the server as its Backend.

// withSatori serves /v1/ by package satori, the rest by next.
func (s *Server) withSatori(next http.Handler) http.Handler {
	var self http.Handler
	self = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A first screen asks its parts of this handler, as its caller (first.go).
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/first") {
			r = r.WithContext(context.WithValue(r.Context(), firstKey{}, self))
		}
		// A session by its id's start or self (resolve.go).
		r, err := s.withSessionArg(r)
		if err != nil {
			refuse(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		// /v1/internal/<path>: Iridium's own API (Satori's "internal" routes, spec advanced/internal),
		// served by next. Satori-Platform and Satori-User-ID, if given, must be the caller's.
		// (button and the records' blocks are the Satori package's own.)
		if rest, ok := strings.CutPrefix(r.URL.Path, "/v1/internal/"); ok && rest != "button" && rest != "block.list" && rest != "block.get" && rest != "block.outline" {
			if c, ok := (satoriBackend{s}).Who(r); ok {
				if p := r.Header.Get(satori.HeaderPlatform); p != "" && p != c.App && p != satori.Platform {
					refuse(w, http.StatusForbidden, "no_such_login", satori.HeaderPlatform+" is not this caller's")
					return
				}
				if u := r.Header.Get(satori.HeaderUser); u != "" && c.Login != "" && u != c.Login {
					refuse(w, http.StatusForbidden, "no_such_login", satori.HeaderUser+" is not this caller's")
					return
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		if s.sat != nil && (r.URL.Path == "/v1" || strings.HasPrefix(r.URL.Path, "/v1/")) {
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
func callerAs(c satori.Caller) caller {
	if cl, ok := c.Self.(caller); ok {
		return cl
	}
	return caller{Identity: gate.Identity{App: c.App, Login: c.Login, Name: c.AppName}}
}

// irCaller is ir's caller in Satori: the host's ir on the socket, an agent's (as the login its
// session's turn is for, socketHandler), or an agent's at another machine (its session's TOKEN:
// as that turn's login too, within its machine's permissions). What it may do is cl's own
// (Self), the same as on /v1/internal; it speaks as that login. ok false: not ir.
func (b satoriBackend) irCaller(cl caller) (satori.Caller, bool) {
	if !cl.socket && cl.session == "" {
		return satori.Caller{}, false
	}
	id := cl.Identity
	if !cl.socket {
		// Its turn's login; none known, the host's name. Either way only the name it speaks by:
		// what it may do is its machine's (Self).
		id = gate.HostIdentity
		if o, ok := b.s.originOf(cl.session); ok {
			id = o
		}
	}
	sc := satori.Caller{App: id.App, AppName: b.s.Tag(id.App), Login: id.Login, LoginName: id.Name, Only: true, Self: cl}
	switch {
	case id.Host():
		sc.AppName, sc.Login, sc.LoginName = b.s.Tag(gate.HostID), gate.HostID, b.s.Tag(gate.HostID)
	case id.Web():
		sc.AppName = gate.WebApp
	case id.Login == "":
		return satori.Caller{}, false
	}
	return sc, true
}

// Who: an app by its TOKEN (and the login it named); a login of ir_web likewise, by ir_web's
// TOKEN (package webapp forwards a browser so); the host (its own page, with no public origin) as
// the login "local" of the platform "local". Every app alike (draft 一): ir_web speaks Satori as
// any other, one login a connection.
func (b satoriBackend) Who(r *http.Request) (satori.Caller, bool) {
	if cl, ok := r.Context().Value(callerKey{}).(caller); ok && (cl.socket || cl.session != "") {
		return b.irCaller(cl)
	}
	id, ok := gate.FromContext(r.Context())
	switch {
	case !ok || id.Session != "":
		return satori.Caller{}, false
	case id.Host():
		// The host's own name when it has one (gate host.go), else Iridium.
		name := b.s.Tag(gate.HostID)
		return satori.Caller{App: gate.HostID, AppName: name, Login: gate.HostID, LoginName: name, Only: true}, true
	case id.Web():
		return satori.Caller{App: gate.WebApp, AppName: gate.WebApp, Login: id.Login, LoginName: id.Name, Only: true}, true
	case id.App == "" || id.App == gate.WebApp:
		return satori.Caller{}, false
	}
	return satori.Caller{App: id.App, AppName: id.Name, Login: id.Login}, true
}

func (b satoriBackend) AppByToken(r *http.Request, tok string) (satori.Caller, bool) {
	info, ok := b.s.gate().ByTokenFrom(r, tok)
	if !ok || info.Host() || info.Kind != gate.KindChannel || b.s.isComputer(info) {
		return satori.Caller{}, false
	}
	return satori.Caller{App: info.ID, AppName: info.Name}, true
}

func (b satoriBackend) Logins(app string) []satori.LoginInfo {
	switch app {
	case gate.HostID:
		return []satori.LoginInfo{{ID: gate.HostID, Name: b.s.Tag(gate.HostID)}}
	case gate.WebApp:
		var out []satori.LoginInfo
		for _, e := range b.s.gate().Access().Endpoints {
			if e.Kind == gate.KindPanel {
				out = append(out, satori.LoginInfo{ID: e.ID, Name: e.Name})
			}
		}
		return out
	}
	l, err := b.s.st.Logins()
	if err != nil {
		b.s.logf("server: logins: %v", err)
		return nil
	}
	var out []satori.LoginInfo
	for _, x := range l {
		if x.App == app && !x.ApprovedAt.IsZero() {
			out = append(out, satori.LoginInfo{ID: x.ID, Name: x.Name, Avatar: b.s.botFace(app, x.ID)})
		}
	}
	// A bot's name is Iridium's to say, as a platform's (kumo, 2026-12-02): the app's for its one
	// login (an app made by hand is one bot), the login's own among several.
	if len(out) == 1 {
		if info, ok := b.s.gate().Endpoint(app); ok {
			out[0].Shown, out[0].Name = info.Name, info.Name
		}
	}
	return out
}

func (b satoriBackend) Track(r *http.Request, app string, closeFn func()) func() {
	// A login's own connection ends as it is removed; a browser's also as it logs out (package
	// webapp ends the request it forwarded).
	if id, ok := gate.FromContext(r.Context()); ok && id.App == app {
		return b.s.gate().Track(r, closeFn)
	}
	return b.s.gate().Track(r.WithContext(gate.NewContext(r.Context(), gate.Identity{App: app})), closeFn)
}

// Watch sends the states keys name (and the drafts) to a connection of ir_web or the host, as
// the page's event stream had them (Iridium's own, op STATE).
func (b satoriBackend) Watch(ctx context.Context, r *http.Request, c satori.Caller, keys []string, emit func(kind string, data []byte) error) error {
	cl := callerOf(r)
	if cl.App != c.App {
		cl = callerAs(c)
	}
	return b.s.watchStates(ctx, cl, keys, emit)
}

func (b satoriBackend) User(id string) (satori.User, bool) {
	info, ok := b.s.gate().Endpoint(id)
	if !ok {
		return satori.User{}, false
	}
	return satori.User{ID: info.ID, Name: info.Name, Avatar: info.Avatar}, true
}

func (b satoriBackend) Sessions(ctx context.Context) ([]api.Session, error) { return b.s.m.List(ctx) }

func (b satoriBackend) Session(id string) (*api.SessionState, error) { return b.s.m.State(id) }

// KnownModels are the models kept for agent a at machine, for a session that says none.
func (b satoriBackend) KnownModels(a api.Agent, machine string) []api.Model {
	return b.s.knownModels(a, machine)
}

func (b satoriBackend) Patch(ctx context.Context, c satori.Caller, id string, p api.SessionPatch) error {
	cl := callerAs(c)
	if _, err := b.s.using(cl, id); err != nil {
		return err
	}
	// A guest changes no channel; an agent of its turn names its own session.
	if !b.s.nonGuest(cl) && (cl.session == "" || cl.session != id) {
		return errGuest
	}
	if err := b.s.inChannel(cl, id); err != nil {
		return err
	}
	// An agent's name never covers one a person gave (as ir rename did).
	if p.Name != nil && (cl.agent || cl.session != "") {
		p.ByAgent = true
		// A channel of several agents is named by people: an agent's title for it is let be.
		// One that is no session's and has no name yet takes it (the agent that made it names it).
		if c, own := b.s.ch.Own(id); b.s.multi(id) && !(own && c.Name == "") {
			p.Name = nil
		}
	}
	err := b.s.patch(ctx, id, p)
	if errors.Is(err, errPatchManager) {
		return errors.Unwrap(err)
	}
	return err
}

// satoriKeeper keeps Satori's events in the store's outbox (plugin "satori").
type satoriKeeper struct{ st *store.Store }

func (k satoriKeeper) Keep(session, typ string, data []byte) error {
	_, err := k.st.Post("satori", session, typ, string(data))
	return err
}

func (k satoriKeeper) Kept(since time.Time) ([][]byte, error) {
	l, err := k.st.OutboxAfter("satori", 0)
	var out [][]byte
	for _, o := range l {
		if o.At >= since.UnixMilli() {
			out = append(out, []byte(o.Data))
		}
	}
	return out, err
}

func (k satoriKeeper) Drop(before time.Time) error { return k.st.PruneOutbox(time.Since(before)) }

// watchList gives Satori the session list as it changes, for its channel events, till ctx ends.
func (s *Server) watchList(ctx context.Context) {
	sub := s.hub.Subscribe([]string{"list"})
	defer sub.Close()
	_ = sub.Run(ctx, func(event string, data []byte) error {
		var st struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		if event != "state" || json.Unmarshal(data, &st) != nil || st.Key != "list" {
			return nil
		}
		var l []api.Session
		if json.Unmarshal(st.Value, &l) == nil {
			s.sat.Sessions(l)
			s.facesOnList(l)
		}
		return nil
	}, func() error { return nil }, func() {})
}

// satoriUser is the caller as Satori's user of a message it wrote.
func (s *Server) satoriUser(c caller) satori.User {
	switch {
	case c.Host():
		return satori.User{ID: gate.HostID, Name: s.Tag(gate.HostID)}
	case c.Login != "" && !c.Web():
		return satori.User{ID: botUser(c.App, c.Login), Name: s.shownName(c.App, c.Login, c.Name)}
	case c.Login != "":
		return satori.User{ID: c.Login, Name: c.Name}
	}
	return satori.User{ID: c.App, Name: s.Tag(c.App)}
}

func (b satoriBackend) SeesGuild(c satori.Caller, w api.Workspace) bool {
	return b.s.guildSeen(callerAs(c), w)
}

func (b satoriBackend) Workspaces() ([]api.Workspace, error) {
	if b.s.Discover == nil {
		return nil, nil
	}
	return b.s.Discover.Workspaces()
}

// Sees: the caller sees the session (seenBy).
func (b satoriBackend) Sees(c satori.Caller, id string) bool {
	// Where it is alone, not its whole state: asked for every event of every connection.
	at, ok := b.s.m.Where(id)
	return ok && b.s.seenBy(callerAs(c), at)
}

// SeesListed: Sees, of a row of the list.
func (b satoriBackend) SeesListed(c satori.Caller, ss api.Session) bool {
	return b.s.seenBy(callerAs(c), ss)
}

func (b satoriBackend) Messages(id string, before, after int64) (api.MessagePage, error) {
	return b.s.m.Messages(id, before, after)
}

func (b satoriBackend) Full(id, at string) (string, error) { return b.s.m.Full(id, at) }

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

func (b satoriBackend) Send(ctx context.Context, c satori.Caller, id, text string, refs []string, o satori.SendOpts) (satori.SendResult, error) {
	s, cl := b.s, callerAs(c)
	// Files by their path here: ir on the socket only, as POST …/attach is.
	if len(o.Paths) > 0 && !cl.socket {
		return satori.SendResult{}, fmt.Errorf("%w: _data.paths is for ir on the host's socket", session.ErrBadRequest)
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
	req := api.Send{Text: text, Attachments: refs, Caller: o.Caller, ID: o.ID, Quote: o.Quote, Twin: o.Twin}
	if _, ok := c.Self.(caller); ok {
		return s.sendAs(ctx, cl, s.fromOf(cl, o.Caller), id, req)
	}
	from := session.FromLogin(c.App, c.Login, sourceTag(c))
	if cl.Host() || cl.Web() {
		from = s.fromOf(cl, o.Caller)
	}
	return s.sendAs(ctx, cl, from, id, req)
}

func (b satoriBackend) Answer(ctx context.Context, c satori.Caller, a api.CardAnswer) error {
	rest, _ := strings.CutPrefix(a.Card, "ask:")
	id, request, _ := strings.Cut(rest, ":")
	if err := b.s.mayAnswerAsk(callerAs(c), id, request); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return b.s.m.AnswerCard(ctx, a)
}

// SeesAsk: c answers session id's asks in a channel its agent is in (mayAnswer).
func (b satoriBackend) SeesAsk(c satori.Caller, id string) bool {
	return b.s.answersIn(callerAs(c), id)
}

func (b satoriBackend) Press(ctx context.Context, c satori.Caller, sid, from, id string) (string, error) {
	if _, err := b.s.using(callerAs(c), sid); err != nil {
		return "", err
	}
	// A key pressed changes a session's settings: a non-guest's (guest.go).
	if err := b.s.needNonGuest(callerAs(c)); err != nil {
		return "", err
	}
	if err := b.s.inChannel(callerAs(c), sid); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return b.s.m.Press(ctx, sid, from, id, session.PressUser{ID: c.Login, Name: c.LoginName})
}

func (b satoriBackend) Upload(c satori.Caller, id, name string, size int64, body io.Reader) (string, error) {
	s := b.s
	if _, err := s.using(callerAs(c), id); err != nil {
		return "", err
	}
	if err := s.inChannel(callerAs(c), id); err != nil {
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
	return b.s.lookupAs(callerAs(c), id, ref)
}

func (b satoriBackend) ServeFile(w http.ResponseWriter, r *http.Request, path string) {
	b.s.files.ServeFile(w, r, path)
}

// MayReadRecord: whoever sees a session reads its record, an agent too (docs/channels.md
// "读记录"): read only, its secrets masked as everywhere. Not a guest: an
// agent's record is its work in every channel it is in (guest.go).
func (b satoriBackend) MayReadRecord(c satori.Caller, id string) bool {
	cl := callerAs(c)
	return b.s.nonGuest(cl) || cl.byAgent()
}

// SeesUser: c may know of user id (guest.go seesUser).
func (b satoriBackend) SeesUser(c satori.Caller, id string) bool {
	return b.s.seesUser(callerAs(c), id)
}

// TellIn: an ask or error of session's agent is told in channel ch (guest.go tellIn).
func (b satoriBackend) TellIn(session, ch string) bool { return b.s.tellIn(session, ch) }

func (b satoriBackend) AgentAvatar(id string) string { return b.s.AgentAvatar(id) }

// SessionNow is the session id goes on as now, cleared (store.Now).
func (b satoriBackend) SessionNow(id string) string { return b.s.st.Now(id) }

func (b satoriBackend) Mask(text string) string { return b.s.MaskText(text) }

func (b satoriBackend) LinkFiles(text string) []api.FileRef { return b.s.files.LinkFiles(text) }

func (b satoriBackend) Relay(session string, blk api.Block) (satori.Relay, bool) {
	return b.s.relayOf(session, blk)
}

// Aside (satori.Asider): nobody has spoken in session id's own channel, and it was started for a
// channel and is still in it, or what its own channel has is only what its agent said in other
// channels (docs/relay.md: marked so) with no word of its own.
func (b satoriBackend) Aside(id string) bool {
	if b.s.ch.Spoken(id) {
		return false
	}
	if sp := b.s.spawnedOf(id); sp != nil && sp.Channel != "" && sp.Channel != id && b.s.ch.Speaks(sp.Channel, id) {
		return true
	}
	if _, bare := b.s.ch.Own(id); bare {
		return false
	}
	return b.s.ch.Copies(id)
}

// Fault: decision 28, what is not there is 422 with its code; 404 is the routes'.
func (b satoriBackend) Fault(err error) (int, string) {
	switch {
	case errors.As(err, new(*behindError)):
		return http.StatusConflict, "behind" // an agent's ir, before it read the channel
	case errors.Is(err, session.ErrNotFound):
		return http.StatusUnprocessableEntity, "no_such_session"
	case errors.Is(err, store.ErrNoInput):
		return http.StatusUnprocessableEntity, "no_such_message"
	case errors.Is(err, store.ErrNoWorkspace):
		return http.StatusUnprocessableEntity, "no_such_guild"
	case errors.Is(err, discover.ErrColor):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, access.ErrManage):
		return http.StatusForbidden, "no_permission"
	case errors.Is(err, transcript.ErrNoBlock):
		return http.StatusUnprocessableEntity, "no_such_message"
	case errors.Is(err, session.ErrGone):
		return http.StatusUnprocessableEntity, "no_such_ask"
	case errors.Is(err, files.ErrNoRef), errors.Is(err, files.ErrNoUpload), errors.Is(err, os.ErrNotExist), errors.Is(err, files.ErrChanged):
		return http.StatusUnprocessableEntity, "no_such_file"
	case errors.Is(err, session.ErrNotLive), errors.Is(err, session.ErrElsewhere), errors.Is(err, session.ErrOtherComputer), errors.Is(err, session.ErrSubagent):
		return http.StatusConflict, "not_live"
	case errors.Is(err, store.ErrUserNamed):
		return http.StatusConflict, "named" // an agent's name over one a person gave
	case errors.Is(err, discover.ErrNoName):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "timeout"
	case access.IsDenied(err):
		return http.StatusForbidden, "no_permission"
	case errors.Is(err, pathsafe.ErrDenied), errors.Is(err, pathsafe.ErrOutside):
		return http.StatusForbidden, "outside"
	case errors.Is(err, files.ErrTooLarge), errors.Is(err, files.ErrTooLong):
		return http.StatusRequestEntityTooLarge, "too_large"
	case errors.As(err, new(*createError)), errors.Is(err, session.ErrBadRequest), errors.Is(err, files.ErrBad), errors.Is(err, files.ErrNotFile),
		errors.Is(err, pathsafe.ErrRelative), errors.Is(err, files.ErrChecksum):
		return http.StatusBadRequest, "bad_request"
	}
	return http.StatusInternalServerError, "internal"
}

func (b satoriBackend) Create(ctx context.Context, c satori.Caller, req api.NewSession) (string, error) {
	return b.s.createAs(ctx, callerAs(c), req)
}

func (b satoriBackend) Marks() []api.FolderMark {
	if b.s.Discover == nil {
		return nil
	}
	m, err := b.s.Discover.Marks()
	if err != nil {
		b.s.logf("server: folder marks: %v", err)
	}
	return m
}

// MarkFolder: the panels' and the host's, as a group's name.
func (b satoriBackend) MarkFolder(c satori.Caller, path string, p api.FolderPatch) error {
	if !b.s.manager(callerAs(c)) {
		return access.ErrManage
	}
	if b.s.Discover == nil {
		return errNotIndexed
	}
	return b.s.Discover.MarkFolder(path, p)
}

func (b satoriBackend) EditQueued(c satori.Caller, id, input string, text *string) error {
	if _, err := b.s.using(callerAs(c), id); err != nil {
		return err
	}
	if text == nil {
		return b.s.m.DeleteQueued(id, input)
	}
	return b.s.m.EditQueued(id, input, *text)
}

// Member: c, an app's login, is one of channel id's people (its own name or its app's; everyone
// does not count): its message events are of those channels alone (satori.MemberSeer).
func (b satoriBackend) Member(c satori.Caller, id string) bool {
	// Another Iridium, linked back, does not hear the mirror of its own channel here (docs/link.md
	// "双向"): it would mirror the mirror.
	if b.s.links != nil && c.App != "" && b.s.links.PeerOf(id) == c.App {
		return false
	}
	return b.s.named(callerAs(c), id)
}

// Named are the names words may call in session id (satori.Namer): its agents by their nicks
// there, the logins that see it by their names (ats.go persons).
func (b satoriBackend) Named(id string) []satori.Mention {
	var out []satori.Mention
	if b.s.ch != nil {
		for _, a := range b.s.ch.Agents(id) {
			if n := b.s.ch.Nick(a); n != "" {
				out = append(out, satori.Mention{Name: n, ID: store.AgentMember(a)})
			}
		}
	}
	at, ok := b.s.m.Where(id)
	if !ok {
		return out
	}
	for _, p := range b.s.persons() {
		if sees, _ := b.s.personSees(p, at); sees && p.name != "" {
			out = append(out, satori.Mention{Name: p.name, ID: p.id})
		}
	}
	return out
}

// UserName is the name an app's one login ("<app>/<login>") goes by now: its app's (satori.UserNamer).
func (b satoriBackend) UserName(id string) (string, bool) {
	n, ok := b.s.shownNames()[id]
	return n, ok
}
