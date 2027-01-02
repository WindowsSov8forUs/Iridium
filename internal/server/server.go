// Package server is Iridium's HTTP API (docs/api.md), served on a loopback TCP address for the
// web page and on a unix socket (0600) for the local ir, the same API on both.
package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agentcolor"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/ipo"
	"github.com/kumoSleeping/iridium/internal/joinscript"
	"github.com/kumoSleeping/iridium/internal/laps"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/namepool"
	"github.com/kumoSleeping/iridium/internal/ownership"
	"github.com/kumoSleeping/iridium/internal/packs"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/pricing"
	"github.com/kumoSleeping/iridium/internal/prochost"
	"github.com/kumoSleeping/iridium/internal/public"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/term"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/voice"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

type Server struct {
	programs programJobs
	space    spaceJob
	loginMu  sync.Mutex // serialize login profile changes and their events
	botFaces sync.Map   // botFaceKey to the current botFaceData

	linkFeed       *hub.Hub
	receivedAccess sync.Map                        // app ID to api.LinkAccess
	peerActs       sync.Map                        // "<peer>\x00<self>/<login>" -> time.Time expiry when a local person writes to peer
	accessMu       sync.Mutex                      // serialize roster authorization and writes on this node
	peerGrantsMu   sync.Mutex                      // serialize pending cross-node invite grants in store.Kept
	adbExecFor     func(machine string) adbExec    // test hook for phone adb commands (phones.go)
	phoneRunnerFor func(machine string) ipo.Runner // test hook for phone ipo commands (phones.go)
	connects       connects                        // applications for a connection (connectask.go)
	drops          bindDrops                       // the pairs ended here, told to the other nodes (binds.go)
	edges          bindDrops                       // the bound edges here, told to the other nodes (binds.go)
	botWork        botWorkState
	pairPCs        pairPlaces // the people's computers at the other nodes (binds.go)
	linkCbMu       sync.Mutex
	linkCallbacks  map[string]linkCallback // per-terminal callback secret -> origin (term_link_command.go)
	// personas: the agents' hosts' personas, kept a while (personas.go).
	personas      personasCache
	browserRanges browserRangeLog // recently logged 206 range reads (file_browser.go)
	// choosing: the kinds whose choices are being asked for behind a reply (agentChoices), by
	// choicesKey.
	choosing sync.Map
	// copies: the copies of files running (copyOne), each once.
	copies folder.Copies
	// probeWait: how long agentChoices waits for a kind's models asked of the agent itself
	// (session.ProbeModels) where no session of it said them; 0: probeWait.
	probeWait time.Duration

	cfg         config.Config
	PeerMarked  bool              // set by the daemon before ServeOn when RLIMIT_LOCKS mark is verified
	detached    bool              // agents are launched by this Iridium itself, not by systemd
	syncTargets map[string]string // latest update notice by app, under cmu with cfg
	m           *session.Manager  // this Iridium's own: its list, its agents, what is no one session's
	// ss: every operation on one session, wherever it is (internal/sessions): far, which says
	// where; feed, this Iridium's sessions' notices for the Iridiums it runs sessions for.
	ss              sessions.Sessions
	far             *sessions.Router
	feed            *sessions.Feed
	farSaved        farSaved
	own             *ownership.Service
	ownConns        sync.Map // peer app -> active sessions.Conn for ownership pushes
	inArchiveBatch  atomic.Int32
	bringingLocks   keyLocks // sid -> refcounted mutex serializing local archive and bring-back (#4173)
	ownArchMu       keyLocks // sid -> refcounted mutex serializing onOwnerArchived, onOwnerCleared, and far bring-back (#4173)
	ownArchRev      sync.Map // sid -> int64 rev already cleaned up by onOwnerArchived
	archBy          sync.Map // sid -> caller for in-flight ArchiveFromHome attribution (#3964)
	peerJoining     sync.Map // peer+"\x00"+sid -> peerJoinEntry (Open before first SyncSession)
	unseatMu        sync.Mutex
	pendingUnseat   map[string]bool
	farPage         sync.Mutex // what the pages are told of a far session, with whether its work goes on as it is then (sayFar)
	toldAway        sync.Map   // a session's id → the turn ranAway last told it in (profile.go)
	farListed       sync.Map   // a far session's id → what the list showed of it last (linksessions.go)
	embeds          sync.Map   // a session's id → its agent's last words with their files linked (embed.go)
	farNamed        sync.Map   // a far session's id → its member fields (agent, name, model, effort, cwd) as last said (linksessions.go)
	farFaced        sync.Map   // a far session's id → its face's version as last said (linksessions.go)
	farSaid         sync.Map   // another Iridium's app → how its sessions connection here last failed, as logged (linksessions.go)
	linkStood       sync.Map   // another Iridium's app → how its sessions connections with this one stand (linkStand, linksessions.go)
	faceTakes       sync.Map   // a caller at another Iridium whose face is being taken from it (usagewho.go)
	nodeFaceChecked sync.Map   // nodeface:<app>:… -> time.Time last verified upstream (linknode.go)
	nodeFaceFlight  singleflightGroup[nodeFaceResult]
	farPending      farPending

	// remotes: what the Iridiums linked here share with this one, as last known (linkremote.go).
	remotes remotes
	hub     *hub.Hub

	// Each mutex serializes computing a snapshot and publishing it with hub.Set for its key.
	atsMu      sync.Mutex
	unreadMu   sync.Mutex
	readsMu    sync.Mutex
	facesSetMu sync.Mutex
	publicMu   sync.Mutex

	turns origins // whose turn each session runs (origin.go)

	overdraftMu sync.Mutex
	overdrafts  map[string]sessionOverdraft
	// watching: the open streams' WATCH by whose trust filters them, begun again as it changes.
	watching       watching
	handed         handed       // the input each agent was last handed, its turn going on (guest.go)
	terminalsSeq   atomic.Int64 // the "terminals" state's count (terminalsChanged)
	terminalsDelay time.Duration
	termMu         sync.Mutex
	termLast       time.Time
	termTimer      *time.Timer
	// terms: the terminals (terms.go); termsSeq, the "terms" state's count; termsMu, one
	// machine's terminals brought in line at a time (termsSync).
	terms     *term.Registry
	termsSeq  atomic.Int64
	termsMu   sync.Mutex
	termsOnce sync.Once
	mayState  mayState // admitted leases and live remote turn holders (may.go)
	// CLI runs the ir of a session at another machine (POST /v1/internal/cli); nil: none.
	CLI CLIAt
	// tokenFor stands in for the session manager's SessionToken in tests.
	tokenFor func(tok string) (endpointID, session string, ok bool)
	st       *store.Store
	// self is this Iridium's node ID (docs/node.md "身份"): its people "<self>/<login>", its
	// agents "<self>/agent:<session>".
	self string
	logf func(string, ...any)
	// packs are the appearance packs (packs.go); packsMu: the state "packs" worked out one at a
	// time; packPuts: one import or deletion at a time.
	packs       *packs.Shelf
	packsMu     sync.Mutex
	packPuts    sync.Mutex
	agentColors *agentcolor.Service
	namePool    *namepool.Service
	// ConfigPath is where PUT /v1/internal/public saves public.origin; "" saves it nowhere.
	ConfigPath string
	// Updater, if set, serves /v1/internal/update and carries the state "update".
	Updater *update.Updater
	// Tunnel runs the Cloudflare tunnel ir public set up (internal/public); nil: none here.
	Tunnel *public.Tunnel
	// Flow turns the public address on (internal/public); nil: not here.
	Flow *public.Flow
	// front is the live TCP/unix server passed to ServeOn, used for live listen rebinds.
	front atomic.Pointer[Front]
	// Joins is this computer as a computer of other Iridiums (joined.go); nil: it joins none.
	Joins Joins
	// Prices, if set, prices the usage the agents gave no cost (GET /v1/internal/usage).
	Prices *pricing.Catalog
	// Procs manages standalone hosted processes and procmon telemetry (routes_procs.go).
	Procs    *prochost.Manager
	wpTokens webPageTokens

	cmu       sync.Mutex   // one config change at a time (SaveConfig); guards cfg's settings
	used      atomic.Int64 // when a person last did something on the page or the app (unix ms; noteUse)
	gmu       sync.Mutex   // one change of the web layer at a time
	renameMu  sync.Mutex   // one app renamed to its node ID at a time (linkrename.go)
	g         *gate.Gate   // the core's door and registry (access.go)
	w         atomic.Pointer[webapp.Web]
	webToken  string     // the web layer's own TOKEN, which it speaks to the core with
	initErr   error      // the web layer for cfg.Public.Origin would not open; Listen gives it
	asks      *needs     // what waits for a person (needs.go)
	more      *moreNeeds // asks' first sightings (needs_more.go)
	escMu     sync.Mutex
	escalated map[string]api.AskEscalated // open asks escalated by an agent approver (card ID -> detail)
	escAt     atomic.Int64                // latest escalation timestamp (ms) for needs/approvals refresh
	pairs     *pairs                      // apps asking to pair (pairing.go)
	joins     *joinCodes                  // codes by which a computer joins as a person's own (joincode.go)
	vault     *vault                      // the credentials' masks and allowed uses (routes_secrets.go)

	// Home is the home folder here, where the scratch folder is (places.go scratchAt); "": the
	// user's.
	Home string
	// FolderRoots are where the folder picker goes here (config folderRoots); none: the home.
	FolderRoots []string
	// App is the web app on the TCP address, past the API; nil is the embedded build (webui).
	App http.Handler
	// Remote, if set, takes executors' connections at /v1/internal/exec (docs/exec.md).
	Remote       *remote.Hub
	localExec    atomic.Pointer[remote.LocalExecAuth]
	localExecSeq atomic.Int64

	// bin: the release archives as served here (binaries()).
	bin     *joinscript.Binaries
	binOnce sync.Once

	files *files.Service   // routes_files.go
	sat   *satori.Service  // /v1/: Satori with ir (satori.go)
	ch    *channel.Service // what is said in the channels (docs/channels.md)
	// broughtIn: the input ids whose words brought agents in (bringIn), not brought in twice.
	broughtIn sync.Map
	// relay: the middle layer (internal/relay): whom a channel's message wakes and what it is
	// given, and where what an agent writes goes.
	relay *relay.Relay

	viewers viewers // who is looking at each channel now (channels.go)
	// route: the calls, each agent's wakes by a channel's message, and where its words go
	// (docs/route.md); its store is s.st.
	route *route.Router
	// joining: the sessions started for a channel and not in it yet, each with that channel
	// (channelOf): listed as in it from the first.
	joining sync.Map
	recalls recalls // the channels a message was taken back in (reactions.go)
	edits   recalls // the channels a message was changed in by its sender (reactions.go editedFor)
	// channelsSeq: the state "channels", up by one at each change of a channel's members.
	channelsSeq atomic.Int64
	// nodeRowsSeq: the state "noderows", bumped whenever cached remote node rows change.
	nodeRowsSeq atomic.Int64
	// nodeWatch tracks active SSE callers watching "noderows" for proactive background prewarming.
	nodeWatch nodeWatchers
	// scripts: the channels' scripts running and waiting (scripts.go); scriptsSeq, the state
	// "scripts", up by one at each change of a script or a run of one.
	scripts    scriptRuns
	scriptsSeq atomic.Int64
	botRuns    botRunTracker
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
	farWarm  sync.Map // far session id -> struct{} while warming missing state
	// listMu guards listTimer and listNotifying for listSoon/listPending.
	listMu        sync.Mutex
	listTimer     *time.Timer
	listNotifying bool
	// sideUrgent wakes watchSide immediately (e.g., need-user status toggled).
	sideUrgent chan struct{}
	// unread: cached unread counts and pending dirty channels (unreadSoon, unread.go).
	unread unreadState
	// closed: Close was called; what was to be told later is not (unreadSoon).
	closed atomic.Bool
	// restarting: PrepareLinkRestart was called; new Link peer dials receive 503 starting.
	restarting atomic.Bool
	// Revisions of the two card libraries and recent model choices.
	templatesSeq, appearancesSeq, modelUsesSeq atomic.Int64
	// favoritesSeq: the state "favorites", up by one when anyone's favorites change; each page
	// asks again for its own (favorites.go).
	favoritesSeq atomic.Int64
	// lctx is cancelled by stopList in Close, bounding server-lifetime background loops.
	lctx     context.Context
	stopList func()
	listWG   sync.WaitGroup // list and side subscriptions, including an in-flight side refresh
	// links: the server connections to other Iridiums (links.go, docs/link.md).
	links       *serverlink.Manager
	offersCache installedOffersCache
	// peerCore: the core as webHandler made it, which serves another Iridium's requests on its
	// connection with this one (ServePeer).
	peerCore atomic.Pointer[http.Handler]
	// linkc: the links as remote channels use them (linkremote.go): another Iridium's Satori as
	// this one's logins there, its events. s.links unless a test gives another.
	linkc serverlink.Client
	// linkOrigin: a test's address another Iridium links back to, where there is no public origin.
	linkOrigin string
	// ir: where an agent's ir goes in a turn another Iridium called (agentir.go).
	ir           irAt
	cu           cuHost
	ipo          *ipo.Engine
	phoneStreams phoneStreamHubs

	// The channels' voice (routes_voice.go); voiceNow is the state "voice": the members of each
	// room with someone in it.
	voice     *voice.Rooms
	voiceMu   sync.Mutex
	voiceNow  map[string][]voice.Member
	homeCache homeSnapshotCache
}

// New is the API over m. Apps and logins live in m's store; on the TCP address the web layer (package
// webapp: passkeys, cookies, the page) stands in front of the core's TOKEN gate (package gate);
// the unix socket is the host.
func New(cfg config.Config, m *session.Manager, h *hub.Hub, logf func(string, ...any)) *Server {
	return NewAfter(cfg, m, h, logf, Left{})
}

// NewAfter is New after a server that left left.
func NewAfter(cfg config.Config, m *session.Manager, h *hub.Hub, logf func(string, ...any), left Left) *Server {
	if logf == nil {
		logf = log.Printf
	}
	parts := laps.New()
	s := &Server{
		linkFeed: hub.New(), cfg: cfg, m: m, hub: h, st: m.Store(),
		namePool: namepool.New(m.Store()), agentColors: agentcolor.New(m.Store()),
		logf: logf, terms: term.NewRegistry(), sideUrgent: make(chan struct{}, 1),
	}
	s.watching.onChange = func() { s.unreadSoon() }
	s.self = s.st.Node()
	s.used.Store(time.Now().UnixMilli())
	s.ir = linkIr{s: s, hello: &sync.Map{}}
	s.cu = newCUHost()
	s.ipo = ipo.NewEngine()
	s.wireSessions()
	s.files = newFiles(cfg, s.ss, m.Visualizations, m.EmbedDir, s.thumbsDir, logf)
	h.Set("terms", 0)
	h.Set(nodeRowsKey, 0)
	s.OpenPacks("")
	parts.End("files")
	s.route = route.New(s.st)
	s.route.Home = s.homeOf
	s.route.Logf = logf
	s.voice = voice.New(logf)
	s.voice.Changed = s.carryVoice
	h.Set("voice", map[string][]voice.Member{})
	s.asks = newNeeds(h)
	s.connects.s = s
	s.pairs = newPairs()
	s.joins = newJoinCodes()
	s.vault = newVault()
	s.openLinks()
	s.reloadSecrets()
	parts.End("links")
	m.SetUploadSum(s.files.UploadSum)
	m.SetAnnotate(s.files.AnnotateBlocks) // a page of messages and a state's tail name files
	s.ch = channel.New(s.st, s.ss, logf)
	s.ch.ParseID = s.parseID
	s.ch.NameOnJoin = func(ch, id string) error {
		if _, starting := s.joining.Load(id); starting {
			return nil
		}
		return s.assignNewAgentName(id, api.NewSession{ForChannel: true, UsedNicks: s.channelNicks(ch)})
	}
	s.ch.PeopleNames = func(channel string) ([]string, error) {
		_, people, bots, err := s.peopleOf(channel)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(people)+len(bots))
		for _, p := range people {
			names = append(names, p.Name)
		}
		for _, b := range bots {
			names = append(names, b.Name)
		}
		return names, nil
	}
	s.ch.OnePerson = func(id string) string { return s.oneID(s.needMemberNorm(id)) }
	// One another Iridium runs: its name is that one's, as its last state said it (docs/link.md).
	s.ch.Far = s.far.FarLast
	s.ch.FarNode = s.far.Far
	m.SetNamed(s.ch.Name)
	// Its face's version, the face it is drawn with (avatarOf), its image not read.
	m.SetFaced(func(id string, st *api.SessionState) string {
		_, v, _ := avatarIn(s.knownFaces(), id, st)
		return v
	})
	// An agent's session in a channel (here, or another Iridium's it runs for) is titled by its
	// agent's name, never by the channel's words it was first given.
	m.SetMemberTitle(func(id string) (string, bool) {
		if len(s.ch.Of(id)) == 0 {
			if _, forPeer := s.holdersOf(id); !forPeer {
				return "", false
			}
		}
		return s.ch.Name(id), true
	})
	// Whom each agent works for now: that channel's lamp alone is lit by it (sidebar).
	m.SetWorking(func(id string) string {
		c, _ := s.route.WorkChannel(id)
		return c.Channel
	})
	parts.End("channels")
	s.loadFar(left.Far)
	parts.End("far")
	s.upgrade(upgrades) // upgrade.go
	parts.End("upgrades")
	s.initOwnership()
	// Known to have a message taken back before it is written: an agent given something between
	// the two was told of none, then never (recalledFor; TestReactionsAndRecall, one run in twenty).
	s.ch.OnRecall = s.recalls.add
	s.sat = satori.New(satoriBackend{s}, logf)
	s.ch.OnPeople = s.peopleChanged
	s.sat.Channels(s.ch)
	// The middle layer (docs/route.md "三层"): whom a channel's message wakes, what it is given,
	// and on the way back what an agent writes, written where its turn was called.
	s.relay = relay.New(relay.Deps{Log: s.ch, Sessions: s.ss, Route: s.route, Store: s.st, Events: s.sat, Host: relayHost{s},
		Facts: relayFacts{s}, Ledger: s.st, Composer: relay.Assembler{}, Logf: logf})
	s.relay.RequireTurnMark = true
	s.relay.HasGrant = func(id, turn string) bool { return slices.Contains(s.asks.grantTurns(id), turn) }
	s.relay.RequestSecret = s.requestSecretForCall
	s.relay.GrantCanResume = s.asks.grantCanResume
	s.relay.EndGrants = s.cancelTaskApprovals
	s.relay.CheckTerminal = s.continuationTerminalState
	s.relay.CanContinue = s.canContinue
	s.relay.ReturnResult = s.returnContinuation
	s.relay.MayResumeGrant = s.mayResumeGrant
	s.relay.GrantEvent = func(computer, channel, outcome string) string {
		return assemble.ComputerGrant(s.computerName(computer), channel, outcome)
	}
	s.relay.TermEvent = assemble.TerminalsEnded
	s.asks.onGrantExpired = func(n api.Need) { s.relay.GrantResolved(n, "expired") }
	s.asks.bindApproval = s.bindApproval
	s.asks.onApprovalResolved = s.relay.GrantResolved
	s.relay.ApprovalEvent = assemble.NeedResolved
	s.relay.CredentialEvent = func(name, executor, channel string) string {
		node := s.ownName()
		if executor != "" {
			node = s.nodeName(executor)
		}
		return assemble.CredentialSaved(name, place.At("", node), channel)
	}
	// Open the gate after satori and relay exist (so Close is safe on initErr) and before exposing
	// channels or session watchers to m, so list snapshots resolve identities from the start.
	if err := s.openGate(); err != nil {
		s.initErr = err
		return s
	}
	s.loadPairPlaces()
	parts.End("gate")
	m.SetChannelOf(s.channelOf)
	m.SetSpawned(s.markSpawned)
	m.SetChannels(s.channelRows, s.channelRow)
	m.SetChannelLast(s.channelLast)
	s.ch.OnAdded(s.channelAdded)
	s.ch.OnList(s.channelListChanged)
	m.SetCleared(s.cleared)
	m.SetCreated(func(ctx context.Context, id string, req api.NewSession) (func(), error) {
		c, _ := ctx.Value(cardCaller{}).(caller)
		if err := s.assignNewAgentName(id, req); err != nil {
			return nil, err
		}
		if err := s.initSessionCard(c, id, req); err != nil {
			return nil, err
		}
		if req.ForChannel || req.Color != "" {
			if err := s.agentColors.AssignNew(id, cmp.Or(req.ColorScope, req.JoinTo), req.Color, req.PreviewColor, req.UsedColors); err != nil {
				return nil, err
			}
		}
		// Started for a channel: known as its member before it is first listed (joiningTo).
		if req.JoinTo != "" {
			s.keepSpawned(id, api.Spawned{By: cmp.Or(req.Caller, c.session), Channel: req.JoinTo})
			s.joining.Store(id, req.JoinTo)
			return func() {
				s.joining.Delete(id)
				if err := s.st.ForgetKept(spawnedKey(id)); err != nil {
					s.logf("server: forgetting failed start %s: %v", id, err)
				}
			}, nil
		}
		return nil, nil
	})
	m.SetSelf(s.selfText)
	m.SetMember(func(id, ch string) bool { return s.ch.In(ch, id) })
	s.sat.Keep(satoriKeeper{s.st})
	// What a link's change starts resolves identities: from here on, not while loadFar restores
	// the peers that were updating.
	s.links.OnChange = func() {
		s.terminalsChanged()
		s.dropsSoon()
		s.edgesSoon()
		s.pairPlacesSoon()
		go s.pushFarHoldersAll()
	}
	m.SetTurnHolders(s.turnHolderInfos)
	m.SetWaits(s.relay.Waits)
	m.SetOnQuota(s.onQuotaUpdated)
	s.relay.SeedWaits()
	s.refreshAllTurnHolders()
	s.loadTerms()
	parts.End("turns")
	// The calls, what the agents write, their turns' ends (internal/relay).
	s.ss.Watch(s.relay.Notice)
	s.ss.Watch(s.faceFollows)
	// Which input each agent was handed last, as it is handed (guest.go handed).
	s.ss.Watch(s.handed.notice)
	// Whose turn each runs, kept across a restart while it goes on (origin.go).
	s.ss.Watch(s.originNotice)
	// An input taken may bind the turn to a channel: the list says it (api.Session.WorkChannel).
	s.ss.Watch(func(n session.Notice) {
		if n.Kind == session.NoticeTaken {
			s.m.PublishList()
		}
		if s.own != nil && (n.Kind == session.NoticeTurnEnd || n.Kind == session.NoticeEnded || (n.Kind == session.NoticeStatus && n.Status == api.StatusIdle)) {
			go s.own.OnTurnEnded(context.Background(), n.Session)
		}
	})
	lctx, lstop := context.WithCancel(context.Background())
	s.lctx = lctx
	s.stopList = lstop
	{
		l, _, _ := m.UnitConfig()
		_, s.detached = l.(*platform.Detached)
	}
	if stDir := cfg.StatePath(); stDir != "" {
		l, exe, up := m.UnitConfig()
		prefix := prochost.DefaultUnitPrefix
		if up != "" {
			prefix = up + "proc-"
		}
		if ph, perr := prochost.New(prochost.Options{
			Dir:        filepath.Join(stDir, "procs"),
			Launcher:   l,
			Exe:        exe,
			UnitPrefix: prefix,
			ResolveSecret: func(name string) (string, bool) {
				if s.st == nil {
					return "", false
				}
				v, err := s.st.SecretValue(name)
				return v, err == nil
			},
			Logf: logf,
		}); perr == nil {
			s.Procs = ph
			s.wireProcSources()
			ph.Start(lctx)
		} else {
			logf("server: prochost: %v", perr)
		}
	}
	parts.End("services")
	s.listWG.Go(func() { s.watchList(lctx) })
	s.listWG.Go(func() { s.watchSide(lctx) })
	s.wireNeeds()
	s.listWG.Go(func() { s.asks.expire(lctx) })
	if !testing.Testing() {
		s.listWG.Go(func() { s.autoGCLoop(lctx) })
	}
	go s.cronLoop(lctx)
	go s.relay.Missed(lctx)
	go s.loadLoop(lctx)
	s.upgrade(gatedUpgrades)
	web, err := s.newWeb(cfg.Gated(), cfg.Public.Origin)
	if err != nil {
		s.initErr = err
		web, _ = s.newWeb(false, "")
	}
	s.w.Store(web)
	s.upgrade(webUpgrades)
	parts.End("web")
	h.Set("update", s.updateState())
	h.Set("terminals", int64(0))
	s.atsChanged() // who was named and has not read it (ats.go)
	// How much each login has not read (unread.go).
	if left.Unread != nil {
		s.unreadAsLeft(left.Unread)
	} else {
		s.unreadChanged()
	}
	parts.End("unread")
	m.SetNodeOnline(func(id string) bool {
		return s.isNodeApp(id) && s.nodeOnline(id)
	})
	m.SetComputerNames(func(id string) string {
		info, _ := s.gate().Endpoint(id)
		return info.Name
	})
	// Refresh the hosted sessions before a Link subscribes to their first state.
	m.PublishHosted()
	parts.End("sessions")
	s.applyDirect(cfg.LinkDirect)
	if s.own != nil {
		s.own.DrainPendingAutoArchives(context.Background())
	}
	s.links.Start()
	parts.End("connect")
	logf("server: made in %s", parts)
	return s
}

// Close closes the web layer and the gate and stops Satori's events.
func (s *Server) Close() {
	s.closed.Store(true)
	// The faces being worked out read the store (facesSoon): done before it closes.
	s.facesSetMu.Lock()
	s.facesSetMu.Unlock()
	// A side refresh already reading the store can finish after cancellation.
	// Join the watchers before closing the gate or returning to the store owner.
	if s.stopList != nil {
		s.stopList()
		s.listWG.Wait()
	}
	if a := s.localExec.Swap(nil); a != nil {
		_ = a.Close()
	}
	if w := s.web(); w != nil {
		w.Close()
	}
	if s.g != nil {
		s.g.Close()
	}
	s.listMu.Lock()
	if s.listTimer != nil {
		s.listTimer.Stop()
		s.listTimer = nil
	}
	s.listMu.Unlock()
	s.termMu.Lock()
	if s.termTimer != nil {
		s.termTimer.Stop()
		s.termTimer = nil
	}
	s.termMu.Unlock()
	s.remotes.close()
	s.links.Close()
	if s.own != nil {
		s.own.Close()
	}
	s.relay.Close()
	s.sat.Close()
	if s.Procs != nil {
		s.Procs.Close()
	}
	s.saveTerms()
	s.terms.CloseLocal(3 * time.Second)
}

// Handler is the API. local: requests come from the unix socket, from the local ir.
func (s *Server) Handler(local bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/internal/storage", s.storageGuard(s.spaceStatus))
	mux.HandleFunc("POST /v1/internal/storage", s.storageGuard(s.spaceAction))
	mux.HandleFunc("GET /v1/internal/harness", s.maintenance(s.programList))
	mux.HandleFunc("POST /v1/internal/harness", s.maintenance(s.programAction))
	mux.HandleFunc("GET /v1/internal/agents", func(w http.ResponseWriter, r *http.Request) {
		// Another Iridium's channel's (?channel=): the kinds it has, to add one there.
		if s.nodeAsk(w, r, "/v1/internal/agents") {
			return
		}
		l := agents.Describe()
		c := callerOf(r)
		for i := range l {
			l[i].Missing = s.m.Missing(l[i].Agent)
			use, link := s.agentRights(c, l[i].Agent)
			l[i].Denied, l[i].CanLink = !use, link
		}
		reply(w, http.StatusOK, l)
	})
	// What carries transcripts goes out with the credentials' values masked (routes_secrets.go).
	mux.HandleFunc("GET /v1/internal/sessions", s.masked(s.sessionsGet))
	mux.HandleFunc("GET /v1/internal/sessions/{id}", s.masked(s.get))
	mux.HandleFunc("GET /v1/internal/sessions/{id}/first", s.first)
	mux.HandleFunc("GET /v1/internal/sessions/{id}/image", s.image)
	mux.HandleFunc("POST /v1/internal/sessions/{id}/interrupt", s.stopping(s.inGuestTurn(s.interrupt)))
	mux.HandleFunc("POST /v1/internal/sessions/{id}/tasks/{task}/stop", s.steers(s.inGuestTurn(s.stopTask)))
	mux.HandleFunc("POST /v1/internal/sessions/{id}/stop", s.steers(s.inGuestTurn(s.stop)))
	mux.HandleFunc("DELETE /v1/internal/sessions/{id}/turn/permission", s.steers(s.inGuestTurn(s.revokeTurnPerm)))
	mux.HandleFunc("POST /v1/internal/sessions/{id}/recheck", s.use(s.recheck))
	// The session's agent's own commands (an app sets its menu from them).
	mux.HandleFunc("GET /v1/internal/sessions/{id}/commands", func(w http.ResponseWriter, r *http.Request) {
		st, err := s.ss.State(r.PathValue("id"))
		if err != nil {
			s.error(w, r, err)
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
	if local {
		mux.HandleFunc("POST /v1/internal/update/runtime", s.runtimeUpdate)
		mux.HandleFunc("GET /v1/internal/cu/captures", s.cuCaptures)
		mux.HandleFunc("POST /v1/internal/cu/captures/stop", s.cuCapturesStop)
		s.pprofRoutes(mux)
	}
	s.settingsRoutes(mux)
	s.procRoutes(mux)
	s.webpageRoutes(mux)
	s.namePoolRoutes(mux)
	mux.HandleFunc("GET /v1/internal/color-preview", s.nonGuestOr(s.readsCardLibrary, s.colorPreviewGet))
	s.peerRoutes(mux)
	s.bindRoutes(mux)
	s.syncRoutes(mux)
	s.sessionRoutes(mux)
	s.channelRoutes(mux)  // channels.go
	s.linkRoutes(mux)     // links.go
	s.sessionsRoutes(mux) // linksessions.go
	s.joinedRoutes(mux)   // joined.go
	s.voiceRoutes(mux)
	s.cuRoutes(mux)
	s.termRoutes(mux) // terms.go
	s.botWorkRoutes(mux)
	if s.Remote != nil {
		// A computer that connects: its terminals are heard again, or taken up.
		s.termsOnce.Do(func() { s.Remote.OnChanged(func(id string) { go s.termsSync(id) }) })
	}
	mux.HandleFunc("GET /v1/internal/exec", s.execConnect)
	mux.HandleFunc("PUT /v1/internal/exec/name", s.execRename)
	mux.HandleFunc("POST /v1/internal/exec/upgrade", s.execUpgrade)
	s.pairRoutes(mux)
	s.serverFaceRoutes(mux)
	s.machineRoutes(mux)
	s.phoneRoutes(mux)
	s.ipoRoutes(mux)
	s.discoverRoutes(mux)
	s.fileRoutes(mux, local)
	if !local {
		s.cliRoutes(mux)
	}
	if local {
		// Satori too: ir speaks it (ir api), as the login it acts for (irCaller).
		return s.socketHandler(s.withSatori(s.sessionGuard(mux)))
	}
	return s.webHandler(s.noteUse(s.sessionGuard(mux)))
}

// noteUse notes when a person last did something on the web page or in the app: a request that
// changes something (not a GET, which pages also send by themselves while open), not an agent's.
// A beta waits for AutoIdle of none before it is installed by itself (update.Auto).
func (s *Server) noteUse(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if c := callerOf(r); c.person() && !c.byAgent() {
				s.used.Store(time.Now().UnixMilli())
			}
		}
		next.ServeHTTP(w, r)
	})
}

// SinceUse is how long since a person last did something on the web page or in the app (since
// the daemon started, if none has).
func (s *Server) SinceUse() time.Duration { return time.Since(time.UnixMilli(s.used.Load())) }

// The handlers can already be serving settings changes during startup.
// Even StatePath copies the whole Config because it has a value receiver.
func (s *Server) listenConfig() config.Config {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	return s.cfg
}

// Listen opens the TCP address and the unix socket, or takes those handed over (package Listen).
func (s *Server) Listen() (tcp, unix net.Listener, err error) {
	if s.initErr != nil {
		return nil, nil, s.initErr
	}
	return Listen(s.listenConfig())
}

// Serve serves both until ctx ends (ServeOn), the API from the first request: none answered as
// starting.
func (s *Server) Serve(ctx context.Context, tcp, unix net.Listener) error {
	if s.initErr != nil {
		return s.initErr
	}
	return s.ServeOn(ctx, newFront(tcp, unix, s.Handler(false), s.Handler(true)))
}

// ServeOn puts the API on f, served from before s was made (starting), until ctx ends; then f is
// closed.
func (s *Server) ServeOn(ctx context.Context, f *Front) error {
	if s.initErr != nil {
		return s.initErr
	}
	s.front.Store(f)
	state := s.listenConfig().StatePath()
	var tcpAddr string
	if a := f.Addr(); a != nil {
		tcpAddr = a.String()
	}
	if ws := remote.LocalExecWSURL(tcpAddr); ws != "" && state != "" {
		if a, lerr := remote.WriteLocalExec(state, ws); lerr == nil {
			s.localExec.Store(a)
		} else {
			s.logf("server: local-exec credential file: %v", lerr)
		}
	}
	go s.files.Janitor(ctx)
	go s.sat.SortAll(ctx)
	if f.h[0].Load() == nil {
		f.Use(s.Handler(false), s.Handler(true))
	}
	if s.unread.left {
		s.unreadSoon()
	}
	defer func() {
		if f.ParkOnExit() {
			f.Park()
			return
		}
		f.Close()
	}()
	select {
	case <-ctx.Done():
	case err := <-f.errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	return nil
}

// createError is a refusal before a session is available to the caller.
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
// by the agent that started it, handed to the new one (handWords).
func (s *Server) createWith(ctx context.Context, c caller, req api.NewSession) (string, error) {
	setup := api.ChannelSetup{}
	if req.Members != nil {
		setup = *req.Members
	}
	// The agent that starts it, if one does: in it, and the one that says its first words.
	by := ""
	if st, err := s.ss.State(req.Caller); req.Members == nil && req.Caller != "" && err == nil && !st.Archived && !st.Subagent && !st.Channel {
		by = st.Session.ID
	}
	first := api.NewMember{Agent: req.Agent, Model: req.Model, Mode: req.Mode, Effort: req.Effort, Preset: req.Preset, Attach: req.Attach,
		Template: req.Template, TemplateNode: req.TemplateNode, Appearance: req.Appearance, AppearanceNode: req.AppearanceNode, RoleLabel: req.RoleLabel, TemplateAvatar: req.TemplateAvatar, Persona: req.Persona, Avatar: req.Avatar, Nick: cmp.Or(setup.Nick, req.Nick),
		Color: req.Color, PreviewNick: req.PreviewNick, PreviewColor: req.PreviewColor, On: setup.On}
	cards := append([]api.NewMember{first}, setup.Agents...)
	if err := s.validateHand("", cards); err != nil {
		return "", &createError{err}
	}
	first, setup.Agents = cards[0], cards[1:]
	id := session.NewChannelID()
	room := api.NewSession{Cwd: req.Cwd, Computer: req.Computer, Workspace: req.Workspace, Caller: req.Caller, Name: req.Name, Members: &api.ChannelSetup{People: setup.People}}
	if made, err := s.createChannelAs(ctx, c, room, id); !made || err != nil {
		if made {
			s.unmake(id)
		}
		return "", err
	}
	st, err := s.ss.State(id)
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
		if _, err := s.ch.Join(id, by, nil, "", false); err != nil {
			s.logf("server: channel %s: %s, which started it, is not in it: %v", id, by, err)
			by = ""
		} else {
			s.logf("server: channel %s: %s, which started it, is in it", id, by)
		}
	}
	s.m.Refresh([]string{id, agent})
	s.membersChanged()
	text := req.Text
	if strings.TrimSpace(text) == "" {
		return id, failed
	}
	from := s.fromOf(c, by)
	if by != "" {
		text = s.handWords(id, agent, text)
	} else {
		// Not an agent of the channel: its first words are its maker's, whoever that is.
		c.session, c.agent = "", false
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
	// A guest's new channel: in a folder group given to it, in its folder (guestcan.go).
	guest := !s.nonGuest(c)
	if guest && !req.ForChannel {
		if err := s.guestChannel(c, &req); err != nil {
			return "", err
		}
	}
	// An explicit guild supplies the channel default even for an agent whose
	// own session runs elsewhere. An unbound guild never inherits that cwd.
	if !req.ForChannel && req.Workspace != 0 && req.Cwd == "" && req.Computer == "" {
		g, err := s.st.Workspace(req.Workspace)
		if err != nil {
			return "", err
		}
		dir := place.FromKey(g.Path)
		if dir.App != "" && s.isNodeApp(dir.App) {
			req.Computer = gate.HostID
			req.Cwd, err = s.scratchAt(ctx, "")
			if err != nil {
				return "", err
			}
		} else {
			req.Computer, req.Cwd = cmp.Or(dir.App, gate.HostID), dir.Path
			if req.Cwd == "" {
				req.Cwd, err = s.scratchAt(ctx, "")
				if err != nil {
					return "", err
				}
			}
		}
	}
	// Its folder as written: a place, ~, a path from the caller's own session's (places.go).
	if err := s.where(ctx, c, &req); err != nil {
		return "", err
	}
	if req.Agent == "" && (req.Template != "" || req.Appearance != "" || req.ForChannel) {
		return "", fmt.Errorf("%w: agent required", session.ErrBadRequest)
	}
	// An agent a guest starts: in a mode that asks (guestMode).
	if req.ForChannel && !s.nonGuestAt(c, req.JoinTo) {
		mode, err := guestMode(req.Agent, req.Mode)
		if err != nil {
			return "", err
		}
		req.Mode = mode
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
	if err := s.resolveCards(&req); err != nil {
		return "", err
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
	req.Opener = c.ID()
	id, err := s.m.Create(ctx, req, s.fromOf(c, req.Caller))
	if id != "" && err == nil {
		// Who sees its record: the people any new channel has (defaultPeople).
		if err := s.setNewPeople(c, id, nil); err != nil {
			s.logf("server: %s: its people: %v", id, err)
		}
	}
	if id != "" {
		s.noteInput(id, "", by)
		if err == nil && req.Agent != "" {
			if who, ok := s.userOf(c, req.Caller); ok && who != "" {
				s.noteCards(who, req)
				if s.noteKindUseAt(who, id, api.KindUse{
					Agent:          req.Agent,
					Model:          req.Model,
					Effort:         req.Effort,
					Preset:         req.Preset,
					Attach:         req.Attach,
					Template:       cmp.Or(req.UsedTemplate, req.Template),
					TemplateNode:   req.UsedTemplateNode,
					Appearance:     cmp.Or(req.UsedAppearance, req.Appearance),
					AppearanceNode: req.UsedAppearanceNode,
				}) {
					s.hub.Set("modeluses", s.modelUsesSeq.Add(1))
				}
			}
		}
	}
	if err != nil && id == "" {
		return "", &createError{err}
	}
	return id, err
}

// sessionsGet is the list of the sessions and channels the caller sees, archived ones too, as
// the page's state "sessions" has it: a session is no Satori channel (channel.list lists the
// channels alone; kumo, 2026-12-06).
// sessionsGet is GET /v1/internal/sessions[?node=]: the sessions and channels c sees; node, by
// name or ID ("" or host this one): only those on that node (Session.Node), as listed here.
func (s *Server) sessionsGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	node, only := "", r.URL.Query().Has("node")
	if only {
		var err error
		if node, err = s.nodeRef(r.URL.Query().Get("node")); err != nil {
			s.error(w, r, err)
			return
		}
		if node != "" {
			if err := s.readsShared(c, node); err != nil {
				s.forbid(w, r, err)
				return
			}
			out, err := s.farSessions(r.Context(), node)
			if err != nil {
				s.error(w, r, err)
				return
			}
			reply(w, http.StatusOK, out)
			return
		}
	}
	l, err := s.sessionRows(r.Context(), c)
	if err != nil {
		s.error(w, r, err)
		return
	}
	out := []api.Session{}
	for _, ss := range l {
		if only && ss.Node != node {
			continue
		}
		if s.seenBy(c, ss) {
			out = append(out, ss)
		}
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	// An agent of another Iridium's channel ("<node>/<session>"): its state there (linknode.go).
	if s.nodeSession(w, r, "") {
		return
	}
	st, err := s.ss.State(r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	// An agent of a channel a guest is in: what it sees of it (guestcan.go).
	if c := callerOf(r); !c.Host() && !s.seenBy(c, st.Session) {
		reply(w, http.StatusOK, s.guestView(c, st))
		return
	}
	reply(w, http.StatusOK, st)
}

// errFiles wraps what the files service refused of a message's attachments.
var errFiles = fault.New(fault.BadRequest, "attachments")

type fileErr struct{ err error }

func (e fileErr) Error() string        { return e.err.Error() }
func (e fileErr) Unwrap() error        { return e.err }
func (e fileErr) Is(target error) bool { return target == errFiles }

// sendAs sends req into session id as c, from (the source tag): what Satori's message.create does. /clear starts the session anew.
func (s *Server) sendAs(ctx context.Context, c caller, from, id string, req api.Send, beforeWake ...func()) (api.SendReply, error) {
	// A script's ir speaks as the script; a script's command goes to the script, not to an agent
	// (scripts.go).
	if c.script != "" {
		return s.scriptSend(c, id, req)
	}
	if _, ok := s.scriptCommandOf(id, strings.TrimSpace(req.Text)); ok {
		return s.sayCommand(c, from, id, req)
	}
	// A session is no channel (kumo, 2026-12-06): what is said is said in a channel, a command
	// too ("@nick /compact").
	if _, is := s.ch.Channel(id); !is {
		if _, err := s.ss.State(id); err != nil {
			return api.SendReply{}, err
		}
		return api.SendReply{}, satori.ErrSessionNoChannel
	}
	// An agent speaks where its session is (kumo, 2026-12-04: as in any chat, one is in a group
	// before one speaks in it): a channel it has joined. From outside it was told none of the
	// channel's rules nor who is there, and its words went to whoever its turn's login woke
	// (docs/route.md).
	if c.session != "" && !s.ch.In(id, c.session) {
		return api.SendReply{}, s.notInChannel(c, id)
	}
	// A command is its agent's alone (relay.Command): "@nick /compact" by a person, or "/compact"
	// in a channel of one agent. Else said there, given to those it wakes (channels.go).
	if to, cmd, ok := s.relay.Command(id, req.Text, c.session == ""); ok {
		req.Text = cmd
		return s.command(ctx, c, from, id, to, req)
	}
	var hook func()
	if len(beforeWake) > 0 {
		hook = beforeWake[0]
	}
	return s.sendChannel(ctx, c, from, id, req, hook)
}

// command gives session to its own command (relay.Command), said in channel ch as c: not written
// in the channel. /clear replaces the session in place: the channel keeps its member and its
// history, and the answer names the channel.
func (s *Server) command(ctx context.Context, c caller, from, ch, to string, req api.Send) (api.SendReply, error) {
	// One that may use its session; a guest of the channel, of its agent there (guestcan.go).
	if _, err := s.usesAgent(c, ch, to); err != nil {
		return api.SendReply{}, err
	}
	if err := s.inChannel(c, ch); err != nil {
		return api.SendReply{}, err
	}
	via := c.session
	if via == "" && c.socket {
		via = req.Caller
	}
	if session.IsClear(req.Text) {
		if s.own != nil {
			if archOnly, _ := s.own.IsArchivedOnly(to); archOnly {
				return api.SendReply{}, &access.Denied{What: "clearing this agent", Rule: "all channels this agent is in are archived"}
			}
		}
		if s.far != nil && s.far.Far(to) != "" {
			return s.clearFarSession(ctx, c, from, ch, to, via)
		}
		nid, err := s.m.Clear(ctx, to, from)
		if nid != "" && nid != to {
			if err := s.st.SetOpener(nid, c.ID()); err != nil {
				s.logf("server: opener of %s: %v", nid, err)
			}
			s.noteInput(nid, "", s.originFor(c, via))
		}
		return api.SendReply{Session: ch, To: to, Command: true}, err
	}
	text, images, err := s.files.Message(ch, req.Text, req.Attachments)
	if err != nil {
		return api.SendReply{}, fileErr{err}
	}
	// Where it runs: one another Iridium runs, its files put there, named by their paths there.
	s.relay.GiveFiles(ctx, to, s.files.Refs(ch, req.Attachments), &text)
	if req.ID == "" {
		req.ID = session.NewInputID()
	}
	origin := s.originFor(c, via)
	createdOrigin := s.noteInput(to, req.ID, origin)
	input, queued, err := s.ss.SendAs(ctx, to, req.ID, satori.ForwardWords(text), s.callBy(session.Call{Channel: ch, From: from}, &origin), true, images...)
	if err != nil {
		if errors.Is(err, sessions.ErrUnanswered) {
			s.relay.NoteUnansweredInput(to, req.ID, err)
			return api.SendReply{Input: cmp.Or(input, req.ID), Queued: true, To: to, Command: s.ss.RunsItself(to, text)}, nil
		}
		s.relay.UndoSend(relay.Sent{Session: to, Input: req.ID, Origin: createdOrigin}, err)
		return api.SendReply{}, err
	}
	return api.SendReply{Input: input, Queued: queued, To: to, Command: s.ss.RunsItself(to, text)}, nil
}

// recheck looks at once whether the folder of a session or channel is there (its page's 重新检查,
// docs/channels.md "路径不存在"): {gone}; one back comes out of the archive at once.
func (s *Server) recheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	gone, err := s.m.Recheck(ctx, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, struct {
		Gone bool `json:"gone"`
	}{gone})
}

func (s *Server) interrupt(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	id := r.PathValue("id")
	// An agent ending its own turn (ir api POST internal/sessions/<its id>/interrupt; kumo,
	// 2026-11-16): called with nothing to say, it says nothing. The calls it was answering are
	// closed as answered: nothing is said for it, no line that it said nothing.
	c := callerOf(r)
	if c.session != "" && c.session == id {
		// Serialize with turnEnded, but keep the call intact until the
		// driver accepts the interrupt. A queued call is a separate turn.
		unlock := s.relay.Lock(id)
		defer unlock()
	}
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
	turn := s.route.Now(id)
	err := s.ss.Interrupt(ctx, id)
	if err == nil {
		s.relay.CancelContinuations(id, turn)
	}
	if err == nil && c.session == id {
		s.route.CloseAnswered(id, turn)
	}
	if err != nil && marked {
		s.relay.Unmark(id)
	}
	s.done(w, r, err)
}

// stopTask stops one background task of a session's agent (api.Task.Stop).
func (s *Server) stopTask(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	id := r.PathValue("id")
	s.logf("server: %s: task %s stop asked", id, r.PathValue("task"))
	err := s.ss.StopTask(ctx, id, r.PathValue("task"))
	if errors.Is(err, session.ErrBadRequest) {
		refuse(w, fault.BadRequest, err.Error())
		return
	}
	s.done(w, r, err)
}

func (s *Server) revokeTurnPerm(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() || c.script != "" || strings.HasPrefix(c.Login, ident.AgentPrefix) {
		s.forbid(w, r, &access.Denied{What: "revoking turn permission on " + s.ownName(), Need: access.NeedPerson})
		return
	}
	if !c.Web() && !c.Host() && !s.isLinkCaller(c) {
		s.forbid(w, r, &access.Denied{What: "revoking turn permission on " + s.ownName(), Need: access.NeedLogin})
		return
	}
	id := r.PathValue("id")
	keys, remoteKeys, actor := s.prepareTurnRevoke(id, c)
	if len(keys) > 0 && c.Web() {
		here := s.personID(c.Login)
		if s.far != nil {
			if app := s.far.Far(id); app != "" {
				s.forgetPeerActsWhere(app, here)
			}
		}
		s.mayState.mu.Lock()
		for peer := range s.mayState.farSent[id] {
			s.forgetPeerActsWhere(peer, here)
		}
		s.mayState.mu.Unlock()
	}
	if len(keys) > 0 && s.far != nil {
		if app := s.far.Far(id); app != "" {
			if err := s.far.Remote(app).RevokeTurn(r.Context(), id, remoteKeys); err != nil {
				s.error(w, r, err)
				return
			}
		}
	}
	changed := s.recordTurnRevoke(id, keys)
	remaining, allRevoked := s.turnHolderInfos(id)
	if changed {
		s.refreshTurnHolders(id)
	}
	if remaining == nil {
		remaining = []api.TurnHolder{}
	}
	if changed && s.ss != nil {
		names := make([]string, 0, len(remaining))
		for _, h := range remaining {
			names = append(names, h.Name)
		}
		now := "none"
		if len(names) > 0 {
			now = strings.Join(names, ", ")
		}
		note := cmp.Or(actor, c.Name, c.ID()) + " revoked permission; this turn now has: " + now
		line := assemble.Of(assemble.IridiumPart(assemble.Iridium{Events: []string{note}}))
		_, _ = s.ss.SendIfRunning(r.Context(), id, "", line)
	}
	reply(w, http.StatusOK, map[string]any{"ok": true, "changed": changed, "turnHolders": remaining, "turnRevoked": allRevoked})
}

func (s *Server) stopSession(ctx context.Context, c caller, id string) error {
	// Its process stopped by another than its agent: its turn's calls told as stopped too.
	marked := c.session != id && s.markStopped(c, id)
	err := s.ss.Stop(ctx, id)
	if err == nil {
		s.relay.CancelContinuations(id, "")
	} else if marked {
		s.relay.Unmark(id)
	}
	return err
}

func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	s.done(w, r, s.stopSession(r.Context(), callerOf(r), r.PathValue("id")))
}

// markStopped keeps who stops session id's turn (c, not its own agent), by name, for the lines its
// calls get (closeCalls); only for a turn at work: one already over is not this stop's, and a
// mark left by it would name a later turn's silence. Whether it was kept.
func (s *Server) markStopped(c caller, id string) bool {
	if st, err := s.ss.State(id); err != nil || st.Status == api.StatusIdle {
		return false
	}
	by := s.actorOf(c)
	by.Name = stopperName(s, c.session, c)
	s.relay.MarkStopped(id, by)
	return true
}

// stopperName is how the line of a stopped call names who stopped it: Iridium for the host's
// own page, an agent by its nick, a login by its name.
func stopperName(s *Server, session string, c ...caller) string {
	if session != "" {
		return "@" + s.ch.Shown(session)
	}
	if len(c) > 0 {
		if c[0].Host() && !c[0].byAgent() {
			return "Iridium"
		}
		return c[0].Name
	}
	return ""
}

var stateKey = regexp.MustCompile(`^(list|live|archived|guilds|noderows|needs|update|terminals|machines|voice|channels|avatars|faces|ats|unread|templates|appearances|modeluses|favorites|packs|side|cards|scripts|public|terms|binds|(session|context|reads|viewers|cu|webpages):[0-9a-zA-Z_-]{1,128})$`)

// stateKeys splits the states a WATCH asks for into those it carries and those it leaves
// out (unknown, or not this caller's: needs are a person's or the host's; pairing,
// asked by a page from before 2026-12-02, is no more).
func (s *Server) stateKeys(c caller, keys []string) (carried []string, ignored []api.StateEvent) {
	for _, k := range keys {
		switch {
		case !stateKey.MatchString(k) && !linkViewerKey.MatchString(k):
			ignored = append(ignored, api.StateEvent{Key: k, Ignored: "unknown"})
		case k == "public" && !s.publicAdmin(c) && !s.localPanel(c), k == "needs" && !s.watchesNeeds(c):
			ignored = append(ignored, api.StateEvent{Key: k, Ignored: "forbidden"})
		case !slices.Contains(carried, k):
			carried = append(carried, k)
		}
	}
	return carried, ignored
}

// A connection keeps its subscription across WATCHes. Clearing the keys or
// changing access starts a fresh subscription with all states filtered anew.
func (s *Server) watchStates(ctx context.Context, c caller, changes <-chan satori.Watch, emit func(kind string, data []byte) error) error {
	again, done := s.watching.add(accessKey(c))
	defer done()
	var sub *hub.Sub
	var keys []string
	rows := false
	viewing := map[string]func(){}
	var remote *viewerStream
	var unwatchNodes func()
	reset := func() {
		if sub != nil {
			sub.Close()
			sub = nil
		}
		if unwatchNodes != nil {
			unwatchNodes()
			unwatchNodes = nil
		}
		if remote != nil {
			remote.cancel()
			remote = nil
		}
		for k, leave := range viewing {
			leave()
			delete(viewing, k)
		}
	}
	defer reset()
	masked := func(kind string, data []byte) error {
		return emit(kind, s.jsonMask().Mask(data))
	}
	for {
		if len(keys) == 0 {
			select {
			case <-ctx.Done():
				return nil
			case next := <-changes:
				keys, rows = next.Keys, next.Rows
			}
			continue
		}
		if len(keys) > api.MaxWatch {
			keys = keys[:api.MaxWatch]
		}
		carried, ignored := s.stateKeys(c, keys)
		for _, e := range ignored {
			b, _ := json.Marshal(e)
			if err := emit("state", b); err != nil {
				return err
			}
		}
		// Watching viewers counts as looking. A retained viewer stays present.
		for k, leave := range viewing {
			if !slices.Contains(carried, k) {
				leave()
				delete(viewing, k)
			}
		}
		// A page follows one open Link channel. Keep its list private to this
		// connection and login, even when other pages watch the same key.
		remoteKey := ""
		for _, k := range carried {
			ch, ok := strings.CutPrefix(k, "viewers:")
			if !ok || c.byAgent() {
				continue
			}
			if strings.Contains(ch, "/") {
				if remoteKey == "" {
					remoteKey = k
				}
			} else if viewing[k] == nil && s.seesID(c, ch) {
				viewing[k] = s.viewing(c, ch)
			}
		}
		if slices.Contains(carried, nodeRowsKey) && (c.Web() || c.Host()) {
			if unwatchNodes == nil {
				unwatchNodes = s.nodeWatch.add(c)
			}
		} else if unwatchNodes != nil {
			unwatchNodes()
			unwatchNodes = nil
		}
		if sub == nil {
			sub = s.hub.Subscribe(nil)
			filter := s.streamFilter(c)
			sub.Filter = func(key string, v []byte) []byte {
				if remote != nil && remote.key == key {
					return remote.value.Load().([]byte)
				}
				return filter(key, v)
			}
			if rows {
				sub.Rows = func(key string) bool { return key == session.LiveKey || key == session.ArchivedKey }
			}
			if !s.nonGuest(c) {
				sub.Drafts = s.draftsFor(c)
			}
		}
		sub.SetKeys(carried)
		if remote != nil && remote.key != remoteKey {
			remote.cancel()
			remote = nil
		}
		if remoteKey != "" && remote == nil {
			remote = s.watchLinkViewers(ctx, c, remoteKey, sub)
		}

		// Stop the sender between batches. The subscription stays registered
		// while its keys change, so a concurrent Set or draft is not missed.
		wctx, stop := context.WithCancel(ctx)
		finished := make(chan error, 1)
		go func() { finished <- sub.Run(wctx, masked, func() error { return nil }, func() {}) }()
		accessChanged := false
		select {
		case err := <-finished:
			stop()
			return err
		case <-again:
			accessChanged = true
		case next := <-changes:
			keys, rows = next.Keys, next.Rows
		}
		stop()
		if err := <-finished; err != nil || ctx.Err() != nil {
			return err
		}
		// Access may have changed while the last batch was going out.
		select {
		case <-again:
			accessChanged = true
		default:
		}
		if accessChanged || len(keys) == 0 {
			reset()
		}
	}
}

func (s *Server) done(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// error answers with err by its registered cause (fault.Of), the one way every route tells one. One
// with none is a 500 "internal", logged: register its cause where it is made (docs/faults.md).
func (s *Server) error(w http.ResponseWriter, r *http.Request, err error) {
	err = s.told(r, err)
	k := fault.Of(err)
	if k == nil || k.Is(fault.Internal) {
		s.logf("server: %s %s: %v", r.Method, r.URL.Path, err)
		k = fault.Internal
	}
	refuse(w, k, err.Error())
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSON(w, http.MaxBytesReader(w, r.Body, 1<<20), v)
}

func decodeJSON(w http.ResponseWriter, body io.Reader, v any) bool {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		refuse(w, fault.BadRequest, "bad request body: "+err.Error())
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

// refuse answers a refusal by its registered cause: its code and status (decision 8, decision 28),
// msg the detail of this one. No code or status is written anywhere else.
func refuse(w http.ResponseWriter, k *fault.Kind, msg string) {
	if k.Is(fault.NodeUpdating) {
		w.Header().Set("Retry-After", "1")
	}
	reply(w, k.Status, api.Error{Code: k.Code, Message: msg})
}

func (s *Server) matchLocalExec(tok string) bool {
	if a := s.localExec.Load(); a != nil {
		return a.Match(tok)
	}
	return false
}

// execConnect takes an executor's WebSocket (docs/exec.md): a terminal with a TOKEN, as which the
// machine is known, or a local loopback executor authenticated via the state-dir credential file.
// execRename is PUT /v1/internal/exec/name {name}: a computer renames itself here with its own
// TOKEN (kumo, 2026-12-06: its name is its own, as it paired by it; the desktop app's 名字 and
// iridium computer join --name once paired). Taken: 409 name_taken; not a name: 422 bad_name.
func (s *Server) execRename(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.App)
	if c.Login != "" || c.Host() || c.socket || c.session != "" || !ok || !s.isComputer(info) {
		s.forbid(w, r, &access.Denied{What: "renaming a computer", Rule: "a computer renames itself with its own TOKEN"})
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == info.Name {
		reply(w, http.StatusOK, map[string]string{"name": info.Name})
		return
	}
	info, err := s.gate().UpdateProfile(info.ID, gate.Profile{Name: &name})
	if err != nil {
		s.nameRefused(w, r, name, err)
		return
	}
	s.logf("server: computer %s renamed itself %s", info.ID, info.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]string{"name": info.Name})
}

func (s *Server) execConnect(w http.ResponseWriter, r *http.Request) {
	if s.Remote == nil {
		refuse(w, fault.NotHere, "no executors here")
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
		refuse(w, fault.NoPermission, "an executor connects to "+s.ownName()+" with a TOKEN")
		return
	}
	s.Remote.Serve(w, r, c.App, c.Name)
}
