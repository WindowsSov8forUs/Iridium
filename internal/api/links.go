package api

// ServerLink is a Link from this Iridium out to another one, B (docs/link.md), as listed (GET
// /v1/internal/serverlinks, and Apps.Links): never its TOKEN.
type ServerLink struct {
	Confirm    string            `json:"confirm,omitempty"`
	On         bool              `json:"on"`
	All        bool              `json:"all,omitempty"`
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	URL        string            `json:"url"`
	Offered    []ServerLinkOffer `json:"offered"`
	// App: B as an app here (its logins: who spoke there); "" none yet.
	App string `json:"app,omitempty"`
	// Connected: its event stream to B is up now; Error: why the last try failed.
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
	// Pairing: it has no TOKEN yet: "asking" (B not asked yet), "pending" (a person at B is to
	// allow it: Code is what both sides show), "denied", "expired", "refused" (Error says why).
	Pairing string `json:"pairing,omitempty"`
	Code    string `json:"code,omitempty"`
	// Refusal: B's code for a pairing it refused ("name_taken": As is another's there).
	Refusal string `json:"refusal,omitempty"`
	// As: this Iridium's name at B, what it pairs by.
	As string `json:"as,omitempty"`
	// Taken: B is no app here yet, Name being another app's here (one a link removed left, say):
	// never taken over; that app renamed or removed, B is made at the next dial.
	Taken bool `json:"taken,omitempty"`
	// Groups: the folder groups shared with B (docs/link.md "共享"): B lists the channels in
	// them and reads them, read only; none at first.
	Groups []int64 `json:"groups"`
}

// ServerLinkOffer is an agent offered to B: a login of this Iridium's app there (Login: its ID
// there), answered here by a kind of agent (never a role: kumo, 2026-12-06), working
// in Cwd ("" the channel's own folder). State, how the login stands at B: "ok" approved,
// "pending" waiting for a person there, "" not asked yet, else why it failed.
type ServerLinkOffer struct {
	Login string `json:"login"`
	Agent Agent  `json:"agent,omitempty"`
	Cwd   string `json:"cwd,omitempty"`
	State string `json:"state,omitempty"`
}

// NewServerLink is POST /v1/internal/serverlinks: B's address (URL) and what is offered there.
// Token, the TOKEN of an app made at B by hand; none, it pairs at B: a person there allows it by
// the code both sides show, named As there ("" this Iridium's own name).
type NewServerLink struct {
	V       int               `json:"v,omitempty"`
	Back    *LinkScope        `json:"back,omitempty"`
	All     bool              `json:"all,omitempty"`
	Name    string            `json:"name,omitempty"`
	URL     string            `json:"url"`
	Token   string            `json:"token,omitempty"`
	As      string            `json:"as,omitempty"`
	Offered []ServerLinkOffer `json:"offered"`
	// Groups: the folder groups shared with B (ServerLink.Groups).
	Groups []int64 `json:"groups,omitempty"`
}

// ServerLinkPatch is PATCH /v1/internal/serverlinks/{id}: what is changed of a link (absent:
// as it is).
type ServerLinkPatch struct {
	Offered *[]ServerLinkOffer `json:"offered,omitempty"`
	On      *bool              `json:"on,omitempty"`
	All     *bool              `json:"all,omitempty"`
	Groups  *[]int64           `json:"groups,omitempty"`
}

type LinkAccess struct {
	Offered []string        `json:"offered"`
	Folders []LinkGroup     `json:"folders,omitempty"`
	On      bool            `json:"on"`
	All     bool            `json:"all"`
	Groups  []int64         `json:"groups"`
	Users   []MachineMember `json:"users"`
}

type LinkScope struct {
	All     bool              `json:"all,omitempty"`
	Groups  []int64           `json:"groups,omitempty"`
	Offered []ServerLinkOffer `json:"offered,omitempty"`
}
type ConfirmLink struct {
	Later bool       `json:"later,omitempty"`
	Code  string     `json:"code"`
	Back  *LinkScope `json:"back,omitempty"`
}
type LinkGroup struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type LinkConfirmation struct {
	Login  string      `json:"login"`
	Groups []LinkGroup `json:"groups,omitempty"`
	Agents []Agent     `json:"agents,omitempty"`
	Name   string      `json:"name"`
	By     PairLogin   `json:"by"`
	Back   *LinkScope  `json:"back,omitempty"`
	Admin  bool        `json:"admin"`
}
