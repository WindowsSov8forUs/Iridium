package api

// ServerLink is a Link from this Iridium out to another one, B (docs/link.md), as listed (GET
// /v1/internal/serverlinks, and Apps.Links): never its TOKEN.
type ServerLink struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Offered []ServerLinkOffer `json:"offered"`
	// App: B as an app here (its logins: who spoke there); "" none yet.
	App string `json:"app,omitempty"`
	// Connected: its event stream to B is up now; Error: why the last try failed.
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
	// Pairing: it has no TOKEN yet: "asking" (B not asked yet), "pending" (a person at B is to
	// allow it: Code is what both sides show), "denied", "expired", "refused" (Error says why).
	Pairing string             `json:"pairing,omitempty"`
	Code    string             `json:"code,omitempty"`
	Mirrors []ServerLinkMirror `json:"mirrors,omitempty"`
}

// ServerLinkOffer is an agent offered to B: a login of this Iridium's app there (Login: its ID
// there), answered here by a kept role (Role: its ID or name) or else a kind of agent, working
// in Cwd ("" the channel's own folder). State, how the login stands at B: "ok" approved,
// "pending" waiting for a person there, "" not asked yet, else why it failed.
type ServerLinkOffer struct {
	Login string `json:"login"`
	Role  string `json:"role,omitempty"`
	Agent Agent  `json:"agent,omitempty"`
	Cwd   string `json:"cwd,omitempty"`
	State string `json:"state,omitempty"`
}

// ServerLinkMirror is B's channel Channel as login Login hears it, kept here as channel Here.
type ServerLinkMirror struct {
	Channel string `json:"channel"`
	Login   string `json:"login"`
	Here    string `json:"here"`
}

// NewServerLink is POST /v1/internal/serverlinks: B's address (URL) and what is offered there.
// Token, the TOKEN of an app made at B by hand; none, it pairs at B: a person there allows it by
// the code both sides show, named As there ("" this Iridium's own name).
type NewServerLink struct {
	Name    string            `json:"name,omitempty"`
	URL     string            `json:"url"`
	Token   string            `json:"token,omitempty"`
	As      string            `json:"as,omitempty"`
	Offered []ServerLinkOffer `json:"offered"`
}
