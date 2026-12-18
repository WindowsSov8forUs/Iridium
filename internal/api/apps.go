package api

import (
	"encoding/json"
	"slices"
)

// Apps and their logins (0.2, docs/next/k_glossary.md "应用"): an app connects with its TOKEN (a dsh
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

// App is an app as listed, or the host (Host) or this node's app (Web) beside them. No secrets.
type App struct {
	Received  *LinkAccess   `json:"received,omitempty"`  // the incoming grant visible to this login
	LinkGrant *MachineGrant `json:"linkGrant,omitempty"` // nil until a peer advertises its access policy
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Type      string        `json:"type,omitempty"`   // computer (it paired as one, saying its system), else what it is shown as (bot…)
	Avatar    string        `json:"avatar,omitempty"` // URL for <img src>
	// Host: the host, listed with the apps but not managed. Web: this node's app, the built-in one
	// (its logins people).
	Host   bool `json:"host,omitempty"`
	Web    bool `json:"web,omitempty"`
	Logins int  `json:"logins,omitempty"` // this node's app: its logins
	// Online: it can be used now, one meaning for every app: a computer's executor connected, a
	// Bot's connection (Connections), this node's login online in some browser; the host always.
	// Written out false too.
	Online bool `json:"online"`
	// Far: another Iridium that takes seats (its agents added to a channel as agents are, POST
	// internal/channels/{id}/far): it is connected and said so. Shares: the logins it shares here,
	// each a role or a kind of agent of its own.
	Far    bool     `json:"far,omitempty"`
	Shares []string `json:"shares,omitempty"`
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
	// (Login.Device). Not another app's: a computer or a Bot has no device (k_glossary "电脑").
	Device Device `json:"device,omitempty"`
	// Computer: a computer (docs/next/k_glossary.md "电脑"): the host's own, or what an app that
	// runs agents or command lines (an executor: Lite Bash, a dsh plugin) last said in its hello;
	// nil for any other app.
	Computer *Computer `json:"computer,omitempty"`
	// Owner: whose computer it is, the login of this node that allowed its pairing (or set it later,
	// PUT /v1/internal/apps/{id}/owner); one there before 2026-11-30, the first login's; nil for one
	// paired at the host since, and for any app not a computer.
	Owner *AppOwner `json:"owner,omitempty"`
	// Users: the logins of this node (IDs) a computer is shared with besides its owner
	// through the machine roster ("*": every login with host bash). The owner can see all shares.
	Users         []string `json:"users,omitempty"`
	ManagedLogins bool     `json:"managedLogins,omitempty"`
}

// AppOwner is a computer's owner: a login of this node, by its ID and its name now.
type AppOwner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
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
// or "*" every kind; nil in a write keeps what the row has, a new row every kind) and whether it
// may offer what it uses over a Link (ShareLink). Admin is 管理成员: Bash and every group with it.
type MachineGrant struct {
	Admin     bool     `json:"admin,omitempty"`
	Bash      bool     `json:"bash,omitempty"`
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
	All       bool     `json:"all,omitempty"`
	Guilds    []int64  `json:"guilds,omitempty"`
	Harness   []string `json:"harness,omitempty"`
	ShareLink bool     `json:"shareLink,omitempty"`
}

type MachineAccess struct {
	Master string          `json:"master"`
	Users  []MachineMember `json:"users"`
}

type SetMaster struct {
	Who string `json:"who"`
}

// LocalLogin is POST /v1/internal/local/login (docs/node.md "本机"): this machine's own window or
// ir logs in as a person, a local login of theirs (本机登录). Login: an approved login of this node,
// by its ID or name; else Name: the login of that name, or a new one so named (Avatar its face);
// neither: the one login not a guest there is, or a new one named after the system account.
type LocalLogin struct {
	Login  string `json:"login,omitempty"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	// Window: the desktop app asks for its window, over the socket (its device is this computer,
	// not its ir).
	Window bool `json:"window,omitempty"`
}

// LocalLoginReply is the local login made, or the one asked about (GET): its login, the
// device's login it is (Device), and to ir on the socket alone, its token (the page gets a cookie).
type LocalLoginReply struct {
	Login  string `json:"login"`
	Name   string `json:"name"`
	Device string `json:"device"`
	Token  string `json:"token,omitempty"`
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
	// Roots: the folders it serves files under (its own paths); none: all but its keys and logins,
	// or not known (Grant false).
	Roots []string `json:"roots,omitempty"`
	// Grant: it takes a grant (POST /v1/internal/machines/{id}/grant): Shell and Roots widened from
	// here, confirmed at its terminal.
	Grant bool `json:"grant,omitempty"`
	// Latency: the connection's last round trip (ms), by its heartbeat; 0 not known.
	Latency int64 `json:"latency,omitempty"`
	// Program: what connects it, as its hello says (Lite Bash and its version).
	Program string `json:"program,omitempty"`
	// Stale: its executor's release (Program's) when older than this Iridium's, which it follows
	// as what runs there ends; "" not older, or not one of Iridium's (the dsh plugin).
	Stale string `json:"stale,omitempty"`
}

// TypeComputer is the type of an app that paired as a computer (PairRequest.OS said).
const TypeComputer = "computer"

// Login is a login of an app as listed: this node's (a person), a browser with a passkey; another
// app's, as it spoke (Satori-User-ID), waiting till approved (ApprovedAt 0). No secrets.
type Login struct {
	App    string `json:"app"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	// OwnName, OwnAvatar: a login of a bound pair (docs/link.md "账号绑定"), shown by the pair's
	// chosen name and face: its own, which its profile edits.
	OwnName   string `json:"ownName,omitempty"`
	OwnAvatar string `json:"ownAvatar,omitempty"`
	Passkeys  int    `json:"passkeys,omitempty"`
	Sessions  int    `json:"sessions,omitempty"` // browsers logged in
	// Online: open in some browser now, Connections of them; false written out too.
	Online      bool   `json:"online"`
	Connections int    `json:"connections,omitempty"`
	CreatedAt   int64  `json:"createdAt,omitempty"`
	LastSeenAt  int64  `json:"lastSeenAt,omitempty"`
	ApprovedAt  int64  `json:"approvedAt,omitempty"` // 0: waits to be approved
	UsedToday   int64  `json:"usedToday"`
	Device      Device `json:"device,omitempty"`
	// Host grants, visible to its managers.
	Master bool    `json:"master,omitempty"`
	Admin  bool    `json:"admin,omitempty"`
	Bash   bool    `json:"bash,omitempty"`
	All    bool    `json:"all,omitempty"`
	Guilds []int64 `json:"guilds,omitempty"`
	// Of a login of this node: Authenticator, it has one (身份验证器); RenewLocked, wrong codes stopped
	// some device of it from renewing (for an hour, or till one not a guest unlocks it:
	// …/devices/{device}/unlock).
	Authenticator bool `json:"authenticator,omitempty"`
	RenewLocked   bool `json:"renewLocked,omitempty"`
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
// 续期 (renew), 命令行 (cli); "" from before.
type DeviceVia string

const (
	ViaIssue   DeviceVia = "issue"
	ViaDevice  DeviceVia = "device"
	ViaPasskey DeviceVia = "passkey"
	ViaRenew   DeviceVia = "renew"
	ViaCLI     DeviceVia = "cli" // 命令行: ir at a terminal (ir login); only what the chat uses
)

// DeviceLogin is a device's login (设备登录) of a login of this node, as listed: 180 days from when it
// was made (Bound: its device holds a key of its own; not: 未绑定, the browser's session only;
// Legacy: from before device keys, bound as it is next used).
type DeviceLogin struct {
	ID       string    `json:"id"`
	Platform string    `json:"platform,omitempty"` // its browser ("Mac · Chrome"), or the desktop app's computer
	Device   Device    `json:"device,omitempty"`
	Via      DeviceVia `json:"via,omitempty"`
	App      bool      `json:"app,omitempty"`   // the desktop app
	Place    string    `json:"place,omitempty"` // its country as it came (ISO 3166 code), "" not known
	Bound    bool      `json:"bound"`
	Legacy   bool      `json:"legacy,omitempty"`
	Current  bool      `json:"current,omitempty"` // the one asking
	Expired  bool      `json:"expired,omitempty"` // its 180 days are over: kept for 续期
	// RenewLockedUntil: wrong codes stopped its renewal till then (ms; 0 not).
	RenewLockedUntil int64 `json:"renewLockedUntil,omitempty"`
	CreatedAt        int64 `json:"createdAt"`
	LastSeenAt       int64 `json:"lastSeenAt"`
	ExpiresAt        int64 `json:"expiresAt"`
}

// Devices is GET /v1/internal/apps/{app}/logins/{login}/devices: its devices' logins (newest
// first), the links issued for it not used yet, its authenticator, whether it may bind a passkey
// and an authenticator (MayBind: it is the one asking, in person).
type Devices struct {
	Devices         []DeviceLogin `json:"devices"`
	Links           []IssuedLink  `json:"links"`
	Authenticator   bool          `json:"authenticator"`
	AuthenticatorAt int64         `json:"authenticatorAt,omitempty"`
	MayBind         bool          `json:"mayBind,omitempty"`
}

// AuthenticatorSetup answers POST …/authenticator: a new secret to bind, shown this once (its
// text, its otpauth:// URI and that as a QR code); bound as a code from it is given (PUT).
type AuthenticatorSetup struct {
	Secret    string `json:"secret"`
	URI       string `json:"uri"`
	QR        string `json:"qr,omitempty"`
	ExpiresAt int64  `json:"expiresAt"`
}

// AuthenticatorCode is PUT …/authenticator: a code from the secret just shown.
type AuthenticatorCode struct {
	Code string `json:"code"`
}

// PasskeyDevice is PUT …/passkeys/{id}/device: a device, or "" by the browser it is used in.
type PasskeyDevice struct {
	Device Device `json:"device"`
}

// PendingInvite is a slot for a login of this node not taken yet.
type PendingInvite struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	Setup     bool   `json:"setup,omitempty"` // the first-run link in the state directory
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
}

// Apps is GET /v1/internal/apps (ir apps): the host first, this node's app (with a public origin),
// the apps; the logins of this node; the invites not taken. Public (draft 二「消息」): any caller gets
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
	Local  bool    `json:"local,omitempty"`
	Web    bool    `json:"web,omitempty"` // a login of this node
	Master bool    `json:"master,omitempty"`
	Admin  bool    `json:"admin"`
	Bash   bool    `json:"bash"`
	All    bool    `json:"all,omitempty"`
	Guilds []int64 `json:"guilds,omitempty"`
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

// NewInvite grants a new login access, or issues another device for Login.
type NewInvite struct {
	Name   string  `json:"name,omitempty"`
	Admin  bool    `json:"admin,omitempty"`
	Bash   bool    `json:"bash,omitempty"`
	All    bool    `json:"all,omitempty"`
	Guilds []int64 `json:"guilds,omitempty"`
	Login  string  `json:"login,omitempty"`
}

// Invite is a new invite of this node. URL holds the secret: only a login of this node (or a person's
// ir at the host) sees it.
type Invite struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expiresAt"`
}

// NewApp is POST /v1/internal/apps: an app made by hand (a Bot connecting the standard Satori
// way, its TOKEN filled in there; kumo, 2026-12-02), answered with its Token, shown this once.
type NewApp struct {
	Name string `json:"name"`
	// Secret: an agent's call (202, a need a person allows): the credential its TOKEN is stored
	// as, never shown to it (ir run --secret); none said: <NAME>_TOKEN.
	Secret string `json:"secret,omitempty"`
}

// RenewAppToken is POST /v1/internal/apps/{id}/token's body, an agent's alone: the credential the
// new TOKEN is stored as (NewApp.Secret).
type RenewAppToken struct {
	Secret string `json:"secret,omitempty"`
}

// AppToken answers POST /v1/internal/apps/{id}/token: the app's new TOKEN, shown this once; the
// old one is void and its connections are closed.
type AppToken struct {
	Token string `json:"token"`
}

// Token is an app's new TOKEN, as a pairing allowed gives it to the app alone, or as an app made
// by hand is answered (NewApp).
type Token struct {
	App   App    `json:"app"`
	Token string `json:"token,omitempty"`
	// Login: the ID of the login it was given (Iridium's), the one it speaks as.
	Login string `json:"login,omitempty"`
}

// NeedKind is what a Need waits for a person to decide.
type NeedKind string

const (
	NeedAppJoin   NeedKind = "app_join"   // an app asks to pair (by a name no app has: docs/api.md)
	NeedLoginJoin NeedKind = "login_join" // a login an app spoke as the first time
	NeedInvite    NeedKind = "invite"     // an agent's ir invite
	NeedSecretSet NeedKind = "secret_set" // an agent's ir secret set: a person types the value
	NeedSecretUse NeedKind = "secret_use" // an agent's ir run with credentials
	// An agent's app made by hand, or its new TOKEN: the TOKEN stored as the credential
	// Need.Secrets[0], never shown to it (kumo, 2026-12-02). Need.App: app_token's app.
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
)

// Need is what waits for a person (docs/next/k_glossary.md "需要"): an app's or a login's request,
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
	// Name: the invite's name; secret_set: the secret's; app_join: the name the app asks for;
	// login_join: the login's.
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
	// App: login_join, app_token: the app asking, the app whose TOKEN.
	App *App `json:"app,omitempty"`
	// Login: login_join, the login's ID within App.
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
}

// Needs is the carried state "needs" (GET /v1/internal/needs): the pending ones, oldest first, as the
// caller may see them: applications for a person or the host, asks of the sessions it
// may use.
type Needs struct {
	Pending []Need `json:"pending"`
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
	Roots []string `json:"roots,omitempty"`
	Only  bool     `json:"only,omitempty"`
}

// NeedAnswer is a person's answer to a Need (POST /v1/internal/needs/{id}).
type NeedAnswer struct {
	All   bool `json:"all,omitempty"`
	Allow bool `json:"allow"`
	// Value: secret_set's value, typed by the person; stored, never given back.
	Value string `json:"value,omitempty"`
	// ForSession: secret_use allowed for the rest of the session (till it stops).
	ForSession bool `json:"forSession,omitempty"`
	// Offered: app_join of another Iridium that said where it is (PairRequest.Back):
	// what this Iridium offers there in turn (docs/link.md "双向"); none: nothing offered, linked
	// back all the same.
	Offered []ServerLinkOffer `json:"offered,omitempty"`
	// Groups: the same Iridium's: the folder groups shared there in turn (ServerLink.Groups).
	Groups []int64 `json:"groups,omitempty"`
	// Invite approvals may also name the channel that initiated the request.
	Admin    bool     `json:"admin,omitempty"`
	Bash     bool     `json:"bash,omitempty"`
	Guilds   []int64  `json:"guilds,omitempty"`
	Channels []string `json:"channels,omitempty"`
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
	Type       string      `json:"type,omitempty"` // bot, script…: what an app is shown as; one that says OS is a computer
	OS         string      `json:"os,omitempty"`   // windows | darwin | linux
	Arch       string      `json:"arch,omitempty"`
	Program    string      `json:"program,omitempty"`
	Agents     []ExecAgent `json:"agents,omitempty"`
	Shell      *bool       `json:"shell,omitempty"`
	NoShell    bool        `json:"noShell,omitempty"`
	AgentShell bool        `json:"agentShell,omitempty"`
	Home       string      `json:"home,omitempty"`
	MachineID  string      `json:"machineId,omitempty"`
	// Login: the login it speaks as (Satori-User-ID), approved with it; nil: none (Lite Bash).
	Login *PairLogin `json:"login,omitempty"`
	// JoinCode: a computer's join code (POST /v1/internal/computers/code, in the line the page
	// gave): it is that code's maker's computer at once, nobody asked; never kept or shown.
	JoinCode string `json:"joinCode,omitempty"`
	// Logins: the logins another Iridium offers (docs/link.md), approved with it, each by the
	// ID it says (as a login an app first speaks as later is); not a computer's.
	Logins []PairLogin `json:"logins,omitempty"`
	// Node: another Iridium's own node ID (docs/node.md "身份"): its app here has it for its ID;
	// paired again, that app is kept, its TOKEN renewed.
	Node string `json:"node,omitempty"`
	// Back: another Iridium's own address, where the one that allows it may link back to it
	// (docs/link.md "双向"); "" it has none others reach.
	Back string `json:"back,omitempty"`
}

// PairLogin is the login a pairing app speaks as. Name: ID when not given.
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
	// Login: allowed, the ID Iridium gave the login it asked for (its name what it asked).
	Login string `json:"login,omitempty"`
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
