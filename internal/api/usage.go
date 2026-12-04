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
}

// UsageRow is one day's use by one terminal of one agent's model. Turns counts each turn once per
// model it used.
type UsageRow struct {
	Day        string `json:"day"`
	Terminal   string `json:"terminal"` // its ID; "" when who began the turns is not known
	// Via: the app the turns came by, where not Iridium's own (kumo, 2026-12-03): a computer whose
	// own TOKEN spoke as its owner (Terminal that login), an app whose login spoke (Terminal
	// "<app>/<login>"); "" for ir_web's logins and the host. Named in Terminals too.
	Via        string `json:"via,omitempty"`
	// Machine: the computer the turns ran at, an executor's ID (kumo, 2026-12-04); "" this one.
	// Named in Terminals too.
	Machine    string `json:"machine,omitempty"`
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
}

// UsageWho names who began turns in Usage: an app, a login (of ir_web, or another app's: App its
// app), or the host.
type UsageWho struct {
	Name   string `json:"name"`
	App    string `json:"app"` // the app's ID; WebApp for a login of ir_web; HostID for the host
	Avatar string `json:"avatar,omitempty"`
	Host   bool   `json:"host,omitempty"`
	Named  bool   `json:"named,omitempty"` // the host with a name and face of its own (Me.Named)
}

// QuotaRefresh is POST /v1/internal/quota/refresh: read agent Agent's quota at Machine (an
// executor's ID or name; "": this computer) now, for one looking at it; the answer is Quota.
type QuotaRefresh struct {
	Agent   Agent  `json:"agent"`
	Machine string `json:"machine,omitempty"`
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
