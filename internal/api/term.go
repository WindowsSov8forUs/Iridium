package api

// Term is a terminal at a computer (docs/term.md): a program in a pseudo-terminal there, a
// person's shell or the command line of an ir sh.
type Term struct {
	ID       string `json:"id"`
	Computer string `json:"computer"`          // the computer's ID; HostID for Iridium's own
	At       string `json:"at,omitempty"`      // in the list: the computer's name as ir sh takes it; "host" for Iridium's own
	Line     string `json:"line,omitempty"`    // the command line it runs; "": a shell
	Cwd      string `json:"cwd,omitempty"`     // the folder it was opened in; "": the home there
	By       string `json:"by,omitempty"`      // who opened it
	Session  string `json:"session,omitempty"` // the agent's session that opened it; "": a person did
	Channel  string `json:"channel,omitempty"` // the channel it was opened from (a person's, from its menu) or its agent was working for
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
	Started  int64  `json:"started"`         // ms
	Ended    int64  `json:"ended,omitempty"` // ms; 0 while it runs
	Exit     *int   `json:"exit,omitempty"`
	Signal   string `json:"signal,omitempty"` // the signal that ended it, without "SIG"
}

// NewTerm is POST /v1/internal/terms: a person's terminal opened at Computer ("" or HostID:
// Iridium's own), a shell there, in Cwd ("" the home), of Cols by Rows (0: 80 by 24). Channel: the
// channel it is opened from (one the caller sees), whose agents are told of it while it runs.
type NewTerm struct {
	Computer string `json:"computer,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	Channel  string `json:"channel,omitempty"`
	Cols     int    `json:"cols,omitempty"`
	Rows     int    `json:"rows,omitempty"`
}

// TermRun is POST /v1/internal/terms/run, ir sh <computer> -- <line>: Line run in a terminal of
// its own at Computer (its ID or name; "host": Iridium's own), in Cwd ("" the home there). The
// answer (TermScreen) comes when it has ended, or when it has gone quiet (a prompt: 5 s; nothing
// written: 30 s), or after Wait seconds (0: 100): it runs on then, read and typed to by its ID.
// Shell, with no Line: a shell there (ir sh <computer>), left running as it waits to be typed to.
type TermRun struct {
	Computer string `json:"computer"`
	Line     string `json:"line,omitempty"`
	Shell    bool   `json:"shell,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	Wait     int    `json:"wait,omitempty"`
}

// TermType is POST /v1/internal/terms/{id}/input, ir sh <terminal> -- <text>: Text typed into the
// terminal, then Enter (not with Raw), then Keys (enter, tab, esc, up, ctrl-c…). It is done only
// if the caller has read the terminal as it is now (TermScreen.Refused if not). Wait as TermRun's.
type TermType struct {
	Text string   `json:"text,omitempty"`
	Raw  bool     `json:"raw,omitempty"`
	Keys []string `json:"keys,omitempty"`
	Wait int      `json:"wait,omitempty"`
}

// TermScreen is a terminal as an agent reads it: Text, what a person would see on it (what
// scrolled off too; after the first reading, the last screen of it unless all is asked for);
// Running, with the Term to read and type to; or how it ended (Exit, Signal, Error). Refused:
// what was to be typed was not, the terminal having changed since the caller read it (somebody
// typed, or its program wrote): Text is how it is now, to be read before typing again. Open: how
// many terminals the agent's session that reads it opened and still run (this one counted while
// Running).
type TermScreen struct {
	Term    string `json:"term,omitempty"`
	Text    string `json:"text"`
	Running bool   `json:"running,omitempty"`
	Open    int    `json:"open,omitempty"`
	Exit    *int   `json:"exit,omitempty"`
	Signal  string `json:"signal,omitempty"`
	Error   string `json:"error,omitempty"`
	Refused bool   `json:"refused,omitempty"`
}
