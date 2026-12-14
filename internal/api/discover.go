package api

// Workspace is a guild, optionally bound to a folder. A session's Workspace 0 means ungrouped.
type Workspace struct {
	Avatar string `json:"avatar,omitempty"`
	Color  Color  `json:"color,omitempty"`
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	// Path: its folder as stored: a path here, "<computer's app ID>:<path with />" at a computer.
	Path string `json:"path"`
	// Computer, ComputerName: of a group at another computer joined here, that computer's app ID
	// and its name now ("" if it has none known); Folder, its folder there, without the prefix
	// ('/'-separated, as Path). The page writes it "<ComputerName>:<Folder>".
	Computer     string `json:"computer,omitempty"`
	ComputerName string `json:"computerName,omitempty"`
	Folder       string `json:"folder,omitempty"`
	// Only: it holds only the sessions right in its folder (/, a home, a drive's root at another
	// machine, one split before splitting went, 2026-12-01: kept so), none in a folder under it.
	Only bool `json:"only,omitempty"`
	// Scratch: the group of a computer's scratch folder (ScratchDir in its home), where agents
	// started with no folder chosen work; the page names it 临时 and puts it last, folded
	// (kumo, 2026-12-03).
	Scratch bool `json:"scratch,omitempty"`
	// Node: a group another Iridium shares (Satori's guild "<node>/<id>", docs/link.md "重新设计"):
	// that node's app ID here.
	Node string `json:"node,omitempty"`
	// Offline: where the group is is not connected now: its node (as last known), or its computer
	// (Computer). The page greys the group and makes nothing new in it.
	Offline bool `json:"offline,omitempty"`
	// Gone: its folder is not on disk (its computer connected): the group stays, its channels are
	// archived one by one (Session.Gone).
	Gone bool `json:"gone,omitempty"`
}

// ScratchDir is the scratch folder's name in a computer's home: ~/Iridium, %USERPROFILE%\Iridium.
const ScratchDir = "Iridium"

// Guilds is the carried state "guilds": the folder groups in the order they were dragged to (those
// never dragged after them, newest last), those with no session shown too; and the folders marked
// by hand.
type Guilds struct {
	Guilds  []Workspace  `json:"guilds"`
	Folders []FolderMark `json:"folders"`
	Order   []string     `json:"order,omitempty"`
}

// NodeRows is the carried state "noderows": the folder groups and channels that linked Iridiums
// share with this viewer, filtered to what the viewer may see.
type NodeRows struct {
	Guilds   []Workspace `json:"guilds"`
	Channels []Session   `json:"channels"`
}

// FolderMark is what was put on a folder by hand, by its path as grouped (Session's cwd, or
// "<machine>:<cwd>"): its colour tag; pinned first in its group; Order, the key it was dragged to
// among those in its group (as Session.Order), else it goes by its latest session's activity.
// Satori's channel.list gives each folder sessions are in as a category channel (folder:<path>)
// with its mark in _data.
type FolderMark struct {
	Path   string  `json:"path"`
	Color  Color   `json:"color,omitempty"`
	Pinned bool    `json:"pinned,omitempty"`
	Order  float64 `json:"order,omitempty"`
}

// FolderPatch marks a folder (Satori's channel.update of its category, _data); a field left out
// stays. Color "" takes the tag off (a folder here only: an absolute path); Order 0 the key.
type FolderPatch struct {
	Color  *Color   `json:"color,omitempty"`
	Pinned *bool    `json:"pinned,omitempty"`
	Order  *float64 `json:"order,omitempty"`
}

// NewGuild needs a name or a folder. A folder supplies its name when Name is omitted.
type NewGuild struct {
	Path  string `json:"path,omitempty"`
	Name  string `json:"name,omitempty"`
	Color Color  `json:"color,omitempty"`
}

// GuildPatch changes a folder group (PATCH /v1/internal/guilds/{id}); a field left out stays.
// Position: its place among the groups, 0 first (as the carried "guilds" lists them).
type GuildPatch struct {
	// Path binds a folder. An empty path unbinds it without moving any channels.
	Path     *string `json:"path,omitempty"`
	Name     *string `json:"name,omitempty"`
	Color    *Color  `json:"color,omitempty"`
	Position *int    `json:"position,omitempty"`
}

// GuildOrder sets the sidebar's folder group order by key (local "w<id>" and linked "w<node>/<id>").
type GuildOrder struct {
	Keys []string `json:"keys"`
}

// SessionPatch changes what lies over a session; a field left out stays. Name "" takes the name
// off. Workspace moves it (0: none), and it is never moved by discovery again. Color "" takes the
// colour tag off. ByAgent: Name is the session's agent's (ir rename from a session), which does
// not replace a name the user gave (409) and is cleaned as a title line is. Order: the key it was
// dragged to among those beside it (Session.Order); 0 takes it off. Archived archives (or brings
// back) the sessions hung under it too, all the way down. Detach takes it out from under its
// launcher: it goes in its own folder's group, put there by hand, so it is Own from now on.
type SessionPatch struct {
	Cwd     *string `json:"cwd,omitempty"`
	Name    *string `json:"name,omitempty"`
	ByAgent bool    `json:"byAgent,omitempty"`
	// By: who asks it (agent:<session>, or a person's ID), set by the server, never read from a
	// request: a channel keeps who named it.
	By        string   `json:"-"`
	Pinned    *bool    `json:"pinned,omitempty"`
	Archived  *bool    `json:"archived,omitempty"`
	Workspace *int64   `json:"workspace,omitempty"`
	Color     *Color   `json:"color,omitempty"`
	Order     *float64 `json:"order,omitempty"`
	Detach    *bool    `json:"detach,omitempty"`
}

// Folders is one folder's subfolders for the picker: names only, no hidden ones, sorted. Parent
// is "" at the top of what may be listed.
type Folders struct {
	Path    string   `json:"path"`
	Parent  string   `json:"parent,omitempty"`
	Folders []string `json:"folders"`
}

// NewFolder makes folder Name in Path, a place (<computer>@<node>:<path>). A computer's paths are
// '/'-separated, as GET /v1/internal/folders gives them.
type NewFolder struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// FolderReply is the folder made.
type FolderReply struct {
	Path string `json:"path"`
}
