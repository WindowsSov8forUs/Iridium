package api

import (
	"encoding/json"
	"slices"
)

// Apps and their logins (0.2, GLOSSARY.md): an app connects with its TOKEN (a dsh
// plugin, an executor, Koishi), this node's own is the built-in one whose logins are people
// (browsers with a passkey), and the host is the machine Iridium runs on: listed with them, never
// managed. See docs/api.md.

// HostID is the host's ID as the gate gives it (gate.HostID): never stored, the server speaks it as
// the owner's login (docs/node.md "所有者"); read in old rows as the owner. The node row of the
// apps' list (App.Host) has it too.
const HostID = "local"

// SystemID is Iridium's own as an author and a source (docs/node.md "系统"): its notes in a
// channel, its words to an agent (relays, reminders, a turn resumed); shown as Iridium.
const SystemID = "system"

// A linked Iridium's usage as a login here reads it (App.Usage): PeerUsageAll, its own usage page, as
// a Member there (GET internal/nodes/{node}/settings/usage); PeerUsageOwn, this node's there alone
// (GET internal/usage?peer=).
const (
	PeerUsageAll = "all"
	PeerUsageOwn = "own"
)

// App is an app as listed, or the host (Host) or this node's app (Web) beside them. No secrets.
type App struct {
	Received     *LinkAccess    `json:"received,omitempty"`     // the incoming grant visible to this login
	LinkGrant    *MachineGrant  `json:"linkGrant,omitempty"`    // nil until a peer advertises its access policy
	PendingAsk   *LinkAccessAsk `json:"pendingAsk,omitempty"`   // caller's pending permission ask to this linked Iridium
	PendingOffer *LinkOfferAsk  `json:"pendingOffer,omitempty"` // pending outbound share offer to this inbound-only linked Iridium
	RunAs        *RunHolder     `json:"runAs,omitempty"`        // live permission holder while this Bot is running work
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Type         string         `json:"type,omitempty"`   // computer (it paired as one, saying its system), iridium (a linked one) or bot (a Bot of this node)
	Avatar       string         `json:"avatar,omitempty"` // URL for <img src>
	// Host: the host, listed with the apps but not managed. Web: this node's app, the built-in one
	// (its logins people).
	Host   bool `json:"host,omitempty"`
	Web    bool `json:"web,omitempty"`
	Logins int  `json:"logins,omitempty"` // this node's app: its logins
	// Online: it can be used now, one meaning for every app: a computer's executor connected, a
	// Bot's connection (Connections), this node's login online in some browser; the host always.
	// Written out false too. Updating: a linked Iridium is restarting for an update (offline now,
	// within the reconnect window).
	Online   bool `json:"online"`
	Updating bool `json:"updating,omitempty"`
	// Path ("direct" or "public") and Latency (ms, 0 if unmeasured) for online Link peers.
	Path    string     `json:"path,omitempty"`
	Latency int64      `json:"latency,omitempty"`
	Via     *DirectVia `json:"via,omitempty"`
	// Far: another Iridium that takes seats (its agents added to a channel as agents are, POST
	// internal/channels/{id}/far): it is connected and said so. Shares: the logins it shares here,
	// each a role or a kind of agent of its own.
	Far bool `json:"far,omitempty"`
	// Why: not Far, the registered cause (internal/fault, its code): node_offline,
	// node_sessions_down, peer_old, not_shared…
	Why    string   `json:"why,omitempty"`
	Shares []string `json:"shares,omitempty"`
	// Usage: a linked Iridium's as this login reads it: PeerUsageAll, PeerUsageOwn, or "" nothing.
	Usage string `json:"usage,omitempty"`
	// Version: another Iridium's (a Link's app), its release as it last said (sessions.Hello);
	// Old: its connection refused as of another version, "peer" (it is older) or "here" (this one
	// is), till one is made (docs/link.md "版本").
	Version     string `json:"version,omitempty"`
	Old         string `json:"old,omitempty"`
	Connections int    `json:"connections,omitempty"` // its live connections (a Bot's)
	CreatedAt   int64  `json:"createdAt,omitempty"`
	LastSeenAt  int64  `json:"lastSeenAt,omitempty"`
	UsedToday   int64  `json:"usedToday"` // tokens of the turns it started today
	// Device: what the host runs on, as the badge on its messages' avatar shows; a browser's own
	// (Login.Device). Not another app's: a computer or a Bot has no device (docs/node.md "四样东西").
	Device Device `json:"device,omitempty"`
	// Computer: a computer (docs/node.md "四样东西"): the host's own, or what an app that
	// runs agents or command lines (an executor: Lite Bash, a dsh plugin) last said in its hello;
	// nil for any other app.
	Computer *Computer `json:"computer,omitempty"`
	// Owner: whose computer or Bot it is, the login of this node that created or allowed its pairing
	// (or set it later, PUT /v1/internal/apps/{id}/owner).
	Owner *AppOwner `json:"owner,omitempty"`
	// Users: the logins a computer is shared with besides its owner through the machine roster: this
	// node's by their IDs ("*": every one), another's by its whole ID. The owner can see all shares.
	Users []string `json:"users,omitempty"`
	// Node: the linked Iridium (its app's ID) at the same machine as this computer, by the machine's
	// own ID each said (internal/machineid); "" none, or several say so.
	Node string `json:"node,omitempty"`
	// InOnly: an Iridium linked from its side alone: nothing is asked of it from
	// here, so its settings cannot be shown.
	InOnly bool `json:"inOnly,omitempty"`
	// HasToken: a Bot with a TOKEN, which a program connects as it with; without, none does.
	HasToken bool `json:"hasToken,omitempty"`
	// Channels lists caller-visible channels this Bot is explicitly joined to (settings view).
	Channels []BotChannel `json:"channels,omitempty"`
	// Color: a Bot's colour, drawn over its name as an agent's is ("" none).
	Color Color `json:"color,omitempty"`
}

// AppColor is PUT /v1/internal/apps/{id}/color: a Bot's colour, "" none.
type AppColor struct {
	Color Color `json:"color"`
}

// BotChannel is a channel a Bot is explicitly joined to, returned on App.Channels.
type BotChannel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
}

// AppOwner is a computer's or Bot's owner: a login of this node, by its ID and its name now.
type AppOwner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RunHolder is the person whose permissions an automation (Bot, channel script, or cron trigger)
// was created by or is currently executing with.
type RunHolder struct {
	Who     string `json:"who"`
	Name    string `json:"name"`
	Avatar  string `json:"avatar,omitempty"`
	Channel string `json:"channel,omitempty"`
}

// SetOwner is PUT /v1/internal/apps/{id}/owner: the computer is Login's (a login of this node, by its
// ID or name; "" the caller's own), or nobody's (Clear).
type SetOwner struct {
	Login string `json:"login,omitempty"`
	Clear bool   `json:"clear,omitempty"`
}

// MachineGrant replaces one entry. Five unified tiers across host and Link (Links have no Master):
// Master (host meta), admin[bash] (Admin+Bash), admin (Admin), user (All), user[guilds] (Guilds).
//
// On the host and a Link (docs/access.md "成员"), a row also says the Harness it uses (Harness: kinds,
// or "*" every kind; nil in a write keeps what the row has, a new row every kind, a Link's none)
// and whether it may offer what it uses over a Link (ShareLink). Admin is 管理成员: Bash with it;
// at the host, given with no Harness and no groups said, every group too.
type MachineGrant struct {
	Admin bool `json:"admin,omitempty"`
	Bash  bool `json:"bash,omitempty"`
	// ICU: a computer's row alone (its files and terminal, Bash, with it); at the host and over a
	// Link, Computer Use is Bash's.
	ICU       bool     `json:"icu,omitempty"`
	All       bool     `json:"all,omitempty"`
	Guilds    []int64  `json:"guilds,omitempty"`
	Harness   []string `json:"harness,omitempty"`
	ShareLink bool     `json:"shareLink,omitempty"`
}

// Uses: g's Harness has kind.
func (g MachineGrant) Uses(kind Agent) bool {
	return slices.Contains(g.Harness, AllHarness) || slices.Contains(g.Harness, string(kind))
}

// AllHarness in a Harness list: every kind, those to come too.
const AllHarness = "*"

type MachineMember struct {
	Who       string   `json:"who"`
	Admin     bool     `json:"admin"`
	Bash      bool     `json:"bash"`
	ICU       bool     `json:"icu,omitempty"`
	All       bool     `json:"all,omitempty"`
	Guilds    []int64  `json:"guilds,omitempty"`
	Harness   []string `json:"harness,omitempty"`
	ShareLink bool     `json:"shareLink,omitempty"`
}

type MachineAccess struct {
	Master string          `json:"master"`
	Users  []MachineMember `json:"users"`
	// Nodes: a computer's, for its owner: the Iridiums allowed there for other nodes' people.
	Nodes []ComputerNode `json:"nodes,omitempty"`
	// Eligible: a phone's, for those managing its roster: logins holding bash on its computer.
	Eligible []string `json:"eligible,omitempty"`
}

type SetMaster struct {
	Who string `json:"who"`
}

// LocalLogin is POST /v1/internal/local/login (docs/node.md "本机"): this machine's own window or
// ir logs in as a person, a local login of theirs (本机登录). On the page (not gated, or with the
// local window's cookie), Login names an approved login of this node, else Name names one or makes
// a new one (Avatar its face); neither picks the sole non-guest login or makes the first one. On a
// gated instance with existing logins, ir on the socket sends Verifier to start a device-approval
// request and polls with ID and Secret until a signed-in device picks its number.
type LocalLogin struct {
	Login    string `json:"login,omitempty"`
	Name     string `json:"name,omitempty"`
	Avatar   string `json:"avatar,omitempty"`
	Window   bool   `json:"window,omitempty"`
	Verifier string `json:"verifier,omitempty"`
	ID       string `json:"id,omitempty"`
	Secret   string `json:"secret,omitempty"`
}

// LocalLoginReply is the local login made, the one asked about (GET), or a pending device-approval
// request on a gated instance (Pending): its login, the device's login it is (Device), and to ir
// on the socket alone, its token (the page gets a cookie).
type LocalLoginReply struct {
	Login   string `json:"login,omitempty"`
	Name    string `json:"name,omitempty"`
	Device  string `json:"device,omitempty"`
	Token   string `json:"token,omitempty"`
	Pending bool   `json:"pending,omitempty"`
	ID      string `json:"id,omitempty"`
	Code    string `json:"code,omitempty"`
	Number  int    `json:"number,omitempty"`
	URL     string `json:"url,omitempty"`
}

// Node is an Iridium as GET /v1/internal/nodes lists it (docs/node.md "接口"): this one (Kind
// self, its node ID) or one linked to it (Kind link, its app's ID here). Aliases: the names it had, which
// still find it (this one's: its reserved names, host, 主机…); Online: reached now.
type Node struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"` // self | link
	Online  bool     `json:"online"`
	Aliases []string `json:"aliases,omitempty"`
}

// Computer is a computer: the host's, or an app's as its executor last said of itself
// (docs/exec.md "握手"), kept in the store, so one away is listed too. GET /v1/internal/apps lists
// it with the app, to every caller. Routes are /v1/internal/computers/{id}/… (machines/{id} still
// answers); older code calls it a machine.
type Computer struct {
	OS   string `json:"os"` // windows | darwin | linux
	Arch string `json:"arch,omitempty"`
	Home string `json:"home"`
	Sep  string `json:"sep"`
	// Agents: those Iridium runs there: the host's own. Another computer's are its own
	// Iridium's, none here (kumo, 2026-12-04).
	Agents []ExecAgent `json:"agents"`
	// Online: its executor is connected; listed as its app's (App.Online), not here.
	Online bool  `json:"-"`
	SeenAt int64 `json:"seenAt"` // when it last connected (ms)
	// Shell: command lines run there, a person's on the page ($) and agents' (ir sh); else it
	// starts only its agents (docs/exec.md). Its owner's switch.
	Shell bool `json:"shell,omitempty"`
	// CU: Computer Use (CapCU) is enabled on this computer connection.
	CU bool `json:"cu,omitempty"`
	// Link: Desktop App's own Link (Agent) module is enabled for this server (nil from an older client).
	Link *bool `json:"link,omitempty"`
	// ShellModOff / CUModOff: the desktop app's global 终端与文件 or Computer Use module is explicitly off.
	ShellModOff bool `json:"shellModOff,omitempty"`
	CUModOff    bool `json:"cuModOff,omitempty"`
	// Roots: the folders it serves files under (its own paths); none: all but its keys and logins,
	// or not known (Grant false).
	Roots []string `json:"roots,omitempty"`
	// Grant: it takes a grant (POST /v1/internal/machines/{id}/grant): Shell and Roots widened from
	// here, confirmed at its terminal.
	Grant bool `json:"grant,omitempty"`
	// GrantFiles: it advertises CapGrantFiles (files: true/false toggle preserving saved roots).
	GrantFiles bool `json:"grantFiles,omitempty"`
	// Latency: the connection's last round trip (ms), by its heartbeat; 0 not known.
	Latency int64 `json:"latency,omitempty"`
	// Program: what connects it, as its hello says (Lite Bash and its version).
	Program string `json:"program,omitempty"`
	// Stale: its executor's release (Program's) when older than this Iridium's, which it follows
	// as what runs there ends; "" not older, or not one of Iridium's (the dsh plugin).
	Stale string `json:"stale,omitempty"`
}

// TypeComputer is the type of an app that paired as a computer (PairRequest.OS said); TypeBot, a
// Bot's of this node, listed with the apps as what a program connects as: its ID its login's
// ("bot:<id>"), "<node>/bot:<id>" its own (docs/node.md "身份").
const (
	TypeComputer = "computer"
	TypeBot      = "bot"
)

// Login is a login of an app as listed: this node's, a person (a browser with a passkey) or a Bot
// (App its own ID too); a linked Iridium's, as it spoke here. No secrets.
type Login struct {
	App    string `json:"app"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	// OwnName, OwnAvatar: a login of a bound pair (docs/link.md "账号绑定"), shown by the pair's
	// chosen name and face: its own, which its profile edits.
	OwnName   string `json:"ownName,omitempty"`
	OwnAvatar string `json:"ownAvatar,omitempty"`
	// Bound: the login here another Iridium's is bound to ("<self>/<login>"): it has that one's
	// rights on this Iridium's computers and credentials (docs/access.md).
	Bound    string `json:"bound,omitempty"`
	Passkeys int    `json:"passkeys,omitempty"`
	Sessions int    `json:"sessions,omitempty"` // browsers logged in
	// Online: open in some browser now, Connections of them; false written out too.
	Online      bool   `json:"online"`
	Connections int    `json:"connections,omitempty"`
	CreatedAt   int64  `json:"createdAt,omitempty"`
	LastSeenAt  int64  `json:"lastSeenAt,omitempty"`
	ApprovedAt  int64  `json:"approvedAt,omitempty"`
	UsedToday   int64  `json:"usedToday"`
	Device      Device `json:"device,omitempty"`
	// Host grants, visible to its managers.
	Master bool    `json:"master,omitempty"`
	Admin  bool    `json:"admin,omitempty"`
	Bash   bool    `json:"bash,omitempty"`
	All    bool    `json:"all,omitempty"`
	Guilds []int64 `json:"guilds,omitempty"`
}

// Device is what an app or login runs on, set in its settings (PUT /v1/internal/me/device, ir apps
// device): a computer, the default, a laptop, a phone, or none shown (no badge).
type Device string

const (
	DeviceComputer Device = "computer"
	DeviceLaptop   Device = "laptop"
	DevicePhone    Device = "phone"
	DeviceNone     Device = "none"
)

// Valid says whether d is one of the devices.
func (d Device) Valid() bool {
	switch d {
	case DeviceComputer, DeviceLaptop, DevicePhone, DeviceNone:
		return true
	}
	return false
}

// SetDevice is PUT /v1/internal/me/device and PUT /v1/internal/apps/{id}/device.
type SetDevice struct {
	Device Device `json:"device"`
}

// Passkey is a passkey of a login of this node: one device of it (docs/web.md "Passkey"). No key
// material. ID is its credential ID, base64url.
type Passkey struct {
	ID   string `json:"id"`
	Name string `json:"name"` // its provider (iCloud 钥匙串), else the browser it was made in
	// Device: what it shows as; Auto, not set by hand: by the browser it was last used in.
	Device     Device `json:"device"`
	Auto       bool   `json:"auto,omitempty"`
	Current    bool   `json:"current,omitempty"` // the browser asking is logged in with it
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt int64  `json:"lastUsedAt"`
}

// Passkeys is GET /v1/internal/apps/{app}/logins/{login}/passkeys: its passkeys, oldest first.
type Passkeys struct {
	Passkeys []Passkey `json:"passkeys"`
}

// IssuedLink is a link issued for a login (签发), not used yet (its secret is not listed).
type IssuedLink struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

// PasskeyCeremony is POST …/passkeys/options: the creation options for
// navigator.credentials.create (publicKey), and the ceremony's ID to bind it with.
type PasskeyCeremony struct {
	Flow    string `json:"flow"`
	Options any    `json:"options"`
}

// BindPasskey is POST …/passkeys: the ceremony's ID and the browser's response.
type BindPasskey struct {
	Flow     string          `json:"flow"`
	Response json.RawMessage `json:"response" tstype:"unknown"`
}

// DeviceVia is how a device's login came: 签发 (issue), 添加设备 (device), 通行密钥 (passkey),
// 命令行 (cli), 本机登录 (local); "" from before.
type DeviceVia string

const (
	ViaIssue   DeviceVia = "issue"
	ViaDevice  DeviceVia = "device"
	ViaPasskey DeviceVia = "passkey"
	ViaCLI     DeviceVia = "cli"   // 命令行: ir at a terminal (ir login); only what the chat uses
	ViaLocal   DeviceVia = "local" // 本机登录: this machine's own window or ir on its socket
)

// DeviceLogin is a device's login (设备登录) of a login of this node, as listed: 180 days from when it
// was made (Bound: its device holds a key of its own; not: 未绑定, the browser's session only;
// Legacy: from before device keys, bound as it is next used).
type DeviceLogin struct {
	ID         string    `json:"id"`
	Platform   string    `json:"platform,omitempty"` // its browser ("Mac · Chrome"), or the desktop app's computer
	Device     Device    `json:"device,omitempty"`
	Via        DeviceVia `json:"via,omitempty"`
	App        bool      `json:"app,omitempty"`   // the desktop app
	Place      string    `json:"place,omitempty"` // its country as it came (ISO 3166 code), "" not known
	Bound      bool      `json:"bound"`
	Legacy     bool      `json:"legacy,omitempty"`
	Current    bool      `json:"current,omitempty"` // the one asking
	Expired    bool      `json:"expired,omitempty"` // its 180 days are over: kept for admin renewal
	CreatedAt  int64     `json:"createdAt"`
	LastSeenAt int64     `json:"lastSeenAt"`
	ExpiresAt  int64     `json:"expiresAt"`
}

// DeviceRenewed answers POST …/devices/{device}/renew: the device's new expiry (ms).
type DeviceRenewed struct {
	OK        bool  `json:"ok"`
	ExpiresAt int64 `json:"expiresAt"`
}

// Devices is GET /v1/internal/apps/{app}/logins/{login}/devices: its devices' logins (newest
// first), the links issued for it not used yet, and whether it may bind a passkey (MayBind: it is
// the one asking, in person).
type Devices struct {
	Devices []DeviceLogin `json:"devices"`
	Links   []IssuedLink  `json:"links"`
	MayBind bool          `json:"mayBind,omitempty"`
}

// PasskeyDevice is PUT …/passkeys/{id}/device: a device, or "" by the browser it is used in.
type PasskeyDevice struct {
	Device Device `json:"device"`
}

// PeerGrant is a pending Link-roster grant on a remote node (Node = peer node ID here), queued
// with an invite and written to that peer's incoming Link roster for this server once the invitee
// joins.
type PeerGrant struct {
	Node    string   `json:"node"`
	Admin   bool     `json:"admin,omitempty"`
	Bash    bool     `json:"bash,omitempty"`
	All     bool     `json:"all,omitempty"`
	Guilds  []int64  `json:"guilds,omitempty"`
	Harness []string `json:"harness,omitempty"`
}

// PendingInvite is a slot for a login of this node not taken yet.
type PendingInvite struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	Setup     bool   `json:"setup,omitempty"` // the first-run link in the state directory
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
	// Grant: what the login that takes it gets, the row it will have (PATCH internal/invites/{id}
	// changes it till then).
	Grant *MachineGrant `json:"grant,omitempty"`
	// Peers: pending Link-roster grants on linked nodes, dispatched when this invite is taken.
	Peers []PeerGrant `json:"peers,omitempty"`
}

// PendingPeerGrant is a cross-node member grant from an accepted invite waiting to sync
// to a peer node, or kept visible after failure so an admin can inspect or dismiss it.
type PendingPeerGrant struct {
	Who       string    `json:"who"`
	Node      string    `json:"node"`
	Grant     PeerGrant `json:"grant"`
	State     string    `json:"state"` // pending | failed
	Error     string    `json:"error,omitempty"`
	CreatedAt int64     `json:"createdAt"`
}

// Apps is GET /v1/internal/apps (ir apps): the host first, this node's app (with a public origin),
// the apps; the logins of this node; the invites not taken. Public: any caller gets
// the apps (names, types, avatars, online, computers) and the approved logins; their 访客模式 and
// usage, the logins waiting and the invites only one that manages (Full).
type Apps struct {
	Apps    []App           `json:"apps"`
	Logins  []Login         `json:"logins"`
	Invites []PendingInvite `json:"invites"`
	Full    bool            `json:"full,omitempty"`
	// Links: the Links out to other Iridiums (docs/link.md), to one that may make them.
	Links []ServerLink `json:"links,omitempty"`
	// Joined: the Iridiums this computer is a computer of (GET /v1/internal/joined), to the same.
	Joined []Joined `json:"joined,omitempty"`
	// OwnName: this Iridium's own name, which a Link asks by at another unless given one; to the same.
	OwnName string `json:"ownName,omitempty"`
	// PendingPeerGrants: cross-node invite grants waiting to sync or failed on peer delivery (managers only).
	PendingPeerGrants []PendingPeerGrant `json:"pendingPeerGrants,omitempty"`
}

// Me is GET /v1/internal/me: who calls. App: the app (Node for a browser and for this machine's
// own window, ir and page logged in as a person; HostID for them as no one); Login: the login of
// it. ID is the one its usage and rules are kept by.
type Me struct {
	CanBindPasskey bool   `json:"canBindPasskey,omitempty"` // this person may register a credential at the public origin
	Welcome        bool   `json:"welcome,omitempty"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	App            string `json:"app"`
	// Node: this Iridium's node ID (docs/node.md "身份"): its people "<node>/<login>", its agents
	// "<node>/agent:<session>"; the app of its people's logins.
	Node   string `json:"node"`
	Login  string `json:"login,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	// OwnName, OwnAvatar: one of a bound pair (docs/link.md "账号绑定"), Name and Avatar the pair's
	// chosen ones: its own.
	OwnName   string `json:"ownName,omitempty"`
	OwnAvatar string `json:"ownAvatar,omitempty"`
	// Local: by this machine's own way in (its window, ir, the page with no public origin): the
	// host's rights; a person by its local login (Login set), else no one, who speaks nowhere.
	Local   bool     `json:"local,omitempty"`
	Web     bool     `json:"web,omitempty"` // a login of this node
	Master  bool     `json:"master,omitempty"`
	Admin   bool     `json:"admin"`
	Bash    bool     `json:"bash"`
	All     bool     `json:"all,omitempty"`
	Guilds  []int64  `json:"guilds,omitempty"`
	Harness []string `json:"harness,omitempty"`
	// Shell: it may open a shell at this Iridium's own computer (POST internal/terms with no
	// computer), as the server decides it: the page's terminal keys there are drawn by this alone.
	Shell     bool   `json:"shell,omitempty"`
	UsedToday int64  `json:"usedToday"`
	Device    Device `json:"device,omitempty"`
	Public    bool   `json:"public"` // a public origin is set: passkeys are on
	// ViaPublic: this request came through the public address (a login of this node, not this
	// machine's own way in nor its own network): the public address is not turned off from here.
	ViaPublic bool `json:"viaPublic,omitempty"`
}

// NewInvite grants a new login access, or issues another device for Login. What is not said is not
// given (Admin or Bash alone: every Harness).
type NewInvite struct {
	Name    string      `json:"name,omitempty"`
	Admin   bool        `json:"admin,omitempty"`
	Bash    bool        `json:"bash,omitempty"`
	All     bool        `json:"all,omitempty"`
	Guilds  []int64     `json:"guilds,omitempty"`
	Harness []string    `json:"harness,omitempty"`
	Peers   []PeerGrant `json:"peers,omitempty"`
	Login   string      `json:"login,omitempty"`
}

// EditInvite is PATCH /v1/internal/invites/{id}: updates the host grant and optionally replaces
// pending cross-node grants (Peers == nil preserves existing peer grants).
type EditInvite struct {
	Admin   bool         `json:"admin,omitempty"`
	Bash    bool         `json:"bash,omitempty"`
	ICU     bool         `json:"icu,omitempty"`
	All     bool         `json:"all,omitempty"`
	Guilds  []int64      `json:"guilds,omitempty"`
	Harness []string     `json:"harness,omitempty"`
	Peers   *[]PeerGrant `json:"peers,omitempty"`
}

// Invite is a new invite of this node. URL holds the secret: only a login of this node (or a person's
// ir at the host) sees it.
type Invite struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expiresAt"`
}

// NewApp is POST /v1/internal/apps: a new Bot, a login of this node as a person's is, the caller
// its owner (kumo, 2026-12-24); answered with the App, no TOKEN yet (AppToken gives it one).
type NewApp struct {
	Name       string `json:"name"`
	Color      Color  `json:"color,omitempty"`
	Appearance string `json:"appearance,omitempty"`
	// Secret: an agent's call (202, a need a person allows): the credential the Bot's TOKEN is
	// stored as, never shown to it (ir run --secret); none said: <NAME>_TOKEN.
	Secret string `json:"secret,omitempty"`
}

// RenewAppToken is POST /v1/internal/apps/{id}/token's body, an agent's alone: the credential the
// new TOKEN is stored as (NewApp.Secret).
type RenewAppToken struct {
	Secret string `json:"secret,omitempty"`
}

// AppToken answers POST /v1/internal/apps/{id}/token: the Bot's new TOKEN, shown this once; the
// old one, if any, is void and its connections are closed. DELETE takes the TOKEN away.
type AppToken struct {
	Token string `json:"token"`
}

// NeedKind is what a Need waits for a person to decide.
type NeedKind string

const (
	NeedAppJoin   NeedKind = "app_join"   // an app asks to pair: a computer, or a program for a Bot (NeedAnswer.Bot)
	NeedInvite    NeedKind = "invite"     // an agent's ir invite
	NeedSecretSet NeedKind = "secret_set" // an agent's ir secret set: a person types the value
	NeedSecretUse NeedKind = "secret_use" // an agent's ir run with credentials
	// An agent's new Bot, or a Bot's new TOKEN: the TOKEN stored as the credential
	// Need.Secrets[0], never shown to it (kumo, 2026-12-02). Need.App: app_token's Bot.
	NeedAppMake  NeedKind = "app_make"
	NeedAppToken NeedKind = "app_token"
	// NeedComputerGrant: a computer turned down an agent's request (command lines off there, a
	// path outside its folders): allowed, the computer asks the person at its terminal. (Before
	// 0.3: machine_grant.)
	NeedComputerGrant NeedKind = "computer_grant"
	// NeedComputerJoin, NeedComputerLeave: an agent asks that this computer join another Iridium
	// as a computer there (Name: its address), or leave it (POST, DELETE /v1/internal/joined).
	NeedComputerJoin  NeedKind = "computer_join"
	NeedComputerLeave NeedKind = "computer_leave"
	// NeedAsk: a session's question, approval or plan (Card), for whoever may use the session;
	// answered through the card (POST /v1/internal/button), not POST /v1/internal/needs/{id}.
	NeedAsk NeedKind = "ask"
	// NeedLinkBind: a login of a linked node asks the login Need.Login here to be bound to it
	// (docs/link.md "账号绑定"; Need.Bind); that login alone sees and answers it.
	NeedLinkBind NeedKind = "link_bind"
	// NeedLinkConfirm is an incoming Link v2 request for a local administrator.
	NeedLinkConfirm NeedKind = "link_confirm"
	// NeedLinkAccess: a login of a linked node asks a local administrator for additional Link
	// permissions (Harness kinds, shared groups, or Member access; Need.LinkAccess).
	NeedLinkAccess NeedKind = "link_access"
	// NeedLinkOffer: an inbound-only linked node offers an outbound Link share back over the
	// existing connection for a local administrator to confirm (Need.LinkOffer).
	NeedLinkOffer NeedKind = "link_offer"
	// NeedComputerNode: a linked Iridium uses Computer in a turn of a third node's person
	// (Need.ComputerNode): its owner alone sees and answers whether that one may say so.
	NeedComputerNode NeedKind = "computer_node"
	// NeedConnect: the desktop app of one with no login here applies for one, or to share its
	// computer (Need.Connect; docs/app.md "申请连接"), or a login page here for one (docs/web.md
	// "申请账号"). It waits till it is answered or taken back.
	NeedConnect NeedKind = "connect"
	// NeedComputerConnect: an agent asks a person in its channel to authorize connecting their
	// personal computer to this Iridium (Need.ComputerConnect; POST /v1/internal/computers/connect).
	NeedComputerConnect NeedKind = "computer_connect"
)

// Need is what waits for a person (docs/api.md "需要"): an app's or a login's request,
// or what an agent's ir asked for that only a person may give. It waits in the carried state
// "needs" till the host or a login of this node not a guest answers it. No secrets.
type Need struct {
	// Local routing only. Never accept a task binding from a client.
	GrantTurn   string     `json:"-"`
	GrantInput  string     `json:"-"`
	ResumeID    string     `json:"-"` // independent of the card ID and any confirmation token
	CommandTerm string     `json:"-"` // a live terminal is waiting for the decision
	ReturnLink  string     `json:"returnLink,omitempty"`
	ReturnScope *LinkScope `json:"returnScope,omitempty"`
	ReturnWho   string     `json:"returnWho,omitempty"`
	ID          string     `json:"id"`
	Kind        NeedKind   `json:"kind"`
	// Name: the invite's name; secret_set: the secret's; app_join: the name the asker says.
	Name      string `json:"name,omitempty"`
	Asker     string `json:"asker"`             // who asked (the app or login, or 主机)
	Session   string `json:"session,omitempty"` // the session whose agent asked, if known
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	// secret_set: the note it was asked with (else the stored one's), and whether one by that
	// name is stored (it is replaced).
	Note    string `json:"note,omitempty"`
	Replace bool   `json:"replace,omitempty"`
	// secret_use: the secrets, the command's opening (as written: {{NAME}}), and whether one of
	// them is confirmed every time (no "this session").
	Secrets []string `json:"secrets,omitempty"`
	Command string   `json:"command,omitempty"`
	Always  bool     `json:"always,omitempty"`
	// app_join: the code both sides show, and what the app says of itself.
	Code string       `json:"code,omitempty"`
	Pair *PairRequest `json:"pair,omitempty"`
	// computer_grant: the computer (its app's ID; Name its name), and what it would give: command
	// lines (Shell), or the folder Path (its own path).
	Computer string `json:"computer,omitempty"`
	Shell    bool   `json:"shell,omitempty"`
	Path     string `json:"path,omitempty"`
	// App: app_token, the Bot whose TOKEN.
	App *App `json:"app,omitempty"`
	// Login: link_bind, the login of this node asked.
	Login string `json:"login,omitempty"`
	// Card: ask, the ask as a card (its id "ask:<session>:<request>" is the need's). Origin: ask,
	// the app or login of this node that began the turn, if known.
	Card   *Card  `json:"card,omitempty"`
	Origin string `json:"origin,omitempty"`
	// Channels: invite, the channels the asking agent was called in, which a guest it
	// makes enters unless the answer says other ones.
	Channels []string `json:"channels,omitempty"`
	// Bind: link_bind, the pair asked.
	Bind *BindNeed `json:"bind,omitempty"`
	// LinkAccess: link_access, the cross-node permission request.
	LinkAccess *LinkAccessAsk `json:"linkAccess,omitempty"`
	// LinkOffer: link_offer, an outbound share offer over an existing inbound Link.
	LinkOffer *LinkOfferAsk `json:"linkOffer,omitempty"`
	// ComputerNode: computer_node, the linked Iridium asking and whom it names.
	ComputerNode *ComputerNodeAsk `json:"computerNode,omitempty"`
	// Connect: connect, what is applied for (Name: who applies; Code: both sides show).
	Connect *ConnectAsk `json:"connect,omitempty"`
	// ComputerConnect: computer_connect, the target member, server and requested permissions.
	ComputerConnect *ComputerConnectAsk `json:"computerConnect,omitempty"`
}

// ComputerConnectAsk is the payload of a computer_connect Need: an agent asks Target to authorize
// connecting a personal computer to Server.
type ComputerConnectAsk struct {
	Target     string `json:"target"`
	TargetName string `json:"targetName"`
	Server     string `json:"server"`
	Origin     string `json:"origin,omitempty"`
	OriginName string `json:"originName,omitempty"`
	Shell      bool   `json:"shell"`
	Path       string `json:"path,omitempty"`
	Note       string `json:"note,omitempty"`
}

// NewComputerConnect is POST /v1/internal/computers/connect.
type NewComputerConnect struct {
	Who     string `json:"who,omitempty"`
	Shell   *bool  `json:"shell,omitempty"`
	Path    string `json:"path,omitempty"`
	Note    string `json:"note,omitempty"`
	Channel string `json:"channel,omitempty"`
}

// JoinCodeAsk is the optional body of POST /v1/internal/computers/code when minting a code for an
// open computer_connect Need.
type JoinCodeAsk struct {
	Need        string `json:"need,omitempty"`
	Computer    string `json:"computer,omitempty"`
	ShareOrigin bool   `json:"shareOrigin,omitempty"`
}

// ConnectAsk is an application: Way "use" (a login here), "share" (the applicant's computer linked
// here) or "both". Computer: its name; OS: darwin, windows or linux, if said; Node: its Iridium's
// node ID, where it is shared. Page: made on a login page here, which says no computer: Browser it
// is ("Android · Chrome"), Place its country ("JP"), each if known.
type ConnectAsk struct {
	Way      string `json:"way"`
	Computer string `json:"computer"`
	OS       string `json:"os,omitempty"`
	Node     string `json:"node,omitempty"`
	Page     bool   `json:"page,omitempty"`
	Browser  string `json:"browser,omitempty"`
	Place    string `json:"place,omitempty"`
}

// ComputerNodeAsk is the linked Iridium Node using an owner's computer for Who, a person of
// another node ("<node>/<login>").
type ComputerNodeAsk struct {
	Node     string `json:"node"`
	NodeName string `json:"nodeName,omitempty"`
	Who      string `json:"who"`
	WhoName  string `json:"whoName,omitempty"`
}

// ComputerNode is a linked Iridium an owner lets use their computers for other nodes' people
// (allowed on a computer_node card; DELETE /v1/internal/computers/nodes/{node} takes it back).
type ComputerNode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	At   int64  `json:"at"`
}

// NewLinkAccessAsk is POST /v1/internal/nodes/{node}/ask-access.
type NewLinkAccessAsk struct {
	Harness []string `json:"harness,omitempty"`
	Groups  bool     `json:"groups,omitempty"`
	Admin   bool     `json:"admin,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// LinkAccessAsk describes a cross-node permission request from Who on Peer to a linked Iridium.
type LinkAccessAsk struct {
	Peer    string   `json:"peer"`
	Node    string   `json:"node,omitempty"`
	Who     string   `json:"who"`
	WhoName string   `json:"whoName,omitempty"`
	Avatar  string   `json:"avatar,omitempty"`
	Harness []string `json:"harness,omitempty"`
	Groups  bool     `json:"groups,omitempty"`
	Admin   bool     `json:"admin,omitempty"`
	Note    string   `json:"note,omitempty"`
	At      int64    `json:"at,omitempty"`
}

// NewLinkOfferAsk is POST /v1/internal/nodes/{node}/offer-link.
type NewLinkOfferAsk struct {
	// Member: the login that accepts gets Member on this Iridium.
	Member  bool     `json:"member,omitempty"`
	Harness []string `json:"harness,omitempty"`
	All     bool     `json:"all,omitempty"`
	Groups  []int64  `json:"groups,omitempty"`
}

// LinkOfferAsk describes an outbound share offer sent over an existing ReceiveOnly Link.
type LinkOfferAsk struct {
	Member  bool     `json:"member,omitempty"`
	Peer    string   `json:"peer"`
	Node    string   `json:"node,omitempty"`
	Who     string   `json:"who"`
	WhoName string   `json:"whoName,omitempty"`
	Avatar  string   `json:"avatar,omitempty"`
	Harness []string `json:"harness,omitempty"`
	All     bool     `json:"all,omitempty"`
	Groups  []int64  `json:"groups,omitempty"`
	At      int64    `json:"at,omitempty"`
}

// PeerLinkAccess is POST /v1/internal/link/asks over a Link connection.
type PeerLinkAccess struct {
	Op        string   `json:"op"` // ask, drop, done, offer, offer_drop, offer_done
	From      string   `json:"from"`
	Name      string   `json:"name,omitempty"`
	Harness   []string `json:"harness,omitempty"`
	Groups    bool     `json:"groups,omitempty"`
	All       bool     `json:"all,omitempty"`
	GroupList []int64  `json:"groupList,omitempty"`
	Admin     bool     `json:"admin,omitempty"`
	Note      string   `json:"note,omitempty"`
	Allowed   bool     `json:"allowed,omitempty"`
}

// Needs is the carried state "needs" (GET /v1/internal/needs): the pending ones, oldest first, as the
// caller may see them: applications for a person or the host, asks of the sessions it
// may use.
type Needs struct {
	Pending []Need `json:"pending"`
	// Applied: the applications (NeedConnect) made while Settings.Apply is off, for who would answer
	// them: not among Pending, so nothing counts or tells of them; denied (deleted), never allowed.
	Applied []Need `json:"applied,omitempty"`
	// EscalatedAt: latest timestamp (ms) an agent approver escalated a permission ask, so clients
	// refresh GET internal/approvals immediately.
	EscalatedAt int64 `json:"escalatedAt,omitempty"`
}

// ComputerGrant is POST /v1/internal/computers/{id}/grant: command lines on (asked at that
// computer) or off (Shell; nil: as they are), and more folders it serves files under (Roots, its
// own whole paths; asked there). Only: Roots are all its folders after (none: all of them), what
// is wider asked there, what is narrower not.
type ComputerGrant struct {
	Shell *bool    `json:"shell,omitempty"`
	Files *bool    `json:"files,omitempty"`
	CU    *bool    `json:"cu,omitempty"`
	Roots []string `json:"roots,omitempty"`
	Only  bool     `json:"only,omitempty"`
}

// NeedAnswer is a person's answer to a Need (POST /v1/internal/needs/{id}).
type NeedAnswer struct {
	All   bool `json:"all,omitempty"`
	Allow bool `json:"allow"`
	// Back: an earlier Iridium's pairing (app_join) allowed with a Link back to it.
	Back bool `json:"back,omitempty"`
	// Bot: a program's pairing (app_join) allowed: the ID of the Bot it connects as, one no
	// program has connected to yet.
	Bot string `json:"bot,omitempty"`
	// Make: in place of Bot, the name of a new one, made as it is allowed.
	Make string `json:"make,omitempty"`
	// Member: allowing a Link request, or an application for a login, also gives who asked Member
	// on this Iridium.
	Member bool `json:"member,omitempty"`
	// GitHubNode: a link_bind of two logins with different GitHub accounts: whose the pair acts by.
	GitHubNode string `json:"githubNode,omitempty"`
	// Value: secret_set's value, typed by the person; stored, never given back.
	Value string `json:"value,omitempty"`
	// ForSession: secret_use allowed for the rest of the session (till it stops).
	ForSession bool `json:"forSession,omitempty"`
	// Channels: an invite's, the ones a guest it makes enters; a program's, the ones its Bot joins.
	Admin    bool     `json:"admin,omitempty"`
	Bash     bool     `json:"bash,omitempty"`
	Guilds   []int64  `json:"guilds,omitempty"`
	Harness  []string `json:"harness,omitempty"`
	Channels []string `json:"channels,omitempty"`
	// Computer, ShareOrigin: computer_connect answered with an already-online computer owned by the
	// caller, optionally granting the turn's initiator (ComputerConnect.Origin) use of it.
	Computer    string `json:"computer,omitempty"`
	ShareOrigin bool   `json:"shareOrigin,omitempty"`
}

// PairRequest is what an app says of itself asking to pair (POST /v1/internal/pair; no login): its name,
// what it is shown as, and what it wants. An executor (Lite Bash) says its machine too. Shell is
// what it means to say in its hello (Computer's), so the card tells whether command lines would run
// there; the dsh plugin says NoShell and AgentShell instead (shell: AgentShell without NoShell),
// which the Iridium turns into Shell. Home, as its hello will say it. Agents, MachineID: the dsh
// plugin says them, neither taken: a computer is its files and command lines (kumo, 2026-12-04),
// each pairing a new app, never told apart as on one machine (docs/node.md "名字").
type PairRequest struct {
	Name       string      `json:"name"`
	Type       string      `json:"type,omitempty"` // iridium: another Iridium; one that says OS is a computer; any other, a program for a Bot
	OS         string      `json:"os,omitempty"`   // windows | darwin | linux
	Arch       string      `json:"arch,omitempty"`
	Program    string      `json:"program,omitempty"`
	Agents     []ExecAgent `json:"agents,omitempty"`
	Shell      *bool       `json:"shell,omitempty"`
	NoShell    bool        `json:"noShell,omitempty"`
	AgentShell bool        `json:"agentShell,omitempty"`
	Home       string      `json:"home,omitempty"`
	MachineID  string      `json:"machineId,omitempty"`
	// Make: a program's: a new Bot by Name is meant, not one there. Channel: the channel its Bot is
	// to join, by its ID or as its person wrote it.
	Make    bool   `json:"make,omitempty"`
	Channel string `json:"channel,omitempty"`
	// Login: the person of another Iridium who asks for the Link.
	Login *PairLogin `json:"login,omitempty"`
	// JoinCode: a computer's join code (POST /v1/internal/computers/code, in the line the page
	// gave): it is that code's maker's computer at once, nobody asked; never kept or shown.
	JoinCode string `json:"joinCode,omitempty"`
	// Logins: the logins another Iridium offers (docs/link.md), approved with it, each by the
	// ID it says; not a computer's.
	Logins []PairLogin `json:"logins,omitempty"`
	// Node: another Iridium's own node ID (docs/node.md "身份"): its app here has it for its ID;
	// paired again, that app is kept, its TOKEN renewed.
	Node string `json:"node,omitempty"`
	// Back: another Iridium's own address, where the one that allows it may link back to it
	// (docs/link.md "双向"); "" it has none others reach.
	Back string `json:"back,omitempty"`
}

// PairLogin is a login a pairing Iridium says. Name: ID when not given.
type PairLogin struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// ExecAgent is an agent an executor has. Off: turned off at that app (Computer's only).
// Sync: non-nil when the agent supports "sync new sessions" on that computer.
// PathNeeded/Path: manual install path fallback on the host computer when the host app
// is neither connected nor auto-discovered.
type ExecAgent struct {
	Agent      string `json:"agent"`
	Version    string `json:"version,omitempty"`
	Sync       *bool  `json:"sync,omitempty"`
	PathNeeded bool   `json:"pathNeeded,omitempty"`
	Path       string `json:"path,omitempty"`
}

// ComputerAgentConfig is PUT /v1/internal/computers/{id}/{agent}/config.
type ComputerAgentConfig struct {
	Sync *bool   `json:"sync,omitempty"`
	Path *string `json:"path,omitempty"`
}

// ComputerAgentState answers PUT /v1/internal/computers/{id}/{agent}/config.
type ComputerAgentState struct {
	Sync       *bool  `json:"sync,omitempty"`
	PathNeeded bool   `json:"pathNeeded,omitempty"`
	Path       string `json:"path,omitempty"`
}

// ExternalSession is an unsynced session found on demand in an external host app
// (GET /v1/internal/external/sessions) and passed to POST /v1/internal/external/adopt.
type ExternalSession struct {
	ID        string `json:"id"`
	Agent     Agent  `json:"agent"`
	Cwd       string `json:"cwd,omitempty"`
	Title     string `json:"title,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
	Archived  bool   `json:"archived,omitempty"`
}

// Pairing answers a pairing request: the code to show, and the request to ask after.
type Pairing struct {
	Confirm string `json:"confirm,omitempty"`
	Code    string `json:"code"`
	Request string `json:"request"`
}

// Joined is this computer as a computer of another Iridium (GET /v1/internal/joined): that
// Iridium's address, and the join as it is: connected, else what it last said (配对码 ABC-DEF,
// 已断开, …).
type Joined struct {
	URL       string `json:"url"`
	Host      string `json:"host"`
	Connected bool   `json:"connected"`
	Status    string `json:"status,omitempty"`
}

// NewJoined is POST /v1/internal/joined: the Iridium to join (its address).
type NewJoined struct {
	Address string `json:"address"`
}

// JoinCode is POST /v1/internal/computers/code: a code for one computer to join as the caller's
// own (PairRequest.JoinCode), once, till ExpiresAt.
type JoinCode struct {
	Code      string `json:"code"`
	ExpiresAt int64  `json:"expiresAt"`
}

// PairState is how a pairing request stands (GET /v1/internal/pair/{request}): pending, allowed (with the
// TOKEN, given once), denied or expired.
type PairState struct {
	Master *PairLogin `json:"master,omitempty"`
	Status string     `json:"status"`
	Token  string     `json:"token,omitempty"`
	// Login: allowed, a program: the ID of the Bot it connects as (Name: its name), Endpoint: the
	// address it connects at, Channels: those that Bot is in.
	Login    string       `json:"login,omitempty"`
	Endpoint string       `json:"endpoint,omitempty"`
	Channels []BotChannel `json:"channels,omitempty"`
	// LinkBack: allowed, the Iridium that allowed it links back (docs/link.md "双向"): it is
	// handed a TOKEN for that (POST /v1/internal/pair/back). Back: the logins it offers in turn
	// (none: linked all the same).
	LinkBack bool `json:"linkBack,omitempty"`
	// Name: allowed by an Iridium, what it is called: who allowed it there (kumo, 2026-12-05: an
	// Iridium is named as a person is, never by its address).
	Name string      `json:"name,omitempty"`
	Back []PairLogin `json:"back,omitempty"`
	// Node: allowed by an Iridium, its node ID: its app at the asker has it for its ID.
	Node string `json:"node,omitempty"`
}

// NeedState is how a Need went, as the asker sees it: never a secret.
type NeedState struct {
	ID        string   `json:"id"`
	Kind      NeedKind `json:"kind"`
	State     string   `json:"state"` // pending | allowed | denied | expired | failed
	Name      string   `json:"name,omitempty"`
	ExpiresAt int64    `json:"expiresAt,omitempty"` // allowed invite: until when the link works
	Error     string   `json:"error,omitempty"`
	// App, Secret, Endpoint: an allowed app_make or app_token: the app's ID, the credential its
	// TOKEN is stored as, the Satori address to connect at. Never the TOKEN.
	App      string `json:"app,omitempty"`
	Secret   string `json:"secret,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
}

// NeedReply answers the one that allowed a Need: the secret is for it alone.
type NeedReply struct {
	NeedState `tstype:",extends"`
	Invite    *Invite `json:"invite,omitempty"`
}

// Pending is the reply to what must wait for a person (an agent's ir invite, an app's change): 202.
type Pending struct {
	Need Need `json:"need"`
}

// SetPublic is PUT /v1/internal/public: ListenAll given, where the daemon listens (127.0.0.1 or
// 0.0.0.0, its port kept) alone; else the public address, Origin ("" none). Whether others log in
// follows from both (PublicState.Gated).
type SetPublic struct {
	Origin    string `json:"origin"`
	ListenAll *bool  `json:"listenAll,omitempty"`
}

// LocalWindow answers POST /v1/internal/public/local (the host's own ir on the socket): the way in
// for this machine's own window while the public address is on (docs/public.md "本机窗口").
type LocalWindow struct {
	// Link is this machine's address with a one-time code: opened within Expires (Unix ms), once,
	// it gives the browser the local window's cookie.
	Link    string `json:"link"`
	Expires int64  `json:"expires"`
	// Cookie is that cookie's name and value, for a window set up on this machine (the desktop
	// app's); never shown.
	Cookie      string `json:"cookie"`
	CookieValue string `json:"cookieValue"`
}

// PublicState is GET /v1/internal/public.
type PublicState struct {
	// Gated: anyone but this machine's window logs in (an address set, or listening past
	// loopback: config.Gated).
	Gated  bool   `json:"gated"`
	Origin string `json:"origin,omitempty"`
	// Listen is the current TCP listen address (e.g. "127.0.0.1:7810" or "0.0.0.0:7810").
	Listen string `json:"listen,omitempty"`
	// ListenAll reports whether Listen binds all interfaces (0.0.0.0 / :: / "").
	ListenAll bool `json:"listenAll,omitempty"`
	Passkeys  bool `json:"passkeys"` // some login of this node has a passkey
	// Method is how the public address is had: "cloudflare" or "url"; "" when off.
	Method string `json:"method,omitempty"`
	// Tunnel: Iridium's Cloudflare tunnel runs (Method cloudflare).
	Tunnel bool `json:"tunnel,omitempty"`
	// Flow is turning it on, step by step (docs/public.md "步骤"); also the hub's "public".
	Flow PublicFlow `json:"flow"`
}

// PublicFlow is the way to a public address being made: its steps and where it is.
type PublicFlow struct {
	Method string       `json:"method,omitempty"` // "cloudflare" or "url"; "": not begun
	Steps  []PublicStep `json:"steps"`
	// Running: a step is at work; Done: all done, the address is set.
	Running bool `json:"running,omitempty"`
	Done    bool `json:"done,omitempty"`
	// Link is Cloudflare's login link while it waits for it.
	Link string `json:"link,omitempty"`
	// Ask: the subdomain is asked for (PublicAnswer), this the answer offered; Domain the
	// domain it goes under.
	Ask    string `json:"ask,omitempty"`
	Domain string `json:"domain,omitempty"`
	// Local is where a reverse proxy or a tunnel of one's own sends requests (Method url).
	Local string `json:"local,omitempty"`
	URL   string `json:"url,omitempty"`
}

// PublicStep is one step: cloudflared, login, host, tunnel, check.
type PublicStep struct {
	Key   string `json:"key"`
	State string `json:"state"` // wait, run, ask, done, fail
	// Note is the step's word at its right: a version, a domain, an address; or a code, with a
	// number after a space for some, each page and ir saying it in its own language: running,
	// checking <seconds>, download_failed, unauthorized, no_domain, dns_taken, bad_name, error,
	// not_address, not_https, timeout, unreachable <status>, not_this, not_outside,
	// forwarded_unmarked.
	Note string `json:"note,omitempty"`
}

// StartPublic begins (or goes on with) turning the public address on: Method cloudflare, Host
// the address wanted (its subdomain not asked); Method url, URL the address one has.
type StartPublic struct {
	Method string `json:"method"`
	Host   string `json:"host,omitempty"`
	URL    string `json:"url,omitempty"`
}

// PublicAnswer answers the subdomain asked for.
type PublicAnswer struct {
	Host string `json:"host"`
}

// CallComputer is a place at the Iridium a call came from that the call's person may use there
// (session.Call's Computers): a computer by its name there, or its host (Name "").
type CallComputer struct {
	ID      string `json:"-"` // Stable target within a bound peer. Never part of the agent prompt.
	Name    string `json:"name,omitempty"`
	OS      string `json:"os,omitempty"`
	Offline bool   `json:"offline,omitempty"`
}

// OwnName is PUT /v1/internal/name, and its answer: this Iridium's own name as a node
// (Apps.ownName, docs/node.md "名字").
type OwnName struct {
	Name string `json:"name"`
}
