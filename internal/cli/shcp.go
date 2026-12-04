package cli

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/term"
)

// ir sh and ir cp, what an agent does most at a computer (kumo, 2026-12-03), here and at another
// computer alike (remote.go): the same routes, the same rights. ir sh runs its command line in a
// terminal (docs/term.md; kumo, 2026-12-04) and is told its screen as text.

const shUsage = `usage: ir sh <computer>[:<dir>] [--] <command line>
  the command line in a terminal of its own at that computer (host: Iridium's own; its name or
  id), in dir (else its home): what it wrote, as a person would see it, and its exit code as ir's.
  Still running when it goes quiet (it waits to be typed to, or takes long): its screen, a last
  line with the terminal's ID, and exit code 75; it runs on, read and typed to by that ID:
       ir sh <computer>[:<dir>]           no command line: a shell there, left running (75)
       ir sh <terminal>                   its screen, once it has ended or gone quiet
       ir sh <terminal> -- <text>         text typed into it, then Enter
       ir sh <terminal> --keys <key>...   keys typed: enter tab esc space backspace delete up down
                                          left right home end pageup pagedown ctrl-<letter>
       ir sh <terminal> --full            all it wrote, not its last screen
       ir sh <terminal> --stop            ended
       ir sh                              the terminals there are: running, and ended in the last
                                          ten minutes
  A terminal left running runs till it is ended: end yours once done with them.
  Typing is done only by one who has read the terminal as it is now: if it changed since (its
  program wrote, somebody typed), nothing is typed, its screen is given, and the exit code is 77.
  --wait <seconds>: how long at most a call waits for it to end or go quiet (100).
  The command line is run by /bin/sh. A Windows computer has no terminals: there it is run by
  cmd.exe /c, to its end (PowerShell: powershell -Command "..."), nothing typed into it.
`

const cpUsage = `usage: ir cp <from> <to>
  a file copied: each a path at Iridium's own computer, or <computer>:<path> (POST internal/files/copy);
  run again to resume
`

// What ir sh exits with beside the command line's own code: it still runs; nothing was typed.
const (
	exitRunning = 75
	exitRefused = 77
)

// cmdSh is ir sh.
func cmdSh(e *env, args []string) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(e.out, shUsage)
		return exitDone
	}
	if len(args) == 0 {
		return shList(e)
	}
	wait := 0
	// --wait may come first too.
	if len(args) >= 3 && args[0] == "--wait" {
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 0 {
			return e.failf("--wait takes seconds")
		}
		wait, args = n, args[2:]
	}
	at, rest := args[0], args[1:]
	// Its own flags come before the --, or where there is none before anything else.
	var mode string
	var keys []string
	for len(rest) > 0 && strings.HasPrefix(rest[0], "--") && rest[0] != "--" {
		switch f := rest[0]; f {
		case "--wait":
			if len(rest) < 2 {
				fmt.Fprint(e.err, shUsage)
				return exitError
			}
			n, err := strconv.Atoi(rest[1])
			if err != nil || n < 0 {
				return e.failf("--wait takes seconds")
			}
			wait, rest = n, rest[2:]
			continue
		case "--full", "--stop":
			mode, rest = f, rest[1:]
			continue
		case "--keys":
			mode, keys, rest = f, rest[1:], nil
			continue
		}
		break
	}
	typing := len(rest) > 0
	if typing && rest[0] == "--" {
		rest = rest[1:]
	}
	if term.IsID(strings.ToLower(at)) {
		id := url.PathEscape(strings.ToLower(at))
		var out api.TermScreen
		var err error
		switch {
		case mode == "--stop":
			err = e.do("DELETE", "/v1/internal/terms/"+id, nil, &out)
		case mode == "--keys":
			if len(keys) == 0 {
				fmt.Fprint(e.err, shUsage)
				return exitError
			}
			err = e.do("POST", "/v1/internal/terms/"+id+"/input", api.TermType{Keys: keys, Raw: true, Wait: wait}, &out)
		case typing:
			err = e.do("POST", "/v1/internal/terms/"+id+"/input", api.TermType{Text: strings.Join(rest, " "), Wait: wait}, &out)
		default:
			q := "?wait=" + strconv.Itoa(wait)
			if mode == "--full" {
				q += "&full"
			}
			err = e.do("GET", "/v1/internal/terms/"+id+"/screen"+q, nil, &out)
		}
		if err != nil {
			return e.fail(err)
		}
		code := shScreen(e, out)
		if mode == "--stop" && !out.Running && out.Open > 0 {
			fmt.Fprintf(e.out, "[%d of the terminals you opened still run: `ir sh` lists them]\n", out.Open)
		}
		return code
	}
	if mode != "" {
		fmt.Fprint(e.err, shUsage)
		return exitError
	}
	machine, dir, _ := strings.Cut(at, ":")
	if machine == "" {
		fmt.Fprint(e.err, shUsage)
		return exitError
	}
	var out api.TermScreen
	// No command line: a shell there, which waits to be typed to.
	if err := e.do("POST", "/v1/internal/terms/run", api.TermRun{Computer: machine, Line: strings.Join(rest, " "), Shell: len(rest) == 0, Cwd: dir, Wait: wait}, &out); err != nil {
		return e.fail(err)
	}
	return shScreen(e, out)
}

// shScreen prints a terminal as it was read, and is ir sh's exit code for it.
func shScreen(e *env, s api.TermScreen) int {
	if s.Text != "" {
		fmt.Fprintln(e.out, s.Text)
	}
	switch {
	case s.Refused && s.Error != "":
		fmt.Fprintf(e.err, "ir: %s\n", s.Error)
		return exitRefused
	case s.Refused:
		fmt.Fprintf(e.err, "ir: nothing was typed: %s changed since you read it (its screen now is above). Read it, then type again if that is still right.\n", s.Term)
		return exitRefused
	case s.Running:
		fmt.Fprintf(e.out, "[still running: %s. `ir sh %s` reads its screen, `ir sh %s -- <text>` types into it, `ir sh %s --stop` ends it]\n", s.Term, s.Term, s.Term, s.Term)
		if s.Open > 1 {
			fmt.Fprintf(e.out, "[%d terminals you opened still run: `ir sh` lists them. End those you are done with]\n", s.Open)
		}
		return exitRunning
	case s.Error != "":
		fmt.Fprintf(e.err, "ir: %s\n", s.Error)
		if s.Exit != nil && *s.Exit != 0 {
			return *s.Exit
		}
		return exitError
	case s.Signal != "":
		fmt.Fprintf(e.err, "ir: ended by SIG%s\n", s.Signal)
		return exitError
	case s.Exit != nil:
		return *s.Exit
	}
	return exitDone
}

// shList prints the terminals there are.
func shList(e *env) int {
	var ts []api.Term
	if err := e.do("GET", "/v1/internal/terms", nil, &ts); err != nil {
		return e.fail(err)
	}
	running := 0
	for _, t := range ts {
		state := "running"
		switch {
		case t.Ended != 0 && t.Exit != nil:
			state = "exit " + strconv.Itoa(*t.Exit)
		case t.Ended != 0 && t.Signal != "":
			state = "SIG" + t.Signal
		case t.Ended != 0:
			state = "ended"
		}
		what := t.Line
		if what == "" {
			what = "(a shell)"
		}
		fmt.Fprintf(e.out, "%s\t%s\t%s\t%s\t%s\n", t.ID, cmp.Or(t.At, t.Computer), state, t.By, what)
		if t.Ended == 0 {
			running++
		}
	}
	// How many run, and what is done with one: said each time, for an agent that only lists.
	switch {
	case len(ts) == 0:
		fmt.Fprintln(e.out, "[no terminals. `ir sh <computer> -- <command line>` runs one; `ir sh <computer>` opens a shell]")
	case running == 0:
		fmt.Fprintf(e.out, "[none running, %d ended (kept ten minutes). `ir sh <id>` reads one]\n", len(ts))
	default:
		fmt.Fprintf(e.out, "[%d running, %d ended (kept ten minutes). `ir sh <id>` reads one, `ir sh <id> -- <text>` types into it, `ir sh <id> --stop` ends it]\n", running, len(ts)-running)
	}
	return exitDone
}

// cmdCp is ir cp.
func cmdCp(e *env, args []string) int {
	if len(args) != 2 {
		w, code := e.err, exitError
		if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
			w, code = e.out, exitDone
		}
		fmt.Fprint(w, cpUsage)
		return code
	}
	return cmdAPI(e, []string{"POST", "internal/files/copy", "from:=" + jsonString(args[0]), "to:=" + jsonString(args[1])})
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
