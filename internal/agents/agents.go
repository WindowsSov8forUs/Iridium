// Package agents is the registry of the agents Iridium hosts, one row each (Rhodium src/agents.ts):
// its driver, its approval modes, what it can report, and where its transcripts are. What
// differs by agent outside its driver is read from here.
package agents

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agent/agy"
	"github.com/kumoSleeping/iridium/internal/agent/claude"
	"github.com/kumoSleeping/iridium/internal/agent/codex"
	"github.com/kumoSleeping/iridium/internal/agent/dsh"
	"github.com/kumoSleeping/iridium/internal/agent/pi"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// MaxLine is the longest output line a driver reads; out.log keeps longer ones whole.
const MaxLine = 64 << 20

// Where says where to look for a session's transcript.
type Where struct {
	ID         string   // the agent's own id for the session
	Cwd        string   // where it was started
	Env        []string // the environment agents start from (CODEX_HOME, PI_CODING_AGENT_SESSION_DIR...)
	ClaudeHome string   // Claude's directory
	// Record is where the record Iridium keeps itself of the session is (OwnRecord), whether or
	// not it is there yet.
	Record string
}

// Info is one agent's row.
type Info struct {
	Agent api.Agent
	Name  string
	// Modes are its approval modes, as SetMode and SpawnOptions.Mode take them; DefaultMode is
	// the one an empty mode means: for every agent the one that approves by itself (Claude auto,
	// Codex auto, pi auto without the approval extension).
	Modes       []string
	DefaultMode string
	// ModeSwitch: when a mode set on a running agent takes effect: "now", "next turn", or
	// "restart" (SetMode fails; the agent takes it at its next start).
	ModeSwitch string
	// Efforts are the thinking efforts SetEffort and SpawnOptions.Effort take (a model may take
	// fewer; the driver says so).
	Efforts []string
	// ContextBreakdown: Context gives categories, not only a total. Quota: Quota gives quota
	// windows (an account's limits).
	ContextBreakdown bool
	Quota            bool
	// Ultracode: its sessions can turn ultracode on (Claude; the driver is an agent.Ultracoder).
	Ultracode bool
	// ModelEfforts: its efforts are each model's (dsh: as its catalog says; pi: as each model
	// takes them); Efforts, if any, all it has.
	ModelEfforts bool
	// Presets: it takes an agent preset (SpawnOptions.Preset), at launch only (dsh's tools and
	// prompt); which, those it registers where it runs (session.Manager.Presets).
	Presets bool
	// OwnID: the agent makes the session's id itself (Codex's thread) and reports it with
	// Started; the session keeps it as the agent's id, beside its own.
	OwnID bool
	// OwnRecord: the agent keeps no transcript Iridium can read (agy), so Iridium keeps one itself
	// (transcript.Own) from its driver's agent.Record events; Find gives it once it is there.
	OwnRecord bool
	// ModelNamed: its models' names say whose they are (agy's Gemini, Claude, GPT-OSS), so a
	// session goes by its model's name alone, not after the agent's (satori.SessionName).
	ModelNamed bool
	New        func(emit func(agent.Event), logf func(string, ...any)) agent.Driver
	// Find is the transcript of the session, "" if there is none yet.
	Find   func(w Where) (string, error)
	Format transcript.Format
	// HomeDir is its directory in the user's home (".claude"), HomeVars the variables that move it
	// elsewhere: what holds its logins and keys, never served nor offered (Homes).
	HomeDir  string
	HomeVars []string
	// SessionEnv are the variables it sets in the processes it starts, naming its session
	// (SessionVars).
	SessionEnv []string
}

var all = []Info{
	{
		Agent: api.AgentClaude, Name: "Claude",
		// claude --help (2.1.318); "default" is still taken as manual's old name. New sessions
		// start in auto (the user's choice, 2026-11-05): Claude decides what to ask.
		Modes:       []string{"manual", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"},
		DefaultMode: "auto", ModeSwitch: "now", ContextBreakdown: true, Quota: true, Ultracode: true,
		Efforts: []string{"low", "medium", "high", "xhigh", "max"},
		New: func(emit func(agent.Event), logf func(string, ...any)) agent.Driver {
			return claude.New(claude.Options{Emit: emit, Logf: logf})
		},
		Find:    func(w Where) (string, error) { return transcript.Find(w.ClaudeHome, w.ID) },
		Format:  transcript.Claude,
		HomeDir: ".claude", HomeVars: []string{"CLAUDE_CONFIG_DIR"}, SessionEnv: []string{"CLAUDE_CODE_SESSION_ID"},
	},
	{
		Agent: api.AgentCodex, Name: "Codex",
		Modes: codex.Modes, DefaultMode: codex.DefaultMode, ModeSwitch: "next turn", Quota: true, OwnID: true,
		Efforts: []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra"},
		New: func(emit func(agent.Event), logf func(string, ...any)) agent.Driver {
			return codex.New(codex.Options{Emit: emit, Logf: logf})
		},
		Find: func(w Where) (string, error) {
			if w.ID == "" {
				return "", nil
			}
			return transcript.FindCodex(transcript.CodexHome(w.Env), w.ID)
		},
		Format:  transcript.Codex,
		HomeDir: ".codex", HomeVars: []string{"CODEX_HOME"}, SessionEnv: []string{"CODEX_THREAD_ID", "CODEX_SESSION_ID"},
	},
	{
		Agent: api.AgentPi, Name: "pi",
		Modes: pi.Modes, DefaultMode: pi.DefaultMode, ModeSwitch: "restart", Efforts: pi.Levels, ModelEfforts: true,
		New: func(emit func(agent.Event), logf func(string, ...any)) agent.Driver {
			return pi.New(pi.Options{Emit: emit, Logf: logf})
		},
		Find:    func(w Where) (string, error) { return transcript.FindPi(transcript.PiSessions(w.Env, w.Cwd), w.ID) },
		Format:  transcript.Pi,
		HomeDir: ".pi", HomeVars: []string{"PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR"}, SessionEnv: []string{"PI_SESSION_ID"},
	},
	{
		// dsh --profile sdk (0.2.2-rc.1): mode at once (/permission, /plan); model, effort and
		// preset only at launch (the driver says agent.ErrRestart, the host restarts it).
		Agent: api.AgentDsh, Name: "DeepSeek Harness",
		Modes: dsh.Modes, DefaultMode: dsh.DefaultMode, ModeSwitch: "now", ModelEfforts: true,
		Presets: true,
		New: func(emit func(agent.Event), logf func(string, ...any)) agent.Driver {
			return dsh.New(dsh.Options{Emit: emit, Logf: logf})
		},
		Find:    func(w Where) (string, error) { return transcript.FindDsh(transcript.DshHome(w.Env), w.ID) },
		Format:  transcript.Dsh,
		HomeDir: ".dsh", HomeVars: []string{"DSH_HOME"}, SessionEnv: []string{"DSH_IRIDIUM_SESSION", "DSH_SESSION_ID"},
	},
	{
		// agy acp (1.5.9): the Agent Client Protocol; model, level and mode at once
		// (session/set_config_option). Its store is SQLite of protobufs: Iridium keeps the record.
		Agent: api.AgentAgy, Name: "Antigravity",
		Modes: agy.Modes, DefaultMode: agy.DefaultMode, ModeSwitch: "now", Efforts: agy.Efforts, ModelEfforts: true,
		Quota: true, OwnID: true, OwnRecord: true, ModelNamed: true,
		New: func(emit func(agent.Event), logf func(string, ...any)) agent.Driver {
			return agy.New(agy.Options{Emit: emit, Logf: logf})
		},
		Find: func(w Where) (string, error) {
			if w.Record == "" {
				return "", nil
			}
			if _, err := os.Stat(w.Record); err != nil {
				return "", nil
			}
			return w.Record, nil
		},
		Format:  transcript.Own,
		HomeDir: ".gemini", SessionEnv: []string{"ANTIGRAVITY_CONVERSATION_ID"},
	},
}

// Get is agent a's row.
func Get(a api.Agent) (Info, bool) {
	i := slices.IndexFunc(all, func(x Info) bool { return x.Agent == a })
	if i < 0 {
		return Info{}, false
	}
	return all[i], true
}

// Homes are the agents' own directories (Info.HomeDir under home, and where getenv says their
// HomeVars move them): never served nor offered, they hold logins and keys.
func Homes(home string, getenv func(string) string) []string {
	var out []string
	for _, i := range all {
		if home != "" && i.HomeDir != "" {
			out = append(out, filepath.Join(home, i.HomeDir))
		}
		for _, v := range i.HomeVars {
			if p := getenv(v); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// SessionVars are the variables naming the session a process was started from, in the order
// they are believed (docs/api.md): Iridium's own first (it sets it for every agent it hosts),
// then each agent's (Info.SessionEnv), in sessionVarOrder.
func SessionVars() []string {
	out := []string{"IRIDIUM_SESSION"}
	for _, a := range sessionVarOrder {
		if i, ok := Get(a); ok {
			out = append(out, i.SessionEnv...)
		}
	}
	return out
}

// ForwardEnv returns the Iridium URL and per-session token (irs_…) for `ir` forwarding via
// POST /v1/internal/cli: IRIDIUM_URL/IRIDIUM_TOKEN first, then host-scoped pairs injected by
// in-process agent shells (such as DSH_IRIDIUM_URL/DSH_IRIDIUM_TOKEN).
func ForwardEnv(getenv func(string) string) (url, token string) {
	pairs := [][2]string{
		{"IRIDIUM_URL", "IRIDIUM_TOKEN"},
		{"DSH_IRIDIUM_URL", "DSH_IRIDIUM_TOKEN"},
	}
	for _, p := range pairs {
		u, tok := getenv(p[0]), getenv(p[1])
		if u != "" && strings.HasPrefix(tok, "irs_") {
			return u, tok
		}
	}
	return "", ""
}

// sessionVarOrder is the order agents' session variables are believed in: dsh's before pi's (a
// shell of dsh's model inside pi's names the nearer one).
var sessionVarOrder = []api.Agent{api.AgentClaude, api.AgentCodex, api.AgentDsh, api.AgentPi, api.AgentAgy}

// All is every agent's row, Claude first.
func All() []Info { return slices.Clone(all) }

// Describe is the rows as the API gives them.
func Describe() []api.AgentInfo {
	out := make([]api.AgentInfo, 0, len(all))
	for _, i := range all {
		out = append(out, api.AgentInfo{Agent: i.Agent, Name: i.Name, Modes: slices.Clone(i.Modes), DefaultMode: i.DefaultMode, ModeSwitch: i.ModeSwitch, ContextBreakdown: i.ContextBreakdown, Quota: i.Quota, Ultracode: i.Ultracode, Presets: i.Presets})
	}
	return out
}

// NewDriver is agent a's driver; Claude's for one not registered.
func NewDriver(a api.Agent, emit func(agent.Event), logf func(string, ...any)) agent.Driver {
	if logf == nil {
		logf = log.Printf
	}
	i, ok := Get(a)
	if !ok {
		i, _ = Get(api.AgentClaude)
	}
	return i.New(emit, logf)
}
