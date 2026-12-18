// Package irhelp is ir's help: what ir --help prints, and its agent part. A hosted agent's
// system prompt (assemble.System, its <ir> section) says the same commands in its own words, with
// ir api help's topics from here.
package irhelp

import "strings"

// Help is ir --help: at most 20 lines (plan "ir"). The agent part is before Admin.
const Help = `ir: the host's Iridium on the command line (over its unix socket).
  ir api [METHOD] <path|satori.method> [k=v | k:=json | k==query]... [--wait]   Iridium's API as it is: ir api help
  ir sh host@<node> | <name>@<node> (or <place>) [--pin] <<'EOF' … EOF   a command line in a terminal on a Link host (host@<node>) or Lite Bash connection (<name>@<node>), from stdin as written: what it wrote, its exit code; still running: its ID, then ir sh <id> reads it, ir sh <id> <<'EOF' … EOF types; --pin: shown to the person, only when they should watch or use it (ir sh --help); at a Windows machine ir cmd … (cmd.exe) or ir ps … (PowerShell) instead, to its end
  ir cp <from>... <to>   a file or a folder copied, or several into a folder: each a place, /@ir/host@<node>/<path> or /@ir/<name>@<node>/<path> (ir api's files/copy)
  ir icu [host@<node>] [--save path] <script|stdin> | ir see [--crop x,y,w,h] <path...>   desktop control (CLI) | inspect/save images (CLI)
  ir run [--secret name,…] -- command …   a command line with secrets in it ({{name}}, {{file:name}}, env vars); their values masked in its output
Admin, a person at a terminal:
  ir cli [-c <channel>] [--agent <agent>]... | login [<address>] [--as <name>] | login link <login> | logout [<address>]   experimental: a channel's chat (ir help cli) | this terminal logged in, here as a person (till then ir here speaks as no one), or at another Iridium | a one-time link (10 minutes) logging a device in as <login>, at this machine's own terminal
  ir start [--headless] [--no-server] | stop | status | server on|off   ir as this computer's service (at login too), its window unless --headless | stopped and taken away | what runs here | this computer's own Iridium on or off
  ir computer join <address> [--name n] [--roots a,b] [--no-shell] [--proxy] | ls | leave <address>   connect this machine to another Iridium via Lite Bash (a person there allows it), kept | those joined | disconnect
  ir serve [--no-server]   what ir start runs, in this terminal, till it closes
  ir master [<login>]    the Master of this node: who it is | that login from now on
  ir public [cloudflare [--host <host>] | url <address> | off] | pair [<address>] --name n --env file:VAR   the public address (on: how; off: turned on step by step, a person at a terminal) | an app's TOKEN and login by pairing, into a file; no address: here (-h on each command)
`

// Agent is Help's agent part: the commands an agent uses, without Admin.
func Agent() string {
	h, _, _ := strings.Cut(Help, "Admin")
	return h
}

// Remote is the agent part for a session hosted at another computer (docs/exec.md "远端的 ir"):
// its ir reaches the Iridium over HTTPS with the session's own TOKEN, as that computer's app. The
// session commands as Help has them; a folder is this computer's; the host's files, command lines
// and secrets are not reached from here.
func Remote() string {
	var b strings.Builder
	b.WriteString("ir: the Iridium hosting this session, reached over HTTPS as this computer's app. A folder is this computer's.\n")
	for _, l := range strings.Split(Agent(), "\n") {
		if strings.HasPrefix(l, "  ir api ") || strings.HasPrefix(l, "  ir sh ") || strings.HasPrefix(l, "  ir cp ") {
			b.WriteString(l + "\n")
		}
	}
	b.WriteString("  Not from here: ir run, the routes marked socket only, the admin commands; ask a session on the host.\n")
	return b.String()
}
