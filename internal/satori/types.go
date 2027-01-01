package satori

import (
	"encoding/json"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Satori's resources (satorijs/docs@50fee9ef), as Iridium fills them in: docs/satori.md.

// Opcodes of the WebSocket's signals. Iridium's own, if any, are 6 and up (decision 26).
const (
	OpEvent    = 0
	OpPing     = 1
	OpPong     = 2
	OpIdentify = 3
	OpReady    = 4
	OpMeta     = 5
	// Iridium's own (decision 26): WATCH (to it: Watch) names the states a stream carries,
	// STATE (from it: {type: "state"|"draft", data}) carries them. Not EVENTs: not kept, no sn.
	OpWatch = 6
	OpState = 7
)

// Login statuses.
const (
	StatusOffline = 0
	StatusOnline  = 1
)

// Channel types: a session; a folder sessions are in (folder:<its path as grouped>).
const (
	ChannelText     = 0
	ChannelCategory = 2
)

// FolderPrefix starts a folder's channel id.
const FolderPrefix = "folder:"

// Signal is one WebSocket frame.
type Signal struct {
	Op   int             `json:"op"`
	Body json.RawMessage `json:"body,omitempty"`
}

// Identify is IDENTIFY's body.
type Identify struct {
	Token string `json:"token,omitempty"`
	SN    int64  `json:"sn,omitempty"`
	// Watch: Iridium's own: the states to carry from the start (as WATCH).
	Watch []string `json:"_watch,omitempty"`
	// Live: Iridium's own: the connection takes an agent's message as it is written
	// (message-created as it begins, message-updated as it grows and as its work goes on:
	// docs/satori.md "边写边发与工作行") in place of message-created once it is whole.
	Live bool `json:"_live,omitempty"`
	// Rows: Iridium's own: "live" and "archived" whole once, then by the rows that changed
	// (api.RowsChange).
	Rows   bool `json:"_rows,omitempty"`
	Deltas bool `json:"_deltas,omitempty"`
}

// Watch replaces the stream's keys. Keys present in both sets stay subscribed.
type Watch struct {
	Keys []string `json:"keys"`
	Rows bool     `json:"-"` // Identify.Rows
}

// State is STATE's body: a state (api.StateEvent) or a draft (api.DraftEvent).
type State struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// Ready is READY's body.
type Ready struct {
	Logins    []Login  `json:"logins"`
	ProxyURLs []string `json:"proxy_urls"`
}

// Meta is POST /v1/meta's reply.
type Meta = Ready

// Login is one login of the app: platform is the app's ID, user.id the login's.
type Login struct {
	SN       int64    `json:"sn"`
	Platform string   `json:"platform,omitempty"`
	User     *User    `json:"user,omitempty"`
	Status   *int     `json:"status,omitempty"`
	Adapter  string   `json:"adapter,omitempty"`
	Features []string `json:"features,omitempty"`
}

// User is an agent (is_bot) or someone who spoke: a login, an app, the host.
type User struct {
	ID     string    `json:"id"`
	Name   string    `json:"name,omitempty"`
	Nick   string    `json:"nick,omitempty"`
	Avatar string    `json:"avatar,omitempty"`
	IsBot  bool      `json:"is_bot,omitempty"`
	XData  *UserData `json:"_data,omitempty"`
}

// UserData is what Iridium says of a user beside Satori's fields. Runs: an agent's, what it runs
// as now (the harness, the model, the effort: "Opus 5.5 High"), never its name.
type UserData struct {
	Runs string `json:"runs,omitempty"`
	// Node: the agent's running node (its ID still addresses its record), or a login's node
	// (docs/link.md "重新设计"): one a node's channel brings, and a login here of a node's app.
	// The one word a page reads to know a user is not this Iridium's: never guessed from its id.
	Node string `json:"node,omitempty"`
	// Agent: an agent's, its kind (claude, codex…): the logo its face is drawn with where it has
	// none of its own, at another Iridium too.
	Agent string `json:"agent,omitempty"`
}

// GuildMember is a member of a guild: an agent (its session's user, its nick), or a login of the
// app that asks. JoinedAt: when it came to be there (ms): an agent's session was started, or it
// joined the channel asked about.
type GuildMember struct {
	User     *User  `json:"user,omitempty"`
	Nick     string `json:"nick,omitempty"`
	Avatar   string `json:"avatar,omitempty"`
	JoinedAt int64  `json:"joined_at,omitempty"`
}

// Channel is a session, or a folder sessions are in (ChannelCategory).
type Channel struct {
	Audience *Audience `json:"_audience,omitempty"`
	ID       string    `json:"id"`
	Type     int       `json:"type"`
	Name     string    `json:"name,omitempty"`
	ParentID string    `json:"parent_id,omitempty"`
	// Data: Iridium's own (advanced/internal.md), in channel.get and channel.list: the session as
	// the carried "list" has it, its words masked.
	Data *api.Session `json:"_data,omitempty"`
	// Mark: a folder's _data in place of Data: its path and what was put on it by hand.
	Mark *api.FolderMark `json:"-"`
}

func (c Channel) MarshalJSON() ([]byte, error) {
	type plain Channel
	if c.Mark == nil {
		return json.Marshal(plain(c))
	}
	return json.Marshal(struct {
		plain
		Mark *api.FolderMark `json:"_data"`
	}{plain(c), c.Mark})
}

// Guild is a folder group (the web's workspace), or Loose for the sessions in none.
type Guild struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	// Data: Iridium's own, in guild.get and guild.list: the folder group (its folder, whether it
	// holds only the sessions right in it); none for Loose.
	Data *api.Workspace `json:"_data,omitempty"`
}

// Message is a block of a session's transcript (id: its place, "<offset>.<index>"), something
// said live (the same id once it is in the transcript), or an ask ("ask:<session>:<request>").
type Message struct {
	ID      string   `json:"id"`
	Content string   `json:"content"`
	Channel *Channel `json:"channel,omitempty"`
	Guild   *Guild   `json:"guild,omitempty"`
	User    *User    `json:"user,omitempty"`
	// Member: an agent author's name in the channel (docs/channels.md "称呼").
	Member    *GuildMember `json:"member,omitempty"`
	CreatedAt int64        `json:"created_at,omitempty"`
	UpdatedAt int64        `json:"updated_at,omitempty"`
	// Data: Iridium's own (Satori's _data): message.create's send result.
	Data any `json:"_data,omitempty"`
}

// Button is an interaction/button event's button.
type Button struct {
	ID string `json:"id"`
}

// Event is an EVENT's body.
type Event struct {
	AppendTo  int64        `json:"_append_to,omitempty"` // Link only: SN of the preceding content
	Audience  *Audience    `json:"_audience,omitempty"`
	SN        int64        `json:"sn"`
	Type      string       `json:"type"`
	Timestamp int64        `json:"timestamp"`
	Login     *Login       `json:"login,omitempty"`
	Channel   *Channel     `json:"channel,omitempty"`
	Guild     *Guild       `json:"guild,omitempty"`
	Message   *Message     `json:"message,omitempty"`
	User      *User        `json:"user,omitempty"`
	Operator  *User        `json:"operator,omitempty"`
	Member    *GuildMember `json:"member,omitempty"` // guild-member-added, -removed
	Button    *Button      `json:"button,omitempty"`
	// Emoji: reaction-added's and reaction-removed's (Satori's reaction resource).
	Emoji *Emoji `json:"emoji,omitempty"`
	// Iridium's own (Satori's extension fields): _type "iridium", _data an EventData.
	XType string     `json:"_type,omitempty"`
	XData *EventData `json:"_data,omitempty"`
}

// EventData is what Iridium adds to an event: what the message is (reply, progress, ask, error,
// user, event), and the app or login of this node that began the turn, if known. An internal event
// (type "internal", members.go memberEvent) has its own: Type (channel-member-added, -removed,
// -updated), the Channel, who did it (Operator; none for no one) and the member (User).
type EventData struct {
	Kind     string   `json:"kind,omitempty"`
	Origin   string   `json:"origin,omitempty"`
	Type     string   `json:"type,omitempty"`
	Channel  *Channel `json:"channel,omitempty"`
	Operator *User    `json:"operator,omitempty"`
	User     *User    `json:"user,omitempty"`
}

// List is a paged list.
type List[T any] struct {
	Data []T    `json:"data"`
	Next string `json:"next,omitempty"`
}

// BidiList is a list paged both ways. XData: Iridium's own (_data), message.list's.
type BidiList[T any] struct {
	Data  []T       `json:"data"`
	Prev  string    `json:"prev,omitempty"`
	Next  string    `json:"next,omitempty"`
	XData *PageData `json:"_data,omitempty"`
}

// PageData is where a page of message.list is in the transcript, as the web pages it: Start, the
// line it begins at (next for the page before); End, where the transcript ended as it was read
// (next for what comes after, with direction after); More, there is more before Start.
type PageData struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	More  bool  `json:"more"`
	// Count: how many messages there are in all by what was asked (_data.count).
	Count *int `json:"count,omitempty"`
	// Blocks: the page's blocks as Iridium has them, their words masked, when asked for
	// (_data.blocks): ir's --wait reads them.
	Blocks []api.Block `json:"blocks,omitempty"`
	Brief  bool        `json:"brief,omitempty"`
}

// Audience travels only between nodes. One event stream carries both
// shared groups and return channels for all logins on the receiving node.
type Audience struct {
	Guild  int64    `json:"guild,omitempty"`
	Return bool     `json:"return,omitempty"`
	Bots   []string `json:"bots,omitempty"`
}

// SameAudience reports whether a and b grant identical visibility (including explicit Link Bots).
func (a Audience) Same(b Audience) bool {
	if a.Guild != b.Guild || a.Return != b.Return || len(a.Bots) != len(b.Bots) {
		return false
	}
	for i := range a.Bots {
		if a.Bots[i] != b.Bots[i] {
			return false
		}
	}
	return true
}
