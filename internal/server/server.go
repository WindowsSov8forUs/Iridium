// Package server is Iridium's HTTP API (docs/api.md), served on a loopback TCP address for the
// web page and on a unix socket (0600) for the local ir, the same API on both.
package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/handoff"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/joinscript"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/pricing"
	"github.com/kumoSleeping/iridium/internal/public"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/term"
	"github.com/kumoSleeping/iridium/internal/transcript"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/voice"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

type Server struct {
	// personas: the agents' hosts' personas, kept a while (personas.go).
	personas      personasCache
	browserRanges browserRangeLog // recently logged 206 range reads (file_browser.go)
	// choosing: the kinds whose choices are being asked for behind a reply (agentChoices), by
	// choicesKey.
	choosing sync.Map
	// copyPiece, when set (tests), is told each piece a copy across machines wrote (copyPieces).
	copyPiece func(done int64)
	// probeWait: how long agentChoices waits for a kind's models asked of the agent itself
	// (session.ProbeModels) where no session of it said them; 0: probeWait.
	probeWait time.Duration

	cfg config.Config
	m   *session.Manager
	hub *hub.Hub

	turns  origins    // whose turn each session runs (origin.go)
	guests guestCache // who is not a guest, as read from the store (perms.go)
	// watching: the open streams' WATCH by whose trust filters them, begun again as it changes.
	watching watching
	handed   handed // the input each agent was last handed, its turn going on (guest.go)
	// stoppedBy: who stopped each session's turn, by name, till its calls are closed (closeCalls).
	stoppedBy    sync.Map
	terminalsSeq atomic.Int64 // the "terminals" state's count (terminalsChanged)
	// terms: the terminals (terms.go); termsSeq, the "terms" state's count; termsMu, one
	// machine's terminals brought in line at a time (termsSync).
	terms     *term.Registry
	termsSeq  atomic.Int64
	termsMu   sync.Mutex
	termsOnce sync.Once
	// CLI runs the ir of a session at another machine (POST /v1/internal/cli); nil: none.
	CLI CLIAt
	// tokenFor stands in for the session manager's SessionToken in tests.
	tokenFor func(tok string) (endpointID, session string, ok bool)
	st       *store.Store
	logf     func(string, ...any)
	// ConfigPath is where PUT /v1/internal/public saves public.origin; "" saves it nowhere.
	ConfigPath string
	// Updater, if set, serves /v1/internal/update and carries the state "update".
	Updater *update.Updater
	// Tunnel runs the Cloudflare tunnel ir public set up (internal/public); nil: none here.
	Tunnel *public.Tunnel
	// Flow turns the public address on (internal/public); nil: not here.
	Flow *public.Flow
	// Joins is this computer as a computer of other Iridiums (joined.go); nil: it joins none.
	Joins Joins
	// Prices, if set, prices the usage the agents gave no cost (GET /v1/internal/usage).
	Prices *pricing.Catalog

	cmu      sync.Mutex // one config change at a time (SaveConfig); guards cfg's settings
	gmu      sync.Mutex // one change of ir_web at a time
	g        *gate.Gate // the core's door and registry (access.go)
	w        atomic.Pointer[webapp.Web]
	webToken string     // ir_web's own TOKEN, which it speaks to the core with
	initErr  error      // ir_web for cfg.Public.Origin would not open; Listen gives it
	asks     *needs     // what waits for a person (needs.go)
	more     *moreNeeds // asks' first sightings (needs_more.go)
	pairs    *pairs     // apps asking to pair (pairing.go)
	joins    *joinCodes // codes by which a computer joins as a person's own (joincode.go)
	vault    *vault     // the credentials' masks and allowed uses (routes_secrets.go)

	// Home is the home folder here, where the scratch folder is (places.go scratchAt); "": the
	// user's.
	Home string
	// Discover and Folders, if set, serve the workspaces and the folder picker (routes_discover.go).
	Discover *discover.Index
	Folders  discover.Folders
	// App is the web app on the TCP address, past the API; nil is the embedded build (webui).
	App http.Handler
	// Remote, if set, takes executors' connections at /v1/internal/exec (docs/exec.md).
	Remote       *remote.Hub
	localExec    atomic.Pointer[remote.LocalExecAuth]
	localExecSeq atomic.Int64

	// bin: the release archives as served here (binaries()).
	bin     *joinscript.Binaries
	binOnce sync.Once

	files  *files.Service   // routes_files.go
	sat    *satori.Service  // /v1/: Satori with ir (satori.go)
	ch     *channel.Service // what is said in the channels (docs/channels.md)
	chain  chains           // each channel's run of agents passing messages on (channels.go)
	goneOn goOns            // the paused messages a person went on with (channels.go goOn)

	viewers viewers // who is looking at each channel now (channels.go)
	dms     dms     // the channels that are two people's (channels.go)
	calls   calls   // the channels each agent was called in by a subscription (channels.go)
	// joining: the sessions started for a channel and not in it yet, each with that channel
	// (channelOf): listed as in it from the first.
	joining sync.Map
	// ownMu: one at a time finds or makes the channel a session is spoken to in (channelFor).
	ownMu   sync.Mutex
	answers answers // what each agent writes, said in turn where it was called (channels.go)
	twins   twins   // the messages of other channels that are ones agents are saying in their own (liveSaid)
	recalls recalls // the channels a message was taken back in (reactions.go)
	edits   recalls // the channels a message was changed in by its sender (reactions.go editedFor)
	halts   halts   // why each session's last turn failed, as its agent told it (halts.go)
	// channelsSeq: the state "channels", up by one at each change of a channel's members.
	channelsSeq atomic.Int64
	// scripts: the channels' scripts running and waiting (scripts.go); scriptsSeq, the state
	// "scripts", up by one at each change of a script or a run of one.
	scripts    scriptRuns
	scriptsSeq atomic.Int64
	// avatarsSeq: the state "avatars", up by one at each change of a face.
	avatarsSeq atomic.Int64
	// faceSeen: the version of each session's face as last looked at (faceFollows); faceMu guards it.
	// faceDue: the state "faces" is to be worked out again (faces.go facesSoon).
	faceMu   sync.Mutex
	faceSeen map[string]string
	faceDue  bool
	faceIDs  string // the hosted channels in the list, as last seen (faces.go facesOnList)
	// cardsSeq: the state "cards", up by one at each change of a card (its name, face).
	cardsSeq atomic.Int64
	// listDue: the list of sessions is to be made again shortly (listSoon).
	listDue atomic.Bool
	// unreadDue: the unread is to be told again shortly (unreadSoon, unread.go).
	unreadDue atomic.Bool
	// closed: Close was called; what was to be told later is not (unreadSoon).
	closed atomic.Bool
	// memorySeq: the state "memory", up by one when an agent's memory changes; rolesSeq: the
	// state "roles", when a role does.
	memorySeq atomic.Int64
	rolesSeq  atomic.Int64
	// favoritesSeq: the state "favorites", up by one when anyone's favorites change; each page
	// asks again for its own (favorites.go).
	favoritesSeq atomic.Int64
	// stopList stops giving Satori the session list (its channel events).
	stopList func()
	// links: the server connections to other Iridiums (links.go, docs/link.md).
	links *serverlink.Manager

	// The channels' voice (routes_voice.go); voiceNow is the state "voice": the members of each
	// room with someone in it.
	voice    *voice.Rooms
	voiceMu  sync.Mutex
	voiceNow map[string][]voice.Member
}

// New is the API over m. Apps and logins live in m's store; on the TCP address ir_web (package
// webapp: passkeys, cookies, the page) stands in front of the core's TOKEN gate (package gate);
// the unix socket is the host.
func New(cfg config.Config, m *session.Manager, h *hub.Hub, logf func(string, ...any)) *Server {
	if logf == nil {
		logf = log.Printf
	}
	s := &Server{cfg: cfg, m: m, hub: h, st: m.Store(), files: newFiles(cfg, m, logf), logf: logf, terms: term.NewRegistry()}
	h.Set("terms", 0)
	s.calls.st = s.st
	s.calls.open()
	s.voice = voice.New(logf)
	s.voice.Changed = s.carryVoice
	h.Set("voice", map[string][]voice.Member{})
	s.asks = newNeeds(h)
	s.pairs = newPairs()
	s.joins = newJoinCodes()
	s.vault = newVault()
	s.openLinks()
	s.reloadSecrets()
	m.SetAnnotate(s.files.AnnotateBlocks) // a page of messages and a state's tail name files
	s.ch = channel.New(s.st, m, logf)
	// Known to have a message taken back before it is written: an agent given something between
	// the two was told of none, then never (recalledFor; TestReactionsAndRecall, one run in twenty).
	s.ch.OnRecall = s.recalls.add
	s.sat = satori.New(satoriBackend{s}, logf)
	s.ch.OnPeople = s.sat.PeopleChanged
	s.sat.Channels(s.ch)
	s.sat.OnSaid(s.routeSaid)
	s.sat.OnAsk(s.askCalls) // manual.go
	s.sat.OnLive(s.liveSaid)
	s.sat.OnLiveGone(s.liveGone)
	// A turn's start and end in order with what its agent wrote (answers), so that its words
	// are said where it was called before the call closes.
	s.sat.OnTaken(s.answers.took)
	s.sat.OnTurnStart(func(id string) { s.answers.add(id, func() { s.twins.drop(id); s.turnBegan(id) }) })
	s.sat.OnTurnEnd(func(id, _ string, _ []string, background bool, failed string) {
		taken, self := s.answers.ended(id)
		s.answers.add(id, func() {
			s.halts.fail(id, failed)
			s.turnEnded(id, taken, self, background)
		})
	})
	m.SetChannelOf(s.channelOf)
	m.SetSpawned(s.spawnedOf)
	m.SetBare(s.bareChannels, s.bareChannel)
	m.SetChannelLast(s.channelLast)
	s.ch.OnAdded(s.channelAdded)
	s.ch.OnList(s.channelListChanged)
	m.SetCleared(s.cleared)
	m.SetCreated(func(ctx context.Context, id string, req api.NewSession) error {
		c, _ := ctx.Value(cardCaller{}).(caller)
		// Started for a channel: known as its member before it is first listed (joiningTo).
		if req.JoinTo != "" {
			s.keepSpawned(id, api.Spawned{By: cmp.Or(req.Caller, c.session), Channel: req.JoinTo})
			s.joining.Store(id, req.JoinTo)
		}
		return s.carded(c, id, req)
	})
	m.SetSelf(s.selfText)
	m.SetSpeaks(func(id, ch string) bool { return s.ch.Speaks(ch, id) })
	s.sat.Keep(satoriKeeper{s.st})
	m.Watch(s.sat.Notice)
	m.Watch(s.faceFollows)
	// Each agent turn's tools counted: turns of words alone passed on are paused (deliver.MaxIdle).
	m.Watch(s.chain.saw)
	// A call held for its agent's background tasks is let go once they are over (calls.settle).
	m.Watch(s.tasksChanged)
	// Which input each agent was handed last, as it is handed (guest.go handed).
	m.Watch(s.handed.notice)
	// Whose turn each runs, kept across a restart while it goes on (origin.go).
	m.Watch(s.originNotice)
	lctx, lstop := context.WithCancel(context.Background())
	s.stopList = lstop
	go s.watchList(lctx)
	go s.cronLoop(lctx)
	go s.missedLoop(lctx)
	s.wireNeeds()
	if err := s.openGate(); err != nil {
		s.initErr = err
		return s
	}
	web, err := s.newWeb(cfg.Public.Origin)
	if err != nil {
		s.initErr = err
		web, _ = s.newWeb("")
	}
	s.w.Store(web)
	h.Set("update", s.updateState())
	h.Set("terminals", int64(0))
	s.atsChanged()    // who was named and has not read it (ats.go)
	s.unreadChanged() // how much each login has not read (unread.go)
	s.links.Start()
	return s
}

// Close closes ir_web and the gate and stops Satori's events.
func (s *Server) Close() {
	s.closed.Store(true)
	if a := s.localExec.Swap(nil); a != nil {
		_ = a.Close()
	}
	if w := s.web(); w != nil {
		w.Close()
	}
	if s.g != nil {
		s.g.Close()
	}
	if s.stopList != nil {
		s.stopList()
	}
	s.links.Close()
	s.answers.close()
	s.sat.Close()
}

// Handler is the API. local: requests come from the unix socket, from the local ir.
func (s *Server) Handler(local bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/internal/agents", func(w http.ResponseWriter, r *http.Request) {
		l := agents.Describe()
		for i := range l {
			l[i].Missing = s.m.Missing(l[i].Agent)
		}
		reply(w, http.StatusOK, l)
	})
	// What carries transcripts goes out with the credentials' values masked (routes_secrets.go).
	mux.HandleFunc("GET /v1/internal/sessions/{id}", s.masked(s.get))
	mux.HandleFunc("GET /v1/internal/sessions/{id}/first", s.first)
	mux.HandleFunc("GET /v1/internal/sessions/{id}/image", s.image)
	mux.HandleFunc("POST /v1/internal/sessions/{id}/interrupt", s.stopping(s.interrupt))
	mux.HandleFunc("POST /v1/internal/sessions/{id}/tasks/{task}/stop", s.use(s.stopTask))
	mux.HandleFunc("POST /v1/internal/sessions/{id}/stop", s.use(s.stop))
	mux.HandleFunc("POST /v1/internal/sessions/{id}/manual", s.use(s.askManual)) // manual.go
	mux.HandleFunc("GET /v1/internal/sessions/{id}/manual", s.use(s.manualState))
	// The session's agent's own commands (an app sets its menu from them).
	mux.HandleFunc("GET /v1/internal/sessions/{id}/commands", func(w http.ResponseWriter, r *http.Request) {
		st, err := s.m.State(r.PathValue("id"))
		if err != nil {
			s.error(w, err)
			return
		}
		reply(w, http.StatusOK, st.Commands)
	})
	s.appRoutes(mux)
	s.appMakeRoutes(mux)
	s.secretRoutes(mux)
	s.githubRoutes(mux)
	s.approvalRoutes(mux)
	s.updateRoutes(mux)
	s.settingsRoutes(mux)
	s.sessionRoutes(mux)
	s.channelRoutes(mux) // channels.go
	s.linkRoutes(mux)    // links.go
	s.joinedRoutes(mux)  // joined.go
	s.voiceRoutes(mux)
	s.termRoutes(mux) // terms.go
	if s.Remote != nil {
		// A computer that connects: its terminals are heard again, or taken up.
		s.termsOnce.Do(func() { s.Remote.OnChanged(func(id string) { go s.termsSync(id) }) })
	}
	mux.HandleFunc("GET /v1/internal/exec", s.execConnect)
	s.pairRoutes(mux)
	s.serverFaceRoutes(mux)
	s.machineRoutes(mux)
	s.discoverRoutes(mux)
	s.fileRoutes(mux, local)
	if !local {
		s.cliRoutes(mux)
	}
	if local {
		// Satori too: ir speaks it (ir api), as the login it acts for (irCaller).
		return s.socketHandler(s.withSatori(s.sessionGuard(mux)))
	}
	return s.webHandler(s.sessionGuard(mux))
}

// Listen opens the TCP address and the unix socket, or takes those the previous daemon handed
// over across a restart (internal/handoff). A socket file left by a daemon that is gone is
// replaced; one a running daemon answers on is an error.
func (s *Server) Listen() (tcp, unix net.Listener, err error) {
	if s.initErr != nil {
		return nil, nil, s.initErr
	}
	if tcp = handoff.Take("tcp"); tcp == nil {
		if tcp, err = net.Listen("tcp", s.cfg.Listen); err != nil {
			return nil, nil, err
		}
	}
	path := s.cfg.SocketPath()
	if unix = handoff.Take("unix"); unix == nil {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			tcp.Close()
			return nil, nil, err
		}
		if c, err := net.Dial("unix", path); err == nil {
			c.Close()
			tcp.Close()
			return nil, nil, fmt.Errorf("another daemon serves %s", path)
		}
		_ = os.Remove(path)
		unix, err = net.Listen("unix", path)
		if err == nil {
			err = os.Chmod(path, 0o600)
		}
		if err != nil {
			tcp.Close()
			return nil, nil, err
		}
	}
	handoff.Drop()
	if ws := remote.LocalExecWSURL(tcp.Addr().String()); ws != "" && s.cfg.StatePath() != "" {
		if a, lerr := remote.WriteLocalExec(s.cfg.StatePath(), ws); lerr == nil {
			s.localExec.Store(a)
		} else {
			s.logf("server: local-exec credential file: %v", lerr)
		}
	}
	return tcp, unix, nil
}

// Serve serves both until ctx ends. Requests' contexts end with it, so event streams close at
// once rather than hold the shutdown.
func (s *Server) Serve(ctx context.Context, tcp, unix net.Listener) error {
	base := func(net.Listener) context.Context { return ctx }
	servers := []*http.Server{
		{Handler: s.Handler(false), ReadHeaderTimeout: 10 * time.Second, BaseContext: base},
		{Handler: s.Handler(true), ReadHeaderTimeout: 10 * time.Second, BaseContext: base},
	}
	go s.files.Janitor(ctx)
	errs := make(chan error, 2)
	for i, l := range []net.Listener{tcp, unix} {
		go func() { errs <- servers[i].Serve(l) }()
	}
	select {
	case <-ctx.Done():
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, srv := range servers {
		_ = srv.Shutdown(shut)
	}
	return nil
}

// createError is a session that did not start (the manager's refusal before it had an id).
type createError struct{ err error }

func (e *createError) Error() string { return e.err.Error() }
func (e *createError) Unwrap() error { return e.err }

// createWith makes a channel with an agent in it, for a request to start that agent (channel.create
// with an agent; kumo, 2026-12-05: no session is a channel, as the page makes them since
// 2026-11-25): the channel in req's folder, then the agent started for it as its first member
// (addAgent), woken by what its maker says unless the setup says what wakes it, then the setup's
// other agents, then req.Text said in it. The agent not started: no channel.
//
// Started by an agent from inside its session (no setup): that agent is in the channel too, as
// whoever makes a group is in it (kumo, 2026-12-04), the new one is called by the name it was
// given unless it was given a nick (kumo, 2026-11-16: not claude2), and the first words are said
// by the agent that started it, calling it.
func (s *Server) createWith(ctx context.Context, c caller, req api.NewSession) (string, error) {
	setup := api.ChannelSetup{}
	if req.Members != nil {
		setup = *req.Members
	}
	// The agent that starts it, if one does: in it, and the one that says its first words.
	by := ""
	if st, err := s.m.State(req.Caller); req.Members == nil && req.Caller != "" && err == nil && !st.Archived && !st.Subagent && !st.Bare {
		by = st.Session.ID
	}
	first := api.NewMember{Agent: req.Agent, Model: req.Model, Mode: req.Mode, Effort: req.Effort, Preset: req.Preset, Attach: req.Attach,
		Role: req.Role, Persona: req.Persona, Avatar: req.Avatar, Nick: cmp.Or(setup.Nick, req.Nick), On: setup.On}
	if first.Nick == "" && req.Role == "" && req.Caller != "" && req.Members == nil {
		first.Nick = deliver.NickFrom(req.Name)
	}
	if first.On == nil {
		first.On = makerOn(c)
	}
	for _, a := range append([]api.NewMember{first}, setup.Agents...) {
		if a.Nick != "" && !deliver.ValidNick(a.Nick) {
			return "", &createError{fmt.Errorf("%w: %w", session.ErrBadRequest, channel.ErrNick)}
		}
	}
	id := session.NewChannelID()
	room := api.NewSession{Cwd: req.Cwd, Machine: req.Machine, Workspace: req.Workspace, Caller: req.Caller, Members: &api.ChannelSetup{People: setup.People}}
	if made, err := s.createChannelAs(ctx, c, room, id); !made || err != nil {
		if made {
			s.unmake(id)
		}
		return "", err
	}
	st, err := s.m.State(id)
	if err != nil {
		s.unmake(id)
		return "", &createError{err}
	}
	agent, err := s.addAgent(ctx, c, id, st, first)
	if err != nil {
		s.unmake(id)
		return "", &createError{err}
	}
	failed := s.addOthers(ctx, c, id, st, setup.Agents)
	if by != "" {
		if m, err := s.ch.Join(id, by, nil, "", s.harnessOf); err != nil {
			s.logf("server: channel %s: %s, which started it, is not in it: %v", id, by, err)
			by = ""
		} else {
			s.logf("server: channel %s: %s, which started it, is in it as @%s", id, by, m.Nick)
		}
	}
	s.m.Refresh([]string{id, agent})
	s.membersChanged()
	text := req.Text
	if strings.TrimSpace(text) == "" {
		return id, failed
	}
	from := s.fromOf(c, by)
	if nick := s.ch.Nick(agent); by != "" && nick != "" {
		text = "@" + nick + " " + text
	} else {
		// Not an agent of the channel: its first words are its maker's, whoever that is.
		c.session = ""
	}
	if _, err := s.sendAs(ctx, c, from, id, api.Send{Text: text}); err != nil {
		return id, err
	}
	return id, failed
}

// unmake takes back channel id, made a moment ago for an agent that was not started.
func (s *Server) unmake(id string) {
	if err := s.ch.Remove(id); err != nil {
		s.logf("server: channel %s: taking it back: %v", id, err)
	}
	s.m.RefreshSoon([]string{id})
	s.membersChanged()
}

// create starts session req as c: its id.
func (s *Server) create(ctx context.Context, c caller, req api.NewSession) (string, error) {
	// Started from inside a session (ir's X-Iridium-Session, a session's own TOKEN): that session
	// is its launcher (who started it) unless the body names another.
	if req.Caller == "" {
		req.Caller = c.session
	}
	// Its folder as written: a place, ~, a path from the caller's own session's (places.go).
	if err := s.where(ctx, c, &req); err != nil {
		return "", err
	}
	// As a role: its agent, model and card, where the request says nothing (roles.go).
	if _, err := s.asRole(&req); err != nil {
		return "", err
	}
	ctx = context.WithValue(ctx, cardCaller{}, c)
	if req.Agent == "" {
		return s.createChannel(ctx, c, req)
	}
	// With an agent: a channel with it in it. Only an agent started for a channel (addAgent) is
	// a session started here.
	if !req.ForChannel {
		return s.createWith(ctx, c, req)
	}
	if err := s.checkCreate(c, &req); err != nil {
		return "", err
	}
	// Its first words are its maker's (or, by an agent's ir, its turn's): noted before they are
	// given (origin.go).
	via := c.session
	if via == "" && c.socket {
		via = req.Caller
	}
	by := s.originFor(c, via)
	if strings.TrimSpace(req.Text) != "" {
		req.Input = session.NewInputID()
		s.noteInput("", req.Input, by)
	}
	id, err := s.m.Create(ctx, req, s.fromOf(c, req.Caller))
	if id != "" && err == nil {
		// Who sees its record: the people any new channel has (DefaultPeople).
		if err := s.setNewPeople(c, id, nil); err != nil {
			s.logf("server: %s: its people: %v", id, err)
		}
	}
	if id != "" {
		s.noteInput(id, "", by)
		if err := s.st.SetOpener(id, c.ID()); err != nil {
			s.logf("server: opener of %s: %v", id, err)
		}
	}
	if err != nil && id == "" {
		return "", &createError{err}
	}
	return id, err
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	st, err := s.m.State(r.PathValue("id"))
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, st)
}

// channelFor is the channel that what is said to session id is said in. No session is a channel
// (kumo, 2026-12-05): the one made for it (store.OwnChannel: by the move of the sessions that
// were their own channel, or here before) while it is in it; else one made now as c, in the
// session's folder, with the session as its member, woken by what its maker says (a session
// found on this computer that a person speaks to, one taken out of its channels). An agent
// makes none by speaking: it speaks in a channel it is in.
func (s *Server) channelFor(ctx context.Context, c caller, id string) (string, error) {
	st, err := s.using(c, id)
	if err != nil {
		return "", err
	}
	if st.Subagent {
		return "", session.ErrSubagent
	}
	s.ownMu.Lock()
	defer s.ownMu.Unlock()
	if ch := s.st.OwnChannel(id); ch != "" && s.ch.Speaks(ch, id) {
		if _, is := s.ch.Own(ch); is {
			return ch, nil
		}
	}
	if c.session != "" {
		return "", &access.Denied{Reason: "a session is no channel: say it in a channel your session is in (ir api POST message.create channel_id=<channel>)"}
	}
	// Spoken to, it is out of the archive (as one taken up was): a channel passes over an agent
	// whose session is there.
	if st.Archived {
		if err := s.m.SetArchived(ctx, id, false); err != nil {
			return "", err
		}
	}
	ch := session.NewChannelID()
	room := api.NewSession{Cwd: st.Cwd, Machine: st.Machine, Workspace: st.Workspace, Members: &api.ChannelSetup{}}
	if made, err := s.createChannelAs(ctx, c, room, ch); !made || err != nil {
		if made {
			s.unmake(ch)
		}
		return "", err
	}
	cst, err := s.m.State(ch)
	if err == nil {
		_, err = s.addAgent(ctx, c, ch, cst, api.NewMember{Session: id, On: makerOn(c)})
	}
	if err != nil {
		s.unmake(ch)
		return "", err
	}
	if err := s.st.SetOwnChannel(id, ch); err != nil {
		s.logf("server: channel %s, made for %s: %v", ch, id, err)
	}
	// Its channel's member, as one started for it: no row of its own in the list. One started for
	// a channel it is still in stays that channel's.
	if sp := s.spawnedOf(id); sp == nil || !s.ch.Speaks(sp.Channel, id) {
		by := ""
		if sp != nil {
			by = sp.By
		}
		s.keepSpawned(id, api.Spawned{By: by, Channel: ch})
	}
	s.m.Refresh([]string{ch, id})
	s.membersChanged()
	s.logf("server: channel %s made for session %s, spoken to", ch, id)
	return ch, nil
}

// errFiles wraps what the files service refused of a message's attachments.
var errFiles = errors.New("attachments")

type fileErr struct{ err error }

func (e fileErr) Error() string        { return e.err.Error() }
func (e fileErr) Unwrap() error        { return e.err }
func (e fileErr) Is(target error) bool { return target == errFiles }

// sendAs sends req into session id as c, from (the source tag): what Satori's message.create does. /clear starts the session anew.
func (s *Server) sendAs(ctx context.Context, c caller, from, id string, req api.Send) (api.SendReply, error) {
	// A script's ir speaks as the script; a script's command goes to the script, not to an agent
	// (scripts.go).
	if c.script != "" {
		return s.scriptSend(c, id, req)
	}
	if _, ok := s.scriptCommandOf(id, strings.TrimSpace(req.Text)); ok {
		return s.sayCommand(c, from, id, req)
	}
	// A session is no channel (kumo, 2026-12-05): what is said to one is said in the channel
	// made for it (channelFor), and the answer names that channel.
	if _, is := s.ch.Own(id); !is {
		// Its own commands reach it as ever, in no channel.
		if c.session == "" && s.isCommand(id, req.Text) {
			return s.command(ctx, c, from, "", id, req)
		}
		ch, err := s.channelFor(ctx, c, id)
		if err != nil {
			return api.SendReply{}, err
		}
		r, err := s.sendAs(ctx, c, from, ch, req)
		if r.Session == "" {
			r.Session = ch
		}
		return r, err
	}
	// An agent speaks where its session is (kumo, 2026-12-04: as in any chat, one is in a group
	// before one speaks in it): a channel it has joined. From outside it was told none of the
	// channel's rules nor who is there, and its words went to whoever its turn's login woke
	// (docs/relay.md).
	if c.session != "" && !s.ch.Speaks(id, c.session) {
		return api.SendReply{}, s.notInChannel(c, id)
	}
	// Said there, given to those it wakes (channels.go). In a channel with exactly one agent,
	// /clear and that agent's slash commands are its own.
	if solo := s.soloAgent(id); solo != "" && s.isCommand(solo, req.Text) {
		return s.command(ctx, c, from, id, solo, req)
	}
	return s.sendChannel(ctx, c, from, id, req)
}

// isCommand: text is /clear or a command of session id's agent, which goes straight to it.
func (s *Server) isCommand(id, text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "/") && (session.IsClear(text) || s.m.IsCommand(id, text))
}

// command gives session to its own command (isCommand), said in channel ch as c ("": to the
// session itself, in no channel). /clear replaces the session in place: a channel keeps its
// member and its history and the answer names the channel; with no channel it names the new
// session.
func (s *Server) command(ctx context.Context, c caller, from, ch, to string, req api.Send) (api.SendReply, error) {
	if err := s.checkSend(c, to); err != nil {
		return api.SendReply{}, err
	}
	at := cmp.Or(ch, to)
	if err := s.inChannel(c, at); err != nil {
		return api.SendReply{}, err
	}
	via := c.session
	if via == "" && c.socket {
		via = req.Caller
	}
	if session.IsClear(req.Text) {
		nid, err := s.m.Clear(ctx, to, from)
		if nid != "" && nid != to {
			if err := s.st.SetOpener(nid, c.ID()); err != nil {
				s.logf("server: opener of %s: %v", nid, err)
			}
			s.noteInput(nid, "", s.originFor(c, via))
		}
		if ch == "" {
			return api.SendReply{Session: nid, Command: true}, err
		}
		return api.SendReply{Session: ch, Command: true}, err
	}
	text, images, err := s.files.Message(at, req.Text, req.Attachments)
	if err != nil {
		return api.SendReply{}, fileErr{err}
	}
	if req.ID == "" {
		req.ID = session.NewInputID()
	}
	s.noteInput(to, req.ID, s.originFor(c, via))
	input, queued, err := s.m.SendAs(ctx, to, req.ID, satori.ForwardWords(text), from, true, images...)
	if err != nil {
		s.unnoteInput(req.ID)
		return api.SendReply{}, err
	}
	return api.SendReply{Input: input, Queued: queued, Command: s.m.RunsItself(to, text)}, nil
}

func (s *Server) interrupt(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	id := r.PathValue("id")
	// An agent ending its own turn (ir api POST internal/sessions/<its id>/interrupt; kumo,
	// 2026-11-16): called with nothing to say, it says nothing. The calls it was answering are
	// closed as answered: nothing is said for it, no line that it said nothing.
	if c := callerOf(r); c.session != "" && c.session == id {
		unlock := s.chain.lock(id)
		// Not one held for a background task: its report is yet to come (calls.settle).
		s.calls.take(id, func(c called) bool { return !c.Held })
		unlock()
	}
	// Who asked (kumo, 2026-11-26: a turn stopped and no one had pressed anything): a browser's
	// login, an agent's own ir (its session), an app, the host. No secret in it.
	c := callerOf(r)
	who := c.App
	if c.Name != "" {
		who += " " + c.Name
	}
	if c.session != "" {
		who += " agent " + c.session
	}
	s.logf("server: %s: interrupt asked by %s", id, who)
	// Who stopped it, for the line its channel gets (kumo, 2026-11-28: not a bare 无回复).
	marked := c.session != id && s.markStopped(c, id)
	err := s.m.Interrupt(ctx, id)
	if err != nil && marked {
		s.stoppedBy.Delete(id)
	}
	s.done(w, err)
}

// stopTask stops one background task of a session's agent (api.Task.Stop).
func (s *Server) stopTask(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	id := r.PathValue("id")
	s.logf("server: %s: task %s stop asked", id, r.PathValue("task"))
	err := s.m.StopTask(ctx, id, r.PathValue("task"))
	if errors.Is(err, session.ErrBadRequest) {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.done(w, err)
}

func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// Its process stopped by another than its agent: its turn's calls told as stopped too.
	if c := callerOf(r); c.session != id {
		s.markStopped(c, id)
	}
	s.done(w, s.m.Stop(r.Context(), id))
}

// markStopped keeps who stops session id's turn (c, not its own agent), by name, for the lines its
// calls get (closeCalls); only for a turn at work: one already over is not this stop's, and a
// mark left by it would name a later turn's silence. Whether it was kept.
func (s *Server) markStopped(c caller, id string) bool {
	if st, err := s.m.State(id); err != nil || st.Status == api.StatusIdle {
		return false
	}
	s.stoppedBy.Store(id, stopperName(s, c.session, c))
	return true
}

// stopperName is how the line of a stopped call names who stopped it: Iridium for the host's
// own page, an agent by its nick, a login by its name.
func stopperName(s *Server, session string, c ...caller) string {
	if session != "" {
		return "@" + cmp.Or(s.ch.Nick(session), session)
	}
	if len(c) > 0 {
		if c[0].Host() && !c[0].byAgent() {
			return "Iridium"
		}
		return c[0].Name
	}
	return ""
}

var stateKey = regexp.MustCompile(`^(list|guilds|needs|update|terminals|machines|voice|channels|avatars|faces|ats|unread|memory|roles|favorites|cards|scripts|public|terms|(session|context|reads|viewers):[0-9a-zA-Z_-]{1,128})$`)

// stateKeys splits the states a WATCH asks for into those it carries and those it leaves
// out (unknown, or not this caller's: needs are a person's on ir_web or at the host; pairing,
// asked by a page from before 2026-12-02, is no more).
func (s *Server) stateKeys(c caller, keys []string) (carried []string, ignored []api.StateEvent) {
	for _, k := range keys {
		switch {
		case !stateKey.MatchString(k):
			ignored = append(ignored, api.StateEvent{Key: k, Ignored: "unknown"})
		case k == "public" && !s.panel(c), k == "needs" && !s.watchesNeeds(c):
			ignored = append(ignored, api.StateEvent{Key: k, Ignored: "forbidden"})
		case !slices.Contains(carried, k):
			carried = append(carried, k)
		}
	}
	return carried, ignored
}

// watchStates sends c the states keys name (at most api.MaxWatch) and the drafts,
// through emit ("state" or "draft", the JSON), till ctx ends: Satori's /v1/events for ir_web.
// What c is let see is read as it begins; c's trust changing (a login made a guest or not, a
// guest's channels: guestChanged) begins it again on the same
// connection, every state sent whole as now filtered. A state that did not change is not sent
// again by the hub, so a list filtered for what it was before stayed on the page (kumo, 2026-12-02).
func (s *Server) watchStates(ctx context.Context, c caller, keys []string, emit func(kind string, data []byte) error) error {
	if len(keys) > api.MaxWatch {
		keys = keys[:api.MaxWatch]
	}
	again, done := s.watching.add(accessKey(c))
	defer done()
	for {
		wctx, cancel := context.WithCancel(ctx)
		var restarted atomic.Bool
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			select {
			case <-again:
				restarted.Store(true)
				cancel()
			case <-wctx.Done():
			}
		}()
		err := s.watchOnce(wctx, c, keys, emit)
		cancel()
		<-exited
		if err != nil || ctx.Err() != nil || !restarted.Load() {
			return err
		}
	}
}

// watchOnce is watchStates as c's trust is now, till ctx ends.
func (s *Server) watchOnce(ctx context.Context, c caller, keys []string, emit func(kind string, data []byte) error) error {
	carried, ignored := s.stateKeys(c, keys)
	for _, e := range ignored {
		b, _ := json.Marshal(e)
		if err := emit("state", b); err != nil {
			return err
		}
	}
	// Whoever watches who is looking at a channel is looking at it (channels.go "viewers").
	for _, k := range carried {
		if ch, ok := strings.CutPrefix(k, "viewers:"); ok && !c.byAgent() && s.seesID(c, ch) {
			defer s.viewing(c, ch)()
		}
	}
	sub := s.hub.Subscribe(carried)
	defer sub.Close()
	sub.Filter = s.streamFilter(c)
	if !s.nonGuest(c) {
		// The drafts of what is said in a channel it enters, as said there (guest.go draftsFor).
		sub.Drafts = s.draftsFor(c)
	}
	// A session's state carries its transcript's tail: the credentials' values masked, as every
	// answer that carries a transcript is (routes_secrets.go).
	masked := func(kind string, data []byte) error {
		data = s.jsonMask().Mask(data)
		return emit(kind, data)
	}
	return sub.Run(ctx, masked, func() error { return nil }, func() {})
}

func (s *Server) done(w http.ResponseWriter, err error) {
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// fault answers with err, knowing the errors of the session settings and the queue; the
// rest as s.error does.
func (s *Server) fault(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, session.ErrBadRequest):
		fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrNoInput):
		refuse(w, http.StatusUnprocessableEntity, "no_such_input", err.Error())
	case errors.Is(err, session.ErrGone):
		fail(w, http.StatusGone, err.Error())
	default:
		s.error(w, err)
	}
}

func (s *Server) error(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, session.ErrNotFound):
		refuse(w, http.StatusUnprocessableEntity, "no_such_session", err.Error())
	case errors.Is(err, transcript.ErrNoBlock):
		refuse(w, http.StatusUnprocessableEntity, "no_such_message", err.Error())
	case errors.Is(err, session.ErrNotLive), errors.Is(err, session.ErrElsewhere), errors.Is(err, session.ErrOtherComputer), errors.Is(err, session.ErrSubagent):
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		fail(w, http.StatusGatewayTimeout, "the agent did not answer in time")
	case access.IsDenied(err):
		refuse(w, http.StatusForbidden, "no_permission", err.Error())
	case errors.Is(err, session.ErrBadRequest):
		refuse(w, http.StatusBadRequest, "bad_request", err.Error())
	default:
		s.logf("server: %v", err)
		fail(w, http.StatusInternalServerError, err.Error())
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "bad request body: "+err.Error())
		return false
	}
	return true
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) { reply(w, status, api.Error{Message: msg}) }

// refuse answers a refusal with its code (decision 8): 403 for what the caller may not do now,
// 422 for what is not there or not right (decision 28).
func refuse(w http.ResponseWriter, status int, code, msg string) {
	reply(w, status, api.Error{Code: code, Message: msg})
}

func (s *Server) matchLocalExec(tok string) bool {
	if a := s.localExec.Load(); a != nil {
		return a.Match(tok)
	}
	return false
}

// execConnect takes an executor's WebSocket (docs/exec.md): a terminal with a TOKEN, as which the
// machine is known, or a local loopback executor authenticated via the state-dir credential file.
func (s *Server) execConnect(w http.ResponseWriter, r *http.Request) {
	if s.Remote == nil {
		refuse(w, http.StatusUnprocessableEntity, "not_here", "no executors here")
		return
	}
	c := callerOf(r)
	if c.App == gate.LocalExecApp {
		// The hub reuses an ID for a reconnect that still has its holders. A new Desktop needs its
		// own ID so it can connect while the headless host drains.
		id := fmt.Sprintf("%s-%d", remote.LocalExecID, s.localExecSeq.Add(1))
		s.Remote.ServeLocal(w, r, id, c.Name)
		return
	}
	if c.Login != "" || c.Host() || c.socket || c.session != "" {
		refuse(w, http.StatusForbidden, "no_permission", "an executor connects with a TOKEN")
		return
	}
	s.Remote.Serve(w, r, c.ID(), c.Name)
}
