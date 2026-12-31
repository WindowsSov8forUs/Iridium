package store

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/namepool"
)

// ErrNickTaken rejects an explicit choice of a name already in use.
var ErrNickTaken = namepool.ErrNickTaken

// AgentNames includes archived agents and excludes sessions without a name.
func (s *Store) AgentNames() (map[string]string, error) {
	return s.sessionTexts(`SELECT session, name FROM agent_names`)
}

// SetAgentCalled assigns an agent its initial name. SetAgentName writes a session title.
func (s *Store) SetAgentCalled(id, name string) error {
	return s.WithNameTx(id, func(tx namepool.Tx) error { return tx.Claim(name) })
}

// ReleaseUnpublishedName removes the name of a session that failed to start.
func (s *Store) ReleaseUnpublishedName(id string) error {
	defer s.nameRevision.Add(1)
	_, err := s.db.Exec(`DELETE FROM agent_names WHERE session = ?`, id)
	return err
}

// Claim is shared by automatic and explicit initial assignments.
func (p *poolTx) Claim(name string) error {
	var far bool
	if err := p.tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM meta WHERE key=? AND value<>'')`, "far:"+p.id).Scan(&far); err != nil {
		return err
	}
	if far {
		return namepool.ErrFarNick
	}
	var current string
	err := p.tx.QueryRow(`SELECT name FROM agent_names WHERE session=?`, p.id).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current == name {
		return nil
	}
	if current != "" {
		return namepool.ErrFixedName
	}
	if err := p.st.checkName(p.tx, p.member, name); err != nil {
		return err
	}
	_, err = p.tx.Exec(`INSERT INTO agent_names (session, name) VALUES (?, ?)`, p.id, name)
	p.claimed = err == nil
	return err
}

// NickScope supplies the member's fallback name and names visible through the
// channel's linked agents, people and bots. Other nicknames are read in the write transaction.
type NickScope struct {
	Own      string
	Reserved []string
}

func (s *Store) CheckChannelNick(channel, id, nick string, scope NickScope) error {
	return s.checkChannelNick(s.db, channel, ident.AgentOf(s.Node(), id), nick, scope)
}

func (s *Store) checkChannelNick(tx poolReader, channel, member, nick string, scope NickScope) error {
	_, err := s.resolveChannelNick(tx, channel, member, nick, scope, false)
	return err
}

// A restore tries the saved nickname, then the runtime name, then a new
// channel-only nickname. Explicit edits and ordinary invitations never redraw.
func (s *Store) resolveChannelNick(tx poolReader, channel, member, nick string, scope NickScope, restoring bool) (string, error) {
	if nick == "" && scope.Own == "" {
		return "", nil
	}
	rows, err := tx.Query(`SELECT m.nick, coalesce(n.name, '') FROM channel_members m
		LEFT JOIN agent_names n ON n.session = substr(m.member, length(?1)+1) AND m.member = ?1 || n.session
		WHERE m.channel = ? AND m.member <> ?`, ident.AgentOf(s.Node(), ""), channel, member)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var aliases []string
	for rows.Next() {
		var alias, base string
		if err := rows.Scan(&alias, &base); err != nil {
			return "", err
		}
		if alias != "" {
			aliases = append(aliases, alias)
		}
		if base != "" {
			scope.Reserved = append(scope.Reserved, base)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}

	// The same base name can occur on different nodes. Only explicit
	// nicknames have to avoid the other members' base names as well.
	available := func(n string) bool {
		shown := cmp.Or(n, scope.Own)
		match := func(other string) bool { return strings.EqualFold(other, shown) }
		return !slices.ContainsFunc(aliases, match) && (n == "" || !deliver.Reserved(n) && !slices.ContainsFunc(scope.Reserved, match))
	}
	if available(nick) {
		return nick, nil
	}
	if !restoring {
		return "", fmt.Errorf("%q: %w", cmp.Or(nick, scope.Own), ErrNickTaken)
	}
	if nick != "" && available("") {
		return "", nil
	}

	pool, err := s.poolSnapshot(tx, "")
	if err != nil {
		return "", err
	}
	// Prefer a free name, but a nickname can also reuse a name held in
	// another channel. Neither draw reserves a name on this node.
	exclude := append(aliases, scope.Reserved...)
	if n := pool.Draw("", exclude...).Name; n != "" {
		return n, nil
	}
	pool.Active = nil
	if n := pool.Draw("", exclude...).Name; n != "" {
		return n, nil
	}
	// Even if every pool entry is in this channel, restoration must succeed.
	for {
		if n := gate.NewID(5); available(n) {
			return n, nil
		}
	}
}

// SetChannelNick never creates a new member. The channel node owns this
// nickname even when a different node hosts the agent.
func (s *Store) SetChannelNick(channel, id, nick string, scope NickScope) error {
	member := ident.AgentOf(s.Node(), id)
	err := s.Tx(func(tx *sql.Tx) error {
		if err := s.checkChannelNick(tx, channel, member, nick, scope); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE channel_members SET nick = ? WHERE channel = ? AND member = ?`, nick, channel, member)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fault.New(fault.NoSuchMember, "no such member")
		}
		return nil
	})
	if err == nil {
		s.nameRevision.Add(1)
	}
	return err
}

// ActiveName identifies a node login or an agent by its own name.
type ActiveName struct{ Member, Name string }

// ActiveNames includes local logins and agents currently running or shown
// on this node. Archived names are remembered but available for reuse.
func (s *Store) ActiveNames() ([]ActiveName, error) { return s.nodeNames(s.db) }

func (s *Store) nodeNames(q poolReader) ([]ActiveName, error) {
	rows, err := q.Query(`SELECT ?1 || '/' || id, name FROM logins WHERE app = ?1 AND id NOT LIKE 'agent:%'
		UNION ALL SELECT ?2 || session, name FROM agent_names
		WHERE session IN (SELECT session FROM shown WHERE shown = 1 AND agent <> '')
		AND NOT EXISTS (SELECT 1 FROM meta WHERE key = 'far:' || session AND value <> '')`,
		s.Node(), ident.AgentOf(s.Node(), ""))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []ActiveName
	for rows.Next() {
		var n ActiveName
		if err := rows.Scan(&n.Member, &n.Name); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return names, rows.Err()
}

// checkName runs under the same write lock as the name or visibility change.
func (s *Store) checkName(tx *sql.Tx, member, name string) error {
	if name == "" {
		return nil
	}
	names, err := s.nodeNames(tx)
	if err != nil {
		return err
	}
	if deliver.Reserved(name) {
		return fmt.Errorf("%q: %w", name, ErrNickTaken)
	}
	for _, n := range names {
		if n.Member != member && strings.EqualFold(n.Name, name) {
			return fmt.Errorf("%q: %w", name, ErrNickTaken)
		}
	}
	return nil
}

// NameRevision invalidates the channel index after name or nickname writes.
func (s *Store) NameRevision() uint64 { return s.nameRevision.Load() }

// Check before making this session visible. An earlier restore in the
// same batch already holds its name.
func (s *Store) needsNewName(tx *sql.Tx, session string) (bool, error) {
	var name string
	err := tx.QueryRow(`SELECT name FROM agent_names WHERE session = ?`, session).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = s.checkName(tx, ident.AgentOf(s.Node(), session), name)
	if errors.Is(err, ErrNickTaken) {
		return true, nil
	}
	return false, err
}

// Wait until all the returning agents have reclaimed their free names.
// A redraw must not take a sibling's name during a tree restore.
func (s *Store) redrawNames(tx *sql.Tx, ids []string) error {
	pool, err := s.poolSnapshot(tx, "")
	if err != nil {
		return err
	}
	for _, id := range ids {
		// A channel that archived this member has already removed its row.
		// Avoid nicknames there as well as in channels it still belongs to.
		skip, err := strs(tx, `SELECT nick FROM channel_members m WHERE nick<>'' AND member<>?1 AND (
			channel IN (SELECT channel FROM channel_members WHERE member=?1)
			OR EXISTS (SELECT 1 FROM meta WHERE key='archived:'||m.channel||'/'||?1 AND value<>''))`, ident.AgentOf(s.Node(), id))
		if err != nil {
			return err
		}
		draw := pool.Draw("", skip...)
		if draw.Empty {
			_, err = tx.Exec(`DELETE FROM agent_names WHERE session=?`, id)
		} else {
			_, err = tx.Exec(`UPDATE agent_names SET name=? WHERE session=?`, draw.Name, id)
			pool.Active[gate.NameKey(draw.Name)] = true
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// UpgradeActiveNames removes generated channel nicknames and releases duplicate
// local names. A login keeps its name. Among agents the last active session wins.
func (s *Store) UpgradeActiveNames(updatedAt func(string) int64) error {
	// Reading a session's state also reads the store. Resolve duplicates
	// before the write transaction.
	names, err := s.ActiveNames()
	if err != nil {
		return err
	}
	groups := make(map[string][]ActiveName)
	for _, n := range names {
		k := gate.NameKey(n.Name)
		groups[k] = append(groups[k], n)
	}
	var release []ActiveName
	for name, rows := range groups {
		if len(rows) == 1 && !deliver.Reserved(name) {
			continue
		}
		latest := make(map[string]int64)
		keep := ""
		for _, n := range rows {
			id, agent := s.SessionOfMember(n.Member) // local name pool only
			if !agent {
				keep = n.Member // a person always keeps their login name
				break
			}
			latest[n.Member] = updatedAt(id)
		}
		if keep == "" && !deliver.Reserved(name) {
			keep = slices.MinFunc(rows, func(x, y ActiveName) int {
				a, b := x.Member, y.Member
				return cmp.Or(cmp.Compare(latest[b], latest[a]), cmp.Compare(a, b))
			}).Member
		}
		for _, n := range rows {
			if n.Member != keep {
				release = append(release, n)
			}
		}
	}
	defer s.nameRevision.Add(1)
	return s.Tx(func(tx *sql.Tx) error {
		for _, n := range release {
			id, ok := s.SessionOfMember(n.Member)
			if ok {
				if _, err := tx.Exec(`DELETE FROM agent_names WHERE session=? AND name=?`, id, n.Name); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`UPDATE channel_members SET nick='', nick_given=0 WHERE nick_given <> 0`); err != nil {
			return err
		}
		// Check old explicit nicknames only against their own channel.
		rows, err := tx.Query(`SELECT channel, member, nick FROM channel_members WHERE nick<>'' ORDER BY channel, joined_at DESC, member`)
		if err != nil {
			return err
		}
		var aliases []ChannelMember
		for rows.Next() {
			var m ChannelMember
			if err := rows.Scan(&m.Channel, &m.Member, &m.Nick); err != nil {
				rows.Close()
				return err
			}
			aliases = append(aliases, m)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, m := range aliases {
			if err := s.checkChannelNick(tx, m.Channel, m.Member, m.Nick, NickScope{}); errors.Is(err, ErrNickTaken) {
				if _, err := tx.Exec(`UPDATE channel_members SET nick='' WHERE channel=? AND member=?`, m.Channel, m.Member); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
		// A previous release already moved some login keys to the local agent IDs.
		agents := ident.AgentOf(s.Node(), "*")
		if _, err := tx.Exec(`DELETE FROM profiles WHERE key GLOB ?`, PersonProfileKey(agents)); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM meta WHERE key GLOB ?`, "linkfor:"+agents)
		return err
	})
}
