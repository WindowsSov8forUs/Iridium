package api

// Usage is GET /v1/internal/usage (ir usage): the tokens used in the last days, today the last, one row
// per local day, terminal, agent and model that used any. A terminal that does not manage sees
// only its own.
type Usage struct {
	Days []string `json:"days"` // "2006-01-02", oldest first, today last; by hour "2006-01-02T15"
	// Rows: by day (Days' keys); by=weekhour, by weekday and hour, "1T14" (Monday 14:00; 7 Sunday);
	// by=channel, by the channel the turns were for (its ID; "" not known, the turns before
	// 2026-12-04), named in Channels.
	Rows []UsageRow `json:"rows"`
	// Terminals: who the rows' are (apps, logins, the host) still there, by ID, to name them (a
	// removed one is not). Until S2 adds the login to usage, a row is by one ID.
	Terminals map[string]UsageWho `json:"terminals"`
	// Channels: by=channel, the rows' channels' names (title, else nick), by ID; one deleted is not there.
	Channels map[string]string `json:"channels,omitempty"`
	// Missing: scope=used, the Iridiums linked here whose part is not in it (not connected, or
	// not answering in time), by their IDs, named in Terminals.
	Missing []string `json:"missing,omitempty"`
}

// UsageRow is one day's use by one terminal of one agent's model. Turns counts each turn once per
// model it used.
type UsageRow struct {
	Day      string `json:"day"`
	Terminal string `json:"terminal"` // its ID; "" when who began the turns is not known
	// Via: the app the turns came by, where not Iridium's own (kumo, 2026-12-03): a computer whose
	// own TOKEN spoke as its owner (Terminal that login), an app whose login spoke (Terminal
	// "<app>/<login>"); another Iridium linked whose caller there is known (Terminal
	// "<app>/<caller>", docs/link.md "用量"); "" for this node's logins and the host. Named in
	// Terminals too.
	Via string `json:"via,omitempty"`
	// Node: the computer the turns ran at, an executor's ID (kumo, 2026-12-04); "" this one.
	// Named in Terminals too.
	Node       string `json:"machine,omitempty"`
	Agent      Agent  `json:"agent"`
	Model      string `json:"model"`
	Turns      int    `json:"turns"`
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  int64  `json:"cacheRead"`
	CacheWrite int64  `json:"cacheWrite"`
	// CostUSD: what the agent said the turns cost (Claude's); a turn it gave none (or 0) priced at
	// its model's maker's list price (models.dev); 0 when neither is known.
	CostUSD float64 `json:"costUsd,omitempty"`
	// CLI: a CLI agent run in a web terminal, counted from its transcript to whoever gave it its
	// prompt (CLI 补发统计, docs/term.md "底下"); false, turns through Iridium.
	CLI bool `json:"cli,omitempty"`
}

// UsageWho names who began turns in Usage: an app, a login (a person, or another app's: App its
// app), or the host.
type UsageWho struct {
	Name   string `json:"name"`
	App    string `json:"app"` // the app's ID; this node's (Me.Node) for its people; SystemID for Iridium's own
	Avatar string `json:"avatar,omitempty"`
	// Type: an app's type (App.Type): "iridium" another Iridium linked here, its face Iridium's
	// mark where it gave none.
	Type string `json:"type,omitempty"`
}

// QuotaRefresh is POST /v1/internal/quota/refresh: read agent Agent's quota now, for one looking
// at it; the answer is Quota.
type QuotaRefresh struct {
	Agent Agent `json:"agent"`
}

// UsageMove is POST /v1/internal/usage/reassign: the usage counted to one of From (an app's or a
// login's ID as the rows have it: "local" the host, "" no source known, "Iridium" what Iridium
// itself wrote before 2026-11-26, one since removed) is counted to To from now on (an ID or a
// name, as GET internal/usage's app). Opener: a row whose session a login opened goes to that
// login rather than to To. A person who manages, never an agent's ir: it is not undone.
type UsageMove struct {
	From   []string `json:"from"`
	To     string   `json:"to"`
	Opener bool     `json:"opener,omitempty"`
}

// UsageMoved is its answer: how many rows were moved.
type UsageMoved struct {
	Moved int64 `json:"moved"`
}

// Home is GET /v1/internal/home: the home page's numbers, for every caller (kumo, 2026-12-07:
// a guest sees them too). Sums, and the logins online by name and face; no path, no
// session.
type Home struct {
	Days  []HomeDay    `json:"days"`  // the last 7 days, oldest first, today last
	Quota []HomeWindow `json:"quota"` // the quota windows read, the agents' accounts newest read first
	// Computers: this Iridium and the computers paired; online, those connected (this one always).
	Computers       int    `json:"computers"`
	ComputersOnline int    `json:"computersOnline"`
	LoginsOnline    int    `json:"loginsOnline"` // the logins with a page open
	Version         string `json:"version"`      // this Iridium's
	// Online: those logins, the most lately seen first, at most HomeOnlineMax: who they are and
	// their faces alone (kumo, 2026-12-08: the home page's line walked by the people online).
	Online []HomeLogin `json:"online"`
}

// HomeOnlineMax is how many of the logins online the home summary names.
const HomeOnlineMax = 8

// HomeLogin is a login online as the home page shows it: "<app>/<login>", its name, its face
// (its address with its version; "" none).
type HomeLogin struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
}

// HomeDay is a day's tokens, everyone's: input, output and cache read and written.
type HomeDay struct {
	Day    string `json:"day"` // "2006-01-02"
	Tokens int64  `json:"tokens"`
}

// HomeWindow shows how much of a quota window is used, by agent, provider, span and model.
type HomeWindow struct {
	Agent    Agent   `json:"agent"`
	Provider string  `json:"provider,omitempty"`
	Node     string  `json:"node,omitempty"`
	Group    string  `json:"group"`
	Model    string  `json:"model,omitempty"`
	Percent  float64 `json:"percent"`
}
