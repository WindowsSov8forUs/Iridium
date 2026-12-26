package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cmdline"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/desktop"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/install"
	"github.com/kumoSleeping/iridium/internal/launchd"
	"github.com/kumoSleeping/iridium/internal/node"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/version"
)

// installCmd is `iridium install [options] [-public <host>]`: the user unit iridium.service (on
// macOS the LaunchAgent ~/Library/LaunchAgents/iridium.plist, on Windows a logon task) running
// `iridium serve` with the options given, the config and the state directory; started at once
// (-now=false: at the next login). -public then puts this computer's Iridium on the internet
// (ir public --host): Cloudflare asks the person to log in once, the rest is done, and the first
// invite is printed.
func installCmd(args []string) int {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	var rf runFlags
	rf.registerOwn(fs) // never a join (iridium computer join)
	pub := fs.String("public", "", "this computer's Iridium on the internet at this address, through Cloudflare")
	now := fs.Bool("now", true, "start the service now too")
	listen := fs.String("listen", "", "the address a config made now listens on (default the first free 127.0.0.1 port from 7650)")
	reload := fs.Bool("reload", true, "run systemctl --user daemon-reload")
	unit := fs.String("unit", "iridium", "the unit's name (tests: iridium-test-*)")
	prefix, bin := placeFlags(fs)
	place := fs.Bool("place", false, "place this Windows program at --prefix and register ir (the setup wizard's step)")
	allUsers := fs.Bool("all-users", false, "with --place: the installation is machine-wide, so PATH is the system PATH")
	var env envFlag
	fs.Var(&env, "env", "NAME=VALUE the service runs with too (repeatable)")
	fs.Parse(args)
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "iridium install: %q is not an option\n", fs.Arg(0))
		return 2
	}
	if *place {
		if runtime.GOOS != "windows" {
			fmt.Fprintln(os.Stderr, "iridium install: --place is a Windows managed-install operation")
			return 2
		}
		if install.IsManagedDir(*prefix) {
			if err := install.CompleteManagedSetup(*prefix, *allUsers); err != nil {
				log.Print(err)
				return 1
			}
			return 0
		}
		if *allUsers {
			fmt.Fprintln(os.Stderr, "iridium install: --all-users applies only to a managed installation")
			return 2
		}
		if err := install.PlaceApp(false); err != nil {
			log.Print(err)
			return 1
		}
		return 0
	}
	if rf.noServer {
		fmt.Fprintln(os.Stderr, "iridium install: nothing to run: --no-server (ir start --no-server, iridium computer join)")
		return 2
	}
	if rf.noServer && *pub != "" {
		fmt.Fprintln(os.Stderr, "iridium install: -public needs this computer's Iridium (no --no-server)")
		return 2
	}
	s := service{config: rf.config, unit: *unit, prefix: *prefix, bin: *bin, env: env, now: *now, reload: *reload, listen: *listen, args: rf.serveArgs()}
	exe, err := s.register()
	if err != nil {
		log.Print(err)
		return 1
	}
	if *pub == "" {
		return 0
	}
	if !*now {
		fmt.Fprintln(os.Stderr, "iridium install: -public needs it started (no -now=false)")
		return 2
	}
	cfgPath, _ := filepath.Abs(rf.config)
	return goPublic(exe, cfgPath, *pub)
}

// defaultPlacePrefix returns the default binary directory and ir link directory for this OS.
func defaultPlacePrefix() (defPrefix, defBin string) {
	home, _ := os.UserHomeDir()
	defPrefix, defBin = filepath.Join(home, ".local", "opt", "iridium"), filepath.Join(home, ".local", "bin")
	if runtime.GOOS == "windows" {
		// A managed installation keeps its chosen directory; a portable copy is placed in
		// %LOCALAPPDATA%\Programs\Iridium. Data remains in %LOCALAPPDATA%\Iridium.
		defPrefix = install.ProgramDir()
		defBin = defPrefix
	}
	return defPrefix, defBin
}

// placeFlags are where the binary is kept and where ir goes (install, ir start).
func placeFlags(fs *flag.FlagSet) (prefix, bin *string) {
	defPrefix, defBin := defaultPlacePrefix()
	prefix = fs.String("prefix", defPrefix, "where the binary is kept (copied there when it runs from elsewhere)")
	bin = fs.String("bin", defBin, `where the ir link goes; "" none`)
	return prefix, bin
}

// service is the user's service of iridium's: the unit (systemd), LaunchAgent (macOS) or logon
// task (Windows) that runs command (serve, or ir start's run) with args.
type service struct {
	config, unit, prefix, bin string
	env                       []string
	now, reload, restart      bool
	listen, command           string
	args                      []string
}

// resolveServiceExe picks the installed binary when the database is newer, or places self otherwise.
func resolveServiceExe(cfgPath, prefix, bin, defPrefix string, serverOn bool, out io.Writer, selfExe func() (string, error), place func(string, string, string) (string, error)) (string, error) {
	useGlobal := runtime.GOOS == "windows" && install.IsDefaultPrefix(prefix, defPrefix)
	action, target, db, own := install.CheckStart(cfgPath, prefix, useGlobal)
	if action == install.StartRefuseNewer && !serverOn {
		action = install.StartInstall
	}
	switch action {
	case install.StartUseInstalled:
		printUseInstalled(out, db, own, target)
		return target, nil
	case install.StartRefuseNewer:
		return "", install.NewerDatabaseError(db, own, true)
	}
	exe, err := selfExe()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err == nil {
		exe, err = place(exe, prefix, bin)
	}
	return exe, err
}

// register places the binary (internal/install.Place) and writes the service, started with now
// (again, with restart, if it runs). It gives where the binary is.
func (s service) register() (string, error) {
	home, _ := os.UserHomeDir()
	defPrefix, _ := defaultPlacePrefix()
	exe, err := resolveServiceExe(s.config, s.prefix, s.bin, defPrefix, s.command != "run" || desktop.ServerMode() != "off", os.Stdout, os.Executable, install.Place)
	if err != nil {
		return "", err
	}
	cfgPath, _ := filepath.Abs(s.config)
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		unitDir = filepath.Join(d, "systemd", "user")
	}
	desktop.LoginPath(context.Background(), log.Printf)
	o := install.Options{Exe: exe, ConfigPath: cfgPath, Listen: s.listen, UnitDir: unitDir, Unit: s.unit, Path: os.Getenv("PATH"), Env: s.env,
		Now: s.now, Restart: s.restart, Out: os.Stdout, Command: s.command, Args: s.args}
	if runtime.GOOS == "windows" {
		// A logon task of Task Scheduler, run as this user.
		o.Task = true
		if u, err := user.Current(); err == nil {
			o.User = u.Username
		}
		o.Schtasks = func(args ...string) error {
			cmd := cmdline.Background(exec.Command("schtasks", args...))
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			return cmd.Run()
		}
	} else if runtime.GOOS == "darwin" {
		// A LaunchAgent; launchd gives it a bare PATH, so the agents' is written into it.
		o.Launchd, o.UnitDir, o.Log = true, launchd.Dir(home), launchd.LogFile(home, s.unit)
		o.Launchctl, o.Domain = launchd.Run, launchd.Domain(context.Background())
	} else if s.reload || s.now {
		o.Systemctl = func(args ...string) error {
			cmd := exec.Command("systemctl", append([]string{"--user"}, args...)...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			return cmd.Run()
		}
	}
	return exe, install.Install(o)
}

// goPublic waits for the service just started to answer, then runs ir public --host host at this
// terminal: Cloudflare's login is the person's to do; the rest is done and the first invite
// printed.
func goPublic(exe, cfgPath, host string) int {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Print(err)
		return 1
	}
	fmt.Println("等待服务启动……")
	end := time.Now().Add(30 * time.Second)
	for {
		if c, err := net.DialTimeout("unix", cfg.SocketPath(), time.Second); err == nil {
			c.Close()
			break
		}
		if time.Now().After(end) {
			fmt.Fprintln(os.Stderr, "iridium install: 服务 30 秒内没有启动；之后可再运行 ir public cloudflare --host "+host)
			return 1
		}
		time.Sleep(500 * time.Millisecond)
	}
	cmd := exec.Command(exe, "ir", "public", "cloudflare", "--host", host)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "IRIDIUM_CONFIG="+cfgPath)
	if err := cmd.Run(); err != nil {
		if x, ok := err.(*exec.ExitError); ok {
			return x.ExitCode()
		}
		log.Print(err)
		return 1
	}
	return 0
}

// pushCmd is `iridium push [-i key] [-listen addr] <user@host>`.
func pushCmd(args []string) int {
	fs := flag.NewFlagSet("push", flag.ExitOnError)
	key := fs.String("i", "", "the ssh identity")
	listen := fs.String("listen", "", "the address a first install there listens on")
	fs.Parse(args)
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: iridium push [-i <key>] [-listen <addr>] <user@host>")
		return 2
	}
	if err := node.Push(context.Background(), node.PushOptions{Target: fs.Arg(0), Key: *key, Listen: *listen, Out: os.Stdout}); err != nil {
		log.Print(err)
		return 1
	}
	return 0
}

// nodeCmd is `iridium node new <account> [-listen addr]`.
func nodeCmd(args []string) int {
	if len(args) < 2 || args[0] != "new" {
		fmt.Fprintln(os.Stderr, "usage: iridium node new <account> [-listen <addr>]")
		return 2
	}
	fs := flag.NewFlagSet("node new", flag.ExitOnError)
	listen := fs.String("listen", "", "its address (default the first free 127.0.0.1 port from 7811)")
	fs.Parse(args[2:])
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: iridium node new <account> [-listen <addr>]")
		return 2
	}
	if err := node.New(context.Background(), node.NewOptions{User: args[1], Listen: *listen, Out: os.Stdout}); err != nil {
		log.Print(err)
		return 1
	}
	return 0
}

// envFlag is -env NAME=VALUE, once for each.
type envFlag []string

func (e *envFlag) String() string     { return strings.Join(*e, " ") }
func (e *envFlag) Set(v string) error { *e = append(*e, v); return nil }

// newUpdater looks for new versions where the config says, carrying its state on h; beta says
// whether Beta 更新 is on now, follow the releases of those it updates with (同步更新).
func newUpdater(cfg config.Config, h *hub.Hub, beta func() bool, follow, ghTokens func() []string) *update.Updater {
	return update.New(update.Options{
		Source:       cfg.Update.Source(update.DefaultSource),
		Current:      version.Version,
		Beta:         beta,
		Follow:       follow,
		GitHubTokens: ghTokens,
		Schema:       store.Schema(),
		Publish:      func(s api.UpdateState) { h.Set("update", s) },
		Restart: func() error {
			// After the reply that says so has gone out.
			time.AfterFunc(500*time.Millisecond, func() {
				if err := restart(); err != nil {
					log.Printf("update: restart: %v", err)
				}
			})
			return nil
		},
		Logf: log.Printf,
	})
}

func versionCmd() int {
	fmt.Println("iridium", version.Version)
	return 0
}

func sameExecutable(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if fa, err := os.Stat(a); err == nil {
		if fb, err := os.Stat(b); err == nil && os.SameFile(fa, fb) {
			return true
		}
	}
	return install.SameInstallDir(a, b, runtime.GOOS == "windows")
}

// delegateStart hands `ir start` directly to an installed newer binary when the local database is
// newer, so the newer binary reads config.json and writes the service itself. Never execs self.
func delegateStart(cfgPath, prefix, defPrefix string, rawArgs []string, out io.Writer, selfExe func() (string, error), run func(exe string, args []string) int) (code int, delegated bool) {
	useGlobal := runtime.GOOS == "windows" && install.IsDefaultPrefix(prefix, defPrefix)
	action, target, db, own := install.CheckStart(cfgPath, prefix, useGlobal)
	if action != install.StartUseInstalled || target == "" {
		return 0, false
	}
	if self, err := selfExe(); err == nil && sameExecutable(self, target) {
		return 0, false
	}
	printUseInstalled(out, db, own, target)
	return run(target, append([]string{"start"}, rawArgs...)), true
}

func printUseInstalled(out io.Writer, db, own int, target string) {
	if out != nil {
		fmt.Fprintf(out, "本机数据库版本为 %d，高于当前程序支持的 %d；不覆盖已安装的 %s，直接启动它。\n", db, own, target)
	}
}

func runInstalledStart(exe string, args []string) int {
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "ir start: %v\n", err)
		return 1
	}
	return 0
}
