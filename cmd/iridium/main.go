// Command iridium is the whole of Iridium in one binary: with no arguments (or `iridium app`) the
// desktop app (internal/desktop), `iridium serve` the daemon alone, `iridium hold` the holder it
// starts for each agent process, and run as ir it is the CLI.
// A machine joins another Iridium as a computer by `iridium computer join`, or the line that
// Iridium's page gives (`ir computer <address> <code>`).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	cucli "github.com/kumoSleeping/iridium/icu/cli"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/apppath"
	"github.com/kumoSleeping/iridium/internal/bash"
	"github.com/kumoSleeping/iridium/internal/cli"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/desktop"
	"github.com/kumoSleeping/iridium/internal/handoff"
	"github.com/kumoSleeping/iridium/internal/harness"
	hdsh "github.com/kumoSleeping/iridium/internal/harness/dsh"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/install"
	"github.com/kumoSleeping/iridium/internal/laps"
	"github.com/kumoSleeping/iridium/internal/macright"
	"github.com/kumoSleeping/iridium/internal/netproxy"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/pricing"
	"github.com/kumoSleeping/iridium/internal/prochost"
	"github.com/kumoSleeping/iridium/internal/public"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/server"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/version"
)

// usage is iridium's; ir's own commands are in its help (internal/irhelp) and runtimeUsage.
const usage = `usage: ir <command>   (iridium is the same program: iridium ir <command>)
` + runtimeUsage + `
  iridium                          the window (from the app's icon), ir started under it
  iridium install [options] [-public <host>], iridium uninstall
  Windows: iridium install --place, iridium uninstall --app [--quiet] [--purge]
                                   the daemon alone as the user's service (a server), as before ir
                                   start; -public: on the internet through Cloudflare
  iridium push [-i <key>] [-listen <addr>] <user@host>
                                   this binary onto another account or machine, installed or restarted
  iridium node new <account> [-listen <addr>]
                                   a new account on this machine with an Iridium of its own (root once)
` + computerUsage

// daemonOwn are the commands the daemon runs its own binary with (os.Executable), never a
// person's: they stay the daemon's whatever name the binary goes by.
var daemonOwn = map[string]bool{"hold": true, "tunnel": true, "window": true, "bash": true, "schema": true, macright.CheckCommand: true}

var programName = strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe")

func init() {
	// AppKit's virtual display preview needs the process's initial thread.
	// Pin it before main only for the local cu CLI.
	if runtime.GOOS == "darwin" && programName != "gh" {
		args := os.Args[1:]
		if programName != "ir" && len(args) > 0 && args[0] == "ir" {
			args = args[1:]
		}
		if programName == "ir-cu" || len(args) > 0 && args[0] == "cu" {
			runtime.LockOSThread()
		}
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == macright.CheckCommand {
		os.Exit(macright.CheckMain(os.Args[2:]))
	}
	netproxy.Install()
	apppath.AdoptLegacy()
	cucli.Version = version.Version
	switch programName {
	case "ir-cu":
		os.Exit(cucli.Main(os.Args[1:]))
	case "ir":
		// What the daemon starts with its own binary (os.Executable: hold, tunnel) works whatever
		// the binary is called: one installed as ir alone (a container's) ran its holders as ir's
		// commands, and they ended at once (2026-12-16).
		if len(os.Args) < 2 || !daemonOwn[os.Args[1]] {
			os.Exit(irMain(os.Args[1:]))
		}
	case "gh":
		// An agent's gh (ghenv): the real one, as the person its turn is for.
		os.Exit(irMain(append([]string{"github", "gh"}, os.Args[1:]...)))
	}
	args := os.Args[1:]
	// Opened from the Finder, an older macOS adds -psn_<process serial number>; Windows adds
	// -Embedding as it starts the app for a notification pressed (osnotice).
	if len(args) == 1 && (strings.HasPrefix(args[0], "-psn_") || args[0] == "-Embedding") {
		args = nil
	}
	if runtime.GOOS == "windows" && version.Version != "dev" && (len(args) == 0 || args[0] == "window") {
		if err := install.PlaceApp(true); err != nil {
			log.Printf("desktop installation: %v", err)
		}
	}
	if len(args) == 0 {
		if desktop.CanShow() {
			os.Exit(desktop.Main(desktop.Options{}))
		}
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if code, ok := runtimeCmd(args); ok {
		os.Exit(code)
	}
	if strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help" && args[0] != "--version" {
		os.Exit(startCmd(args)) // iridium [options]: ir start [options]
	}
	switch args[0] {
	case "run":
		os.Exit(runtimeMain(args[1:]))
	case "schema":
		fmt.Println(store.Schema())
		os.Exit(0)
	case "window":
		os.Exit(desktop.Main(desktop.Options{NoServer: len(args) > 1 && args[1] == "--no-server"}))
	case "tunnel":
		os.Exit(public.RunCloudflared(args[1:]))
	case "bash":
		os.Exit(bash.Main(args[1:]))
	case "hold":
		os.Exit(hold.Main(args[1:]))
	case "ir":
		os.Exit(irMain(args[1:]))
	case "install":
		os.Exit(installCmd(args[1:]))
	case "uninstall":
		os.Exit(uninstallCmd(args[1:]))
	case "push":
		os.Exit(pushCmd(args[1:]))
	case "node":
		os.Exit(nodeCmd(args[1:]))
	case "help", "-h", "--help":
		fmt.Print(usage)
		os.Exit(0)
	// Older words, kept for what runs them (services, scripts): not in the usage.
	case "version", "--version":
		os.Exit(versionCmd())
	case "headless":
		os.Exit(run(append([]string{"--no-server"}, joinArgs(args[1:])...)))
	}
	fmt.Fprintf(os.Stderr, "iridium: unknown command %q\nRun 'iridium --help' for usage.\n", args[0])
	os.Exit(2)
}

// irMain is ir: join here, the rest the CLI's.
func irMain(args []string) int {
	if code, ok := runtimeCmd(args); ok {
		return code
	}
	return cli.Main(args)
}

// serve is this computer's Iridium, the daemon, with its config file at path, till a signal; or
// till an update asks for the new binary (restart), which then takes its sockets over (handover,
// docs/public.md "更新不断连").
func serve(cfgPath, mode string) int {
	// A beta installed by itself that did not stay up: the binary before put back, which the
	// service manager starts (update.StartTrial).
	if exe, err := update.OwnExe(); err == nil && update.StartTrial(exe, version.Version, log.Printf) {
		return 1
	}
	code, socks := serveOnce(cfgPath, mode == "link")
	if socks == nil {
		return code
	}
	return handover(socks)
}

// restartAsk: the updater wants the new binary (restart).
var restartAsk = make(chan struct{}, 1)

// restart asks the daemon to end its run and hand its sockets to the binary now on disk.
func restart() error {
	select {
	case restartAsk <- struct{}{}:
	default:
	}
	return nil
}

// serveOnce is one run of the daemon. socks: an update asked for the new binary; everything is
// closed but these, still open, to hand over.
func serveOnce(cfgPath string, linkOnly bool) (code int, socks []handoff.Socket) {
	path := &cfgPath
	cfg, err := config.Load(*path)
	if err != nil {
		log.Print(err)
		if _, _, newer := install.CheckDatabase(*path); newer {
			return desktop.ExitSchemaNewer, nil
		}
		return 1, nil
	}
	state := cfg.StatePath()
	if err := os.MkdirAll(state, 0o700); err != nil {
		log.Print(err)
		return 1, nil
	}
	// One daemon per state directory.
	unlock, err := platform.TryLock(filepath.Join(state, "daemon.lock"))
	if err != nil {
		log.Printf("another daemon runs on %s: %v", state, err)
		return 1, nil
	}
	defer unlock()
	// The sockets served at once, before the store opens and the upgrade steps run: a browser
	// loading the page meanwhile gets one that waits for it, not a tunnel's error after a
	// while in the kernel's queue (docs/public.md "更新不断连").
	tcp, sock, err := server.ListenMode(cfg, linkOnly)
	if err != nil {
		log.Print(err)
		return 1, nil
	}
	var kt *handoff.Kept
	if tcp != nil {
		kt = handoff.Keep(tcp)
	}
	ku := handoff.Keep(sock)
	var front *server.Front
	if kt != nil {
		front = server.NewFront(kt, ku)
	} else {
		front = server.NewFront(nil, ku)
	}
	defer func() {
		front.Close()
		if socks == nil {
			if ft := front.TCP(); ft != nil {
				if k, ok := ft.(*handoff.Kept); ok {
					k.Release()
				} else {
					_ = ft.Close()
				}
			}
			ku.Release()
		}
	}()
	if linkOnly {
		log.SetOutput(io.MultiWriter(log.Writer(), prochost.SelfLog))
		log.Printf("iridium %s: starting link-only on %s", version.Version, cfg.SocketPath())
	} else {
		log.SetOutput(io.MultiWriter(log.Writer(), prochost.SelfLog))
		log.Printf("iridium %s: starting on http://%s and %s", version.Version, tcp.Addr(), cfg.SocketPath())
	}

	parts := laps.New()
	st, err := store.Open(filepath.Join(state, "iridium.db"))
	if err != nil {
		log.Print(err)
		if errors.Is(err, store.ErrSchemaNewer) {
			return desktop.ExitSchemaNewer, nil
		}
		return 1, nil
	}
	defer st.Close()
	schema, _ := st.Version()
	before := takeLeft(state, schema)
	// Mark this daemon before launching any child process so unattributed socket callers
	// cannot impersonate the host when agents share its scope/service (docs/node.md).
	peerMarked := markStarted(launcher(state))
	// The upgrade steps of what an older Iridium left on disk, before anything reads it; what one of
	// them changed is not as the daemon before knew it.
	if server.BeforeLoad(cfg, st, launcher(state), log.Printf) {
		before = left{}
	}
	parts.End("store")
	h := hub.New()
	var srv *server.Server // names terminals in source tags, once it is there
	tag := func(id string) string { return srv.Tag(id) }
	owner := func(id string) (string, string) { return srv.Owner(id) }
	person := func(who string) string { return srv.Person(who) }
	turnFor := func(id, input string) string { return srv.TurnFor(id, input) }
	// Closed once srv is made: the sessions are taken up first (m.Start), their turns going on
	// meanwhile; a turn's usage waits for it (session.Options.Wired).
	wired := make(chan struct{})
	executors := &remote.Hub{Logf: log.Printf, LocalProcessStart: platform.ProcessStart}
	// The harnesses' own channels (internal/harness): only here is an agent's own code wired in.
	dshChannel := hdsh.New(hdsh.Options{
		Remote:   executors,
		StateDir: state,
		Logf:     log.Printf,
	})
	defer dshChannel.Close()
	channels := harness.Set{api.AgentDsh: dshChannel}
	loginHome, _ := os.UserHomeDir() // the agents' logins (session.LoginMark)
	m, err := session.New(session.Options{Config: cfg, Store: st, Hub: h, Launcher: launcher(state), UnitPrefix: cfg.UnitPrefix, Tag: tag, Owner: owner, Person: person, For: turnFor, Wired: wired, Serving: front.Ready(), Remote: executors, Channels: channels, LoginHome: loginHome, LoginEnv: true, Left: before.Sessions})
	if err != nil {
		log.Print(err)
		return 1, nil
	}
	// The upgrade steps of what is in the store (internal/upgrade), with the sessions known and
	// none taken up, before anything is served.
	m.Load()
	server.AfterLoad(cfg, m, log.Printf)
	parts.End("load")
	if err := m.Start(); err != nil {
		log.Print(err)
		return 1, nil
	}
	var restarting atomic.Bool
	defer func() {
		if restarting.Load() { // srv and m are closed: what they know stays so
			leave(state, st, m, srv)
		}
	}()
	defer m.Close()
	parts.End("sessions")
	go func() {
		if err := m.LimitWork(context.Background()); err != nil {
			log.Printf("session: limiting all work together: %v", err)
		}
	}()
	srv = server.NewAfter(cfg, m, h, nil, before.Server)
	srv.PeerMarked = peerMarked
	close(wired)
	parts.End("server")
	defer srv.Close()
	srv.Remote = executors
	srv.WatchMachines()
	if !linkOnly {
		srv.PrefetchBinaries()
	}
	srv.ConfigPath = *path
	srv.OpenPacks(filepath.Join(filepath.Dir(*path), "packs"))
	srv.CLI = func(args []string, stdout, stderr io.Writer, hc *http.Client, machine, session, cwd string) int {
		return cli.RunAt(args, stdout, stderr, hc, cli.At{Machine: machine, Session: session, Cwd: cwd})
	}
	srv.Joins = joins{}
	srv.Updater = newUpdater(cfg, h, srv.Beta, srv.Follow, srv.UpdateGitHubTokens)
	h.Set("update", srv.Updater.State())
	srv.CUHost().Ask = desktop.AskRights
	srv.Prices = pricing.Open(state)
	srv.FolderRoots = cfg.FolderRoots
	if linkOnly {
		log.Printf("iridium %s: serving link-only on %s", version.Version, cfg.SocketPath())
	} else {
		log.Printf("iridium %s: serving http://%s and %s", version.Version, tcp.Addr(), cfg.SocketPath())
	}
	dumpStacksOn(state)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		select {
		case <-restartAsk:
			front.SetParkOnExit(true)
			front.Park()
			srv.PrepareLinkRestart()
			log.Print("update: restarting on the new binary, its sockets kept")
			restarting.Store(true)
			stop()
		case <-ctx.Done():
		}
	}()
	go srv.Updater.Clean()
	// Betas installed by themselves while Beta 更新 is on (update.Auto); one on trial kept once it
	// has run a while.
	go srv.Updater.Auto(ctx, srv.SinceUse)
	if exe, err := update.OwnExe(); err == nil {
		t := time.AfterFunc(update.TrialFor, func() { update.PassTrial(exe, version.Version) })
		defer t.Stop()
	}
	go srv.Prices.Run(ctx)
	if !linkOnly {
		srv.Tunnel = newTunnel(cfgPath, cfg, launcher(state))
		srv.Tunnel.Changed = func() {
			srv.PublishPublic()
			srv.SyncProcs()
		}
		go srv.Tunnel.Run(ctx)
		if o, err := cli.PublicOptions(cfgPath, io.Discard); err != nil {
			log.Printf("public: %v", err)
		} else {
			srv.Flow = &public.Flow{O: o, Logf: log.Printf, Tunnel: srv.Tunnel.Check,
				SetOrigin: func(_ context.Context, origin string) error { return srv.SetPublicOrigin(origin) },
				Publish:   func(api.PublicFlow) { srv.PublishPublic() }}
			srv.Flow.Load(cfg.Public.Origin)
			srv.PublishPublic()
		}
	}
	parts.End("rest")
	log.Printf("started in %s", parts)
	if err := srv.ServeOn(ctx, front); err != nil {
		log.Print(err)
		return 1, nil
	}
	if restarting.Load() {
		if k, ok := front.TCP().(*handoff.Kept); ok {
			return 0, []handoff.Socket{{Name: "tcp", L: k}, {Name: "unix", L: ku}}
		}
		return 0, []handoff.Socket{{Name: "unix", L: ku}}
	}
	return 0, nil
}

// newTunnel runs the tunnel ir public set up, as a unit of its own (docs/public.md "隧道"); an
// old system service of an earlier ir public is taken down once it runs.
func newTunnel(cfgPath string, cfg config.Config, l platform.Launcher) *public.Tunnel {
	self, _ := os.Executable()
	if p, err := filepath.EvalSymlinks(self); err == nil {
		self = p
	}
	state := cfg.StatePath()
	return &public.Tunnel{
		Dir: filepath.Join(state, "cloudflared"), Launcher: l, Name: public.UnitName(state), Self: self, Logf: log.Printf,
		Legacy: func(ctx context.Context, unit string) error {
			o, err := cli.PublicOptions(cfgPath, io.Discard)
			if err != nil {
				return err
			}
			return o.RemoveService(ctx, unit)
		},
	}
}
