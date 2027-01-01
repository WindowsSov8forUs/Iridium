package api

import "encoding/json"

// ChannelMember is a member of a channel (docs/channels.md). Member: "agent:<session>", an
// app's login "<app>/<login>", or all of an app's "<app>/*". An agent's: Session, the session
// it is; Agent, its harness; Name, what it runs as now ("Claude Opus 5.5 High"), for people; Model,
// the model's own id (claude-opus-5-5, mistral/deepseek-v4-1-flash-1017), Effort, its thinking
// level, for agents. AgentName is read-only on its node. Nick is what calls it in this channel
// (the nickname or AgentName). Status, its lamp; Cwd, Machine, where it runs. On: an
// agent's subscriptions (Trigger), what wakes it beside what names it. What an agent writes in a turn
// a channel called is said in that channel. Seen: the number of the last message the agent was
// given.
type ChannelMember struct {
	Color     Color  `json:"color,omitempty"`
	Member    string `json:"member"`
	Session   string `json:"session,omitempty"`
	Agent     Agent  `json:"agent,omitempty"`
	Name      string `json:"name,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	AgentName string `json:"agentName,omitempty"`
	Nick      string `json:"nick,omitempty"`
	// Shown: an agent's, what it is shown as: Nick, else its model's name, else its kind's
	// (docs/channels.md "称呼").
	Shown string    `json:"shown,omitempty"`
	On    []Trigger `json:"on,omitempty"`
	// Approvers: who receives this agent's permission asks (docs/channels.md "审批转发"); empty: default.
	Approvers []string `json:"approvers,omitempty"`
	Seen      int64    `json:"seen,omitempty"`
	Status    Status   `json:"status,omitempty"`
	Cwd       string   `json:"cwd,omitempty"`
	// Computer: the computer Cwd is at ("" this node's); Node: the Iridium it runs on ("" this
	// one; another: an app here, Cwd a folder there). As Session's.
	Computer string `json:"computer,omitempty"`
	Node     string `json:"node,omitempty"`
	// Its card (Profile): Avatar where it is an emoji or a colour.
	Avatar    string     `json:"avatar,omitempty"`
	Ownership *Ownership `json:"ownership,omitempty"`
}

// ChannelMembers are a channel's members: Channel, its id.
type ChannelMembers struct {
	Limited bool            `json:"limited,omitempty"` // linked channel with messages and mentions only
	Channel string          `json:"channel"`
	Members []ChannelMember `json:"members"`
	// Joined: the caller is one of its people (may speak, answer, change the members); not
	// joined, it only reads. Me: the member the caller is as a login ("<app>/<login>").
	Joined bool   `json:"joined"`
	Me     string `json:"me,omitempty"`
	// Warn: what a change just made may lead to (a loop of subscriptions), a line each.
	Warn []string `json:"warn,omitempty"`
	// Archived: its agents taken out and archived (移出并归档) whose sessions are still in the
	// archive, newest first; POST …/archived/{member} brings one back (kumo, 2026-11-27).
	Archived []ChannelMember `json:"archived,omitempty"`
	// Apps, Logins: who its people are (docs/channels.md "人"), as its Iridium names them: each
	// app with one of its logins, or all of them, among the people (no computer: none is
	// invited), and those logins. What a wake-up's list of senders is made of.
	// Bots: Bot members explicitly joined to this channel (local and cross-Link), newest first.
	Apps   []ChannelApp   `json:"apps"`
	Logins []ChannelLogin `json:"logins"`
	Bots   []ChannelBot   `json:"bots,omitempty"`
}

// ChannelBot is a Bot explicitly joined to a channel, local or from a linked Iridium.
type ChannelBot struct {
	App       string `json:"app"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Avatar    string `json:"avatar,omitempty"`
	Member    string `json:"member"`
	Node      string `json:"node,omitempty"`
	Online    bool   `json:"online"`
	CreatedAt int64  `json:"createdAt,omitempty"`
}

// ChannelApp is an app among a channel's people, by its ID (a node's is its node ID: docs/node.md
// "身份"). Web: this node's own, its people. Member: all of its logins
// as a member and as a sender a wake-up names ("<id>/*"); Whole: everyone or "<id>/*" is
// among the channel's people, or the Link's default row grants its group (a login whose own
// row omits the group is still excluded from Logins).
type ChannelApp struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	Web    bool   `json:"web,omitempty"`
	Member string `json:"member"`
	Whole  bool   `json:"whole,omitempty"`
}

// ChannelLogin is a login among a channel's people, of App (a ChannelApp's ID). Member: it as a
// member and as a sender, its whole ID. Node: the Iridium it is of, where the channel is
// another's (as ChannelMember's).
type ChannelLogin struct {
	App           string `json:"app"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Avatar        string `json:"avatar,omitempty"`
	Member        string `json:"member"`
	Node          string `json:"node,omitempty"`
	CannotApprove bool   `json:"cannotApprove,omitempty"`
}

// NewMember adds an agent to a channel: Session, a session there is; else a new session of
// Agent (Model, Mode, Effort, Preset as NewSession's) started in Cwd (none: the channel's
// folder; at this node, in its scratch folder, ~/Iridium, when the channel's folder is at a
// computer), listed there as any session. Node: the Iridium that runs it, by name or ID (GET
// internal/nodes; "" this one): another, linked here, runs its Agent (one it offers) there, its
// session made there (docs/link.md "会话接口"). Nick sets a new agent's initial name
// or an existing session’s nickname here. On: what wakes it beside what names it (none: nothing).
type NewMember struct {
	Session string    `json:"session,omitempty"`
	Agent   Agent     `json:"agent,omitempty"`
	Cwd     string    `json:"cwd,omitempty"`
	Node    string    `json:"node,omitempty"`
	Model   string    `json:"model,omitempty"`
	Mode    string    `json:"mode,omitempty"`
	Effort  string    `json:"effort,omitempty"`
	Preset  string    `json:"preset,omitempty"`
	Attach  string    `json:"attach,omitempty"`
	Nick    string    `json:"nick,omitempty"`
	On      []Trigger `json:"on,omitempty"`
	// App, Login: Node and Agent as the server settles them (agent "link", an agent another
	// Iridium runs: that Iridium as an app here, and the login it shares); never sent.
	App   string `json:"-"`
	Login string `json:"-"`
	// FromArchive marks an old nickname, never a choice by the caller.
	FromArchive bool  `json:"-"`
	Color       Color `json:"color,omitempty"`
	// Unreserved hand previews. The host checks availability at creation.
	PreviewNick  string   `json:"previewNick,omitempty"`
	PreviewColor Color    `json:"previewColor,omitempty"`
	HandNames    []string `json:"-"` // Explicit names on other cards in the hand.
	// Colours selected on other cards in the same hand, for automatic assignment.
	HandColors map[Color]bool `json:"-"`
	// Card sources are relative to the accepting node. Empty means its own library.
	Template       string `json:"template,omitempty"`
	TemplateNode   string `json:"templateNode,omitempty"`
	Appearance     string `json:"appearance,omitempty"`
	AppearanceNode string `json:"appearanceNode,omitempty"`
	// Original card references captured before prepareMemberCards flattens cross-node cards.
	UsedTemplate       string `json:"-"`
	UsedTemplateNode   string `json:"-"`
	UsedAppearance     string `json:"-"`
	UsedAppearanceNode string `json:"-"`
	TemplateAvatar     string `json:"templateAvatar,omitempty"` // Snapshot for a template on another node.
	RoleLabel      string `json:"roleLabel,omitempty"`
	Persona        string `json:"persona,omitempty"`
	Avatar         string `json:"avatar,omitempty"`
	// Text: its first words, said in the channel by the one inviting it as "@nick text" once it
	// is in (one call: no @ before it has joined). Given, it does not greet.
	Text string `json:"text,omitempty"`
	// Greet: it is asked to say a line as it joins, hello and who it is (the page's invites,
	// kumo, 2026-11-16).
	Greet bool `json:"greet,omitempty"`
}

// MemberPatch changes a member: its nick, an agent's subscriptions (On; [] only what names it),
// or who receives its permission asks (Approvers; [] default, non-guest people only).
type MemberPatch struct {
	Nick      *string    `json:"nick,omitempty"`
	On        *[]Trigger `json:"on,omitempty"`
	Approvers *[]string  `json:"approvers,omitempty"`
}

// Injection is what an agent was given once (docs/channels.md "可追溯"): for message Seq of
// its channel, as input Input, at At (ms); Record is what it was (assemble.Record, docs/inputs.md
// "记账": each part's kind and sections with their characters, the whole count and text).
type Injection struct {
	ID int64 `json:"id"`
	// Channel: the channel the message is of (the session's own, or one it is in).
	Channel string          `json:"channel,omitempty"`
	Seq     int64           `json:"seq,omitempty"`
	Input   string          `json:"input,omitempty"`
	At      int64           `json:"at"`
	Record  json.RawMessage `json:"record"`
}

// ChannelAgent is an agent of a channel as the list of sessions has it: its session, its
// harness, what it is shown as (Nick: its nick, else its name; docs/channels.md "称呼"), its lamp
// in this channel (ShowSession; another node's channel's are drawn by it), whose every
// message wakes it (WakeFrom: the senders its plain message trigger names; the composer says so
// before the members come), and for one another Iridium runs (no row of its own in the list) its
// face as its state says it.
type ChannelAgent struct {
	ArchiveWith bool     `json:"archiveWith,omitempty"`
	Session     string   `json:"session"`
	Agent       Agent    `json:"agent,omitempty"`
	Node        string   `json:"node,omitempty"` // where the session runs, as on Session
	Nick        string   `json:"nick,omitempty"`
	Status      Status   `json:"status,omitempty"` // empty at rest
	Avatar      string   `json:"avatar,omitempty"`
	Color       Color    `json:"color,omitempty"`
	WakeFrom    []string `json:"wakeFrom,omitempty"`
}

// ShowSession puts on a what its channel shows of its session s: its harness, its colour tag, and
// its lamp (Session.Lamp) while lit for this channel: none at rest, not connected, or at work for
// another.
func (a *ChannelAgent) ShowSession(s Session, channel string) {
	a.Agent, a.Node, a.Color = s.Agent, s.Node, s.Color
	if s.Offline || s.WorkChannel != "" && s.WorkChannel != channel {
		return
	}
	switch l := s.Lamp(); l {
	case StatusRunning, StatusStarting, StatusCompacting, StatusWaiting:
		a.Status = l
	}
}

// Spawned is where a session was started for a channel: Channel, the channel; By, the session
// whose agent started it ("": a person did).
type Spawned struct {
	By      string `json:"by,omitempty"`
	Channel string `json:"channel"`
}

// OwnershipSeat is one caller-visible channel seat in Ownership.
type OwnershipSeat struct {
	Channel  string `json:"channel"`
	Name     string `json:"name,omitempty"`
	Archived bool   `json:"archived,omitempty"`
}

// Ownership is the caller-visible home-channel summary of a session.
type Ownership struct {
	ForChannel         bool            `json:"forChannel"`
	Home               string          `json:"home,omitempty"`
	HomeHidden         bool            `json:"homeHidden,omitempty"`
	CreatedBy          string          `json:"createdBy,omitempty"`
	RunsIn             []OwnershipSeat `json:"runsIn,omitempty"`
	OtherChannelsCount int             `json:"otherChannelsCount,omitempty"`
	CanArchive         bool            `json:"canArchive,omitempty"`
	MustArchive        bool            `json:"mustArchive,omitempty"`
	Rev                int64           `json:"rev,omitempty"`
}

// ChannelSetup is who a new channel has beside the agent it is made with. Agents: more agents,
// each a session of its own (NewMember), in it by a subscription: called by what names it, what
// it writes there said there. People: who may speak in it ("*" everyone, "<app>/*",
// "<app>/<login>"); none: the panel's logins and the host's. The one who makes it is always
// one of them.
type ChannelSetup struct {
	Agents []NewMember `json:"agents,omitempty"`
	People []string    `json:"people,omitempty"`
	// Nick, On: the first agent's (the one it is made with), as NewMember's; On none: the messages of
	// whoever makes it (docs/channels.md "订阅事件").
	Nick string    `json:"nick,omitempty"`
	On   []Trigger `json:"on,omitempty"`
}

// ChannelReads is how far each member has read a channel (GET …/reads, the carried state
// "reads:<channel>"): End, the number of its last message; Readers, a person a login that
// opened it, an agent each one in it. Who has read message n: those whose Seq is n or more.
type ChannelReads struct {
	Channel string   `json:"channel"`
	End     int64    `json:"end"`
	Readers []Reader `json:"readers"`
}

// Reader is how far Member (a login "<app>/<login>", an agent "agent:<session>") has read: Seq,
// the number of the last message it read (an agent: was given), at At (ms; a person's). Name:
// what it goes by; Nick, Agent: an agent's.
type Reader struct {
	Member string `json:"member"`
	Name   string `json:"name,omitempty"`
	Nick   string `json:"nick,omitempty"`
	Agent  Agent  `json:"agent,omitempty"`
	Seq    int64  `json:"seq"`
	At     int64  `json:"at,omitempty"`
}

// Viewer is someone looking at a channel now (the carried state "viewers:<channel>", a list of
// them): Member, the login ("<app>/<login>"); Name, what it goes by; Pages, how many of its
// pages have the channel open; Since, when the first did (ms).
type Viewer struct {
	Avatar string `json:"avatar,omitempty"`
	Member string `json:"member"`
	Name   string `json:"name,omitempty"`
	Pages  int    `json:"pages"`
	Since  int64  `json:"since"`
}

// Read moves the caller's place in a channel up to message Seq (POST …/read).
type Read struct {
	Seq int64 `json:"seq"`
}

// ChannelAt is the first message of a channel that names the caller and that it has not read
// (docs/channels.md "有人 @ 我"): Seq, its number; Everyone: it names all the members
// ("@全体成员"), not the caller alone.
type ChannelAt struct {
	Seq      int64 `json:"seq"`
	Everyone bool  `json:"everyone,omitempty"`
}

// ChannelAts are the caller's own, by channel: the carried state "ats", GET /v1/internal/ats.
type ChannelAts map[string]ChannelAt

// ChannelUnread is how much of a channel the caller has not read (the carried state "unread", GET
// /v1/internal/unread; the same on each of its devices): Read, how far it has; End, the
// channel's last message; N, how many words after Read are not its own (a person's or an
// agent's); Mine, the last a person said in it is the caller's own: what came since answers it
// (the 收件箱's 已完成).
type ChannelUnread struct {
	Read int64 `json:"read"`
	End  int64 `json:"end"`
	N    int64 `json:"n"`
	Mine bool  `json:"mine,omitempty"`
}

// ChannelUnreads are the caller's, by channel: those it has read part of (a channel it never
// read is not in it).
type ChannelUnreads map[string]ChannelUnread

// ReadsDone answers POST /v1/internal/reads (all read): the channels that moved.
type ReadsDone struct {
	Channels []string `json:"channels"`
}

// Outline is a session's record by turn (POST internal/block.outline): between what an agent
// did in counts and the record whole. Start, End: the lines of the record it spans; More: there
// are earlier turns.
type Outline struct {
	Turns []OutlineTurn `json:"turns"`
	Start int64         `json:"start"`
	End   int64         `json:"end"`
	More  bool          `json:"more,omitempty"`
}

// OutlineTurn is one turn of a record in a line: At, End, the blocks it begins and ends with
// (block.list reads between them); Time, when it began (ms); From, who asked; Asked, their first
// words; Did, what the agent did in it (activity.Activity: bash, failed, cmds, read, search,
// fetch, agents, other, files, ms); Said, the first words of the last thing it said; Words,
// how many times it spoke.
type OutlineTurn struct {
	At    string          `json:"at"`
	End   string          `json:"end"`
	Time  int64           `json:"time,omitempty"`
	From  string          `json:"from,omitempty"`
	Asked string          `json:"asked,omitempty"`
	Did   json.RawMessage `json:"did,omitempty"`
	Said  string          `json:"said,omitempty"`
	Words int             `json:"words,omitempty"`
}

// People sets a channel's people (PUT …/people).
type People struct {
	People []string `json:"people"`
}

// AgentChoices is what a new agent of a kind may be started with at a machine, as the latest
// session of that kind there said it: its models (each with its own efforts) and efforts. None
// known (no session of the kind ran there yet): empty, and the agent's own defaults go.
// Presets: an agent with presets (dsh): those a session of it there listed last.
// A new one given no model runs the one of Models marked Default; an agent that names none (pi):
// Ran, the model its kind last ran there, one of Models. Neither: not known till it starts.
// Picked: the level last picked there for each model (by its Value; one a person set, as a
// session was started or after, never the level the agent says it runs at), for a new session of
// it; a model with none: none is sent, the agent's own goes.
type AgentChoices struct {
	Models  []Model           `json:"models"`
	Efforts []string          `json:"efforts"`
	Presets *Presets          `json:"presets,omitempty"`
	Ran     string            `json:"ran,omitempty"`
	Picked  map[string]string `json:"picked,omitempty"`
	// Attached: the keys a new session may start with, as a running one's (SessionState.Attached),
	// all off (Claude's UltraCode, OMD's Ultra): a pick is one button's id (NewSession.Attach).
	Attached []Attached `json:"attached,omitempty"`
	// Stale: the agent's login or settings changed since these were said (otae-c, 2026-12-05:
	// a Codex logged in to Plus offered the Free account's models): they are given till it says
	// its own, which a page asks for on intent (?probe=1). Refreshing: they are being asked for
	// now; asked again shortly, the answer has them.
	Stale      bool `json:"stale,omitempty"`
	Refreshing bool `json:"refreshing,omitempty"`
}

// ManagedAgent is an agent visible in this login's management window.
// Only channel references the login may see are included.
type ManagedAgent struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Agent     Agent            `json:"agent"`
	Model     string           `json:"model,omitempty"`
	Status    Status           `json:"status"`
	Archived  bool             `json:"archived,omitempty"`
	UpdatedAt int64            `json:"updatedAt"`
	Color     Color            `json:"color,omitempty"`
	Avatar    string           `json:"avatar,omitempty"`
	Node      string           `json:"node,omitempty"`
	In        []ManagedChannel `json:"in,omitempty"`
	Launcher  string           `json:"launcher,omitempty"`
}

type ManagedChannel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ArchiveAgents archives a selection and removes it from all its channels,
// or restores the sessions without joining a channel.
type ArchiveAgents struct {
	Sessions []string `json:"sessions"`
	Archived *bool    `json:"archived"`
}

// ArchiveChannels archives or restores a selection of channels in one batch.
type ArchiveChannels struct {
	Channels []string `json:"channels"`
	Archived *bool    `json:"archived"`
}

// TimelineSender is a distinct message sender inside a TimelineBucket.
type TimelineSender struct {
	Member string `json:"member"`
	Name   string `json:"name,omitempty"`
	Agent  Agent  `json:"agent,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// TimelineBucket is one contiguous time window of a channel's history, split on 60-minute gaps
// or calendar day changes (matching the conversation's TimeMark breaks).
type TimelineBucket struct {
	First   int64            `json:"first"`
	Last    int64            `json:"last"`
	At      int64            `json:"at"`
	EndAt   int64            `json:"endAt"`
	Count   int              `json:"count"`
	Preview string           `json:"preview,omitempty"`
	Senders []TimelineSender `json:"senders,omitempty"`
}

// ChannelTimeline is a channel's lightweight chronological index, ordered oldest to newest.
type ChannelTimeline struct {
	Channel string           `json:"channel"`
	End     int64            `json:"end"`
	Total   int              `json:"total"`
	Buckets []TimelineBucket `json:"buckets"`
}
