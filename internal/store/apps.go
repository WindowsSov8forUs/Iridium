package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// appsSchema is migration 26 (0.2, docs/gate.md "应用和登录"): terminals split into apps and the
// logins of ir_web; the host stays "local".
//
//   - The old logins table (the panels' browser cookies) is web_sessions, by login.
//   - A channel is an app: its ID and token_hash kept, so its TOKEN still works. type is what it
//     is shown as, display only: "computer" for an executor, else "".
//   - A panel is a login of the built-in app ir_web, its ID kept; approved as it was made.
//   - logins is any app's: (app, id); approved_at NULL is a login waiting to be approved. perms is
//     a placeholder for S2's permissions; until then they stay in permissions, by ID.
//   - An invite is a slot for a login of ir_web, approved beforehand, with what it may do (perms,
//     the server's JSON): an --owner one's is Claude, by the person at the machine.
//   - A device is its app's or login's; the devices table keeps only the host's.
//   - Push subscriptions only of the host and ir_web's logins (an app's browser had none).
const appsSchema = `ALTER TABLE logins RENAME TO web_sessions;
	ALTER TABLE web_sessions RENAME COLUMN terminal TO login;
	DROP INDEX logins_terminal;
	CREATE INDEX web_sessions_login ON web_sessions(login);
	-- Times in ns since the epoch, 0 for none.
	CREATE TABLE apps (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		type TEXT NOT NULL DEFAULT '',
		token_hash TEXT UNIQUE,
		avatar BLOB,
		avatar_version TEXT NOT NULL DEFAULT '',
		device TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		last_seen_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE logins (
		app TEXT NOT NULL,
		id TEXT NOT NULL,
		name TEXT NOT NULL,
		avatar BLOB,
		avatar_version TEXT NOT NULL DEFAULT '',
		user_handle BLOB,
		passkeys TEXT NOT NULL DEFAULT '[]',
		device TEXT NOT NULL DEFAULT '',
		perms TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		approved_at INTEGER,
		last_active INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (app, id)
	);
	INSERT INTO apps (id, name, type, token_hash, avatar, avatar_version, device, created_at, last_seen_at)
		SELECT t.id, t.name, IIF(EXISTS (SELECT 1 FROM machines m WHERE m.terminal = t.id), 'computer', ''), t.token_hash,
			t.avatar, t.avatar_version, IFNULL((SELECT d.device FROM devices d WHERE d.terminal = t.id), ''), t.created_at, t.last_seen_at
		FROM terminals t WHERE t.kind = 'channel';
	INSERT INTO logins (app, id, name, avatar, avatar_version, user_handle, passkeys, device, created_at, approved_at, last_active)
		SELECT 'ir_web', t.id, t.name, t.avatar, t.avatar_version, t.user_handle, t.passkeys,
			IFNULL((SELECT d.device FROM devices d WHERE d.terminal = t.id), ''), t.created_at, t.created_at, t.last_seen_at
		FROM terminals t WHERE t.kind = 'panel';
	DELETE FROM devices WHERE terminal <> 'local';
	DROP TABLE terminals;
	ALTER TABLE invites ADD COLUMN perms TEXT NOT NULL DEFAULT '';
	UPDATE invites SET perms = json_object('claudeOwner', json_object('by', 'local', 'at', created_at / 1000000)) WHERE owner = 1;
	ALTER TABLE invites DROP COLUMN owner;
	DELETE FROM push_subscriptions WHERE terminal <> 'local'
		AND terminal NOT IN (SELECT id FROM logins WHERE app = 'ir_web');`

// peopleSchema is migration 51 (kumo, 2026-11-30; 56 made it 访客模式): no scopes or agent lists,
// two classes of people instead.
//
//   - A login of ir_web is trusted or basic (class); every one there is trusted. A new row is
//     basic till the server says otherwise (its invite's class, as the login joins).
//   - A basic login enters only its channels (login_channels).
//   - An app is trusted when it was given all (or nothing, as one paired before 0.2); one given
//     less is not, and enters only the channels whose people name it or its logins.
//   - A computer's owner is kept (it was in memory only, lost at each start): the first login of
//     ir_web for every computer there, who approved it not being known.
//   - An invite not yet taken that gave less than all goes (what it would give is no more); the
//     rest make trusted logins.
const peopleSchema = `ALTER TABLE logins ADD COLUMN class TEXT NOT NULL DEFAULT 'basic';
	UPDATE logins SET class = 'trusted' WHERE app = 'ir_web';
	CREATE TABLE IF NOT EXISTS login_channels (
		login   TEXT NOT NULL,
		channel TEXT NOT NULL,
		PRIMARY KEY (login, channel)
	);
	CREATE INDEX IF NOT EXISTS login_channels_channel ON login_channels (channel);
	ALTER TABLE apps ADD COLUMN owner TEXT NOT NULL DEFAULT '';
	UPDATE apps SET owner = IFNULL((SELECT id FROM logins WHERE app = 'ir_web' AND approved_at IS NOT NULL
			ORDER BY created_at, id LIMIT 1), '')
		WHERE type = 'computer' OR id IN (SELECT terminal FROM machines);
	ALTER TABLE apps ADD COLUMN trusted INTEGER NOT NULL DEFAULT 0;
	UPDATE apps SET trusted = 1 WHERE perms = '' OR NOT json_valid(perms)
		OR (EXISTS (SELECT 1 FROM json_each(apps.perms, '$.agents') WHERE value = '*')
			AND EXISTS (SELECT 1 FROM json_each(apps.perms, '$.scope') WHERE value = '*'));
	DELETE FROM invites WHERE login = '' AND perms <> '' AND json_valid(perms) AND json_type(perms, '$._perms') = 'object'
		AND NOT (EXISTS (SELECT 1 FROM json_each(invites.perms, '$._perms.agents') WHERE value = '*')
			AND EXISTS (SELECT 1 FROM json_each(invites.perms, '$._perms.scope') WHERE value = '*'));
	UPDATE invites SET perms = '{"class":"trusted"}' WHERE login = '';`

// deviceLoginsSchema is migration 53 (webapp.Session, webapp.Cred). The sessions from before get an
// ID and keep their long cookie till their device binds a key.
const deviceLoginsSchema = `ALTER TABLE web_sessions ADD COLUMN id TEXT NOT NULL DEFAULT '';
	UPDATE web_sessions SET id = 'h' || substr(hash, 1, 9);
	CREATE UNIQUE INDEX IF NOT EXISTS web_sessions_id ON web_sessions(id);
	ALTER TABLE web_sessions ADD COLUMN cookie_until INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE web_sessions ADD COLUMN pub_key BLOB;
	ALTER TABLE web_sessions ADD COLUMN via TEXT NOT NULL DEFAULT '';
	ALTER TABLE web_sessions ADD COLUMN platform TEXT NOT NULL DEFAULT '';
	ALTER TABLE web_sessions ADD COLUMN place TEXT NOT NULL DEFAULT '';
	ALTER TABLE web_sessions ADD COLUMN fails INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE web_sessions ADD COLUMN renew_locked_until INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE web_sessions ADD COLUMN app INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE logins ADD COLUMN totp BLOB;
	ALTER TABLE logins ADD COLUMN totp_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE logins ADD COLUMN totp_step INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE logins ADD COLUMN self_bind INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE invites ADD COLUMN self_bind INTEGER NOT NULL DEFAULT 0;`

// Gate is the store as the core's (package gate's) Store: apps and the logins of this node.
func (s *Store) Gate() gate.Store { return gateStore{s} }

// Web is the store as the web layer's (package webapp's) Store: its logins' passkeys (in their rows of
// logins), invites and web sessions.
func (s *Store) Web() webapp.Store { return webStore{s} }

type gateStore struct{ s *Store }

type webStore struct{ s *Store }

func nanos(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func fromNanos(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

func (g gateStore) Load() (gate.State, error) {
	st := gate.State{Endpoints: []gate.Endpoint{}}
	rows, err := g.s.db.Query(`SELECT id, name, kind, type, owner, token_hash, avatar, avatar_version, created_at, last_seen_at, approved_at, aliases, owner_manual FROM (
			SELECT id, name, 'channel' AS kind, type, owner, IFNULL(token_hash, '') AS token_hash, avatar, avatar_version, created_at, last_seen_at, 0 AS approved_at, aliases,

				EXISTS(SELECT 1 FROM meta WHERE key = 'ownerManual:' || apps.id) AS owner_manual FROM apps
			UNION ALL SELECT id, name, CASE WHEN `+isBot+` THEN 'bot' ELSE 'panel' END, '', owner, IFNULL((SELECT hash FROM bot_tokens WHERE bot = id), ''),
				avatar, avatar_version, created_at, last_active, IFNULL(approved_at, 0), '', 0 FROM logins WHERE app = ?
		) ORDER BY created_at, id`, g.s.Node())
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var e gate.Endpoint
		var created, seen, approved int64
		var aliases string
		if err := rows.Scan(&e.ID, &e.Name, &e.Kind, &e.Type, &e.Owner, &e.TokenHash, &e.Avatar, &e.AvatarVersion, &created, &seen, &approved, &aliases, &e.OwnerManual); err != nil {
			return st, err
		}
		if aliases != "" {
			_ = json.Unmarshal([]byte(aliases), &e.Aliases)
		}
		e.CreatedAt, e.LastSeenAt, e.ApprovedAt = fromNanos(created), fromNanos(seen), fromNanos(approved)
		st.Endpoints = append(st.Endpoints, e)
	}
	return st, rows.Err()
}

// isBot: a row of logins is a Bot's (ident.BotPrefix).
const isBot = `id GLOB '` + ident.BotPrefix + `*'`

// Apply is one transaction: the deletions, then the upserts. An app or login deleted takes its
// permissions (kept by its ID: a login of the node "<node>/<login>", an app with no login and a
// linked Iridium by their own), the credentials it is Master of (none then) and channels, and an
// app its logins, with it; a person its passkeys (in its row), a Bot its TOKEN.
func (g gateStore) Apply(c gate.Change) error {
	self := g.s.Node()
	defer g.s.accessChanged()
	defer g.s.loginsChanged()
	return g.s.Tx(func(tx *sql.Tx) error {
		for _, id := range c.DeleteEndpoints {
			for _, q := range []string{
				`DELETE FROM access WHERE machine IN (SELECT 'phone:' || id FROM phones WHERE machine = ?1)`,
				`DELETE FROM phones WHERE machine = ?1`,
				`DELETE FROM apps WHERE id = ?1`,
				`DELETE FROM bot_tokens WHERE bot = ?1`,
				`DELETE FROM meta WHERE key IN ('ownerManual:' || ?1, 'app-color:' || ?1) OR (key='master' AND value=?2 || '/' || ?1)`,
				`DELETE FROM access WHERE machine=?1 OR who=?2 || '/' || ?1`,
				`UPDATE secrets SET master='' WHERE master=?2 || '/' || ?1`,
				`DELETE FROM logins WHERE app = ?1 OR (app = ?2 AND id = ?1)`,
				`DELETE FROM permissions WHERE terminal IN (?1, ?2 || '/' || ?1)`,
			} {
				if _, err := tx.Exec(q, id, self); err != nil {
					return err
				}
			}
		}
		for _, e := range c.Endpoints {
			var err error
			if e.Kind != gate.KindChannel {
				var had string
				if err := tx.QueryRow(`SELECT name FROM logins WHERE app = ? AND id = ?`, self, e.ID).Scan(&had); err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if e.Name != had {
					if err := g.s.checkName(tx, ident.PersonOf(self, e.ID), e.Name); errors.Is(err, ErrNickTaken) {
						return gate.ErrNameTaken
					} else if err != nil {
						return err
					}
				}
				if e.Kind == gate.KindBot && e.TokenHash != "" {
					_, err = tx.Exec(`INSERT INTO bot_tokens (bot, hash) VALUES (?, ?) ON CONFLICT (bot) DO UPDATE SET hash = excluded.hash`, e.ID, e.TokenHash)
				} else if e.Kind == gate.KindBot {
					_, err = tx.Exec(`DELETE FROM bot_tokens WHERE bot = ?`, e.ID)
				}
				if err != nil {
					return err
				}
				var approved any
				if !e.ApprovedAt.IsZero() {
					approved = nanos(e.ApprovedAt)
				}
				_, err = tx.Exec(`INSERT INTO logins (app, id, name, owner, avatar, avatar_version, created_at, approved_at, last_active)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT (app, id) DO UPDATE SET name = excluded.name, owner = excluded.owner, avatar = excluded.avatar, avatar_version = excluded.avatar_version,
						created_at = excluded.created_at, approved_at = excluded.approved_at, last_active = excluded.last_active`,
					g.s.Node(), e.ID, e.Name, e.Owner, e.Avatar, e.AvatarVersion, nanos(e.CreatedAt), approved, nanos(e.LastSeenAt))
			} else {
				var token any
				if e.TokenHash != "" {
					token = e.TokenHash
				}
				// Changing the owner revokes all shares (and phone rosters under it) in the same transaction.
				if _, err := tx.Exec(`DELETE FROM access WHERE (machine=?1 OR machine IN (SELECT 'phone:' || id FROM phones WHERE machine=?1)) AND EXISTS(SELECT 1 FROM apps WHERE id=?1 AND owner<>?2)`, e.ID, e.Owner); err != nil {
					return err
				}
				if e.OwnerManual {
					_, err = tx.Exec(`INSERT OR IGNORE INTO meta (key, value) VALUES (?, '1')`, "ownerManual:"+e.ID)
				} else {
					_, err = tx.Exec(`DELETE FROM meta WHERE key = ?`, "ownerManual:"+e.ID)
				}
				if err != nil {
					return err
				}
				aliases := ""
				if len(e.Aliases) > 0 {
					b, _ := json.Marshal(e.Aliases)
					aliases = string(b)
				}
				_, err = tx.Exec(`INSERT INTO apps (id, name, type, owner, token_hash, avatar, avatar_version, created_at, last_seen_at, aliases)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT (id) DO UPDATE SET name = excluded.name, type = excluded.type, owner = excluded.owner,
						token_hash = excluded.token_hash, avatar = excluded.avatar, avatar_version = excluded.avatar_version,
						created_at = excluded.created_at, last_seen_at = excluded.last_seen_at, aliases = excluded.aliases`,
					e.ID, e.Name, e.Type, e.Owner, token, e.Avatar, e.AvatarVersion, nanos(e.CreatedAt), nanos(e.LastSeenAt), aliases)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (w webStore) Load() (webapp.State, error) {
	st := webapp.State{Creds: []webapp.Cred{}, Invites: []webapp.Invite{}, Sessions: []webapp.Session{}}
	db := w.s.db
	rows, err := db.Query(`SELECT id, user_handle, passkeys FROM logins WHERE app = ? AND NOT `+isBot+` ORDER BY created_at, id`, w.s.Node())
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var c webapp.Cred
		var passkeys string
		if err := rows.Scan(&c.Login, &c.UserHandle, &passkeys); err != nil {
			rows.Close()
			return st, err
		}
		if err := json.Unmarshal([]byte(passkeys), &c.Passkeys); err != nil {
			rows.Close()
			return st, err
		}
		if len(c.Passkeys) == 0 {
			c.Passkeys = nil
		}
		st.Creds = append(st.Creds, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	rows, err = db.Query(`SELECT id, hash, name, setup, perms, login, created_at, expires_at FROM invites ORDER BY created_at, id`)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var i webapp.Invite
		var perms string
		var created, expires int64
		if err := rows.Scan(&i.ID, &i.Hash, &i.Name, &i.Setup, &perms, &i.Login, &created, &expires); err != nil {
			rows.Close()
			return st, err
		}
		if perms != "" {
			i.Perms = []byte(perms)
		}
		i.CreatedAt, i.ExpiresAt = fromNanos(created), fromNanos(expires)
		st.Invites = append(st.Invites, i)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	rows, err = db.Query(`SELECT id, hash, cookie_until, pub_key, login, via, platform, place, passkey, device,
		created_at, last_seen_at, expires_at, app FROM web_sessions ORDER BY created_at, id`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var l webapp.Session
		var created, seen, expires, cookie int64
		if err := rows.Scan(&l.ID, &l.Hash, &cookie, &l.PubKey, &l.Login, &l.Via, &l.Platform, &l.Place, &l.Passkey, &l.Device,
			&created, &seen, &expires, &l.App); err != nil {
			return st, err
		}
		l.CreatedAt, l.LastSeenAt, l.ExpiresAt = fromNanos(created), fromNanos(seen), fromNanos(expires)
		l.CookieUntil = fromNanos(cookie)
		st.Sessions = append(st.Sessions, l)
	}
	return st, rows.Err()
}

// Apply is one transaction: the deletions, then the upserts. A login's credentials go into its
// row of logins, which must be there (the core made it).
func (w webStore) Apply(c webapp.Change) error {
	return w.s.Tx(func(tx *sql.Tx) error {
		for _, id := range c.DeleteInvites {
			if _, err := tx.Exec(`DELETE FROM invites WHERE id = ?`, id); err != nil {
				return err
			}
		}
		for _, id := range c.DeleteSessions {
			if _, err := tx.Exec(`DELETE FROM web_sessions WHERE id = ?`, id); err != nil {
				return err
			}
		}
		for _, x := range c.Creds {
			passkeys := []byte("[]")
			if x.Passkeys != nil {
				var err error
				if passkeys, err = json.Marshal(x.Passkeys); err != nil {
					return err
				}
			}
			res, err := tx.Exec(`UPDATE logins SET user_handle = ?, passkeys = ? WHERE app = ? AND id = ?`,
				x.UserHandle, string(passkeys), w.s.Node(), x.Login)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return fmt.Errorf("store: no login %s of this node for its passkeys", x.Login)
			}
		}
		for _, i := range c.Invites {
			_, err := tx.Exec(`INSERT INTO invites (id, hash, name, setup, perms, login, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET hash = excluded.hash, name = excluded.name, setup = excluded.setup,
					perms = excluded.perms, login = excluded.login, created_at = excluded.created_at, expires_at = excluded.expires_at`,
				i.ID, i.Hash, i.Name, i.Setup, string(i.Perms), i.Login, nanos(i.CreatedAt), nanos(i.ExpiresAt))
			if err != nil {
				return err
			}
		}
		for _, l := range c.Sessions {
			// By its ID: its cookie's hash (the table's key) changes as the next cookie comes.
			if _, err := tx.Exec(`DELETE FROM web_sessions WHERE id = ?`, l.ID); err != nil {
				return err
			}
			_, err := tx.Exec(`INSERT INTO web_sessions (id, hash, cookie_until, pub_key, login, via, platform, place,
					passkey, device, created_at, last_seen_at, expires_at, app) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				l.ID, l.Hash, nanos(l.CookieUntil), l.PubKey, l.Login, l.Via, l.Platform, l.Place,
				l.Passkey, l.Device, nanos(l.CreatedAt), nanos(l.LastSeenAt), nanos(l.ExpiresAt), l.App)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// Devices is the device each app, login and the host set (SetDevice), by storage ID.
func (s *Store) Devices() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT id, device FROM apps WHERE device <> ''
		UNION ALL SELECT id, device FROM logins WHERE device <> ''
		UNION ALL SELECT terminal, device FROM devices`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, d string
		if err := rows.Scan(&id, &d); err != nil {
			return nil, err
		}
		out[id] = d
	}
	return out, rows.Err()
}

// Device is the device id (an app's, a login's of the node, or the host's) set, "" for none.
func (s *Store) Device(id string) (string, error) {
	var d string
	err := s.db.QueryRow(`SELECT device FROM apps WHERE id = ?1
		UNION ALL SELECT device FROM logins WHERE app = ?2 AND id = ?1
		UNION ALL SELECT device FROM devices WHERE terminal = ?1 LIMIT 1`, id, s.Node()).Scan(&d)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return d, err
}

// ErrNoOne: no app, login of the node or host by that ID.
var ErrNoOne = fault.New(fault.NoSuchLogin, "no such app or login")

// SetDevice stores the device id (an app, a login of the node, or the host) is on.
func (s *Store) SetDevice(id, device string) error {
	if id == gate.HostID {
		_, err := s.db.Exec(`INSERT INTO devices (terminal, device) VALUES (?, ?) ON CONFLICT (terminal) DO UPDATE SET device = excluded.device`, id, device)
		return err
	}
	self := s.Node()
	return s.Tx(func(tx *sql.Tx) error {
		n := int64(0)
		for _, q := range []string{`UPDATE apps SET device = ?2 WHERE id = ?1`, `UPDATE logins SET device = ?2 WHERE app = ?3 AND id = ?1`} {
			r, err := tx.Exec(q, id, device, self)
			if err != nil {
				return err
			}
			k, _ := r.RowsAffected()
			n += k
		}
		if n == 0 {
			return ErrNoOne
		}
		return nil
	})
}
