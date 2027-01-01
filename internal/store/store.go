// Package store is Iridium's database: SQLite through a pure-Go driver, WAL, writes in BEGIN
// IMMEDIATE transactions. It holds only what lies over the sessions found on disk:
// workspaces and who belongs where, pins, colour tags, which sessions are shown, names, the queue
// of messages to send, apps, their logins and their permissions, usage, the event outbox, and the
// credentials, sealed (secrets.go). Never the conversations themselves, nor asks.
package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
)

// Schema is the schema version this binary migrates a database to: how many migrations it has.
func Schema() int { return len(schema) }

// schema is every version's migration, in order; PRAGMA user_version says how many ran. Only
// ever appended to.
var schema = []string{
	// 1
	`CREATE TABLE workspaces (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		path TEXT NOT NULL UNIQUE,
		sort INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	);
	-- manual: dragged there, so discovery never moves it again.
	CREATE TABLE assignments (
		session TEXT PRIMARY KEY,
		workspace INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
		manual INTEGER NOT NULL DEFAULT 0,
		at INTEGER NOT NULL
	);
	CREATE TABLE pins (session TEXT PRIMARY KEY, at INTEGER NOT NULL);
	CREATE TABLE archive (session TEXT PRIMARY KEY, at INTEGER NOT NULL);
	CREATE TABLE names (session TEXT PRIMARY KEY, name TEXT NOT NULL);
	-- Per session settings over the config's: idle_reap in seconds, 0 off, NULL the config's.
	CREATE TABLE session_settings (
		session TEXT PRIMARY KEY,
		idle_reap INTEGER,
		model TEXT,
		mode TEXT
	);
	-- Messages for agents. id: what the agent's record names it by (Claude: the uuid), so the
	-- transcript reader knows which messages Iridium wrote and from whom. state: queued, paused,
	-- sent.
	CREATE TABLE inputs (
		id TEXT PRIMARY KEY,
		session TEXT NOT NULL,
		terminal TEXT NOT NULL,
		text TEXT NOT NULL,
		state TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		sent_at INTEGER
	);
	CREATE INDEX inputs_session ON inputs(session, created_at);
	-- Interactive terminals: panels, plugins, peers, the local ir. Placeholders.
	CREATE TABLE terminals (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		kind TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX terminals_name ON terminals(name COLLATE NOCASE);
	CREATE TABLE permissions (
		terminal TEXT PRIMARY KEY REFERENCES terminals(id) ON DELETE CASCADE,
		rules TEXT NOT NULL
	);
	CREATE TABLE push_subscriptions (
		id INTEGER PRIMARY KEY,
		terminal TEXT NOT NULL,
		endpoint TEXT NOT NULL UNIQUE,
		keys TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	-- One row per turn and model: who asked (terminal), what it cost.
	CREATE TABLE usage (
		id INTEGER PRIMARY KEY,
		at INTEGER NOT NULL,
		terminal TEXT NOT NULL,
		session TEXT NOT NULL,
		agent TEXT NOT NULL,
		model TEXT NOT NULL,
		input INTEGER NOT NULL,
		output INTEGER NOT NULL,
		cache_read INTEGER NOT NULL,
		cache_write INTEGER NOT NULL,
		cost_usd REAL
	);
	CREATE INDEX usage_at ON usage(at);
	-- The plugin events: the only events stored, kept 24 hours for a plugin to read on after it
	-- reconnects (Last-Event-ID).
	CREATE TABLE outbox (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		plugin TEXT NOT NULL,
		chat TEXT NOT NULL,
		type TEXT NOT NULL,
		data TEXT NOT NULL,
		at INTEGER NOT NULL
	);
	CREATE INDEX outbox_plugin ON outbox(plugin, seq);`,
	// 2: session effort, "always allow" rules, push settings by workspace, plugin chat pointers.
	`ALTER TABLE session_settings ADD COLUMN effort TEXT;
	CREATE TABLE allow_rules (
		session TEXT NOT NULL,
		tool TEXT NOT NULL,
		pattern TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (session, tool, pattern)
	);
	-- workspace 0: sessions in none. No row: the defaults (needs you and errors on).
	CREATE TABLE push_settings (
		workspace INTEGER PRIMARY KEY,
		needs_you INTEGER NOT NULL,
		error INTEGER NOT NULL,
		turn_end INTEGER NOT NULL,
		compact INTEGER NOT NULL
	);
	-- What a plugin's chat window points at: its session, and what /new opens.
	CREATE TABLE chat_pointers (
		plugin TEXT NOT NULL,
		chat TEXT NOT NULL,
		session TEXT,
		agent TEXT,
		cwd TEXT,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (plugin, chat)
	);
	CREATE INDEX chat_pointers_session ON chat_pointers(session);`,
	// 3: interactive terminals for real (the gate's endpoints, invites and logins; see
	// terminals.go), who opened which session, and the tag an input was written with.
	terminalsSchema,
	// 4: the shown marker in place of the archive flag (shown.go).
	shownSchema,
	// 5: owner invites, and Claude for the first panel once (terminals.go).
	ownerSchema,
	// 6: a session's ultracode (Claude); NULL: never set, the user's own settings hold.
	`ALTER TABLE session_settings ADD COLUMN ultracode INTEGER;`,
	// 7: the device a terminal is on (terminals.go).
	devicesSchema,
	// 8: colour tags on sessions and folders (colors.go).
	colorsSchema,
	// 9: push rules on workspaces, folders and sessions in place of push settings by workspace
	// (pushrules.go).
	pushRulesSchema,
	// 10: credentials and their uses (secrets.go).
	secretsSchema,
	// 11: auto: a name Iridium gave (the folder's), standing only till the session has a title.
	`ALTER TABLE names ADD COLUMN auto INTEGER NOT NULL DEFAULT 0;`,
	// 12: a session's agent preset (dsh's tools and prompt); NULL: the agent's default.
	`ALTER TABLE session_settings ADD COLUMN preset TEXT;`,
	// 13: who made a workspace (a terminal's ID); unused since workspaces are folder groups
	// (2026-11-08), kept as the schema only grows.
	`ALTER TABLE workspaces ADD COLUMN creator TEXT;`,
	// 14: when a chat window last said something with a session in it (more.go: Seen), for what
	// reaches the user through a bot.
	`CREATE TABLE chat_seen (
		plugin TEXT NOT NULL,
		chat TEXT NOT NULL,
		session TEXT NOT NULL,
		at INTEGER NOT NULL,
		PRIMARY KEY (plugin, chat, session)
	);`,
	// 15: what each executor last said of itself (machines.go).
	machinesSchema,
	// 16: a workspace hidden from the page (the user, 2026-11-08): listed only while a session in
	// it runs elsewhere (DSH Desktop). Unused since 2026-11-10.
	`ALTER TABLE workspaces ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;`,
	// 17: no placeholder names (the user, 2026-11-08): auto marks a name the session's agent gave
	// (ir rename) from now on.
	`DELETE FROM names WHERE auto = 1;`,
	// 18: notes and their folders; dropped by 42.
	`CREATE TABLE note_folders (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		pos REAL NOT NULL
	);
	CREATE TABLE notes (
		id TEXT PRIMARY KEY,
		folder INTEGER NOT NULL DEFAULT 0,
		body TEXT NOT NULL,
		pos REAL NOT NULL,
		color TEXT NOT NULL DEFAULT '',
		done_at INTEGER NOT NULL DEFAULT 0,
		from_session TEXT NOT NULL DEFAULT '',
		sessions TEXT NOT NULL DEFAULT '[]',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);`,
	// 19: the root folder a note serves (the user, 2026-11-09): the composer lists those of its
	// session's; "" (older notes) every one's.
	`ALTER TABLE notes ADD COLUMN root TEXT NOT NULL DEFAULT '';`,
	// 20: the panels each Bot follows (follows.go).
	`CREATE TABLE bot_follows (
		bot TEXT NOT NULL,
		panel TEXT NOT NULL,
		PRIMARY KEY (bot, panel)
	);
	CREATE INDEX bot_follows_panel ON bot_follows(panel);`,
	// 21: where a session was dragged to in the list (the user, 2026-11-09): the key it is sorted by
	// in place of its last activity (order.go). 21 to 23: IF NOT EXISTS, as a test instance had
	// them under other numbers once.
	`CREATE TABLE IF NOT EXISTS session_order (session TEXT PRIMARY KEY, at REAL NOT NULL);`,
	// 22: where a folder was dragged to among those in its group, by its path as grouped (order.go).
	`CREATE TABLE IF NOT EXISTS folder_order (path TEXT PRIMARY KEY, at REAL NOT NULL);`,
	// 23: folders pinned in the list (the user, 2026-11-09): first among those in their group.
	`CREATE TABLE IF NOT EXISTS folder_pins (path TEXT PRIMARY KEY, at INTEGER NOT NULL);`,
	// 24: the groups' rows in the order they were dragged to, by the page's key for each (the user,
	// 2026-11-09).
	`CREATE TABLE group_order (key TEXT PRIMARY KEY, sort INTEGER NOT NULL);`,
	// 25: the folder at another machine a session of this machine's was opened for (a coordinator,
	// the user, 2026-11-09; unused since 2026-11-10). A group split (flat):
	// it holds only the sessions right in its folder, its subfolders groups of their own (order.go).
	`CREATE TABLE session_at (session TEXT PRIMARY KEY, path TEXT NOT NULL);
	ALTER TABLE workspaces ADD COLUMN flat INTEGER NOT NULL DEFAULT 0;`,
	// 26: apps, the logins of ir_web and the host in place of terminals (0.2, apps.go).
	appsSchema,
	// 27: what an app was given as it paired, or by a change it asked for (logins.go): '' all.
	`ALTER TABLE apps ADD COLUMN perms TEXT NOT NULL DEFAULT '';`,
	// 28: the plugins' chat layer gone (0.2, S4a): where chats pointed, what they last said, the
	// Bots' follows, and their events (the outbox stays, empty, for the apps' events).
	`DROP TABLE chat_pointers;
	DROP TABLE chat_seen;
	DROP TABLE bot_follows;
	DELETE FROM outbox;`,
	// 29: the agents an app carries that are turned off there (machines.go): a JSON list, '' none.
	`ALTER TABLE apps ADD COLUMN agents_off TEXT NOT NULL DEFAULT '';`,
	// 30: the login of the app an input came from (not ir_web's: its terminal is its login).
	`ALTER TABLE inputs ADD COLUMN login TEXT NOT NULL DEFAULT '';`,
	// 31: a session's public read-only link, left from before, read by nothing (kumo, 2026-11-26:
	// public links are gone).
	`CREATE TABLE IF NOT EXISTS public_links (
		session    TEXT PRIMARY KEY,
		hash       TEXT NOT NULL UNIQUE,
		creator    TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);`,
	// 32: channels (channels.go): who is in one, what was said in it, and how far each agent's
	// record has been read into it.
	channelsSchema,
	// 33: what each agent of a channel was given, turn by turn (channels.go "injections"): where
	// every part of it came from, not the text.
	`CREATE TABLE IF NOT EXISTS injections (
		id      INTEGER PRIMARY KEY AUTOINCREMENT,
		session TEXT NOT NULL,
		channel TEXT NOT NULL DEFAULT '',
		input   TEXT NOT NULL DEFAULT '',
		seq     INTEGER NOT NULL DEFAULT 0,
		at      INTEGER NOT NULL,
		record  TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS injections_session ON injections (session, id);`,
	// 34: what an agent did since it last spoke, while its record is read in (channel_sync).
	`ALTER TABLE channel_sync ADD COLUMN pending TEXT NOT NULL DEFAULT '';`,
	// 35: the channels' messages by their words (channels.go "search"): a row a message, under
	// the message's rowid; what is there already is indexed by the step below.
	`CREATE VIRTUAL TABLE IF NOT EXISTS channel_fts USING fts5(terms, tokenize = 'unicode61');`,
	// 36: a channel's people are everyone ("*") unless chosen; what was written as the web's
	// logins was that default.
	`UPDATE OR REPLACE channel_members SET member = '*' WHERE member = 'ir_web/*';`,
	// 37: a channel is its own (channels.go): one that is no session's has a row here; a session
	// is in a channel by a row of channel_members (a subscription), speaking in it directly (its
	// own channel, whose id is the session's) or through ir; an agent's nick is the session's, one
	// in all of Iridium (the step below takes them from the members' rows).
	`CREATE TABLE IF NOT EXISTS channels (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL DEFAULT '',
		cwd        TEXT NOT NULL DEFAULT '',
		machine    TEXT NOT NULL DEFAULT '',
		creator    TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS agent_nicks (
		session TEXT PRIMARY KEY,
		nick    TEXT NOT NULL
	);
	CREATE UNIQUE INDEX IF NOT EXISTS agent_nicks_nick ON agent_nicks (nick COLLATE NOCASE);
	ALTER TABLE channel_members ADD COLUMN send TEXT NOT NULL DEFAULT '';
	UPDATE channel_members SET send = CASE WHEN member = 'agent:' || channel THEN 'direct' ELSE 'ir' END WHERE member LIKE 'agent:%';`,
	// 38: the nicks are the sessions' now.
	`ALTER TABLE channel_members DROP COLUMN nick;`,
	// 39: how far each person has read each channel (channels.go "read"): the number of the last
	// message read, under the login ("<app>/<login>") with the name it goes by.
	`CREATE TABLE IF NOT EXISTS channel_reads (
		channel TEXT NOT NULL,
		reader  TEXT NOT NULL,
		name    TEXT NOT NULL DEFAULT '',
		seq     INTEGER NOT NULL,
		at      INTEGER NOT NULL,
		PRIMARY KEY (channel, reader)
	);`,
	// 40: the faces of channels and sessions (channels.go "avatars"): key "c:<id>" a channel's
	// (a session's is its own channel's), "m:<agent>:<model>" the one the sessions of a model
	// have when they have none of their own.
	`CREATE TABLE IF NOT EXISTS avatars (
		key     TEXT PRIMARY KEY,
		image   BLOB NOT NULL,
		version TEXT NOT NULL,
		at      INTEGER NOT NULL
	);`,
	// 41: profiles, roles and memory (profiles.go; docs/channels.md "资料"). profiles: the intro of
	// a session's agent or a channel ("c:<id>"), a person or an app ("u:<member>"), a role
	// ("r:<id>"), and an emoji or a colour where its face or its background is no image (the
	// images are in avatars: the face under the key, the background under "b:<key>").
	// session_before: the session a cleared one went on from. channel_ats: per login, the first
	// message of a channel that names it and it has not read. profile_told: the profiles an agent
	// was last told of in a channel. roles: an agent, a model and a profile kept to start sessions
	// as; session_roles: the role a session was started as. memories: what an agent chose to
	// remember, the role's ("r:<id>") or the session's ("c:<id>").
	`CREATE TABLE IF NOT EXISTS profiles (
		key        TEXT PRIMARY KEY,
		intro      TEXT NOT NULL DEFAULT '',
		avatar     TEXT NOT NULL DEFAULT '',
		background TEXT NOT NULL DEFAULT '',
		at         INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS session_before (
		session TEXT PRIMARY KEY,
		before  TEXT NOT NULL,
		at      INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS channel_ats (
		channel  TEXT NOT NULL,
		reader   TEXT NOT NULL,
		seq      INTEGER NOT NULL,
		everyone INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (channel, reader)
	);
	CREATE TABLE IF NOT EXISTS profile_told (
		session TEXT NOT NULL,
		channel TEXT NOT NULL,
		told    TEXT NOT NULL,
		PRIMARY KEY (session, channel)
	);
	CREATE TABLE IF NOT EXISTS roles (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		agent      TEXT NOT NULL,
		model      TEXT NOT NULL DEFAULT '',
		effort     TEXT NOT NULL DEFAULT '',
		mode       TEXT NOT NULL DEFAULT '',
		preset     TEXT NOT NULL DEFAULT '',
		machine    TEXT NOT NULL DEFAULT '',
		sort       REAL NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX IF NOT EXISTS roles_name ON roles (name COLLATE NOCASE);
	CREATE TABLE IF NOT EXISTS session_roles (
		session TEXT PRIMARY KEY,
		role    TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS memories (
		id      INTEGER PRIMARY KEY AUTOINCREMENT,
		owner   TEXT NOT NULL,
		text    TEXT NOT NULL,
		session TEXT NOT NULL DEFAULT '',
		channel TEXT NOT NULL DEFAULT '',
		seq     INTEGER NOT NULL DEFAULT 0,
		at      INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS memories_owner ON memories (owner, id);`,
	// 42: the notes gone (the user, 2026-11-16): their tables (18, 19).
	`DROP TABLE IF EXISTS notes;
	DROP TABLE IF EXISTS note_folders;`,
	// 43: a login of ir_web on several devices (docs/web.md "Passkey"): an invite that adds a
	// passkey to a login; the passkey a browser logged in with and the device its browser said;
	// the device a message was sent from.
	`ALTER TABLE invites ADD COLUMN login TEXT NOT NULL DEFAULT '';
	ALTER TABLE web_sessions ADD COLUMN passkey BLOB;
	ALTER TABLE web_sessions ADD COLUMN device TEXT NOT NULL DEFAULT '';
	ALTER TABLE inputs ADD COLUMN device TEXT NOT NULL DEFAULT '';`,
	// 44: an agent's receive set (docs/channels.md "接收"): "all" was every person's words, "at"
	// only what named it; and the channels' scripts with what each run did (scripts.go).
	`UPDATE channel_members SET recv = '["*"]' WHERE member LIKE 'agent:%' AND recv = 'all';
	UPDATE channel_members SET recv = '[]' WHERE member LIKE 'agent:%' AND recv != '' AND substr(recv, 1, 1) != '[';
	` + scriptsSchema,
	// 45: reactions on a channel's messages, and the messages taken back (reactions.go;
	// docs/channels.md "表情" "撤回").
	reactionsSchema,
	// 46: an agent's persona beside its intro (docs/channels.md "资料" 设定); a role keeps no
	// effort and no mode: they are the task's, chosen as a session starts (otae, 2026-11-21).
	`ALTER TABLE profiles ADD COLUMN persona TEXT NOT NULL DEFAULT '';
	ALTER TABLE roles DROP COLUMN effort;
	ALTER TABLE roles DROP COLUMN mode;`,
	// 47: an agent's receive set is its subscriptions (docs/channels.md "订阅事件", kumo,
	// 2026-11-23): ["*", "agent:x"] is [{"message":{"from":["*","agent:x"]}}], [] none.
	`ALTER TABLE channel_members RENAME COLUMN recv TO triggers;
	UPDATE channel_members SET triggers = CASE
		WHEN triggers = 'all' THEN '[{"message":{"from":["*"]}}]'
		WHEN triggers IN ('', 'at', '[]') OR json_valid(triggers) = 0 THEN '[]'
		ELSE json_array(json_object('message', json_object('from', json(triggers))))
	END WHERE member LIKE 'agent:%';`,
	// 48: each member's favorites (favorites.go; kumo, 2026-11-26): channels in its own order.
	`CREATE TABLE IF NOT EXISTS favorites (
		member  TEXT NOT NULL,
		channel TEXT NOT NULL,
		sort    INTEGER NOT NULL,
		PRIMARY KEY (member, channel)
	);`,
	// 49: the colour of each member's favorites' folder (favorites.go; kumo, 2026-11-26).
	`CREATE TABLE IF NOT EXISTS favorite_colors (member TEXT PRIMARY KEY, color TEXT NOT NULL);`,
	// 50: the name each member gave its favorites' folder ("" or none: 收藏; kumo, 2026-11-26).
	`CREATE TABLE IF NOT EXISTS favorite_names (member TEXT PRIMARY KEY, name TEXT NOT NULL);`,
	// 51: trusted and basic in place of permissions (docs/access.md "成员", kumo, 2026-11-30); the
	// scopes and agent lists (logins.perms, apps.perms) are no longer read.
	peopleSchema,
	// 52: a basic login is given folder groups (docs/access.md "成员", kumo, 2026-12-02): it enters
	// every channel in them, those made there later too. The channels given one by one before
	// (login_channels) stay as they are.
	`CREATE TABLE IF NOT EXISTS login_guilds (
		login TEXT NOT NULL,
		guild INTEGER NOT NULL,
		PRIMARY KEY (login, guild)
	);
	CREATE INDEX IF NOT EXISTS login_guilds_guild ON login_guilds (guild);`,
	// 53: devices' logins (docs/web.md "设备"; kumo, 2026-12-02): each web session a device's row,
	// by its own ID, its key's public half, how it came, its browser and rough place, its cookie
	// short-lived (hash the current one's); a login's authenticator (sealed) and whether a basic
	// one may bind itself; an issued link's.
	deviceLoginsSchema,
	// 54: the desktop app's device login says its computer (webapp.Session.Machine): the computer
	// it joins as is that login's (kumo, 2026-12-02).
	`ALTER TABLE web_sessions ADD COLUMN machine TEXT NOT NULL DEFAULT '';`,
	// 55: no 允许自行绑定 (kumo, 2026-12-02): every login binds its own passkeys and authenticator.
	`ALTER TABLE logins DROP COLUMN self_bind;
	ALTER TABLE invites DROP COLUMN self_bind;`,
	// 56: 访客模式 in place of trusted and basic (kumo, 2026-12-02): a login of ir_web is a guest
	// (was basic) or not (trusted); an app is a guest (was not trusted) or not. An invite's slot
	// says guest in place of its class. A new row is a guest till the server says otherwise.
	`ALTER TABLE logins ADD COLUMN guest INTEGER NOT NULL DEFAULT 1;
	UPDATE logins SET guest = CASE WHEN class = 'trusted' THEN 0 ELSE 1 END;
	ALTER TABLE logins DROP COLUMN class;
	ALTER TABLE apps ADD COLUMN guest INTEGER NOT NULL DEFAULT 1;
	UPDATE apps SET guest = CASE WHEN trusted THEN 0 ELSE 1 END;
	ALTER TABLE apps DROP COLUMN trusted;
	UPDATE invites SET perms = json_set(json_remove(perms, '$.class'), '$.guest', json(CASE WHEN json_extract(perms, '$.class') = 'trusted' THEN 'false' ELSE 'true' END))
		WHERE json_valid(perms) AND json_type(perms, '$.class') IS NOT NULL;`,
	// 57: the app a turn's usage came by (kumo, 2026-12-03: 经哪台电脑来的): a computer whose own
	// TOKEN spoke as its owner, an app whose login spoke; '' for Iridium's own (ir_web, the host).
	`ALTER TABLE usage ADD COLUMN via TEXT NOT NULL DEFAULT '';`,
	// 58: the computer a turn ran at (kumo, 2026-12-04: usage by computer): an executor's ID, ''
	// this one; NULL in the rows before, read as where their session is now.
	`ALTER TABLE usage ADD COLUMN machine TEXT;`,
	// 59: the channel a turn was for (kumo, 2026-12-04: what a channel cost): where its agent was
	// called, its own channel when spoken to there; '' in the rows before.
	`ALTER TABLE usage ADD COLUMN channel TEXT NOT NULL DEFAULT '';
	CREATE INDEX usage_channel ON usage (channel, at);`,
	// 60: a message of a session's own channel said in another channel as well, where its agent
	// was called, says which: no part of its own channel to its readers.
	// Its step marks the copies there are and drops those of the sessions started for a channel
	// (step 2). Read by MoveOwn alone since docs/route.md.
	`ALTER TABLE channel_messages ADD COLUMN said_in TEXT NOT NULL DEFAULT '';
	CREATE INDEX channel_messages_said_in ON channel_messages (channel, seq) WHERE said_in != '';`,
	// 61: no 访客模式 of an app (kumo, 2026-12-04: never asked for; the people's alone).
	`ALTER TABLE apps DROP COLUMN guest;`,
	// 62: the hidden markers of no known agent the old archive flag left (4: size -1), of
	// sessions no look has found since (one found was given its agent then): none is read any
	// more. A channel's row (no agent, its size 0 or more) stays.
	`DELETE FROM shown WHERE agent = '' AND size < 0;`,
	// 63: what nothing reads: Web Push's tables and the public links (kumo, 2026-11-26: both
	// gone), and how an agent spoke in a channel, kept for builds before 0.2.34.
	`DROP TABLE IF EXISTS push_subscriptions;
	DROP TABLE IF EXISTS push_rules;
	DROP TABLE IF EXISTS public_links;
	ALTER TABLE channel_members DROP COLUMN send;`,
	// 64: every agent's subscriptions a list of them (api.Trigger), as 47 left most: a receive
	// set or none from before it is too; the step below gives their events the names of now.
	`UPDATE channel_members SET triggers = CASE
		WHEN json_valid(triggers) = 0 OR json_type(triggers) != 'array' THEN '[]'
		WHEN json_type(triggers, '$[0]') = 'text' THEN json_array(json_object('message', json_object('from', json(triggers))))
		ELSE triggers
	END WHERE member LIKE 'agent:%';`,
	// 65: the calls (docs/route.md): each wake of an agent by a channel's message, and which of
	// its turns took it; in place of meta's "calls:<session>", which its step moves here.
	`CREATE TABLE calls (
		id      INTEGER PRIMARY KEY,
		session TEXT NOT NULL,
		turn    TEXT NOT NULL DEFAULT '',
		input   TEXT NOT NULL DEFAULT '',
		ir      TEXT NOT NULL DEFAULT '',
		channel TEXT NOT NULL,
		seq     INTEGER NOT NULL DEFAULT 0,
		line    INTEGER NOT NULL DEFAULT 0,
		react   INTEGER NOT NULL DEFAULT 0,
		spoke   INTEGER NOT NULL DEFAULT 0,
		held    INTEGER NOT NULL DEFAULT 0,
		tasks   TEXT NOT NULL DEFAULT '',
		open    INTEGER NOT NULL DEFAULT 1,
		at      INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX calls_open ON calls (session) WHERE open = 1;
	CREATE INDEX calls_turn ON calls (session, turn) WHERE turn != '';`,
	// 66: CLI 补发统计 (docs/term.md "底下" 六): a CLI agent run in a web terminal, counted from
	// its transcript (internal/cliusage), its rows told apart (source 'cli', the terminal), and
	// how far each transcript is read.
	cliUsageSchema,
	// 67: what a queued input carries (docs/api.md "待发队列"): the channel it was said in and the
	// number of its message there (0: a command, "@nick /compact", no message of the channel), so
	// a page can tell its message waits and take it back.
	`ALTER TABLE inputs ADD COLUMN channel TEXT NOT NULL DEFAULT '';
	ALTER TABLE inputs ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;`,
	// 68: who last named a channel (a member: agent:<session>, or a person's ID; kumo,
	// 2026-12-06: an agent renames any channel, and whoever reads it is told who named it).
	`ALTER TABLE channels ADD COLUMN named_by TEXT NOT NULL DEFAULT '';`,
	// 69: what each session was told (docs/inputs.md "账"; ledger.go): its own ledger (channel
	// ''), and one for each channel it is called in, as JSON. A session there was before has its
	// own with a system prompt of before (ledgersOfBefore): its first call after this is told the
	// changes since (prompts/changes.json), and given the members and the channel again. One
	// with none started after: its system prompt is as it is now.
	`CREATE TABLE ledgers (
		session TEXT NOT NULL,
		channel TEXT NOT NULL DEFAULT '',
		data TEXT NOT NULL,
		at INTEGER NOT NULL,
		PRIMARY KEY (session, channel)
	);`,
	// 70: an agent's name and its name in each channel (docs/channels.md "称呼", kumo,
	// 2026-12-06): agent_names, the name it chose (Satori's user.name; two may be alike); a
	// member's nick, its name in that channel ('' its own name), and nick_given, Iridium gave it
	// (another went by its name there: it goes once the name is free). The nicks of before (agent_nicks)
	// are made names by the upgrade 0.2.113-names, which drops their table.
	`CREATE TABLE agent_names (
		session TEXT PRIMARY KEY,
		name    TEXT NOT NULL
	);
	ALTER TABLE channel_members ADD COLUMN nick TEXT NOT NULL DEFAULT '';
	ALTER TABLE channel_members ADD COLUMN nick_given INTEGER NOT NULL DEFAULT 0;`,
	// 71: a role is only a card to start sessions from (docs/channels.md "模板与外观", kumo,
	// 2026-12-06): no session is a role's any more. Each session started as one keeps a copy of
	// what the role remembered (its memory till now) as its own; session_roles and the unread
	// roles.machine go. One with no nick has the role's name as its own (it was shown by it).
	`INSERT OR IGNORE INTO agent_names (session, name)
		SELECT sr.session, r.name FROM session_roles sr JOIN roles r ON r.id = sr.role
		WHERE r.name != '' AND sr.session NOT IN (SELECT session FROM agent_nicks WHERE nick != '');
	INSERT INTO memories (owner, text, session, channel, seq, at)
		SELECT 'c:' || sr.session, m.text, m.session, m.channel, m.seq, m.at
		FROM session_roles sr JOIN memories m ON m.owner = 'r:' || sr.role ORDER BY m.id;
	DROP TABLE session_roles;
	ALTER TABLE roles DROP COLUMN machine;`,
	// 72: an app's old names (docs/node.md "名字", gate.Endpoint.Aliases): a JSON list, '' none.
	// Each still finds it, till another app takes that name.
	`ALTER TABLE apps ADD COLUMN aliases TEXT NOT NULL DEFAULT '';`,
	// 73: what an on may have is fewer (docs/channels.md "唤醒", kumo, 2026-12-07): an agent's
	// message, cron and join; a command's command too. The rest goes from what is kept
	// (onTrimmed), each channel told in a line what it lost.
	`SELECT 1;`,
	// 74: the host's "local" is split by what it meant as the server starts (upgrade
	// 0.2.115-owner, MergeLocal), after the copy before it (<path>.v73.bak). An input of
	// Iridium's own keeps whom the turn it begins is counted to (payer; kumo, 2026-12-07: a
	// person, never Iridium).
	`ALTER TABLE inputs ADD COLUMN payer TEXT NOT NULL DEFAULT '';`,
	// 75: Iridium is no member of a channel (kumo, 2026-12-07): its lines there (kind note,
	// author "system", "iridium" before 0.2.115) are events (kind event) by no one; what they
	// said of who did it stays in their data (event.by), for a page to read. A command's words,
	// said as Iridium before, are its own ("script:<name>").
	`UPDATE channel_messages SET kind = 'event', author = '' WHERE kind = 'note';
	UPDATE channel_messages SET author = 'script:' || CASE WHEN json_valid(data) THEN json_extract(data, '$.script') END
		WHERE author IN ('system', 'iridium') AND CASE WHEN json_valid(data) THEN COALESCE(json_extract(data, '$.script'), '') ELSE '' END != '';
	UPDATE channel_messages SET author = '' WHERE author IN ('system', 'iridium');`,
	// 76: when a session was last started as each role (ms, 0 never): the empty channel's hand
	// shows the most recently used first (kumo, 2026-12-07).
	`ALTER TABLE roles ADD COLUMN used_at INTEGER NOT NULL DEFAULT 0;`,
	// 77: the last use is each person's own (kumo, 2026-12-07: the one they used last first): when
	// each login (a member) last started a session as each role; roles.used_at, everyone's, goes.
	`CREATE TABLE role_uses (
		login TEXT NOT NULL,
		role  TEXT NOT NULL,
		at    INTEGER NOT NULL,
		PRIMARY KEY (login, role)
	);
	ALTER TABLE roles DROP COLUMN used_at;`,
	// 78: a role keeps a thinking effort again (kumo, 2026-12-08: a role is a quick preset for
	// starting an agent, its model and its effort both): what its sessions start at unless told
	// otherwise, '' the agent's own; and its card's colour ("#rrggbb"; '' its face's).
	`ALTER TABLE roles ADD COLUMN effort TEXT NOT NULL DEFAULT '';
	ALTER TABLE roles ADD COLUMN color TEXT NOT NULL DEFAULT '';`,
	// 79: a role keeps the key its sessions start with pressed (kumo, 2026-12-08: Claude's
	// UltraCode, a dsh plugin's): one button's id of the agent's start keys
	// (api.NewSession.Attach), '' none.
	`ALTER TABLE roles ADD COLUMN attach TEXT NOT NULL DEFAULT '';`,
	// 80: another Iridium's agent's login here says its kind and what it runs as (docs/link.md
	// "谁", kumo, 2026-12-08): told with its profile (link.Client.Register), kept with the login
	// in place of meta's "linkagent:<member>", which the upgrade 0.2.121-link-kinds moves here.
	`ALTER TABLE logins ADD COLUMN agent TEXT NOT NULL DEFAULT '';
	ALTER TABLE logins ADD COLUMN runs TEXT NOT NULL DEFAULT '';`,
	// 81: the working folders found gone (kumo, 2026-12-08; gone.go).
	goneSchema,
	// 82: the folders whose group was removed (otae, kumo, 2026-12-08): discovery groups nothing
	// there any more, nor below unless only (a group of / or a home held only its own), till a
	// group is made there by hand.
	`CREATE TABLE ungrouped (
		path TEXT PRIMARY KEY,
		only INTEGER NOT NULL DEFAULT 0,
		at   INTEGER NOT NULL
	);`,
	// 83: a script's colour tag (kumo, 2026-12-08), one of api.Colors or "": over its name, its
	// card's band (docs/channels.md "脚本").
	`ALTER TABLE channel_scripts ADD COLUMN color TEXT NOT NULL DEFAULT '';`,
	// 84: who an agent's tool approvals go to (docs/channels.md "审批转发"): JSON list of full
	// member IDs (people and other agents of the channel), '' default (turn origin / people).
	`ALTER TABLE channel_members ADD COLUMN approvers TEXT NOT NULL DEFAULT '';`,
	// 85: per-machine grants and explicit channel membership.
	accessSchema,
	// 86: groups need no folder. Rebuild the referencing table before dropping
	// its old parent, whose ON DELETE CASCADE would remove the assignments.
	`ALTER TABLE workspaces RENAME TO workspaces85;
    CREATE TABLE workspaces (
        id INTEGER PRIMARY KEY, name TEXT NOT NULL, path TEXT NOT NULL DEFAULT '',
        sort INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, creator TEXT,
        hidden INTEGER NOT NULL DEFAULT 0, flat INTEGER NOT NULL DEFAULT 0
    );
    INSERT INTO workspaces SELECT id, name, path, sort, created_at, creator, hidden, flat FROM workspaces85;
    CREATE UNIQUE INDEX workspace_folder ON workspaces(path) WHERE path <> '';
    ALTER TABLE assignments RENAME TO assignments85;
    CREATE TABLE assignments (
        session TEXT PRIMARY KEY, workspace INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
        manual INTEGER NOT NULL DEFAULT 0, at INTEGER NOT NULL
    );
    INSERT INTO assignments SELECT session, workspace, manual, at FROM assignments85;
    DROP TABLE assignments85;
    DROP TABLE workspaces85;`,
	// 87: one-line "needs you" note set on a channel when an agent stops before a request is finished;
	// cleared when a person replies or marks it done.
	`ALTER TABLE channels ADD COLUMN need TEXT NOT NULL DEFAULT '';`,
	// 88: scoped need-user recipients (JSON []string of member IDs) and channel seq at last mark.
	`ALTER TABLE channels ADD COLUMN need_for TEXT NOT NULL DEFAULT '';
    ALTER TABLE channels ADD COLUMN need_seq INTEGER NOT NULL DEFAULT 0;`,
	// 89: colour tag stored directly on a group so unbound and newly created groups keep their colour.
	`ALTER TABLE workspaces ADD COLUMN color TEXT NOT NULL DEFAULT '';`,
	// 90: scoped name pool for automatic agent naming (universal, agent-specific, or model-specific).
	`CREATE TABLE name_pool (
        name TEXT PRIMARY KEY COLLATE NOCASE,
        scopes TEXT NOT NULL DEFAULT '[]',
        created_at INTEGER NOT NULL DEFAULT 0,
        used_ever INTEGER NOT NULL DEFAULT 0
    );`,
	// 91: five-tier unified access (Master, admin[bash], admin, user, user[guilds]): add all_groups
	// so full user access is distinct from host bash. Existing admin/bash grants get all_groups=1;
	// non-admin host/link bash rows (including Link wildcards) map to user (all_groups=1, bash=0)
	// rather than silently promoting them to admin.
	`ALTER TABLE access ADD COLUMN all_groups INTEGER NOT NULL DEFAULT 0;
    UPDATE access SET all_groups = 1 WHERE admin = 1 OR bash = 1;
    UPDATE access SET bash = 0 WHERE admin = 0 AND (machine = 'host' OR machine LIKE 'link:%');`,
	// 92: role defaults, the role label copied onto each profile, and name pool groups.
	`ALTER TABLE roles ADD COLUMN agent_name TEXT NOT NULL DEFAULT '';
    ALTER TABLE profiles ADD COLUMN role_name TEXT NOT NULL DEFAULT '';
    CREATE TABLE name_pool_groups (
        name TEXT PRIMARY KEY,
        mode TEXT NOT NULL DEFAULT 'auto' CHECK(mode IN ('auto','pick','off')),
        duplicate TEXT NOT NULL DEFAULT 'unique' CHECK(duplicate IN ('unique','suffix'))
    );
    INSERT INTO name_pool_groups(name) VALUES ('');
    ALTER TABLE name_pool ADD COLUMN color TEXT NOT NULL DEFAULT '';
    ALTER TABLE name_pool ADD COLUMN pool_group TEXT NOT NULL DEFAULT '';`,
	// 93: one collision rule for every name. Keep category modes and existing scopes.
	`ALTER TABLE name_pool_groups DROP COLUMN duplicate;
    ALTER TABLE name_pool ADD COLUMN random INTEGER NOT NULL DEFAULT 1;
    CREATE TABLE name_pool_avatars (
        name TEXT PRIMARY KEY COLLATE NOCASE REFERENCES name_pool(name) ON UPDATE CASCADE ON DELETE CASCADE,
        image BLOB NOT NULL,
        version TEXT NOT NULL
    );`,
	// 94: one name pool (docs/channels.md "名字池"): the built-in names (names.json) and the ones
	// added; no groups, scopes, colours, portraits or draw flags; a name used once is one in
	// agent_names. The names seeded by 90 are built in now.
	`DROP TABLE name_pool_avatars;
    DROP TABLE name_pool_groups;
    DELETE FROM name_pool WHERE name IN (
        'Aki', 'Akane', 'Anzu', 'Aoi', 'Aya', 'Botan', 'Chie', 'Chise', 'Ema', 'Emi', 'En', 'Fumi',
        'Fuyu', 'Hana', 'Haru', 'Hina', 'Hiro', 'Hoshi', 'Iori', 'Itsuki', 'Izumi', 'Jun', 'Kaede',
        'Kai', 'Kana', 'Kei', 'Ken', 'Kiri', 'Kiyo', 'Koto', 'Kou', 'Kuro', 'Mai', 'Maki', 'Masa',
        'Mei', 'Mika', 'Mina', 'Mio', 'Mirai', 'Mitsu', 'Momiji', 'Nagi', 'Nao', 'Natsu', 'Nene',
        'Noa', 'Rei', 'Ren', 'Riku', 'Rin', 'Rina', 'Ritsu', 'Rui', 'Ryo', 'Sakura', 'Saki', 'Sena',
        'Shima', 'Shin', 'Shun', 'Sora', 'Sumire', 'Taki', 'Tama', 'Tetsu', 'Toki', 'Tsubaki',
        'Umi', 'Wakaba', 'Yoru', 'Yui', 'Yuki', 'Yuna', 'Zen');
    ALTER TABLE name_pool DROP COLUMN scopes;
    ALTER TABLE name_pool DROP COLUMN used_ever;
    ALTER TABLE name_pool DROP COLUMN color;
    ALTER TABLE name_pool DROP COLUMN pool_group;
    ALTER TABLE name_pool DROP COLUMN random;`,
	// 95: a role card's name may repeat; its agentName (a name reserved for its agents) may not.
	`DROP INDEX roles_name;
    CREATE UNIQUE INDEX roles_agent_name ON roles (agent_name COLLATE NOCASE) WHERE agent_name <> '';`,
	// 96: a login of this node bound to one of a linked node (docs/link.md "账号绑定"): one
	// person on both. sent: asked there; asked: asked here (ask, the request as JSON); bound.
	bindsSchema,
	// 97: a role card's folder (docs/channels.md "模板与外观"): "" none, else one or two segments by "/".
	`ALTER TABLE roles ADD COLUMN folder TEXT NOT NULL DEFAULT '';`,
	// 98: a credential's Master (docs/access.md): "<node>/<login>" of who stored it first; its
	// roster is the access rows of machine "secret:<name>". Filled by the upgrade 0.3.0-secret-access.
	`ALTER TABLE secrets ADD COLUMN master TEXT NOT NULL DEFAULT '';`,
	// 99: a channel's "needs you" marks, one per setter (kumo #254: another agent's turn replaced
	// or cleared the one on kumo): by the session whose turn set it, "" a person's or from before.
	// need_for: JSON member IDs; seq: the channel's end when set. need_seq stays the channel's.
	`CREATE TABLE channel_needs (
        channel TEXT NOT NULL,
        by TEXT NOT NULL,
        need TEXT NOT NULL,
        need_for TEXT NOT NULL DEFAULT '',
        seq INTEGER NOT NULL DEFAULT 0,
        PRIMARY KEY (channel, by)
    );
    INSERT INTO channel_needs (channel, by, need, need_for, seq) SELECT id, '', need, need_for, need_seq FROM channels WHERE need <> '';
    ALTER TABLE channels DROP COLUMN need;
    ALTER TABLE channels DROP COLUMN need_for;`,
	// 100: allow multiple logical groups to share the same working directory (kumo, 2026-12-16).
	`DROP INDEX IF EXISTS workspace_folder;
    CREATE INDEX workspace_folder ON workspaces(path) WHERE path <> '';`,
	// 101: the groups each member hid from its own list (favorites.go; kumo #428, 2026-12-16):
	// "<id>" of this one's, "<node>/<id>" of another Iridium's.
	`CREATE TABLE IF NOT EXISTS hidden_groups (member TEXT NOT NULL, guild TEXT NOT NULL, PRIMARY KEY (member, guild));`,
	// 102: a group in another, one level (kumo #428, #477): 0 at the top.
	`ALTER TABLE workspaces ADD COLUMN parent INTEGER NOT NULL DEFAULT 0;`,
	// 103: split role cards from decor cards (kumo, 2026-12-17): cards keeping only appearance
	// (agentName, color and/or avatar, with no agent, label or persona) upgrade to kind='decor';
	// the rest stay role cards (kind='').
	`ALTER TABLE roles ADD COLUMN kind TEXT NOT NULL DEFAULT '';
    UPDATE roles SET kind = 'decor'
    WHERE agent = '' AND name = ''
      AND NOT EXISTS (
          SELECT 1 FROM profiles p WHERE p.key = 'r:' || roles.id AND TRIM(p.persona) <> ''
      )
      AND (
          agent_name <> '' OR color <> ''
          OR EXISTS (SELECT 1 FROM profiles p WHERE p.key = 'r:' || roles.id AND p.avatar <> '')
          OR EXISTS (SELECT 1 FROM avatars a WHERE a.key = 'r:' || roles.id)
      );`,
	// 104: merge Admin[Bash] into Admin (kumo #206, #208: old admin without bash promotes to Admin
	// with bash=1, all_groups=1) and add master_only on workspaces so the Master can hide a group
	// completely from all other Admins, Users, and Links (#206).
	`ALTER TABLE workspaces ADD COLUMN master_only INTEGER NOT NULL DEFAULT 0;
    UPDATE access SET admin = 1, bash = 1, all_groups = 1 WHERE (admin = 1 OR bash = 1) AND (machine = 'host' OR machine LIKE 'link:%') AND who NOT LIKE '%/*';`,
	// 105: no group is the Master's alone (kumo, 2026-12-18): master_only goes.
	`ALTER TABLE workspaces DROP COLUMN master_only;`,
	// 106: one row a member (kumo #733, #736, 2026-12-18; docs/access.md "成员"): the Harness it
	// uses and whether it offers it over a Link, on its host or Link row, in place of the agent
	// kinds' rosters (agent:<kind>). A host row uses the kinds whose roster had it, or had the
	// node's everyone row ("*": every kind each had); Link on any kind becomes share_link.
	`ALTER TABLE access ADD COLUMN harness TEXT NOT NULL DEFAULT '["*"]';
    ALTER TABLE access ADD COLUMN share_link INTEGER NOT NULL DEFAULT 0;
    UPDATE access SET
      harness = (SELECT CASE WHEN count(DISTINCT a.machine) = (SELECT count(DISTINCT k.machine) FROM access k WHERE k.machine GLOB 'agent:*') THEN '["*"]'
        ELSE json_group_array(DISTINCT substr(a.machine, 7)) END
        FROM access a WHERE a.machine GLOB 'agent:*' AND (a.who = access.who OR a.who = substr(access.who, 1, instr(access.who, '/')) || '*' AND substr(access.who, 1, instr(access.who, '/') - 1) = (SELECT value FROM meta WHERE key = 'server:node'))),
      share_link = EXISTS (SELECT 1 FROM access a WHERE a.machine GLOB 'agent:*' AND a.admin = 1 AND a.who = access.who)
    WHERE machine = 'host' AND EXISTS (SELECT 1 FROM access k WHERE k.machine GLOB 'agent:*');
    DELETE FROM access WHERE machine GLOB 'agent:*';
    DELETE FROM meta WHERE key GLOB 'seeded:agent:*';`,
	// 107: index outbox(at) so periodic PruneOutbox deletes by age without scanning the whole table.
	`CREATE INDEX IF NOT EXISTS outbox_at ON outbox(at);`,
	// 108: interactive web pages mounted to channels or guilds (static file/dir or proxied service).
	webPagesSchema,
	// 109: remove TOTP authenticator and renewal lock columns; clear legacy via='renew' rows.
	`ALTER TABLE logins DROP COLUMN totp;
	ALTER TABLE logins DROP COLUMN totp_at;
	ALTER TABLE logins DROP COLUMN totp_step;
	ALTER TABLE web_sessions DROP COLUMN fails;
	ALTER TABLE web_sessions DROP COLUMN renew_locked_until;
	UPDATE web_sessions SET via = '' WHERE via = 'renew';`,
	// 110: index usage(session, at) for fast startup per-session token/model queries.
	`CREATE INDEX IF NOT EXISTS usage_session ON usage(session, at);`,
	// 111: index the inputs not sent yet: each session reads its queue as the daemon starts, and
	// inputs_session took it through every input the session was ever sent (Queued).
	`CREATE INDEX inputs_pending ON inputs(session, created_at) WHERE state != 'sent';`,
	// 112: whose GitHub account a bound pair acts by (kumo, 2026-12-22): a node of the two, "" not
	// chosen (each node's own first).
	`ALTER TABLE binds ADD COLUMN github_node TEXT NOT NULL DEFAULT '';`,
	// 113: a computer's roster gives Computer Use apart from files and terminals (kumo,
	// 2026-12-22); a row had both, and keeps both.
	`ALTER TABLE access ADD COLUMN icu INTEGER NOT NULL DEFAULT 0;
    UPDATE access SET icu = 1 WHERE bash = 1 AND machine <> 'host' AND machine NOT GLOB 'link:*' AND machine NOT GLOB 'secret:*';`,
	// 114: who has spoken in each channel, read off the index alone (Voices).
	`CREATE INDEX channel_voices ON channel_messages(channel, author) WHERE kind = 'user' AND author <> '';`,
	// 115: a turn's use is counted as it goes (kumo, 2026-12-23): its rows are open till it ends;
	// turns: how many turns a row counts for (0: a part of one counted by another row).
	`ALTER TABLE usage ADD COLUMN open INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE usage ADD COLUMN turns INTEGER NOT NULL DEFAULT 1;
	CREATE INDEX usage_open ON usage(session) WHERE open = 1;`,
	// 116: appearance packs (docs/packs.md): who imported each, and the ones each person or agent
	// has on (who: its ID; packs: their IDs, the topmost first, by spaces).
	`CREATE TABLE packs (id TEXT PRIMARY KEY, by_who TEXT NOT NULL);
	CREATE TABLE packs_worn (who TEXT PRIMARY KEY, packs TEXT NOT NULL);`,
	// 117: agent avatars in three layers (own, role card, model default) and 512px large images.
	`ALTER TABLE profiles ADD COLUMN face_role TEXT NOT NULL DEFAULT '';
	ALTER TABLE avatars ADD COLUMN large BLOB;`,
	// 118: the messages marked as being written or as carrying work that runs, a few at any time,
	// found at a start without reading every message there is (SettleLiveMessages).
	`CREATE INDEX channel_messages_live ON channel_messages(channel, seq) WHERE ` + liveMessage + `;`,
	// 119: a Bot is a login of this node ("bot:<id>", logins), made by a person (owner), its
	// TOKEN apart (kumo, 2026-12-24). UpgradeBotUsers moves the ones that were apps.
	`ALTER TABLE logins ADD COLUMN owner TEXT NOT NULL DEFAULT '';
	CREATE TABLE bot_tokens (bot TEXT PRIMARY KEY, hash TEXT NOT NULL);`,
	// 120: bound accounts as one person across a topology of Links: when a pair's looks were
	// last set (looks_at, the latest across the person's bound set winning), and the direct
	// bound edges each linked peer attested of its own logins (peer_binds, verified from both
	// ends).
	`ALTER TABLE binds ADD COLUMN looks_at INTEGER NOT NULL DEFAULT 0;
	UPDATE binds SET looks_at = at WHERE looks_at = 0;
	CREATE TABLE peer_binds (
		peer TEXT NOT NULL,
		here TEXT NOT NULL,
		there TEXT NOT NULL,
		name_node TEXT NOT NULL DEFAULT '',
		face_node TEXT NOT NULL DEFAULT '',
		github_node TEXT NOT NULL DEFAULT '',
		looks_at INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (peer, here, there)
	);`,
	// 121: phones attached to the host or a computer.
	`CREATE TABLE phones (
		id TEXT PRIMARY KEY,
		machine TEXT NOT NULL,
		serial TEXT NOT NULL,
		name TEXT NOT NULL,
		model TEXT NOT NULL DEFAULT '',
		adb TEXT NOT NULL DEFAULT '',
		UNIQUE (machine, serial)
	);`,
	// 122: how each account's quota windows went (AddQuotaReadings), quota.json having the last read alone.
	quotaReadingsSchema,
	// 123: the faces' versions, read off the index alone (AvatarVersions): in the table each is behind
	// its images, and a start read all of those from the disk to reach it.
	`CREATE INDEX avatars_version ON avatars(key, version);`,
	// 124: separate reusable instructions and faces from runtime choices.
	splitCards,
	// 125: optional default avatars on templates split from the same original card.
	templateAvatars,
	// 126: the messages each person marked (marks.go; docs/channels.md "书签").
	marksSchema,
	// 127: what each message is and carries, 聊天记录's index (kinds.go).
	kindsSchema,
	// 128: authoritative running-node agent ownership records (no legacy_orphan column).
	ownershipSchema,
}

// steps run in Go after the migration of their version, in the same transaction.
var steps = map[int]func(*sql.Tx) error{35: indexChannelMessages, 37: nicksOfSessions, 60: copiesSaidElsewhere, 64: eventsOfNow, 65: callsOfMeta, 69: ledgersOfBefore, 73: onTrimmed, 124: retireRoles}

type Store struct {
	access accessLists
	binds  bindCache
	db     *sql.DB
	// node is this Iridium's node ID, read as it opens (Node).
	node string
	// path is the database's file (MoveOwn copies it beside itself).
	path string
	// keyPath is the secrets' key file, by the database (secrets.go); key, once read or made.
	keyPath string
	kmu     sync.Mutex
	key     []byte
	// msgs: what each channel's newest messages are, as the list asks (msgcache.go).
	msgs msgCache
	// voices: who has spoken in each channel, read at once and added to as they speak (voices.go).
	voices voiceCache
	// unread: per-reader read positions and per-channel message summaries for UnreadOf (unread.go).
	unread unreadCache
	// faces: the faces as Faces read them at once, kept till one changes (faces.go).
	faces faceCache
	// OnShown, if set, is called after ShowAll/HideAll commits sessions whose
	// shown marker actually changed.
	OnShown  func(ids []string, shown bool)
	clearing sync.Map // session IDs currently inside /clear archive-then-move
	// logins: the logins of other apps as Logins read them at once, kept till one changes (logins.go).
	logins loginCache
	// shown: the markers as Visibility reads them at once, kept till one changes (shown.go).
	shown shownCache
	// Names can be assigned and released outside the channel service.
	nameRevision  atomic.Uint64
	usageRevision atomic.Uint64
	// overlay is Overlay's query, parsed once: a session's state asks for it, many times a
	// request, and its parse was a fifth of the daemon's work in the server's tests.
	overlay *sql.Stmt
}

// Open opens (and makes, or migrates) the database at path. The file and its -wal and -shm are
// the owner's alone (0600): they hold the apps' token hashes and the logins' passkeys.
func Open(path string) (*Store, error) {
	st, statErr := os.Stat(path)
	newDB := errors.Is(statErr, os.ErrNotExist) || (statErr == nil && st.Size() == 0)
	if err := private(path); err != nil {
		return nil, err
	}
	// Per connection: an 8 MiB page cache and at most 16 MiB of WAL retained
	// on reuse after checkpoint. Active readers can keep a larger WAL in use.
	dsn := "file:" + path + "?_pragma=auto_vacuum(INCREMENTAL)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)" +
		"&_pragma=synchronous(NORMAL)&_pragma=cache_size(-8192)&_pragma=journal_size_limit(16777216)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(min(4, maxConns))
	db.SetConnMaxIdleTime(5 * time.Minute)
	if newDB {
		var av int
		if db.QueryRow(`PRAGMA auto_vacuum`).Scan(&av) == nil && av != 2 {
			_, _ = db.Exec(`PRAGMA auto_vacuum = INCREMENTAL; VACUUM;`)
		}
	}
	migrating, err := backup(db, path)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("store %s: a copy before the upgrade: %w", path, err)
	}
	s := &Store{db: db, path: path, keyPath: filepath.Join(filepath.Dir(path), "secrets.key")}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("store %s: %w", path, err)
	}
	if migrating {
		pruneBackups(path, maxBackups)
	}
	if err := s.loadNode(); err != nil {
		db.Close()
		return nil, fmt.Errorf("store %s: %w", path, err)
	}
	if s.overlay, err = db.Prepare(overlayQuery); err != nil {
		db.Close()
		return nil, fmt.Errorf("store %s: %w", path, err)
	}
	return s, nil
}

const maxBackups = 2

// backup copies the database to <path>.v<N>.bak (0600, by VACUUM INTO) before the migrations
// from version N run, so a rollback to the binary before has its database to go back to
// (docs/schema.md "库文件与运行约定"). Nothing for a new database (version 0) or one up to date. A copy there
// already is kept: it is of the same version, from an upgrade that failed and rolled back.
func backup(db *sql.DB, path string) (bool, error) {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return false, err
	}
	if v == 0 || v >= len(schema) {
		return false, nil
	}
	bak := fmt.Sprintf("%s.v%d.bak", path, v)
	if _, err := os.Stat(bak); !errors.Is(err, os.ErrNotExist) {
		return err == nil, err
	}
	return true, copyTo(db, bak)
}

// PruneBackups removes older <path>.v*.bak snapshots, keeping at most keep newest regular backups.
func (s *Store) PruneBackups(keep int) {
	if s != nil {
		pruneBackups(s.path, keep)
	}
}

// pruneBackups removes older <path>.v*.bak snapshots after a successful migration,
// keeping at most keep newest regular backup files.
func pruneBackups(path string, keep int) {
	if path == "" || keep <= 0 {
		return
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	prefix, suffix := base+".v", ".bak"
	ds, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type bakEntry struct {
		path string
		info fs.FileInfo
		ver  []int
	}
	var list []bakEntry
	for _, d := range ds {
		name := d.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
			continue
		}
		ver, ok := parseBackupVersion(strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix))
		if !ok {
			continue
		}
		full := filepath.Join(dir, name)
		st, err := os.Lstat(full)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		list = append(list, bakEntry{path: full, info: st, ver: ver})
	}
	if len(list) <= keep {
		return
	}
	slices.SortFunc(list, func(a, b bakEntry) int {
		if c := b.info.ModTime().Compare(a.info.ModTime()); c != 0 {
			return c
		}
		if c := slices.Compare(b.ver, a.ver); c != 0 {
			return c
		}
		return cmp.Compare(b.path, a.path)
	})
	for _, old := range list[keep:] {
		_ = os.Remove(old.path)
		_ = os.Remove(old.path + "-wal")
		_ = os.Remove(old.path + "-shm")
	}
}

func parseBackupVersion(s string) ([]int, bool) {
	if s == "" {
		return nil, false
	}
	parts := strings.Split(s, ".")
	ver := make([]int, len(parts))
	for i, p := range parts {
		if p == "" {
			return nil, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		ver[i] = n
	}
	return ver, true
}

// copyTo copies the database to dst (0600, by VACUUM INTO), in place of what is there: into a file
// of its own first (VACUUM INTO takes an empty one), renamed once whole, so that a crash midway
// leaves no half copy under the name, and two openers do not collide.
func copyTo(db *sql.DB, dst string) error {
	f, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	f.Close()
	if _, err := db.Exec(`VACUUM INTO ?`, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// private makes the database file 0600 before SQLite opens it (SQLite gives the -wal and -shm it
// makes the database's mode), and brings an older one, and its -wal and -shm, down to 0600.
func private(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

// Conns is the connections' use now: how many are open and in use of the limit, and how many
// times and how long in all a query has waited for one since the database was opened.
type Conns struct {
	Open, InUse, Max int
	Waits            int64
	Waited           time.Duration
}

func (s *Store) Conns() Conns {
	st := s.db.Stats()
	return Conns{Open: st.OpenConnections, InUse: st.InUse, Max: st.MaxOpenConnections, Waits: st.WaitCount, Waited: st.WaitDuration}
}

// Version is the schema version the database is at.
func (s *Store) Version() (int, error) {
	var v int
	err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v)
	return v, err
}

// VersionAt is the schema version the database at path is at, opened to read alone; 0 none there.
func VersionAt(path string) (int, error) {
	if _, err := os.Stat(path); err != nil {
		return 0, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var v int
	err = db.QueryRow(`PRAGMA user_version`).Scan(&v)
	return v, err
}

func (s *Store) migrate() error {
	return s.Tx(func(tx *sql.Tx) error {
		var v int
		if err := tx.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
			return err
		}
		if v > len(schema) {
			return SchemaNewerError{DB: v, Own: len(schema)}
		}
		for ; v < len(schema); v++ {
			if _, err := tx.Exec(schema[v]); err != nil {
				return fmt.Errorf("migration %d: %w", v+1, err)
			}
			if step := steps[v+1]; step != nil {
				if err := step(tx); err != nil {
					return fmt.Errorf("migration %d: %w", v+1, err)
				}
			}
		}
		_, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v))
		return err
	})
}

// Retry lock acquisition once after SQLite's busy timeout. Only use this for
// a single idempotent write or BEGIN, never a transaction body or a peer RPC.
func retryBusy(write func() error) error {
	err := write()
	var e *sqlite.Error
	if errors.As(err, &e) && e.Code()&0xff == 5 { // SQLITE_BUSY
		return write()
	}
	return err
}

func (s *Store) upsert(query string, args ...any) error {
	return retryBusy(func() error {
		_, err := s.db.Exec(query, args...)
		return err
	})
}

// Tx runs f in a BEGIN IMMEDIATE transaction: it takes the write lock at once, so two writers
// never deadlock upgrading a read.
func (s *Store) Tx(f func(*sql.Tx) error) error {
	var tx *sql.Tx
	err := retryBusy(func() error {
		var err error
		tx, err = s.db.BeginTx(context.Background(), nil)
		return err
	})
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func now() int64 { return time.Now().UnixMilli() }

// ---- what lies over a session ----

// Overlay is what the database says of a session. Whether it is shown is its marker's
// (shown.go), by its agent.
type Overlay struct {
	Name string
	// AgentNamed: Name is the one the session's agent gave (SetAgentName), not the user's.
	AgentNamed bool
	Pinned     bool
	Workspace  int64
	Manual     bool
	Color      string
	// Order: the key it was dragged to (SetOrder); 0 none.
	Order float64
	// Opened: Iridium opened it through a create, of a terminal (SetOpener).
	Opened bool
}

// Overlay is session's overlay alone, each table read by its key: what a caller that wants one
// session's asks for, not Overlays (every row of six tables, for each call: the main instance's
// load of 2026-11-26, State asked for each agent of each message of a page).
func (s *Store) Overlay(session string) Overlay {
	var o Overlay
	_ = s.overlay.QueryRow(session).
		Scan(&o.Name, &o.AgentNamed, &o.Pinned, &o.Workspace, &o.Manual, &o.Color, &o.Order, &o.Opened)
	return o
}

const overlayQuery = `SELECT
	IFNULL((SELECT name FROM names WHERE session = ?1), ''),
	IFNULL((SELECT auto FROM names WHERE session = ?1), 0),
	EXISTS (SELECT 1 FROM pins WHERE session = ?1),
	IFNULL((SELECT workspace FROM assignments WHERE session = ?1), 0),
	IFNULL((SELECT manual FROM assignments WHERE session = ?1), 0),
	IFNULL((SELECT color FROM session_colors WHERE session = ?1), ''),
	IFNULL((SELECT at FROM session_order WHERE session = ?1), 0.0),
	EXISTS (SELECT 1 FROM openers WHERE session = ?1)`

// Overlays is every session's overlay, by session id.
func (s *Store) Overlays() (map[string]Overlay, error) {
	rows, err := s.db.Query(`
		SELECT session, MAX(name), MAX(auto), MAX(pinned), MAX(workspace), MAX(manual), MAX(color), MAX(ord), MAX(opened) FROM (
			SELECT session, name, auto, 0 AS pinned, 0 AS workspace, 0 AS manual, '' AS color, 0.0 AS ord, 0 AS opened FROM names
			UNION ALL SELECT session, '', 0, 1, 0, 0, '', 0, 0 FROM pins
			UNION ALL SELECT session, '', 0, 0, IFNULL(workspace, 0), manual, '', 0, 0 FROM assignments
			UNION ALL SELECT session, '', 0, 0, 0, 0, color, 0, 0 FROM session_colors
			UNION ALL SELECT session, '', 0, 0, 0, 0, '', at, 0 FROM session_order
			UNION ALL SELECT session, '', 0, 0, 0, 0, '', 0, 1 FROM openers
		) GROUP BY session`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Overlay{}
	for rows.Next() {
		var id string
		var o Overlay
		if err := rows.Scan(&id, &o.Name, &o.AgentNamed, &o.Pinned, &o.Workspace, &o.Manual, &o.Color, &o.Order, &o.Opened); err != nil {
			return nil, err
		}
		out[id] = o
	}
	return out, rows.Err()
}

// Named is the name session was given (the user's or its agent's); "" for none.
func (s *Store) Named(session string) string {
	var name string
	_ = s.db.QueryRow(`SELECT name FROM names WHERE session = ?`, session).Scan(&name)
	return name
}

// SetName renames a session as the user does; "" takes the name off.
func (s *Store) SetName(session, name string) error {
	if name == "" {
		_, err := s.db.Exec(`DELETE FROM names WHERE session = ?`, session)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO names (session, name, auto) VALUES (?, ?, 0)
		ON CONFLICT (session) DO UPDATE SET name = excluded.name, auto = 0`, session, name)
	return err
}

// ErrUserNamed: the session has a name the user gave, which its agent's does not replace.
var ErrUserNamed = fault.New(fault.Named, "用户起的名，不改")

// SetAgentName gives a session the name its agent chose (ir rename): over its title, under a name
// the user gave (ErrUserNamed).
func (s *Store) SetAgentName(session, name string) error {
	r, err := s.db.Exec(`INSERT INTO names (session, name, auto) VALUES (?, ?, 1)
		ON CONFLICT (session) DO UPDATE SET name = excluded.name WHERE names.auto = 1`, session, name)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err == nil && n == 0 {
		return ErrUserNamed
	}
	return nil
}

func (s *Store) SetPinned(session string, on bool) error { return s.flag("pins", session, on) }

func (s *Store) flag(table, session string, on bool) error {
	q := `DELETE FROM ` + table + ` WHERE session = ?`
	args := []any{session}
	if on {
		q = `INSERT INTO ` + table + ` (session, at) VALUES (?, ?) ON CONFLICT (session) DO NOTHING`
		args = append(args, now())
	}
	_, err := s.db.Exec(q, args...)
	return err
}

type Workspace struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Flat: split (SplitWorkspace): it holds only the sessions right in its folder.
	Flat  bool   `json:"flat,omitempty"`
	Color string `json:"color,omitempty"`
	// Parent: the group it is in (one level, kumo #477); 0 at the top.
	Parent int64 `json:"parent,omitempty"`
}

func (s *Store) AddWorkspace(name, path string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO workspaces (name, path, created_at) VALUES (?, ?, ?)`, name, path, now())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func (s *Store) Workspaces() ([]Workspace, error) {
	rows, err := s.db.Query(`SELECT id, name, path, flat, color, parent FROM workspaces ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Workspace
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.ID, &w.Name, &w.Path, &w.Flat, &w.Color, &w.Parent); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Assign puts a session in a workspace (0: none). Not manual: only where it was not dragged.
func (s *Store) Assign(session string, workspace int64, manual bool) error {
	var ws any
	if workspace != 0 {
		ws = workspace
	}
	return s.Tx(func(tx *sql.Tx) error {
		var was bool
		err := tx.QueryRow(`SELECT manual FROM assignments WHERE session = ?`, session).Scan(&was)
		if err == nil && was && !manual {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.Exec(`INSERT INTO assignments (session, workspace, manual, at) VALUES (?, ?, ?, ?)
			ON CONFLICT (session) DO UPDATE SET workspace = excluded.workspace, manual = excluded.manual, at = excluded.at`, session, ws, manual, now())
		return err
	})
}

// Settings are a session's own, over the config's. IdleReap nil: the config's. Ultracode nil:
// never set. Preset: the agent preset (dsh); empty: the agent's default.
type Settings struct {
	IdleReap  *time.Duration
	Model     string
	Mode      string
	Effort    string
	Ultracode *bool
	Preset    string
}

func (s *Store) Settings(session string) (Settings, error) {
	var st Settings
	var reap sql.NullInt64
	var model, mode, effort, preset sql.NullString
	var ultra sql.NullBool
	err := s.db.QueryRow(`SELECT idle_reap, model, mode, effort, ultracode, preset FROM session_settings WHERE session = ?`, session).Scan(&reap, &model, &mode, &effort, &ultra, &preset)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if reap.Valid {
		d := time.Duration(reap.Int64) * time.Second
		st.IdleReap = &d
	}
	st.Model, st.Mode, st.Effort, st.Preset = model.String, mode.String, effort.String, preset.String
	if ultra.Valid {
		st.Ultracode = &ultra.Bool
	}
	return st, err
}

func (s *Store) SetSettings(session string, st Settings) error {
	var reap any
	if st.IdleReap != nil {
		reap = int64(*st.IdleReap / time.Second)
	}
	var ultra any
	if st.Ultracode != nil {
		ultra = *st.Ultracode
	}
	return s.upsert(`INSERT INTO session_settings (session, idle_reap, model, mode, effort, ultracode, preset) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (session) DO UPDATE SET idle_reap = excluded.idle_reap, model = excluded.model, mode = excluded.mode, effort = excluded.effort, ultracode = excluded.ultracode, preset = excluded.preset`,
		session, reap, nullable(st.Model), nullable(st.Mode), nullable(st.Effort), ultra, nullable(st.Preset))
}

// UpdateSettings reads a session's settings, changes them with f and writes them back.
func (s *Store) UpdateSettings(session string, f func(*Settings)) error {
	st, err := s.Settings(session)
	if err != nil {
		return err
	}
	f(&st)
	return s.SetSettings(session, st)
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---- the queue ----

type Input struct {
	ID       string
	Session  string
	Terminal string // who sent it: the interactive terminal's ID
	Login    string // and the login of that app it came from, if one (not a person's: Terminal is it)
	Tag      string // the source it is prefixed with, "[Tag] ": the terminal's name then; "" is Terminal
	Device   string // the device a person's browser sent it from (api.Device), "" not known
	Text     string
	State    string // queued, paused, sent
	Created  int64
	// Channel, Seq: the channel it was said in and its message's number there (0: a command to
	// the agent, no message of the channel); "" for none (session.Call).
	Channel string
	Seq     int64
	// Payer: for one of Iridium's own (Terminal api.SystemID), whom the turn it begins is counted
	// to (usage's terminal); "" none said.
	Payer string
}

func (s *Store) AddInput(in Input) error {
	if in.Created == 0 {
		in.Created = now()
	}
	var sent any
	if in.State == "sent" {
		sent = in.Created
	}
	_, err := s.db.Exec(`INSERT INTO inputs (id, session, terminal, login, tag, device, text, state, created_at, sent_at, channel, seq, payer) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, in.Session, in.Terminal, in.Login, in.Tag, in.Device, in.Text, in.State, in.Created, sent, in.Channel, in.Seq, in.Payer)
	return err
}

// Payer is whom the turn input id begins is counted to, as it was given (Input.Payer); "" none.
func (s *Store) Payer(id string) string {
	var p string
	_ = s.db.QueryRow(`SELECT payer FROM inputs WHERE id = ?`, id).Scan(&p)
	return p
}

func (s *Store) SetInputState(id, state string) error {
	var sent any
	if state == "sent" {
		sent = now()
	}
	_, err := s.db.Exec(`UPDATE inputs SET state = ?, sent_at = COALESCE(?, sent_at) WHERE id = ?`, state, sent, id)
	return err
}

// Source is who sent input id, if Iridium wrote it: the terminal's ID, the login of it the input
// came from (if one said), and the tag the message was prefixed with.
func (s *Store) Source(id string) (terminal, login, tag string, ok bool) {
	if s.db.QueryRow(`SELECT terminal, login, IIF(tag = '', terminal, tag) FROM inputs WHERE id = ?`, id).Scan(&terminal, &login, &tag) != nil {
		return "", "", "", false
	}
	return terminal, login, tag, true
}

// Sender is Source for a transcript (transcript.Sources): the terminal with the login it came
// from, if one, as api.Sender joins them, and the device, as api.WithDevice adds it.
func (s *Store) Sender(id string) (terminal, tag string, ok bool) {
	var login, device string
	if s.db.QueryRow(`SELECT terminal, login, device, IIF(tag = '', terminal, tag) FROM inputs WHERE id = ?`, id).Scan(&terminal, &login, &device, &tag) != nil {
		return "", "", false
	}
	return api.WithDevice(api.Sender(terminal, login), device), tag, true
}

// queuedQuery is Queued's. Its state != 'sent' is inputs_pending's own condition: SQLite takes a
// partial index only where the query says the same.
const queuedQuery = `SELECT id, session, terminal, login, tag, device, text, state, created_at, channel, seq FROM inputs WHERE session = ? AND state != 'sent' ORDER BY created_at, rowid`

// Queued is the session's inputs not sent yet, oldest first.
func (s *Store) Queued(session string) ([]Input, error) {
	rows, err := s.db.Query(queuedQuery, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Input
	for rows.Next() {
		var in Input
		if err := rows.Scan(&in.ID, &in.Session, &in.Terminal, &in.Login, &in.Tag, &in.Device, &in.Text, &in.State, &in.Created, &in.Channel, &in.Seq); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// ---- usage ----

type Usage struct {
	At       int64
	Terminal string
	// Via: the app it came by, where not Iridium's own (a computer's ir speaking as its owner, an
	// app's login): its ID; "" else.
	Via     string // the interactive terminal's ID
	Session string
	// Machine: the computer the turn ran at, an executor's ID; "" this one. The rows before 58
	// had none (NULL) till the server's upgrade placed them where their session is.
	Machine string
	// Channel: the channel the turn was for (where its agent was called; its session's own, the
	// session's ID); "" not known (the rows before 59).
	Channel    string
	Agent      string
	Model      string
	Input      int
	Output     int
	CacheRead  int
	CacheWrite int
	CostUSD    *float64
	// Source: "" a turn through Iridium (a hosted session's driver); SourceCLI, a CLI agent run in
	// a web terminal (internal/cliusage), its Term that terminal.
	Source string
	Term   string
}

// AddTurnUsage counts more of session's running turn: onto its open row of the same hour, model
// and payer, else in a new one. Its rows count as a turn once it ends (EndTurnUsage).
func (s *Store) AddTurnUsage(u Usage) error {
	if u.At == 0 {
		u.At = now()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec(`UPDATE usage SET at = ?, input = input + ?, output = output + ?, cache_read = cache_read + ?, cache_write = cache_write + ?, cost_usd = cost_usd + ?
		WHERE id = (SELECT MAX(id) FROM usage WHERE session = ? AND open = 1 AND at / 3600000 = ? / 3600000 AND terminal = ? AND via = ? AND machine = ? AND channel = ? AND agent = ? AND model = ? AND (cost_usd IS NULL) = (? IS NULL))`,
		u.At, u.Input, u.Output, u.CacheRead, u.CacheWrite, u.CostUSD,
		u.Session, u.At, u.Terminal, u.Via, u.Machine, u.Channel, u.Agent, u.Model, u.CostUSD)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		if _, err := tx.Exec(`INSERT INTO usage (at, terminal, via, session, machine, channel, agent, model, input, output, cache_read, cache_write, cost_usd, open, turns) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 0)`,
			u.At, u.Terminal, u.Via, u.Session, u.Machine, u.Channel, u.Agent, u.Model, u.Input, u.Output, u.CacheRead, u.CacheWrite, u.CostUSD); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.usageRevision.Add(1)
	return nil
}

// EndTurnUsage: session's turn ended: the last of its open rows of each model counts as a turn.
func (s *Store) EndTurnUsage(session string) error {
	r, err := s.db.Exec(`UPDATE usage SET open = 0, turns = id IN (SELECT MAX(id) FROM usage WHERE session = ? AND open = 1 GROUP BY model) WHERE session = ? AND open = 1`, session, session)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err == nil && n > 0 {
		s.usageRevision.Add(1)
	}
	return nil
}

func (s *Store) AddUsage(u Usage) error {
	if u.At == 0 {
		u.At = now()
	}
	_, err := s.db.Exec(`INSERT INTO usage (at, terminal, via, session, machine, channel, agent, model, input, output, cache_read, cache_write, cost_usd, source, term) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.At, u.Terminal, u.Via, u.Session, u.Machine, u.Channel, u.Agent, u.Model, u.Input, u.Output, u.CacheRead, u.CacheWrite, u.CostUSD, u.Source, u.Term)
	if err == nil {
		s.usageRevision.Add(1)
	}
	return err
}

// UsageRevision increments whenever usage rows are added or rewritten locally.
func (s *Store) UsageRevision() uint64 {
	if s == nil {
		return 0
	}
	return s.usageRevision.Load()
}

// SessionInput is a session's input tokens over its usage rows: not cached, read from the cache,
// written to it.
func (s *Store) SessionInput(session string) (input, cacheRead, cacheWrite int64, err error) {
	err = s.db.QueryRow(`SELECT IFNULL(SUM(input), 0), IFNULL(SUM(cache_read), 0), IFNULL(SUM(cache_write), 0) FROM usage WHERE session = ?`, session).Scan(&input, &cacheRead, &cacheWrite)
	return
}

// LastModel is the model of session's last turn as its usage rows have it (of a turn's rows, the
// one with the most input: a side model's, Claude's Haiku, has less); "" with none.
func (s *Store) LastModel(session string) string {
	var model string
	_ = s.db.QueryRow(`SELECT model FROM usage WHERE session = ? AND model != '' ORDER BY at DESC, input + cache_read + cache_write DESC LIMIT 1`, session).Scan(&model)
	return model
}

// UsageSince is every usage row since at (ms), oldest first.
func (s *Store) UsageSince(at int64) ([]Usage, error) {
	rows, err := s.db.Query(`SELECT at, terminal, via, session, IFNULL(machine, ''), channel, agent, model, input, output, cache_read, cache_write, cost_usd, source, term FROM usage WHERE at >= ? ORDER BY at, id`, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Usage
	for rows.Next() {
		var u Usage
		var cost sql.NullFloat64
		if err := rows.Scan(&u.At, &u.Terminal, &u.Via, &u.Session, &u.Machine, &u.Channel, &u.Agent, &u.Model, &u.Input, &u.Output, &u.CacheRead, &u.CacheWrite, &cost, &u.Source, &u.Term); err != nil {
			return nil, err
		}
		if cost.Valid {
			u.CostUSD = &cost.Float64
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UsageDay is the usage of one local day, terminal, agent and model.
type UsageDay struct {
	Day        string // "2006-01-02", local time
	Terminal   string // "" when who began the turns is not known
	Via        string // the app it came by (Usage.Via)
	Machine    string // the computer it ran at (Usage.Machine)
	Source     string // Usage.Source: "" through Iridium, SourceCLI
	Agent      string
	Model      string
	Turns      int // turns ended, one per model of each
	Input      int64
	Output     int64
	CacheRead  int64
	CacheWrite int64
	CostUSD    float64 // of the rows that have one, and those priced (UsageBy's price)
}

// UsageOf narrows and groups UsageBy's rows. Keep: only the rows of the computers it keeps.
// Sessions: only the rows of the sessions it keeps. Terminals: only the rows counted to the
// terminals it keeps. Channel: only the turns for that channel. ByChannel: the rows' keys
// (UsageDay.Day) are the channels the turns were for ("" not known), not bucket's.
type UsageOf struct {
	Keep      func(machine string) bool
	Sessions  func(session string) bool
	Terminals func(terminal string) bool
	Channel   string
	ByChannel bool
}

// UsageSessionsUnplaced are the sessions of the usage rows that say no computer (from before 58).
func (s *Store) UsageSessionsUnplaced() ([]string, error) {
	return strs(s.db, `SELECT DISTINCT session FROM usage WHERE machine IS NULL`)
}

// PlaceUsage says machine is where session's usage rows that say no computer ran.
func (s *Store) PlaceUsage(session, machine string) error {
	_, err := s.db.Exec(`UPDATE usage SET machine = ? WHERE session = ? AND machine IS NULL`, machine, session)
	return err
}

// UsageSessionsBy are the sessions of the usage rows counted to terminal.
func (s *Store) UsageSessionsBy(terminal string) ([]string, error) {
	return strs(s.db, `SELECT DISTINCT session FROM usage WHERE terminal = ?`, terminal)
}

// UsageSessionsOf are the sessions of the usage rows of agent.
func (s *Store) UsageSessionsOf(agent string) ([]string, error) {
	return strs(s.db, `SELECT DISTINCT session FROM usage WHERE agent = ?`, agent)
}

// SetUsageAgent says session's usage rows of agent from are of the agent to says of each one's
// model ("" leaves it): how many changed.
func (s *Store) SetUsageAgent(session, from string, to func(model string) string) (int64, error) {
	models, err := strs(s.db, `SELECT DISTINCT model FROM usage WHERE session = ? AND agent = ?`, session, from)
	if err != nil {
		return 0, err
	}
	var n int64
	for _, m := range models {
		a := to(m)
		if a == "" || a == from {
			continue
		}
		r, err := s.db.Exec(`UPDATE usage SET agent = ? WHERE session = ? AND agent = ? AND model = ?`, a, session, from, m)
		if err != nil {
			return n, err
		}
		k, _ := r.RowsAffected()
		n += k
	}
	return n, nil
}

// FillUsageModels gives each usage row that names no model the model of its session's row of the
// same agent nearest it in time that names one; none, it is left. How many were given one.
func (s *Store) FillUsageModels() (int64, error) {
	sessions, err := strs(s.db, `SELECT DISTINCT session FROM usage WHERE model = '' AND session != ''`)
	if err != nil {
		return 0, err
	}
	type row struct {
		id, at       int64
		agent, model string
	}
	var n int64
	for _, sess := range sessions {
		rs, err := s.db.Query(`SELECT id, at, agent, model FROM usage WHERE session = ? ORDER BY at, id`, sess)
		if err != nil {
			return n, err
		}
		var rows []row
		for rs.Next() {
			var r row
			if err := rs.Scan(&r.id, &r.at, &r.agent, &r.model); err != nil {
				rs.Close()
				return n, err
			}
			rows = append(rows, r)
		}
		rs.Close()
		if err := rs.Err(); err != nil {
			return n, err
		}
		for _, r := range rows {
			if r.model != "" {
				continue
			}
			best, gap := "", int64(-1)
			for _, o := range rows {
				if o.model == "" || o.agent != r.agent {
					continue
				}
				if d := max(o.at-r.at, r.at-o.at); gap < 0 || d < gap {
					best, gap = o.model, d
				}
			}
			if best == "" {
				continue
			}
			if _, err := s.db.Exec(`UPDATE usage SET model = ? WHERE id = ?`, best, r.id); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// RecountUsage counts session's usage rows counted to from to terminal to, by no app (via ""):
// how many.
func (s *Store) RecountUsage(session, from, to string) (int64, error) {
	r, err := s.db.Exec(`UPDATE usage SET terminal = ?, via = '' WHERE session = ? AND terminal = ?`, to, session, from)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	if n > 0 {
		s.usageRevision.Add(1)
	}
	return n, err
}

// NormalizeUsageTerminals rewrites multi-hop or malformed terminal IDs in usage using mapFn,
// which returns (newTerminal, defaultVia, true) when a row's terminal needs canonicalization.
func (s *Store) NormalizeUsageTerminals(mapFn func(terminal string) (to, via string, ok bool)) (int64, error) {
	terminals, err := strs(s.db, `SELECT DISTINCT terminal FROM usage WHERE terminal != ''`)
	if err != nil {
		return 0, err
	}
	type patch struct{ from, to, via string }
	var patches []patch
	for _, t := range terminals {
		if to, via, ok := mapFn(t); ok && to != "" && to != t {
			patches = append(patches, patch{t, to, via})
		}
	}
	if len(patches) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var total int64
	for _, p := range patches {
		r, err := tx.Exec(`UPDATE usage SET terminal = ?, via = CASE WHEN via = '' THEN ? ELSE via END WHERE terminal = ?`, p.to, p.via, p.from)
		if err != nil {
			return total, err
		}
		n, _ := r.RowsAffected()
		total += n
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if total > 0 {
		s.usageRevision.Add(1)
	}
	return total, nil
}

// Price prices a row the agent gave no cost (or a cost of 0): false when it cannot.
type Price func(model string, input, output, cacheRead, cacheWrite int64) (float64, bool)

// UsageMove counts the usage rows of the terminals from to terminal to. byOpener: a row whose
// session was opened by a terminal that is none of from (openers) goes to that one instead. It
// returns how many rows changed. The totals and each session's own numbers stay; who used them
// changes.
func (s *Store) UsageMove(from []string, to string, byOpener bool) (int64, error) {
	if len(from) == 0 {
		return 0, nil
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(from)), ",")
	args := make([]any, len(from))
	for i, f := range from {
		args[i] = f
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var moved int64
	if byOpener {
		r, err := tx.Exec(`UPDATE usage SET terminal = (SELECT o.terminal FROM openers o WHERE o.session = usage.session)
			WHERE terminal IN (`+in+`) AND EXISTS (SELECT 1 FROM openers o WHERE o.session = usage.session AND o.terminal != '' AND o.terminal NOT IN (`+in+`))`, append(slices.Clone(args), args...)...)
		if err != nil {
			return 0, err
		}
		n, _ := r.RowsAffected()
		moved += n
	}
	r, err := tx.Exec(`UPDATE usage SET terminal = ? WHERE terminal IN (`+in+`)`, append([]any{to}, args...)...)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if moved+n > 0 {
		s.usageRevision.Add(1)
	}
	return moved + n, nil
}

// UsageByDay sums the usage since at (ms) by local day, terminal, agent and model, oldest day
// first; terminals given, only theirs (and what came by them, Via).
func (s *Store) UsageByDay(at int64, terminals ...string) ([]UsageDay, error) {
	return s.UsageBy(at, func(t time.Time) string { return t.Format(time.DateOnly) }, nil, UsageOf{}, terminals...)
}

// UsageBy is UsageByDay with the rows put in bucket's keys (UsageDay.Day) rather than days, and
// each row without a cost of its own priced by price (nil: none), row by row, before they are
// summed; of narrows and groups them (UsageOf).
func (s *Store) UsageBy(at int64, bucket func(time.Time) string, price Price, of UsageOf, terminals ...string) ([]UsageDay, error) {
	q := `SELECT at, terminal, via, IFNULL(machine, ''), session, channel, agent, model, input, output, cache_read, cache_write, cost_usd, source, turns FROM usage WHERE at >= ?`
	args := []any{at}
	if len(terminals) > 0 {
		in := `(?` + strings.Repeat(`, ?`, len(terminals)-1) + `)`
		q += ` AND (terminal IN ` + in + ` OR via IN ` + in + `)`
		for range 2 {
			for _, t := range terminals {
				args = append(args, t)
			}
		}
	}
	if of.Channel != "" {
		q += ` AND channel = ?`
		args = append(args, of.Channel)
	}
	rows, err := s.db.Query(q+` ORDER BY at, id`, args...)
	if err != nil {
		return nil, err
	}
	type key struct{ day, terminal, via, machine, source, agent, model string }
	type usageRow struct {
		key
		session, channel                         string
		at, input, output, cacheRead, cacheWrite int64
		cost                                     sql.NullFloat64
		turns                                    int
	}
	// Filters and pricing may query this store. Release the connection before
	// calling any of them, including when the pool has only one connection.
	var usage []usageRow
	for rows.Next() {
		var r usageRow
		if err := rows.Scan(&r.at, &r.terminal, &r.via, &r.machine, &r.session, &r.channel, &r.agent, &r.model,
			&r.input, &r.output, &r.cacheRead, &r.cacheWrite, &r.cost, &r.source, &r.turns); err != nil {
			rows.Close()
			return nil, err
		}
		usage = append(usage, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	index := map[key]int{}
	var out []UsageDay
	for _, r := range usage {
		if of.Keep != nil && !of.Keep(r.machine) || of.Sessions != nil && !of.Sessions(r.session) || of.Terminals != nil && !of.Terminals(r.terminal) {
			continue
		}
		k := r.key
		k.day = bucket(time.UnixMilli(r.at))
		if of.ByChannel {
			k.day = r.channel
		}
		i, ok := index[k]
		if !ok {
			i = len(out)
			index[k] = i
			out = append(out, UsageDay{Day: k.day, Terminal: k.terminal, Via: k.via, Machine: k.machine, Source: k.source, Agent: k.agent, Model: k.model})
		}
		d := &out[i]
		d.Turns += r.turns
		d.Input += r.input
		d.Output += r.output
		d.CacheRead += r.cacheRead
		d.CacheWrite += r.cacheWrite
		if r.cost.Valid && r.cost.Float64 > 0 {
			d.CostUSD += r.cost.Float64
		} else if price != nil {
			if c, ok := price(k.model, r.input, r.output, r.cacheRead, r.cacheWrite); ok {
				d.CostUSD += c
			}
		}
	}
	return out, nil
}

// ---- the plugin outbox ----

type Outgoing struct {
	Seq    int64
	Plugin string
	Chat   string
	Type   string
	Data   string // JSON
	At     int64
}

// Post appends a plugin event and gives its sequence number.
func (s *Store) Post(plugin, chat, typ, data string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO outbox (plugin, chat, type, data, at) VALUES (?, ?, ?, ?, ?)`, plugin, chat, typ, data, now())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// OutboxAfter is the plugin's events after seq (its Last-Event-ID), oldest first.
func (s *Store) OutboxAfter(plugin string, seq int64) ([]Outgoing, error) {
	rows, err := s.db.Query(`SELECT seq, plugin, chat, type, data, at FROM outbox WHERE plugin = ? AND seq > ? ORDER BY seq`, plugin, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Outgoing
	for rows.Next() {
		var o Outgoing
		if err := rows.Scan(&o.Seq, &o.Plugin, &o.Chat, &o.Type, &o.Data, &o.At); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// PruneOutbox drops events older than keep.
func (s *Store) PruneOutbox(keep time.Duration) error {
	_, err := s.db.Exec(`DELETE FROM outbox WHERE at < ?`, now()-keep.Milliseconds())
	return err
}

// PruneOutboxCap drops events older than keep and trims plugin's rows above maxRows (keeping newest).
func (s *Store) PruneOutboxCap(plugin string, keep time.Duration, maxRows int) error {
	if err := s.PruneOutbox(keep); err != nil {
		return err
	}
	if maxRows <= 0 {
		return nil
	}
	_, err := s.db.Exec(`
		DELETE FROM outbox
		WHERE plugin = ?
		  AND seq <= (SELECT seq FROM outbox WHERE plugin = ? ORDER BY seq DESC LIMIT 1 OFFSET ?)`,
		plugin, plugin, maxRows)
	return err
}

// ErrSchemaNewer matches errors returned when iridium.db has a higher schema than this binary.
var ErrSchemaNewer = errors.New("schema version is newer than this binary") // internal: matched locally by cmd/iridium to choose ExitSchemaNewer

// SchemaNewerError wraps a newer-database migration refusal while preserving its message text.
type SchemaNewerError struct {
	DB, Own int
}

func (e SchemaNewerError) Error() string {
	return fmt.Sprintf("schema version %d is newer than this binary's %d", e.DB, e.Own)
}

func (e SchemaNewerError) Is(target error) bool { return target == ErrSchemaNewer }
