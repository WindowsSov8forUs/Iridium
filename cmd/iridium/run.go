package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/desktop"
)

// runFlags are serve's options: this computer's Iridium, unless --no-server; and the joins of a
// service written before 2026-12-04 (legacy).
type runFlags struct {
	config   string
	noServer bool
	legacy   legacyJoins
}

// legacyJoins are the joins said in words, as services written before 2026-12-04 run serve
// (iridium serve --no-server --join <address> --name … --roots … --no-shell): read only to be put
// in the settings once (desktop.ImportJoins), given out by nothing, not in the help. They go
// once no service of before is left.
type legacyJoins struct {
	joins   multi
	name    string
	roots   string
	noShell bool
	agents  string // nothing now (agents run on Iridium's own computer)
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, " ") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// registerOwn: the options of this computer's own Iridium alone (ir start, iridium install).
func (f *runFlags) registerOwn(fs *flag.FlagSet) {
	fs.StringVar(&f.config, "config", config.DefaultPath(), "this computer's Iridium's config file")
	fs.BoolVar(&f.noServer, "no-server", false, "no Iridium of this computer's own")
}

// register: those, and the legacy joins (serve).
func (f *runFlags) register(fs *flag.FlagSet) {
	f.registerOwn(fs)
	l := &f.legacy
	fs.Var(&l.joins, "join", "")
	fs.StringVar(&l.name, "name", "", "")
	fs.StringVar(&l.roots, "roots", "", "")
	fs.BoolVar(&l.noShell, "no-shell", false, "")
	fs.StringVar(&l.agents, "agents", "", "")
}

// serveArgs are the options again, as serve's arguments in a service (install): the config file
// apart (the service writes it itself); never a join (iridium computer join).
func (f *runFlags) serveArgs() []string {
	if f.noServer {
		return []string{"--no-server"}
	}
	return nil
}

// importLegacy puts the legacy joins in the settings, once (those there already as they are);
// it says so in the log. Any: the joins are followed in this process (desktop.RunJoins).
func (f *runFlags) importLegacy() (bool, error) {
	l := f.legacy
	if len(l.joins) == 0 {
		return false, nil
	}
	t, err := desktop.ParseTerms(l.joins, l.name, l.roots, l.noShell)
	if err != nil {
		return false, err
	}
	added, err := desktop.ImportJoins(t)
	if err != nil {
		return false, err
	}
	if len(added) > 0 {
		log.Printf("joins: %s put in the settings from this service's --join (read once; iridium computer ls, ir start writes the service anew)", strings.Join(added, ", "))
	}
	return true, nil
}

// run is iridium serve: this computer's Iridium in this process (unless --no-server); a service
// of before with joins on its command line, those beside it, as the settings have them now.
func run(args []string) int {
	var f runFlags
	fs := flag.NewFlagSet("iridium", flag.ContinueOnError)
	f.register(fs)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "iridium: %q is not an option\n\n%s", fs.Arg(0), usage)
		return 2
	}
	joins, err := f.importLegacy()
	if err != nil {
		fmt.Fprintf(os.Stderr, "iridium: %v\n", err)
		return 2
	}
	if f.noServer && !joins {
		fmt.Fprint(os.Stderr, "iridium: nothing to run: --no-server (ir start --no-server, iridium computer join)\n\n"+usage)
		return 2
	}
	if !joins {
		return serve(f.config)
	}
	// Joins beside (or instead of) this computer's Iridium: they end when it does. With no server
	// here to update the binary, each follows its Iridium's release.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		desktop.RunJoins(ctx, f.noServer, log.Printf)
	}()
	code := 0
	if f.noServer {
		<-ctx.Done()
	} else {
		code = serve(f.config)
	}
	stop()
	<-done
	return code
}

// joinArgs are the older `iridium join <address> [options]` and `iridium headless [options]
// [address...]` as options: each address a --join.
func joinArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name := strings.TrimLeft(a, "-")
		switch {
		case strings.HasPrefix(a, "-") && !strings.Contains(a, "=") && (name == "name" || name == "roots" || name == "agents" || name == "config"):
			out = append(out, a)
			if i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
		case strings.HasPrefix(a, "-"):
			out = append(out, a)
		default:
			out = append(out, "--join", a)
		}
	}
	return out
}
