package store

import (
	"database/sql"
	"encoding/json"
	"math/rand/v2"
	"path"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/deliver"
)

// NamePoolEntry is one name in the node's automatic naming pool.
// Scopes is empty for universal names ("*"), or holds agent names ("claude") and/or
// agent/model patterns ("agy/gemini-*", "claude/opus").
type NamePoolEntry struct {
	Name      string
	Scopes    []string
	CreatedAt int64
	UsedEver  bool
}

const defaultPoolNames = "Aki Akane Anzu Aoi Aya Botan Chie Chise Ema Emi En Fumi Fuyu Hana Haru Hina Hiro Hoshi Iori Itsuki Izumi Jun Kaede Kai Kana Kei Ken Kiri Kiyo Koto Kou Kuro Mai Maki Masa Mei Mika Mina Mio Mirai Mitsu Momiji Nagi Nao Natsu Nene Noa Rei Ren Riku Rin Rina Ritsu Rui Ryo Sakura Saki Sena Shima Shin Shun Sora Sumire Taki Tama Tetsu Toki Tsubaki Umi Wakaba Yoru Yui Yuki Yuna Zen"

func seedNamePool(tx *sql.Tx) error {
	ts := now()
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO name_pool (name, scopes, created_at, used_ever) VALUES (?, '[]', ?, 0)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, n := range strings.Fields(defaultPoolNames) {
		if _, err := stmt.Exec(n, ts); err != nil {
			return err
		}
	}
	// Mark names already held by existing agents as unlocked in the Pokédex.
	_, err = tx.Exec(`UPDATE name_pool SET used_ever = 1 WHERE name IN (SELECT name FROM agent_names)`)
	return err
}

// NormalizeScopes deduplicates and lowercases scopes; empty or containing "*" becomes nil (universal).
func NormalizeScopes(scopes []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range scopes {
		for _, part := range strings.Split(raw, ",") {
			s := strings.ToLower(strings.TrimSpace(part))
			if s == "" || s == "*" || s == "all" {
				return nil
			}
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	slices.Sort(out)
	return out
}

// NamePool lists every entry in the pool ordered alphabetically (case-insensitive).
func (s *Store) NamePool() ([]NamePoolEntry, error) {
	rows, err := s.db.Query(`SELECT name, scopes, created_at, used_ever FROM name_pool ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NamePoolEntry
	for rows.Next() {
		var e NamePoolEntry
		var raw string
		var used int
		if err := rows.Scan(&e.Name, &raw, &e.CreatedAt, &used); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &e.Scopes)
		e.UsedEver = used != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddNamePool inserts new pool entries or updates scopes of existing entries, preserving used_ever.
func (s *Store) AddNamePool(items []NamePoolEntry) (added, updated int, err error) {
	ts := now()
	err = s.Tx(func(tx *sql.Tx) error {
		for _, item := range items {
			name := strings.TrimSpace(item.Name)
			if name == "" {
				continue
			}
			scopes := NormalizeScopes(item.Scopes)
			if scopes == nil {
				scopes = []string{}
			}
			b, _ := json.Marshal(scopes)
			var exists int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM name_pool WHERE name = ? COLLATE NOCASE`, name).Scan(&exists); err != nil {
				return err
			}
			if exists > 0 {
				if _, err := tx.Exec(`UPDATE name_pool SET name = ?, scopes = ? WHERE name = ? COLLATE NOCASE`, name, string(b), name); err != nil {
					return err
				}
				updated++
			} else {
				if _, err := tx.Exec(`INSERT INTO name_pool (name, scopes, created_at, used_ever) VALUES (?, ?, ?, 0)`, name, string(b), ts); err != nil {
					return err
				}
				added++
			}
		}
		return nil
	})
	return added, updated, err
}

// RemoveNamePool deletes matching names from the pool (case-insensitive).
func (s *Store) RemoveNamePool(names []string) (removed int, err error) {
	err = s.Tx(func(tx *sql.Tx) error {
		for _, n := range names {
			n = strings.TrimSpace(n)
			if n == "" {
				continue
			}
			res, err := tx.Exec(`DELETE FROM name_pool WHERE name = ? COLLATE NOCASE`, n)
			if err != nil {
				return err
			}
			if k, _ := res.RowsAffected(); k > 0 {
				removed += int(k)
			}
		}
		return nil
	})
	return removed, err
}

// MarkPoolUsed marks name as having been used at least once if it exists in the pool.
func (s *Store) MarkPoolUsed(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	_, err := s.db.Exec(`UPDATE name_pool SET used_ever = 1 WHERE name = ? COLLATE NOCASE`, name)
	return err
}

// PoolTier classifies how an entry matches (agent, model):
// 0 = model-specific, 1 = agent-specific, 2 = universal, -1 = does not match.
func PoolTier(scopes []string, agent, model string) int {
	if len(scopes) == 0 {
		return 2
	}
	a := strings.ToLower(strings.TrimSpace(agent))
	m := strings.ToLower(strings.TrimSpace(model))
	best := -1
	for _, raw := range scopes {
		sc := strings.ToLower(strings.TrimSpace(raw))
		if sc == "" || sc == "*" {
			if best < 0 || best > 2 {
				best = 2
			}
			continue
		}
		if sa, sm, hasModel := strings.Cut(sc, "/"); hasModel {
			if a != "" && m != "" && (sa == "*" || sa == a) && matchModelPattern(sm, m) {
				return 0
			}
			continue
		}
		if a != "" && sc == a {
			if best < 0 || best > 1 {
				best = 1
			}
		}
	}
	return best
}

// matchModelPattern matches pattern against model (both lowercased): exact, glob (* / ?), or
// substring match (so "opus" matches "claude-opus-4-6" and "gemini-*" matches "gemini-4-neon").
func matchModelPattern(pattern, model string) bool {
	if pattern == "" || pattern == "*" || pattern == model {
		return true
	}
	if strings.ContainsAny(pattern, "*?[]") {
		if ok, err := path.Match(pattern, model); err == nil && ok {
			return true
		}
		return false
	}
	return strings.Contains(model, pattern)
}

// DrawPoolName atomically draws one free name for (agent, model) using inner-to-outer scope
// priority (model-specific > agent-specific > universal), marks it used_ever = 1, and returns
// the picked name plus the number of eligible free names remaining after the draw.
func (s *Store) DrawPoolName(agent, model string) (picked string, remaining int, err error) {
	err = s.Tx(func(tx *sql.Tx) error {
		active, err := s.activeNames(tx)
		if err != nil {
			return err
		}
		taken := map[string]bool{}
		for _, a := range active {
			taken[strings.ToLower(strings.TrimSpace(a.Name))] = true
		}
		rows, err := tx.Query(`SELECT name, scopes FROM name_pool`)
		if err != nil {
			return err
		}
		defer rows.Close()
		var tiers [3][]string
		for rows.Next() {
			var name, raw string
			if err := rows.Scan(&name, &raw); err != nil {
				return err
			}
			if taken[strings.ToLower(name)] || deliver.Reserved(name) || !deliver.NickSyntax(name) {
				continue
			}
			var scopes []string
			_ = json.Unmarshal([]byte(raw), &scopes)
			tier := PoolTier(scopes, agent, model)
			if tier >= 0 && tier < 3 {
				tiers[tier] = append(tiers[tier], name)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		total := len(tiers[0]) + len(tiers[1]) + len(tiers[2])
		if total == 0 {
			return nil
		}
		var bucket []string
		for i := range tiers {
			if len(tiers[i]) > 0 {
				bucket = tiers[i]
				break
			}
		}
		picked = bucket[rand.IntN(len(bucket))]
		remaining = total - 1
		_, err = tx.Exec(`UPDATE name_pool SET used_ever = 1 WHERE name = ? COLLATE NOCASE`, picked)
		return err
	})
	return picked, remaining, err
}
