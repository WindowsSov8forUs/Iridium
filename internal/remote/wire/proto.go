// Package wire is the executor protocol (docs/exec.md) both sides speak: its frames, its types,
// and a connection over a WebSocket. It builds on every system, the executor's too.
package wire

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
)

// Protocol is the version this side speaks.
const Protocol = 1

// Frame is one message either way: a request (Method), its answer (Result or Error, by ID), or an
// event (Event, from the executor only).
type Frame struct {
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Event  string          `json:"event,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error codes.
const (
	CodeNotFound = "not_found"
	CodeExists   = "exists"
	CodeDenied   = "denied"
	// CodeNoPermission: the system there refused it (its files' permissions), not the folders
	// the computer serves (CodeDenied).
	CodeNoPermission = "no_permission"
	CodeBadRequest   = "bad_request"
	CodeUnsupported  = "unsupported"
	CodeFailed       = "failed"
)

// Error is a request's failure as the other side gave it.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("executor: %s: %s", e.Code, e.Message) }

// Fault is the registered cause of what the executor said.
func (e *Error) Fault() *fault.Kind {
	switch e.Code {
	case CodeNotFound:
		return fault.NoSuchPath
	case CodeExists:
		return fault.Exists
	case CodeDenied:
		return fault.Denied
	case CodeNoPermission:
		return fault.SystemDenied
	case CodeBadRequest:
		return fault.BadRequest
	case CodeUnsupported:
		return fault.Unsupported
	}
	return fault.Upstream
}

// IsCode reports whether err is an executor's Error of code.
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// ErrOffline: the machine's executor is not connected.
var ErrOffline = fault.New(fault.Offline, "executor not connected")

// Hello is what an executor says first.
type Hello struct {
	Protocol int    `json:"protocol"`
	Program  string `json:"program"`
	OS       string `json:"os"` // windows, darwin, linux
	Arch     string `json:"arch"`
	Home     string `json:"home"`
	Sep      string `json:"sep"` // its path separator
	// Scratch is a directory of its own this side may write in (agents' launch files).
	Scratch string      `json:"scratch"`
	Env     []string    `json:"env"`
	Agents  []AgentInfo `json:"agents"`
	Holds   []HoldState `json:"holds"`
	// Shell: command lines run there, a person's on the page ($) and agents' (ir sh); else it
	// starts nothing but its agents (each hold.start's argv begins with one of theirs). Its
	// owner's choice, off unless said (ir join --shell). Every executor since v0.2.0 says it, the
	// dsh plugin too; the older two switches (noShell, agentShell) are not read (v0.2.109).
	Shell *bool `json:"shell,omitempty"`
	// Roots: the folders it reads and writes files under (as given, its own paths); none: all but
	// those it never serves. Said by one that has CapGrant; nil from an older one: not known.
	Roots []string `json:"roots,omitempty"`
	// Link: whether this desktop app offers local Agents to this server (nil from an older client
	// that does not report it).
	Link *bool `json:"link,omitempty"`
	// ShellModOff / CUModOff: the desktop app's global 终端与文件 or Computer Use module is
	// explicitly turned off, so web-side grants cannot enable it.
	ShellModOff bool `json:"shellModOff,omitempty"`
	CUModOff    bool `json:"cuModOff,omitempty"`
	// MachineID is a hash of the computer's own ID (MachineHash): one equal to the Iridium's own
	// is an app on the host, whose agents are not offered (they are the host's).
	MachineID string `json:"machineId,omitempty"`
	// IRClient: it puts an ir on the PATH of the agents it starts, which reaches the Iridium over
	// HTTPS with the session's own TOKEN (hold.start's env IRIDIUM_TOKEN; docs/exec.md "远端的
	// ir"): IRIDIUM_URL is set there to the address it connected to, unless the env has one.
	IRClient bool `json:"irClient,omitempty"`
	// Caps: the optional parts of the protocol it speaks (CapRun…); none from an older one.
	Caps []string `json:"caps,omitempty"`
	// Headless: a windowless local host started as an offline fallback (yields when the real
	// desktop app connects).
	Headless bool `json:"headless,omitempty"`
	// PID: the executor's own process id when it runs agents in-process: sessions held by this
	// process are ones Iridium drives through it.
	PID int `json:"pid,omitempty"`
}

// ShellOn: command lines run there (Shell; none said: off).
func (h *Hello) ShellOn() bool { return h.Shell != nil && *h.Shell }

// Caps an executor may say in Hello. CapRun: run, run.stop and the events run.out, run.exit (else
// ir sh runs as a holder). CapAttach: it sends session.attach and takes the event session.button.
// CapGrant: grant (GrantParams), Roots in its hello, and it takes the event denied (DeniedEvent).
// CapPersonas: agent.personas (the personas its host has, to take as a persona of Iridium's).
// CapPersona: host supports per-session persona override (--persona own).
const (
	CapRun    = "run"
	CapAttach = "session.attach"
	CapGrant  = "grant"
	// CapGrantOnly: grant takes Only (GrantParams): its folders set whole, narrower too.
	CapGrantOnly = "grant.only"
	// CapGrantFiles: grant takes Files (GrantParams): toggles file/shell sharing while preserving saved roots.
	CapGrantFiles = "grant.files"
	CapPersonas  = "agent.personas"
	CapPersona   = "session.persona"
	// CapTerm: terminals (docs/term.md): term.open, term.in, term.resize, term.close, term.list,
	// term.attach and the events term.out, term.exit. Without it a command line runs by run.
	CapTerm = "term"
	// CapRunPS: run takes RunParams.Shell, a line run by PowerShell on Windows (ir ps).
	CapRunPS = "run.ps"
	// CapRunSh: run takes Shell "sh" on Windows too (ir sh).
	CapRunSh = "run.sh"
	// CapWritePart: fs.write.part, fs.write.done and fs.write.drop (WritePartParams): a file
	// written in pieces of at most MaxRead to a part beside its place, put there whole as it is
	// done; else one fs.write, its frame within MaxFrame (at most 4 MB).
	CapWritePart = "fs.write.part"
	// CapWriteScope: fs.write, fs.write.part, fs.write.done and fs.mkdir take Scope, as the
	// reads do: the path, resolved, within one of its folders. Without it nothing is written
	// held to folders (folder.Computer's Within).
	CapWriteScope = "fs.write.scope"
	// CapIdle: it takes the event holds.idle (IdleEvent).
	CapIdle = "holds.idle"
	// CapCU: Computer Use over this executor connection (cu.run, cu.stream.open, cu.stream.close,
	// and event cu.frame) without requiring a full local Iridium server or Link.
	CapCU = "cu"
)

// AgentInfo is an agent installed there and how to start it. Argv is the program part, to which
// the driver adds its arguments.
type AgentInfo struct {
	Agent   string   `json:"agent"`
	Argv    []string `json:"argv"`
	Package string   `json:"package,omitempty"` // the agent's package root
	Scope   string   `json:"scope,omitempty"`   // dsh: the directory of its @deepseek-ai packages
	Version string   `json:"version"`
	Home    string   `json:"home,omitempty"` // dsh: its DSH_HOME
}

// HoldState is a holder the executor has: how much output it wrote, the last input written (its
// seq), and how it ended, if it did.
type HoldState struct {
	Hold    string `json:"hold"`
	OutSize int64  `json:"outSize"`
	InSeq   int64  `json:"inSeq"`
	Exit    *Exit  `json:"exit"`
}

// HelloReply answers hello: the name the Iridium knows it by, and the Iridium's version (an
// executor of an older release fetches that one's and restarts into it, join/update.go).
type HelloReply struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

type StartParams struct {
	Hold        string   `json:"hold"`
	Argv        []string `json:"argv"`
	Env         []string `json:"env"`
	Cwd         string   `json:"cwd"`
	StopGraceMS int      `json:"stopGraceMs,omitempty"`
}

type WriteParams struct {
	Hold string `json:"hold"`
	Seq  int64  `json:"seq"`
	Line string `json:"line"`
}

type TailParams struct {
	Hold string `json:"hold"`
	From int64  `json:"from"`
}

type HoldParams struct {
	Hold string `json:"hold"`
}

// OutEvent: Data is whole lines of the holder's out.log from byte offset Off.
type OutEvent struct {
	Hold string `json:"hold"`
	Off  int64  `json:"off"`
	Data string `json:"data"`
}

// ExitEvent: the holder ended; ErrTail is the end of its stderr, for the error shown.
type ExitEvent struct {
	Hold string `json:"hold"`
	Exit
	ErrTail string `json:"errTail,omitempty"`
}

// Exit is how a holder ended, as hold.Exit: From "agent" (Code, or Signal without "SIG") or
// "holder" (it went without seeing its agent end).
type Exit struct {
	From   string  `json:"from"`
	Code   *int    `json:"code"`
	Signal *string `json:"signal"`
}

// RunParams is run: command line Line run there now, in Cwd ("" its home), by its shell (sh -c,
// cmd.exe /c on Windows), with Env (as hold.start's; none: its own). Run is this side's ID for it,
// in the events. Its output comes as run.out events, then one run.exit; run.stop ends it, and so
// does the connection's end. Shell, on Windows (CapRunPS): "ps" PowerShell, "cmd" or none cmd.exe,
// "sh" with CapRunSh (cmdline's names); one without CapRunPS runs every line by cmd.exe.
type RunParams struct {
	Run   string   `json:"run"`
	Line  string   `json:"line"`
	Cwd   string   `json:"cwd,omitempty"`
	Env   []string `json:"env,omitempty"`
	Shell string   `json:"shell,omitempty"`
}

// RunStopParams is run.stop: run ended, its whole tree.
type RunStopParams struct {
	Run string `json:"run"`
}

// RunOut is the event run.out: what the run wrote, as it came (UTF-8 text, whole characters);
// Err: to its stderr.
type RunOut struct {
	Run  string `json:"run"`
	Data string `json:"data"`
	Err  bool   `json:"err,omitempty"`
}

// RunExit is the event run.exit, the run's last: its exit code, or the signal (without "SIG")
// that ended it; Error, why it could not start (Code 127 then).
type RunExit struct {
	Run    string  `json:"run"`
	Code   *int    `json:"code"`
	Signal *string `json:"signal,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// TermOpen is term.open: a terminal of Cols by Rows opened there, in Cwd ("" its home), running
// Line by sh, or with no Line its user's shell. Term is this side's ID for it. Agent: an agent's
// command line (nothing pages in it). Meta is kept with it and given back by term.list. What it
// writes comes as term.out events, its end as one term.exit; it outlives the connection: what it
// wrote is kept (the last of it) for term.attach.
type TermOpen struct {
	Term  string          `json:"term"`
	Line  string          `json:"line,omitempty"`
	Cwd   string          `json:"cwd,omitempty"`
	Cols  int             `json:"cols"`
	Rows  int             `json:"rows"`
	Agent bool            `json:"agent,omitempty"`
	Meta  json.RawMessage `json:"meta,omitempty"`
}

// TermIn is term.in: Data typed into terminal Term.
type TermIn struct {
	Term string `json:"term"`
	Data []byte `json:"data"`
}

// TermSize is term.resize: terminal Term is Cols by Rows now.
type TermSize struct {
	Term string `json:"term"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// TermRef is term.close: terminal Term ended (a hangup, then for good).
type TermRef struct {
	Term string `json:"term"`
}

// TermAttach is term.attach: this connection hears of terminal Term from now on, first what it
// wrote from place From that is still kept, and its end if it has ended.
type TermAttach struct {
	Term string `json:"term"`
	From int64  `json:"from"`
}

// TermOut is the event term.out: Data, what terminal Term's program wrote, as it came (bytes, cut
// anywhere); At, its place in all it wrote.
type TermOut struct {
	Term string `json:"term"`
	At   int64  `json:"at"`
	Data []byte `json:"data"`
}

// TermExit is the event term.exit, a terminal's last: its program's exit code, or the signal
// (without "SIG") that ended it; Error, why it could not start.
type TermExit struct {
	Term   string `json:"term"`
	Code   *int   `json:"code"`
	Signal string `json:"signal,omitempty"`
	Error  string `json:"error,omitempty"`
}

// TermState is a terminal there, in term.list's answer (TermList): as it was opened, where what
// is kept of its output starts (Base) and ends (End), and its end if it has ended.
type TermState struct {
	TermOpen
	Started int64     `json:"started"` // ms
	Base    int64     `json:"base"`
	End     int64     `json:"end"`
	Exit    *TermExit `json:"exit,omitempty"`
}

// TermList is term.list's answer: the terminals there, ended ones for ten minutes.
type TermList struct {
	Terms []TermState `json:"terms"`
}

// Stat is a file there.
type Stat struct {
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"` // ms
	Type  string `json:"type"`  // file, dir, link, other
	Head  string `json:"head,omitempty"`
}

// Entry is one name in a directory there.
type Entry struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Type  string `json:"type"`
}

type StatParams struct {
	Path  string   `json:"path"`
	Head  int      `json:"head,omitempty"`
	Scope []string `json:"scope,omitempty"` // with fs.stat.browser: allowed roots there
}

type PathParams struct {
	Path  string   `json:"path"`
	Scope []string `json:"scope,omitempty"` // allowed roots there (fs.list, fs.mkdir: CapWriteScope)
}

type ListReply struct {
	Entries []Entry `json:"entries"`
}

// BrowseReply is fs.list.browser's listing. If Open is false, entries only lead to open directories.
type BrowseReply struct {
	Entries []Entry `json:"entries"`
	Open    bool    `json:"open"`
}

type ReadParams struct {
	Path   string   `json:"path"`
	Offset int64    `json:"offset"`
	Length int64    `json:"length"`
	Scope  []string `json:"scope,omitempty"` // with fs.read.browser: allowed roots there
}

type ReadReply struct {
	Data []byte `json:"data"` // base64 in JSON
}

type WriteFileParams struct {
	Path    string   `json:"path"`
	Data    []byte   `json:"data"`
	SHA256  string   `json:"sha256"`
	Replace bool     `json:"replace"`
	Scope   []string `json:"scope,omitempty"` // allowed roots there (CapWriteScope)
}

// WritePartParams: fs.write.part, Data written at Offset (the part's size so far: 0 begins it
// anew) of the part Upload (an ID this side makes, 16 to 64 hex digits) of the file at Path;
// fs.write.done, the part checked against SHA256 (the whole file's) and put at Path, never over a
// file unless Replace; fs.write.drop, the part removed.
type WritePartParams struct {
	Path    string `json:"path"`
	Upload  string `json:"upload"`
	Offset  int64  `json:"offset,omitempty"`
	Data    []byte `json:"data,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Replace bool   `json:"replace,omitempty"`
	// Scope: allowed roots there (CapWriteScope).
	Scope []string `json:"scope,omitempty"`
}

// MaxRead is the most one fs.read returns.
const MaxRead = 4 << 20

// PresetsParams is agent.presets: the agent presets Agent has there.
type PresetsParams struct {
	Agent string `json:"agent"`
}

// PresetsReply answers agent.presets: the agent presets its host registers, by its order, and its
// default.
type PresetsReply struct {
	Presets []Preset `json:"presets"`
	Default string   `json:"default"`
}

// Preset is one registered preset: Plugins, its child plugin rows as YAML; Broken, why it cannot
// compose a session there, if it cannot.
type Preset struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Plugins     string `json:"plugins"`
	Broken      string `json:"broken,omitempty"`
}

// PersonasParams is agent.personas: the personas Agent's host has there.
type PersonasParams struct {
	Agent string `json:"agent"`
}

// PersonasReply answers agent.personas: the personas its host has, by its order; none: empty.
type PersonasReply struct {
	Personas []Persona `json:"personas"`
}

// Persona is one its host has: Text, the whole of it as one persona of Iridium's takes it; From,
// where it is from, as shown.
type Persona struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Text        string `json:"text"`
	From        string `json:"from,omitempty"`
}

// AttachParams is session.attach, from the executor: Content (Satori elements; a string, or one
// a language: {"zh": …, "en": …}) at Place on session Session (the agent's own id there); empty
// or null takes it away.
type AttachParams struct {
	Session string          `json:"session"`
	Place   string          `json:"place"`
	Content json.RawMessage `json:"content,omitempty"`
}

// ButtonEvent is the event session.button, to the executor: a button it attached pressed (ID, its
// own id) on session Session, by User.
type ButtonEvent struct {
	Session string     `json:"session"`
	ID      string     `json:"id"`
	User    ButtonUser `json:"user"`
}

// ButtonUser is who pressed a button.
type ButtonUser struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// GrantParams is grant, to the executor: a person on the Iridium's page asks for command lines
// (Shell) or for files under more folders (Roots, added to its own). Anything wider than it has
// is asked of the person at its terminal (docs/exec.md "放开"); By is who asked, as it is shown
// there. Shell false (not nil) turns command lines off, and that is not asked. Only (CapGrantOnly):
// Roots are all the folders it serves after, none being all of them; what is narrower is not
// asked. It answers what it has after (Grant), or CodeDenied: declined there, or no one there to
// ask.
type GrantParams struct {
	Shell *bool    `json:"shell,omitempty"`
	Files *bool    `json:"files,omitempty"`
	CU    *bool    `json:"cu,omitempty"`
	Roots []string `json:"roots,omitempty"`
	Only  bool     `json:"only,omitempty"`
	By    string   `json:"by,omitempty"`
}

// Grant answers grant: what it has now (as its hello says it).
type Grant struct {
	Shell bool     `json:"shell"`
	CU    bool     `json:"cu,omitempty"`
	Roots []string `json:"roots"`
}

// CUStreamOpen is cu.stream.open: subscribe to dirty-tile live screen preview Stream for WindowID/DisplayID.
type CUStreamOpen struct {
	Stream    string `json:"stream"`
	WindowID  uint32 `json:"windowId,omitempty"`
	DisplayID uint32 `json:"displayId,omitempty"`
	Tier      string `json:"tier,omitempty"`
	Video     string `json:"video,omitempty"`
	// By: who looks (api.CURun.By).
	By *api.CUBy `json:"by,omitempty"`
}

// CUStreamClose is cu.stream.close: end live preview Stream.
type CUStreamClose struct {
	Stream string `json:"stream"`
}

// EventCUFrame is the event cu.frame from the executor: one binary preview packet for Stream.
const EventCUFrame = "cu.frame"

// CUFrameEvent carries one encoded packet (cuhost.EncodePacket) for Stream.
type CUFrameEvent struct {
	Stream string `json:"stream"`
	Wire   []byte `json:"wire"`
}

// EventCUStreamAck is the event cu.stream.ack to the executor: cumulative delivered video frame seq.
const EventCUStreamAck = "cu.stream.ack"

// CUStreamAck tells the executor the latest delivered video frame sequence number (0 = base RTT ack).
type CUStreamAck struct {
	Stream string `json:"stream"`
	Seq    int64  `json:"seq"`
}

// EventDenied is the event denied, to the executor: the Iridium turned down something that needs
// what it was not given (DeniedEvent), so it tells the person at its terminal.
const EventDenied = "denied"

// DeniedEvent: What is "shell" (a command line, command lines being off there); By, who asked.
type DeniedEvent struct {
	What string `json:"what"`
	By   string `json:"by,omitempty"`
}

// EventIdle is the event holds.idle, to an executor that says CapIdle: the holds whose agents
// idle between turns as the Iridium sees them (IdleEvent), sent as it connects and whenever that
// changes. Ending one loses nothing (the Iridium starts it again, resumed, at the next message),
// so an update's restart there need not wait for them (docs/exec.md "连上后跟上版本").
const EventIdle = "holds.idle"

// IdleEvent: Holds, all the holds idle now, each said again every time (none: none idle). Any
// other is at work: in a turn, an ask open, a task of its own running, starting, or not known.
type IdleEvent struct {
	Holds []string `json:"holds"`
}

// CommitParams is fs.commit. A separate method makes an older executor
// reject a conditional write instead of treating it as an unconditional one.
type CommitParams struct {
	Path  string   `json:"path"`
	Base  string   `json:"base"`
	Data  []byte   `json:"data"`
	Scope []string `json:"scope,omitempty"`
}
