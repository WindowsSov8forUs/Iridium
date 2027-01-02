package server

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/term"
	"github.com/kumoSleeping/iridium/internal/webapp"
	"github.com/kumoSleeping/iridium/internal/webui"
)

// Headers the local ir sends over the unix socket. HeaderAgent: an agent ran it (its environment
// says so, or it has no terminal), so no secret may go back: what needs one becomes a
// confirmation a panel answers. HeaderSession: the session it ran in (IRIDIUM_SESSION, or the
// agent's own session variable). HeaderTerm: the web terminal it ran in (IRIDIUM_TERM).
// HeaderTurn: the agent turn that opened the command terminal, checked against its record.
const (
	HeaderAgent   = "X-Iridium-Agent"
	HeaderSession = "X-Iridium-Session"
	HeaderTerm    = "X-Iridium-Term"
	HeaderTurn    = "X-Iridium-Turn"
)

// caller is who sent a request: the gate's identity, and for the socket whether an agent ran ir.
type caller struct {
	linkFor        string
	linkHolders    string
	linkHoldersSet bool
	linkHoldersSeq uint64
	linkCallback   string
	hops           string
	selfJoin       bool

	gate.Identity
	socket  bool
	agent   bool
	session string
	// script: the script of a channel the local ir runs in ("<channel>/<name>", HeaderScript).
	script string
	// via: the app an agent's ir came by on HTTP, not run here: a computer's, its session's TOKEN
	// (withAgent), or another Iridium's that runs it, sent on from there (linkAgent; viaLink).
	via string
	// web: the browser's session of the web layer (webapp.SessionOf) the request came in.
	web string
	// record: another Iridium's login or a Bot reads this session's record, an agent's of a channel
	// it is in (satoriEntry): it sees that session, in this call alone.
	record string
	// ownTerm: the local ir runs in a terminal of this Iridium's own (HeaderTerm names one).
	ownTerm       bool
	peerBound     bool // kernel socket peer belongs to a managed session or command terminal
	commandTerm   string
	commandSocket bool // a host command whose terminal and opener were checked on the unix socket
	linkCommand   *term.LinkCommand
	// calledBy: the Iridium (a link's ID) the agent's turn these words are of was called from,
	// known where the turn may be over (embedSaid; calledAt).
	calledBy string
	// member: a linked Iridium's person its Link row makes a Member here, at this Iridium's settings
	// (settingsMember): a Member of this one to the routes, by its own ID.
	member bool
}

// Web is Identity.Web, and a Link's Member at the settings.
func (c caller) Web() bool { return c.member || c.Identity.Web() }

// person reports whether a person sent it, on a login of this node or at the host (ir, or the page
// with no public origin), guest or not: what is its own (its GitHub). What one not a guest
// may do in person is Server.panel.
func (c caller) person() bool { return !c.agent && (c.Web() || c.Host()) }

// byAgent reports whether an agent sent it, not a person: its ir (the agent flag), or anything
// that names the session it runs in (a session's own TOKEN, ir inside a session).
func (c caller) byAgent() bool { return c.agent || c.session != "" }

// viaLink: c is the agent of a session another Iridium runs for this one, its ir sent on from
// there (caller.via that Iridium's app here).
func (s *Server) viaLink(c caller) bool { return c.via != "" && s.isNodeApp(c.via) }

// machine reports whether a person at the host sent it: ir over the socket, not run by an agent.
func (c caller) machine() bool { return c.socket && c.Host() && !c.agent }

// ownLinkToken is a linked Iridium itself, without a login or agent acting through it.
func (s *Server) ownLinkToken(c caller) bool {
	if c.App == "" || c.Login != "" || c.Host() || c.byAgent() {
		return false
	}
	info, ok := s.gate().Endpoint(c.App)
	return ok && isNode(info)
}

type callerKey struct{}

func callerOf(r *http.Request) caller {
	if c, ok := r.Context().Value(callerKey{}).(caller); ok {
		return c
	}
	id, _ := gate.FromContext(r.Context())
	// A session's own TOKEN: its agent's ir, at the machine (docs/exec.md "远端的 ir").
	id.Limited = id.Limited || r.Header.Get(serverlink.LimitedHeader) != ""
	linkHoldersVals, linkHoldersSet := r.Header[serverlink.HoldersHeader]
	var linkHoldersSeq uint64
	if raw := r.Header.Get(serverlink.HoldersSeqHeader); raw != "" {
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil {
			linkHoldersSeq = v
		}
	}
	c := caller{
		Identity:       id,
		agent:          id.Session != "",
		session:        id.Session,
		linkFor:        r.Header.Get(serverlink.ForHeader),
		linkHolders:    strings.Join(linkHoldersVals, " "),
		linkHoldersSet: linkHoldersSet,
		linkHoldersSeq: linkHoldersSeq,
		linkCallback:   r.Header.Get(serverlink.CallbackHeader),
		hops:           r.Header.Get(serverlink.HopsHeader),
	}
	if id.Web() {
		c.web = webapp.SessionOf(r.Context())
	}
	return c
}

// withAgent makes a session's own TOKEN (its agent's ir at another computer, docs/exec.md "远端的
// ir") the caller an agent's ir on the host's socket is: the host, or the login its session's
// turn is for (kumo, 2026-11-18: not its computer's app, whose rights kept it from the host, the
// other computers and the sessions it works with). Not the socket's: what only reads the host's
// own paths, and the credentials, stay the socket's.
func (s *Server) withAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := gate.FromContext(r.Context())
		// An agent another Iridium runs for this one, its ir sent on from there (agentir.go):
		// that Iridium's TOKEN, the session named.
		if sid := r.Header.Get(HeaderSession); ok && id.Session == "" && sid != "" {
			if c, ok := s.linkAgent(id, sid, r.Header.Get(serverlink.CallbackHeader)); ok {
				c.hops = joinHops(appendUnique(parseHops(r.Header.Get(serverlink.HopsHeader)), id.App))
				next.ServeHTTP(w, r.WithContext(context.WithValue(gate.NewContext(r.Context(), c.Identity), callerKey{}, c)))
				return
			}
		}
		if !ok || id.Session == "" {
			if c, ok := s.settingsMember(r); ok {
				r = r.WithContext(context.WithValue(r.Context(), callerKey{}, c))
			}
			next.ServeHTTP(w, r)
			return
		}
		c := caller{Identity: gate.HostIdentity, agent: true, session: id.Session, via: id.App}
		if o, ok := s.actsAs(c.session); ok {
			c.Identity = o
		}
		c.Identity.Session = id.Session
		next.ServeHTTP(w, r.WithContext(context.WithValue(gate.NewContext(r.Context(), c.Identity), callerKey{}, c)))
	})
}

// socketHandler serves the local ir, past the gate: the host, as no one (docs/node.md "本机"), or
// the person whose local login it names (HeaderLocalLogin: ir login); or, when an agent's ir names the
// session it runs in and an app or login opened that session, that one. What an agent does
// through ir is its session's opener's doing: its permissions, its usage.
func (s *Server) socketHandler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := caller{Identity: gate.HostIdentity, socket: true, agent: r.Header.Get(HeaderAgent) != "", session: r.Header.Get(HeaderSession)}
		peer := s.resolveSocketPeer(socketPeerPID(r.Context()))
		if peer.other && !c.byAgent() && r.Header.Get(HeaderScript) == "" {
			refuse(w, fault.NoPermission, "managed background processes cannot act in person on "+s.ownName())
			return
		}
		if peer.uncertain {
			refuse(w, fault.NoPermission, "this process may be an agent's: it cannot act in person on "+s.ownName()+"; run it in a terminal outside Iridium (ssh or this machine's own terminal), not inside tmux or screen started by an agent")
			return
		}
		// A script's ir: no agent's session, whatever the environment it was run in said.
		if peer.script != "" {
			if sc := r.Header.Get(HeaderScript); sc != "" && sc != peer.script {
				refuse(w, fault.NoPermission, "script mismatch on "+s.ownName())
				return
			}
			x, ok := s.scriptOfCaller(caller{script: peer.script})
			if !ok {
				refuse(w, fault.NoPermission, "the script is no longer running on "+s.ownName())
				return
			}
			scCaller := s.activeScriptCaller(x)
			c = caller{Identity: scCaller.Identity, socket: true, agent: true, script: x.Channel + "/" + x.Name}
		} else if sc := r.Header.Get(HeaderScript); sc != "" {
			if peer.term != nil || peer.session != "" || peer.webTerm {
				refuse(w, fault.NoPermission, "cannot claim a script from a session or terminal on "+s.ownName())
				return
			}
			if x, ok := s.scriptOfCaller(caller{script: sc}); ok {
				scCaller := s.activeScriptCaller(x)
				c = caller{Identity: scCaller.Identity, socket: true, agent: true, script: x.Channel + "/" + x.Name}
			}
		}
		turn := r.Header.Get(HeaderTurn)
		var t *term.Terminal
		if peer.term != nil {
			if tid := r.Header.Get(HeaderTerm); tid != "" && !strings.EqualFold(tid, peer.term.ID) {
				refuse(w, fault.NoPermission, "terminal mismatch on "+s.ownName())
				return
			}
			t, c.ownTerm = peer.term, true
			if peer.term.Turn != "" || peer.term.Session != "" {
				c.peerBound = true
			}
		} else if peer.webTerm {
			c.ownTerm = true
		} else if tid := r.Header.Get(HeaderTerm); tid != "" && s.terms != nil {
			t = s.terms.Get(tid)
			c.ownTerm = t != nil
		}
		if peer.session != "" && peer.term == nil && peer.script == "" {
			if c.session != "" && c.session != peer.session {
				refuse(w, fault.NoPermission, "session mismatch on "+s.ownName())
				return
			}
			c.session, c.agent, c.peerBound = peer.session, true, true
		}
		if t != nil && t.LinkCommand != nil {
			if c.script != "" || !s.linkedCommandCaller(&c, t, turn) {
				refuse(w, fault.NoPermission, "the Link command's original caller is unavailable on "+s.ownName())
				return
			}
		} else if !s.localCommandCaller(r, &c, t, turn) {
			refuse(w, fault.NoPermission, "the command on "+s.ownName()+" no longer belongs to the current turn")
			return
		}
		ctx := context.WithValue(gate.NewContext(r.Context(), c.Identity), callerKey{}, c)
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

// localCommandCaller resolves an ordinary socket request or a command of a
// session known here. A bound command always proves its turn.
func (s *Server) localCommandCaller(r *http.Request, c *caller, t *term.Terminal, turn string) bool {
	if c.script != "" {
		return true
	}
	if t != nil {
		if ended, _, _ := t.Ended(); ended {
			return false
		}
		if t.Turn != "" && turn == "" {
			return false
		}
	}
	if turn == "" && !c.peerBound {
		if _, hosted := s.inTurn(c.session); c.session == "" || !hosted {
			if id, dev, ok := s.socketLogin(r); ok {
				c.Identity, c.web = id, dev
			}
		}
	}
	if c.session != "" {
		if o, ok := s.actsAs(c.session); ok {
			c.Identity, c.agent = o, true
		}
	}
	return turn == "" || s.commandCaller(c, t, turn) || s.continuedCredentialCaller(r, c, t, turn)
}

// webHandler serves the TCP address: the web layer (package webapp, whichever is in place now) in
// front of the core. The core is the gate (TOKEN only, or the host by gate.AsHost), the login an
// app speaks as, Satori, and the API; the web layer serves its own pages under /_ir/ and the web
// app (package webui, or Server.App) itself, and forwards a logged-in browser as itself speaking
// for its login.
func (s *Server) webHandler(mux http.Handler) http.Handler {
	app := s.App
	if app == nil {
		app = webui.Handler().Of(s.self)
	}
	core := s.gate().Wrap(s.withLocal(s.withLogin(s.withAgent(s.withSatori(webui.Gzip(mux))))))
	s.peerCore.Store(&core)
	return legacy(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/w/") {
			s.serveWebPageProxy(w, r)
			return
		}
		s.web().Handler(core, app).ServeHTTP(w, r)
	}))
}

func (s *Server) gate() *gate.Gate { return s.g }

func (s *Server) web() *webapp.Web { return s.w.Load() }

func (s *Server) gateLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(logWriter{s.logf}, nil))
}

// openGate opens the core's gate over the store, and the web layer's TOKEN with it.
func (s *Server) openGate() error {
	g, err := gate.New(gate.Config{
		Store:             s.st.Gate(),
		Self:              s.self,
		SessionToken:      s.sessionToken,
		LocalExecToken:    s.matchLocalExec,
		OnRevoke:          s.revoked,
		OnTerminals:       s.terminalsChanged,
		OnUsers:           func(id string) { s.enforce(accessChange{machine: id}) },
		OnProfile:         s.appChanged,
		Open:              openPath,
		LoginNameTaken:    func(name string) bool { w := s.web(); return w != nil && w.NameTaken(name) },
		ComputerNameTaken: func(name string) bool { return s.st != nil && s.st.PhoneNameTaken(name, "") },
		NodeName:          s.ownName,
		Host:              hostStore{s},
		Manager:           func(id gate.Identity) bool { return s.manager(caller{Identity: id}) },
		Logger:            s.gateLog(),
	})
	if err != nil {
		return err
	}
	s.g = g
	s.webToken, err = webapp.AppToken(g)
	return err
}

// newWeb opens the web layer for enabled/origin over the store.
func (s *Server) newWeb(enabled bool, origin string) (*webapp.Web, error) {
	return webapp.New(webapp.Config{
		Public:       enabled,
		PublicOrigin: origin,
		Core:         s.g,
		Token:        s.webToken,
		Store:        s.st.Web(),
		StateDir:     s.cfg.StatePath(),
		Hosts:        s.cfg.Hosts,
		Probe:        s.probing,
		OnJoin:       s.joined,
		Asks:         &s.connects,
		OnPasskey:    func(string) { s.terminalsChanged() },
		Open:         openPath,
		Chat:         chatRoute,
		Logger:       s.gateLog(),
	})
}

const defaultTerminalsDelay = 2 * time.Second

// terminalsChanged tells the pages the apps changed (an app's avatar came, a login renamed, its
// computer connected): they fetch GET /v1/internal/apps again. The key "terminals" carries a count,
// nothing of them. The first change pushes immediately; follow-up changes within the window
// coalesce into one trailing push so bursts do not flood pages with refetches.
func (s *Server) terminalsChanged() {
	if s.linkc != nil {
		s.publishNodeRows()
	}
	s.termMu.Lock()
	defer s.termMu.Unlock()
	if s.closed.Load() {
		return
	}
	d := cmp.Or(s.terminalsDelay, defaultTerminalsDelay)
	now := time.Now()
	if s.termTimer == nil && (s.termLast.IsZero() || now.Sub(s.termLast) >= d) {
		s.termLast = now
		s.hub.Set("terminals", s.terminalsSeq.Add(1))
		return
	}
	if s.termTimer == nil {
		wait := max(d-now.Sub(s.termLast), time.Millisecond)
		s.termTimer = time.AfterFunc(wait, s.flushTerminals)
	}
}

func (s *Server) flushTerminals() {
	s.termMu.Lock()
	defer s.termMu.Unlock()
	if s.closed.Load() || s.termTimer == nil {
		return
	}
	s.termTimer = nil
	s.termLast = time.Now()
	s.hub.Set("terminals", s.terminalsSeq.Add(1))
}

// revoked forgets a revoked app's or login's web sessions and its machine. An executor's
// connection ends now, not when it next connects.
func (s *Server) revoked(id string) {
	s.botFaces.Delete(id)
	s.forgetNodeFaces(id)
	s.forgetPeerActsOfPeer(id)
	s.forgetComputerNodes(id)
	s.forgetPeerActsWhere("", s.personID(id))
	s.enforce(accessChange{machine: store.Host, who: s.personID(id)})
	s.notifyBotsOfOwner(id)
	s.watching.again(id)
	// A login of this node ("<self>/<id>"), a node's logins all together and each of them.
	// Never kick remote agents (<peer>/agent:<sid>) when deleting a Link or app; peer people still leave.
	s.leaveAll(func(m string) bool {
		return !ident.IsAgent(m) && (m == s.personID(id) || m == id || strings.HasPrefix(m, id+"/"))
	})
	if w := s.web(); w != nil {
		w.Forget(id)
	}
	if s.Remote != nil {
		s.Remote.Drop(id)
	}
	if s.terms != nil {
		for _, t := range s.terms.List() {
			if t.Computer == id {
				s.dropTerm(t)
			}
		}
	}
	if s.st == nil {
		return
	}
	// Removing a login revokes the computers it is Master of.
	for _, e := range s.gate().Access().Endpoints {
		if s.isComputer(e) && e.Owner == id {
			if err := s.gate().Revoke(e.ID); err != nil {
				s.logf("server: revoking %s's computer %s: %v", id, e.ID, err)
			}
		}
	}
	s.placesChanged(id) // a computer: by its roster, dropped next
	if err := s.st.DropAccess(id); err != nil {
		s.logf("server: dropping %s's access: %v", id, err)
	}
	// Its pairs with another node's logins, or (a linked node's app) its logins' (binds.go).
	s.dropBinds(s.personID(id))
	s.dropBinds(id)
	if err := s.st.ForgetMachine(id); err != nil {
		s.logf("server: forgetting %s's machine: %v", id, err)
	}
	s.pairPlacesSoon()
}

type logWriter struct{ logf func(string, ...any) }

func (l logWriter) Write(b []byte) (int, error) {
	l.logf("%s", strings.TrimRight(string(b), "\n"))
	return len(b), nil
}

// fromOf is who a message is from, for session.Manager's Send and Create: the caller's terminal;
// for ir on the socket run inside a session (the X-Iridium-Session header, else the request's
// caller), the terminal and that session, which the agent sees as "[ir:<session>]" and the page
// draws as a letter from that session. The terminal (本机, or the one that opened the session)
// still counts the message and its usage. Whether the agent flag is set does not matter: ir send
// does not send it, and a session in the environment is an agent's.
func (s *Server) fromOf(c caller, callerSession string) string {
	if !c.socket && c.session == "" {
		// A login of an app (not this node's): counted to the app, the login kept with the message.
		if c.Login != "" && !c.Web() && !c.Host() {
			return s.loginFrom(c.App, c.Login, sourceTag(satori.Caller{AppName: s.Tag(c.App), LoginName: c.Name}))
		}
		if d := s.deviceOfCaller(c); d != "" {
			return session.FromDevice(c.ID(), d)
		}
		return c.ID()
	}
	from := c.session
	if from == "" {
		from = callerSession
	}
	if from == "" || strings.ContainsAny(from, "[] \n") {
		return c.ID()
	}
	return session.From(c.ID(), "ir:"+from)
}

// Tag is the name terminal goes by in source tags: its name now.
func (s *Server) Tag(terminal string) string {
	if g := s.gate(); g == nil {
		return ""
	} else if info, ok := g.Endpoint(terminal); ok {
		return info.Name
	}
	return ""
}

// startOfDay is local midnight today, in ms.
func startOfDay() int64 {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local).UnixMilli()
}

func (s *Server) usedToday(id string) int64 {
	n, _ := s.st.TokensSince(id, startOfDay())
	return n
}

// using is session id if the caller may use it (start, write to, answer, steer): one it sees; an
// agent's session it sees only as one beside it in a channel (fellow) not, but its own and a
// channel (api.Session.Channel) yes. No agent is kept from anyone (docs/access.md "成员").
func (s *Server) using(c caller, id string) (*api.SessionState, error) {
	st, err := s.usingState(id)
	if err != nil {
		return nil, err
	}
	if !s.seenBy(c, st.Session) {
		return nil, errNoSession
	}
	if !st.Channel && id != c.session && !s.nonGuestAt(c, id) && !s.entersHere(c, id) {
		return st, &access.Denied{What: "using this session", Need: access.NeedBash, Rule: "without it, a session is seen beside an agent, not used"}
	}
	return st, nil
}

// use lets h act on session {id} only for a caller that may use it.
func (s *Server) use(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.using(callerOf(r), r.PathValue("id")); err != nil {
			s.error(w, r, err)
			return
		}
		// To change anything of it by an agent's ir: its own, or one it shares a channel with
		// (inChannel of a session).
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if err := s.inChannel(callerOf(r), r.PathValue("id")); err != nil {
				s.error(w, r, err)
				return
			}
		}
		h(w, r)
	}
}

// stopping lets h stop session {id}'s turn for a caller that may use it, or for the agent of a
// session in a channel with it: one agent here stops another going round or off track (kumo,
// 2026-11-26), what it may not otherwise touch.
func (s *Server) stopping(h http.HandlerFunc) http.HandlerFunc {
	use := s.steers(h)
	return func(w http.ResponseWriter, r *http.Request) {
		if c := callerOf(r); s.peers(c.session, r.PathValue("id")) {
			h(w, r)
			return
		}
		use(w, r)
	}
}

// checkCreate checks a new session: made by one not a guest, or by an agent of a turn of a guest
// into the channel it works for (launches).
func (s *Server) checkCreate(c caller, req *api.NewSession) error {
	if err := s.mayStart(c, req.Agent); err != nil {
		return err
	}
	if !s.nonGuest(c) && s.launches(c, req) {
		return nil
	}
	return s.needNonGuest(c)
}

// checkSend checks a message for session id.
func (s *Server) checkSend(c caller, id string) error {
	_, err := s.using(c, id)
	return err
}

// deviceOf is the device id is on: a login of this node's, that of its browser seen last (the
// passkey it logged in with); else what it set, else a computer.
func (s *Server) deviceOf(id string) api.Device {
	if w := s.web(); w != nil {
		if d := api.Device(w.LoginDevice(id)); d.Valid() {
			return d
		}
	}
	if d, _ := s.st.Device(id); api.Device(d).Valid() {
		return api.Device(d)
	}
	return api.DeviceComputer
}

// deviceOfCaller is the device a person's browser is on (its passkey's), "" for any
// other caller or a browser logged in before passkeys were told apart.
func (s *Server) deviceOfCaller(c caller) string {
	w := s.web()
	if c.web == "" || c.byAgent() || w == nil {
		return ""
	}
	return w.SessionDevice(c.web)
}

// appOf is an app (or the host) as the API lists it, with today's use.
func (s *Server) appOf(info gate.EndpointInfo) api.App {
	a := appFace(info)
	a.UsedToday = s.usedToday(s.cardID(info))
	if a.Host {
		a.Device = s.deviceOf(info.ID)
	}
	if isBot(info) {
		a.Color = s.appColor(info.ID)
	}
	return a
}

// loginOf is a login of this node as the API lists it.
func (s *Server) loginOf(info gate.EndpointInfo) api.Login {
	a := s.can(s.webWho(info.ID, info.Name), store.Host)
	passkeys, sessions := s.web().Counts(info.ID)
	l := s.loginFace(info)
	l.Passkeys, l.Sessions = passkeys, sessions
	l.UsedToday, l.Device = s.usedToday(s.personID(info.ID)), s.deviceOf(info.ID)
	l.Admin, l.Bash, l.All, l.Master, l.Guilds = a.Admin, a.Bash, a.All, s.hostMaster(s.personID(info.ID)), a.Guilds
	return l
}

// appFace and loginFace are who an app or a login of this node is, as the gate has it: nothing of
// it read from the store.
func appFace(info gate.EndpointInfo) api.App {
	a := api.App{
		ID: info.ID, Name: info.Name, Type: info.Type, Avatar: info.Avatar, Host: info.Host(),
		Online: info.Online > 0 || info.Host(), Connections: info.Online, CreatedAt: ms(info.CreatedAt), LastSeenAt: ms(info.LastSeenAt),
	}
	if isBot(info) {
		a.Type, a.HasToken = api.TypeBot, info.Token
	}
	return a
}

func (s *Server) loginFace(info gate.EndpointInfo) api.Login {
	return api.Login{
		App: s.gate().IdentityOf(info).App, ID: info.ID, Name: info.Name, Avatar: info.Avatar, Online: info.Online > 0, Connections: info.Online,
		CreatedAt: ms(info.CreatedAt), LastSeenAt: ms(info.LastSeenAt), ApprovedAt: ms(info.ApprovedAt),
	}
}

// meOf is the caller as GET /v1/internal/me has it.
func (s *Server) meOf(c caller, info gate.EndpointInfo) api.Me {
	id := c.Identity
	w := s.web()
	m := api.Me{
		CanBindPasskey: w != nil && w.CanBindPasskey() && c.person() && id.Login != "",
		Welcome:        id.Login != "" && s.st.WelcomePending(id.Login),
		ID:             c.ID(),
		Name:           info.Name,
		App:            id.App,
		Node:           s.self,
		Login:          id.Login,
		Avatar:         info.Avatar,
		Local:          id.Host(),
		Web:            id.Web() && !id.Host(),
		UsedToday:      s.usedToday(c.ID()),
		Public:         w != nil && w.Public(),
		ViaPublic:      viaPublic(c),
	}
	if c.byAgent() && id.Node && !id.Web() && id.Login != "" {
		// The endpoint describes the Link. A turn belongs to the login it carried.
		m.Name, m.Avatar = cmp.Or(id.Name, id.Login), ""
	}
	if id.Host() || id.Web() {
		m.Device = s.deviceOf(info.ID) // an app has none (docs/node.md "四样东西")
	}
	// One of a bound pair: the pair's name and face, its own beside (docs/link.md "账号绑定").
	if b, ok := s.boundOf(c.ID()); ok {
		m.OwnName, m.OwnAvatar = m.Name, m.Avatar
		m.Name, m.Avatar = s.bindShown(b)
	}
	a := s.canHost(c)
	m.Master, m.Admin, m.Bash, m.All, m.Guilds, m.Harness = s.hostMaster(c.ID()), a.Admin, a.Bash, a.All, a.Guilds, a.Harness
	m.Shell = !c.byAgent() && s.termsAt(c, "") == nil
	return m
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// sessionToken is the gate's Config.SessionToken: the hosted session whose own TOKEN it is, and
// the Bot of the machine it runs at.
func (s *Server) sessionToken(tok string) (endpointID, session string, ok bool) {
	if s.tokenFor != nil {
		return s.tokenFor(tok)
	}
	if s.m == nil {
		return "", "", false
	}
	return s.m.SessionToken(tok)
}

// leaveAll takes each member gone says out of every channel it is in; how many rows.
func (s *Server) leaveAll(gone func(member string) bool) int {
	if s.st == nil || s.ch == nil {
		return 0
	}
	ms, err := s.st.AllChannelMembers()
	if err != nil {
		s.logf("server: channel members: %v", err)
		return 0
	}
	n := 0
	for _, m := range ms {
		if !gone(m.Member) {
			continue
		}
		if err := s.ch.Leave(m.Channel, m.Member); err != nil {
			s.logf("server: %s leaving %s: %v", m.Member, m.Channel, err)
			continue
		}
		n++
	}
	return n
}
