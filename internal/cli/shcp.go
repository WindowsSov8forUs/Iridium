package cli

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cmdline"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/term"
)

// ir sh and ir cp, what an agent does most at a computer (kumo, 2026-12-03), here and at another
// computer alike (remote.go): the same routes, the same rights. ir sh runs its command line in a
// terminal (docs/term.md; kumo, 2026-12-04) and is told its screen as text; at a Windows computer
// ir cmd and ir ps run it to its end instead (kumo, 2026-12-08).

const shUsage = `usage: ir sh <computer>@<node> | /@ir/<computer>@<node>/<dir> [--pin] [--] <command line>
  the command line in a terminal of its own at that computer (host@<node> a node's host), in dir
  (else its home): all it wrote, as a person would see it,
  and its exit code as ir's. Past 64 KB, its start and end, and a line saying how many lines are
  left out (ir sh <terminal> --full shows them).
  Still running when it goes quiet (it waits to be typed to, or takes long): its screen, a last
  line with the terminal's ID, and exit code 75; it runs on, read and typed to by that ID:
       ir sh <computer>@<node>            no command line: a shell there, left running (75)
       ir sh <terminal>                   its screen, once it has ended or gone quiet
       ir sh <terminal> -- <text>         text typed into it, then Enter
       ir sh <terminal> --keys <key>...   keys typed: enter tab esc space backspace delete up down
                                          left right home end pageup pagedown ctrl-<letter>
       ir sh <terminal> --full            all it wrote, not its last screen
       ir sh <terminal> --tail <N>        its last N lines (what scrolled off and the screen)
       ir sh <terminal> --stop            ended
       ir sh <terminal> --pin             shown to people, as with --pin
       ir sh                              the terminals there are: running, ended in the last ten
                                          minutes, and pinned; a person's shell is "(a shell)"
       ir sh --mine                       only those you opened
  A terminal left running runs till it is ended: end yours once done with them.
  --pin: a tab in the people's terminal window, kept after its end till closed. Only when a person
  should watch or use it; without it, yours are not shown to them.
  A terminal is of its computer and who opened it, of no channel. People's shells are read, typed
  into and ended like your own (their whole history too: it may show what they printed).
  Typing is done only by one who has read the terminal as it is now: if it changed since (its
  program wrote, somebody typed), nothing is typed, its screen is given, and the exit code is 77.
  --wait <seconds>: how long at most a call waits for it to end or go quiet (100).
  The command line is run by /bin/sh. A Windows computer takes ir cmd or ir ps instead (no
  terminals there).
`

// winUsage is ir cmd's and ir ps's: what runs the line (cmd.exe, PowerShell) and the other's name.
const winUsage = `usage: ir %[1]s <computer>@<node> | /@ir/<computer>@<node>/<dir> [--wait <seconds>] [--] <command line>
  at a Windows computer (host@<node> a node's host, when it is Windows): the command line
  run by %[2]s, in dir (else its home), to its end: all it wrote,
  and its exit code as ir's. Past 64 KB, its start and end. No terminal: nothing is typed into it.
  --wait <seconds>: how long it may run (100); not ended by then, it is stopped.
  %[3]s
  ir %[4]s: by %[5]s instead. At a computer that is not Windows: ir sh.
`

var (
	cmdUsage = fmt.Sprintf(winUsage, "cmd", "cmd.exe", `As cmd.exe /d /s /c "<command line>": cmd's quoting and %VAR%.`, "ps", "PowerShell")
	psUsage  = fmt.Sprintf(winUsage, "ps", "PowerShell", `pwsh where it is on the PATH, else Windows PowerShell; no profile, given the line whole
  (as base64: no cmd.exe quoting on the way); its output UTF-8 and plain, its errors text. Exit
  code: exit <n>, else 0, or when the last command failed, that program's own code, else 1.`, "cmd", "cmd.exe")
)

const cpUsage = `usage: ir cp <from>... <to>
  a file or a folder copied, or several into the folder <to> (made if not there): each
  /@ir/<computer>@<node>/<path> (/@ir/host@<node>/<path> a node's host; Windows C: as /C/;
  ~ or ~/x the home; ./x from your working folder on your computer, the home elsewhere), either way between computers
  (POST internal/files/copy). A folder is made again file by file, links left out; nothing there
  is written over. One file here to here: run again to resume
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
	if len(args) == 0 || len(args) == 1 && args[0] == "--mine" {
		return shList(e, len(args) == 1)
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
	pin := false
	tail := 0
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
		case "--pin":
			pin, rest = true, rest[1:]
			continue
		case "--full", "--stop":
			mode, rest = f, rest[1:]
			continue
		case "--tail":
			if len(rest) < 2 {
				fmt.Fprint(e.err, shUsage)
				return exitError
			}
			n, err := strconv.Atoi(rest[1])
			if err != nil || n < 1 {
				return e.failf("--tail takes a number of lines")
			}
			mode, tail, rest = f, n, rest[2:]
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
		if pin {
			var t api.Term
			if err := e.do("POST", "/v1/internal/terms/"+id+"/pin", api.TermPin{Pin: true}, &t); err != nil {
				return e.fail(err)
			}
			if mode == "" && !typing {
				fmt.Fprintf(e.out, "[%s pinned: a tab in the people's terminal window, kept till closed]\n", t.ID)
				return exitDone
			}
		}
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
			switch mode {
			case "--full":
				q += "&full"
			case "--tail":
				q += "&tail=" + strconv.Itoa(tail)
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
	machine, dir := runPlace(at)
	if machine == "" && dir == "" {
		fmt.Fprint(e.err, shUsage)
		return exitError
	}
	var out api.TermScreen
	// No command line: a shell there, which waits to be typed to.
	if err := e.do("POST", "/v1/internal/terms/run", api.TermRun{Computer: machine, Line: strings.Join(rest, " "), Shell: len(rest) == 0, Cwd: dir, Wait: wait, Pin: pin}, &out); err != nil {
		return e.fail(err)
	}
	return shScreen(e, out)
}

// runPlace is <computer>@<node> or /@ir/<computer>@<node>/<dir> as a place is written
// (place.Split): a bare path (/x, ~/x, C:\x) has no computer (the server says it is not whole).
func runPlace(at string) (machine, dir string) {
	if machine, dir, ok := place.Split(at); ok {
		return machine, dir
	}
	if strings.HasPrefix(at, "/") || strings.HasPrefix(at, "~") || place.IsDrive(at) || (strings.Contains(at, ":") && !strings.HasPrefix(at, ":")) {
		return "", at
	}
	return at, ""
}

// cmdCmd is ir cmd, cmdPs ir ps: at a Windows computer, the line run to its end by cmd.exe, by
// PowerShell (kumo, 2026-12-08).
func cmdCmd(e *env, args []string) int { return winRun(e, args, cmdline.Cmd, cmdUsage) }
func cmdPs(e *env, args []string) int  { return winRun(e, args, cmdline.PS, psUsage) }

// winRun is ir cmd and ir ps, with (cmdline's) running the line; usage, what is said when misused.
func winRun(e *env, args []string, with, usage string) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(e.out, usage)
		return exitDone
	}
	wait := 0
	var at string
	var rest []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--wait" && i+1 < len(args):
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 0 {
				return e.failf("--wait takes seconds")
			}
			wait = n
			i++
			continue
		case a == "--" && at != "":
			rest = args[i+1:]
		case at == "" && !strings.HasPrefix(a, "--"):
			at = a
			continue
		case at != "" && !strings.HasPrefix(a, "--"):
			rest = args[i:]
		default:
			fmt.Fprint(e.err, usage)
			return exitError
		}
		break
	}
	machine, dir := runPlace(at)
	if machine == "" && dir == "" || len(rest) == 0 {
		fmt.Fprint(e.err, usage)
		return exitError
	}
	var out api.TermScreen
	if err := e.do("POST", "/v1/internal/terms/run", api.TermRun{Computer: machine, Line: strings.Join(rest, " "), With: with, Cwd: dir, Wait: wait}, &out); err != nil {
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

// shList prints the terminals there are; mine: only those the caller opened. This Iridium's own
// first, as it answers; then those the caller opened at the host of each Iridium linked here that
// is connected, each asked by itself (GET internal/terms?node=), printed as its answer comes.
func shList(e *env, mine bool) int {
	var ts []api.Term
	path := "/v1/internal/terms"
	if mine {
		path += "?mine"
	}
	if err := e.do("GET", path, nil, &ts); err != nil {
		return e.fail(err)
	}
	var nodes []api.Node
	_ = e.do("GET", "/v1/internal/nodes", nil, &nodes)
	nodes = slices.DeleteFunc(nodes, func(n api.Node) bool { return n.Kind != "link" || !n.Online })
	// Each computer as a place is written (the list keeps its ID): <computer>@<node>.
	names := map[string]string{}
	for _, n := range nodes {
		names[n.ID] = place.At("", n.Name)
	}
	if len(ts) > 0 {
		var apps api.Apps
		if e.do("GET", "/v1/internal/apps", nil, &apps) == nil {
			names[""] = place.At("", apps.OwnName)
			for _, a := range apps.Apps {
				if _, node := names[a.ID]; !a.Host && !node {
					names[a.ID] = place.At(a.Name, apps.OwnName)
				}
			}
		}
	}
	running, all := 0, 0
	row := func(t api.Term) {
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
		if t.Pinned {
			what += "\t(pinned)"
		}
		fmt.Fprintf(e.out, "%s\t%s\t%s\t%s\t%s\n", t.ID, cmp.Or(names[t.Computer], t.Computer), state, t.By, what)
		all++
		if t.Ended == 0 {
			running++
		}
	}
	for _, t := range ts {
		row(t)
	}
	got := make(chan []api.Term, len(nodes))
	for _, n := range nodes {
		go func() {
			var l []api.Term
			_ = e.do("GET", "/v1/internal/terms?node="+url.QueryEscape(n.ID), nil, &l)
			got <- l
		}()
	}
	for range nodes {
		for _, t := range <-got {
			row(t)
		}
	}
	// How many run, and what is done with one: said each time, for an agent that only lists.
	switch {
	case all == 0 && mine:
		fmt.Fprintln(e.out, "[none you opened. `ir sh` lists them all]")
	case all == 0:
		fmt.Fprintln(e.out, "[no terminals. `ir sh <computer> -- <command line>` runs one; `ir sh <computer>` opens a shell]")
	case running == 0:
		fmt.Fprintf(e.out, "[none running, %d ended (kept ten minutes, the pinned till closed). `ir sh <id>` reads one]\n", all)
	default:
		fmt.Fprintf(e.out, "[%d running, %d ended (kept ten minutes, the pinned till closed). `ir sh <id>` reads one, `ir sh <id> -- <text>` types into it, `ir sh <id> --stop` ends it]\n", running, all-running)
	}
	return exitDone
}

// cmdCp is ir cp.
func cmdCp(e *env, args []string) int {
	if len(args) < 2 {
		w, code := e.err, exitError
		if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
			w, code = e.out, exitDone
		}
		fmt.Fprint(w, cpUsage)
		return code
	}
	to := args[len(args)-1]
	if len(args) == 2 {
		return cmdAPI(e, []string{"POST", "internal/files/copy", "from:=" + jsonString(args[0]), "to:=" + jsonString(to)})
	}
	b, _ := json.Marshal(args[:len(args)-1])
	return cmdAPI(e, []string{"POST", "internal/files/copy", "sources:=" + string(b), "to:=" + jsonString(to)})
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
