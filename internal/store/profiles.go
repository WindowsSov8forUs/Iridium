package store

import (
	"database/sql"
	"errors"
	"strings"
)

// Profiles and roles (docs/channels.md "资料", "角色").

// ChannelProfileKey is the profile key of a channel, or of a session's agent: "c:<id>", by the
// channel's id or the session's.
func ChannelProfileKey(id string) string { return "c:" + id }

// PersonProfileKey is the profile key of a person or an app, by its member ("<app>/<login>", "<app>").
func PersonProfileKey(member string) string { return "u:" + member }

// RoleProfileKey is the profile key of role id.
func RoleProfileKey(id string) string { return "r:" + id }

// BackgroundKey is where the background image of the profile under key was kept (avatars): no
// card has a background now (kumo, 2026-11-25); what was kept is taken away with its profile.
func BackgroundKey(key string) string { return "b:" + key }

// Profile is what is kept of a profile beside its name and its face's image: Persona, an agent's
// own words on how it works, for its system prompt alone; Avatar: an emoji or a colour
// ("#2f4f6f") in place of an image, "" for the image, or none. The table's background column is
// no longer read or written.
type Profile struct {
	Persona string
	Avatar  string
}

// Profile is the profile kept under key; zero if none.
func (s *Store) Profile(key string) Profile {
	var p Profile
	_ = s.db.QueryRow(`SELECT persona, avatar FROM profiles WHERE key = ?`, key).Scan(&p.Persona, &p.Avatar)
	return p
}

// Profiles are the profiles whose keys begin with prefix, by key.
func (s *Store) Profiles(prefix string) (map[string]Profile, error) {
	rows, err := s.db.Query(`SELECT key, persona, avatar FROM profiles WHERE substr(key, 1, ?) = ?`, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Profile{}
	for rows.Next() {
		var k string
		var p Profile
		if err := rows.Scan(&k, &p.Persona, &p.Avatar); err != nil {
			return nil, err
		}
		out[k] = p
	}
	return out, rows.Err()
}

// SetProfile keeps p under key, in place of what was there; a zero p takes the row away.
func (s *Store) SetProfile(key string, p Profile) error {
	defer s.facesChanged()
	if p == (Profile{}) {
		_, err := s.db.Exec(`DELETE FROM profiles WHERE key = ?`, key)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO profiles (key, persona, avatar, at) VALUES (?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET persona = excluded.persona, avatar = excluded.avatar, at = excluded.at`,
		key, p.Persona, p.Avatar, now())
	return err
}

// CopyProfile makes what is kept under key from (the profile, the face) to's too.
func (s *Store) CopyProfile(from, to string) error {
	defer s.facesChanged()
	return s.Tx(func(tx *sql.Tx) error {
		for _, q := range []struct {
			q    string
			args []any
		}{
			{`DELETE FROM profiles WHERE key = ?`, []any{to}},
			{`INSERT INTO profiles (key, persona, avatar, at) SELECT ?, persona, avatar, ? FROM profiles WHERE key = ?`, []any{to, now(), from}},
			{`DELETE FROM avatars WHERE key IN (?, ?)`, []any{to, BackgroundKey(to)}},
			{`INSERT INTO avatars (key, image, version, at) SELECT ?, image, version, ? FROM avatars WHERE key = ?`, []any{to, now(), from}},
		} {
			if _, err := tx.Exec(q.q, q.args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// DropProfile takes away what is kept under key: the profile, the face, a background once kept.
func (s *Store) DropProfile(key string) error {
	defer s.facesChanged()
	return s.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM profiles WHERE key = ?`, key); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM avatars WHERE key IN (?, ?)`, key, BackgroundKey(key))
		return err
	})
}

// AvatarVersions are the versions of the images whose keys begin with prefix, by key.
func (s *Store) AvatarVersions(prefix string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, version FROM avatars WHERE substr(key, 1, ?) = ?`, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ---- the sessions before a cleared one ----

// Now is the session session goes on as now: the one it was cleared into, and on through each
// cleared after (MoveAgent); session itself if it never was.
func (s *Store) Now(session string) string {
	seen := map[string]bool{session: true}
	for range 64 {
		var next string
		if s.db.QueryRow(`SELECT session FROM session_before WHERE before = ? ORDER BY at DESC LIMIT 1`, session).Scan(&next) != nil || seen[next] {
			break
		}
		seen[next] = true
		session = next
	}
	return session
}

// Before are the sessions session went on from, the latest first: the one it was cleared from,
// the one that was, at most limit of them.
func (s *Store) Before(session string, limit int) []Cleared {
	var out []Cleared
	seen := map[string]bool{session: true}
	for len(out) < limit {
		var c Cleared
		if s.db.QueryRow(`SELECT before, at FROM session_before WHERE session = ?`, session).Scan(&c.Session, &c.At) != nil || seen[c.Session] {
			break
		}
		seen[c.Session] = true
		out = append(out, c)
		session = c.Session
	}
	return out
}

// Cleared is a session another went on from, and when (ms).
type Cleared struct {
	Session string
	At      int64
}

// ---- who was named ----

// ChannelAt is the first message of Channel that names Reader (a login, "<app>/<login>") and
// that it has not read. Everyone: it names all the members, not the reader alone.
type ChannelAt struct {
	Channel  string
	Reader   string
	Seq      int64
	Everyone bool
}

// AddChannelAt notes that message seq of channel names reader, unless an earlier one that it
// has not read is noted already, or it has read that far (an agent's words are noted a moment
// after they are in the channel, and may have been read by then); one that named everyone gives
// way to one that names the reader.
func (s *Store) AddChannelAt(channel, reader string, seq int64, everyone bool) error {
	_, err := s.db.Exec(`INSERT INTO channel_ats (channel, reader, seq, everyone)
		SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM channel_reads WHERE channel = ? AND reader = ? AND seq >= ?)
		ON CONFLICT (channel, reader) DO UPDATE SET everyone = 0 WHERE channel_ats.everyone = 1 AND excluded.everyone = 0`,
		channel, reader, seq, everyone, channel, reader, seq)
	return err
}

// ClearChannelAts forgets what named reader in channel up to message seq: it has read them.
// It reports whether there was something.
func (s *Store) ClearChannelAts(channel, reader string, seq int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM channel_ats WHERE channel = ? AND reader = ? AND seq <= ?`, channel, reader, seq)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

type Mention struct {
	Channel, Name, Text string
	Seq                 int64
}

// UnreadMentions returns the sender and words of each marked unread mention for reader.
func (s *Store) UnreadMentions(reader string) ([]Mention, error) {
	rows, err := s.db.Query(`SELECT a.channel, a.seq, m.name, m.text
		FROM channel_ats a JOIN channel_messages m ON m.channel = a.channel AND m.seq = a.seq
		WHERE a.reader = ? AND m.gone = 0 ORDER BY a.channel, a.seq`, reader)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mention
	for rows.Next() {
		var m Mention
		if err := rows.Scan(&m.Channel, &m.Seq, &m.Name, &m.Text); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ChannelAts are what names reader and it has not read, in every channel.
func (s *Store) ChannelAts(reader string) ([]ChannelAt, error) {
	rows, err := s.db.Query(`SELECT channel, reader, seq, everyone FROM channel_ats WHERE reader = ?`, reader)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelAt
	for rows.Next() {
		var a ChannelAt
		if err := rows.Scan(&a.Channel, &a.Reader, &a.Seq, &a.Everyone); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---- what an agent was told of the profiles ----

// ProfileTold is what session's agent was last told of the profiles in channel (JSON); "" if
// nothing yet.
func (s *Store) ProfileTold(session, channel string) string {
	var v string
	_ = s.db.QueryRow(`SELECT told FROM profile_told WHERE session = ? AND channel = ?`, session, channel).Scan(&v)
	return v
}

// SetProfileTold keeps told as what session's agent was last told of the profiles in channel.
func (s *Store) SetProfileTold(session, channel, told string) error {
	_, err := s.db.Exec(`INSERT INTO profile_told (session, channel, told) VALUES (?, ?, ?)
		ON CONFLICT (session, channel) DO UPDATE SET told = excluded.told`, session, channel, told)
	return err
}

// ---- roles ----

// Role is a card kept to start sessions from: Name is the card's own; its intro, persona, face and
// background are the profile under RoleProfileKey(ID). Model, Effort and Preset (dsh's) are what
// its sessions start with unless told otherwise (kumo, 2026-12-08: the effort too); no mode.
// Attach: the key they start with pressed (api.NewSession.Attach: Claude's UltraCode, a dsh
// plugin's; "" none). Color: its card's colour ("#rrggbb"; "" its face's).
type Role struct {
	ID      string
	Name    string
	Agent   string
	Model   string
	Effort  string
	Preset  string
	Attach  string
	Color   string
	Sort    float64
	Created int64
}

// ErrRoleName: another role has the name.
var ErrRoleName = errors.New("another role has the name")

// PutRole writes r, in place of the one with its id; ErrRoleName if another has its name.
func (s *Store) PutRole(r Role) error {
	if r.Created == 0 {
		r.Created = now()
	}
	_, err := s.db.Exec(`INSERT INTO roles (id, name, agent, model, effort, preset, attach, color, sort, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, agent = excluded.agent, model = excluded.model,
			effort = excluded.effort, preset = excluded.preset, attach = excluded.attach, color = excluded.color, sort = excluded.sort`,
		r.ID, r.Name, r.Agent, r.Model, r.Effort, r.Preset, r.Attach, r.Color, r.Sort, r.Created)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrRoleName
	}
	return err
}

// Roles are the roles, in their order.
func (s *Store) Roles() ([]Role, error) {
	rows, err := s.db.Query(`SELECT id, name, agent, model, effort, preset, attach, color, sort, created_at FROM roles ORDER BY sort, created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Role
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.ID, &r.Name, &r.Agent, &r.Model, &r.Effort, &r.Preset, &r.Attach, &r.Color, &r.Sort, &r.Created); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RoleUsed notes that login (a member: channel.PersonMember, AppMember) started a session as role
// id now.
func (s *Store) RoleUsed(login, id string) error {
	_, err := s.db.Exec(`INSERT INTO role_uses (login, role, at) VALUES (?, ?, ?)
		ON CONFLICT (login, role) DO UPDATE SET at = excluded.at`, login, id, now())
	return err
}

// RoleUses is when login last started a session as each role (ms), by the role's id.
func (s *Store) RoleUses(login string) (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT role, at FROM role_uses WHERE login = ?`, login)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// DeleteRole takes role id away, with its profile (the sessions started from it
// keep their copies).
func (s *Store) DeleteRole(id string) error {
	if err := s.DropProfile(RoleProfileKey(id)); err != nil {
		return err
	}
	return s.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM roles WHERE id = ?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM role_uses WHERE role = ?`, id)
		return err
	})
}

