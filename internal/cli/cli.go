// Package cli is `ir`, the command line agents and you use to reach the local daemon over its
// unix socket (plan "ir"), with the same API as the web page. The commands that manage
// interactive terminals, ir public and ir update are in admin.go.
package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/irhelp"
	"github.com/kumoSleeping/iridium/internal/tui"
)

// Help is ir --help (irhelp.Help).
const Help = irhelp.Help

// These commands consume local stdin, including when the session is hosted elsewhere.
var localTools = map[string]func([]string) int{}

// Main runs ir with args, giving the exit code.
// At another machine, or in an in-process agent session (IRIDIUM_URL/IRIDIUM_TOKEN or a host
// agent's scoped equivalent such as DSH_IRIDIUM_*), ir goes to that Iridium over HTTP (remote.go).
func Main(args []string) int {
	if len(args) > 0 {
		if cmd := localTools[args[0]]; cmd != nil {
			return cmd(args[1:])
		}
	}
	if url, tok := agents.ForwardEnv(os.Getenv); url != "" && tok != "" {
		return ForwardAt(url, tok, args, os.Stdout, os.Stderr)
	}
	return run(args, os.Stdout, os.Stderr)
}

// commands are ir's commands by name. Each gets its arguments after the name.
var commands = map[string]func(e *env, args []string) int{
	"api":   cmdAPI,   // api.go: the API as it is
	"utils": cmdUtils, // utils.go: maintenance tools (name pool, etc.)
	"sh":    cmdSh,    // shcp.go: a command line at a computer (ir api's shell, short)
	"cmd":   cmdCmd,   // shcp.go: a command line at a Windows computer, by cmd.exe
	"ps":    cmdPs,    // shcp.go: a command line at a Windows computer, by PowerShell
	"cp":    cmdCp,    // shcp.go: a file copied (ir api's files/copy, short)
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "help" && len(args) > 1 && (args[1] == "cli" || args[1] == "chat") {
		fmt.Fprint(stdout, chatUsage)
		return 0
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, Help)
		return 0
	}
	// ir cli: the chat at a terminal (chat.go), experimental for now (kumo, 2026-12-03).
	if args[0] == "cli" {
		if stdout == io.Writer(os.Stdout) && tui.IsTerminal(os.Stdin) && tui.IsTerminal(os.Stdout) {
			return chatCmd(args[1:], os.Stdin, os.Stdout, stderr)
		}
		fmt.Fprintf(stderr, "ir cli: for a terminal\n%s", chatUsage)
		return 2
	}
	// ir login, ir logout: this terminal's own login at another Iridium (login.go).
	switch args[0] {
	case "login":
		return loginCmd(args[1:], stdout, stderr)
	case "logout":
		return logoutCmd(args[1:], stdout, stderr)
	}
	if admin, ok := adminCommands[args[0]]; ok { // admin.go
		e, err := detect()
		if err != nil {
			return failed(stderr, args[0], err)
		}
		return admin(e, args[1:], stdout, stderr)
	}
	cmd := commands[args[0]]
	if cmd == nil {
		fmt.Fprintf(stderr, "ir: no command %q\n\n%s", args[0], Help)
		return 1
	}
	return cmd(newEnv(stdout, stderr), args[1:])
}
