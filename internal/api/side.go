package api

// Side is the carried state "side" and GET /v1/internal/side: the caller's 收件箱 and 收藏 as rows
// (docs/workspaces.md "底部"), worked out here so that the desktop app shows another Iridium's
// beside this one's without that Iridium's page (docs/app.md "跨服"). The page draws this
// Iridium's own from it too: one way of telling them.
type Side struct {
	// Needs: the rows waiting on the caller (an ask of its agent, or of one at work for it), and
	// Asks: the asks of no row (an app pairing, a secret), counted.
	Needs []SideRow `json:"needs"`
	Asks  int       `json:"asks,omitempty"`
	// Done: the rows whose unread answers the caller (the last a person said there is its own),
	// at rest; Running: those at work. Newest first, each.
	Done    []SideRow `json:"done"`
	Running []SideRow `json:"running"`
	// Favs: the caller's favorites, in its order.
	Favs []SideRow `json:"favs"`
}

// SideRow is a row of Side as a sidebar draws it.
type SideRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Untitled bool   `json:"untitled,omitempty"`
	Agent    Agent  `json:"agent"`
	// Lamp: the row's lamp (its agents' at work for it, and those it started).
	Lamp Status `json:"lamp"`
	// Unread: the words since the caller's place not its own; Quiet: 免打扰 as a page takes it
	// by default (opened by another app or login); At: a message unread names the caller ("me")
	// or everyone ("all").
	Unread int64  `json:"unread,omitempty"`
	Quiet  bool   `json:"quiet,omitempty"`
	At     string `json:"at,omitempty"`
	// Asked: in 需要你 for an ask of its or an agent of its waiting on you (its lamp amber), not
	// only as a message unread names the caller (At "me").
	Asked bool `json:"asked,omitempty"`
	// Mine: this Needs row is for a turn the caller started or an unread direct mention.
	// Other visible requests stay in the inbox without keeping a folded group open.
	Mine bool `json:"mine,omitempty"`
	// Last: the last thing said, as the list has it.
	Last      *LastSaid `json:"last,omitempty"`
	UpdatedAt int64     `json:"updatedAt"`
	Color     Color     `json:"color,omitempty"`
	// Face: where its face is had, its version in it ("" none: its agent's mark); Faces: with
	// none, its first two agents' (a channel of several).
	Face  string   `json:"face,omitempty"`
	Faces []string `json:"faces,omitempty"`
	// Agents: with Faces, each one's agent, its mark where it has no face. A channel of one agent
	// has that one's as Agent (a channel's own is none: the people mark).
	Agents []Agent `json:"agents,omitempty"`
	// Where: the workspace it is listed in, and its group: "ir", "BenchMark/Ds_1017"; "" none.
	Where string `json:"where,omitempty"`
}
