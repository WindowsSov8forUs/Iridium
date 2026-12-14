package store

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"

	"github.com/kumoSleeping/iridium/internal/ident"
)

// GitHub bindings (docs/api.md "GitHub"): a login's GitHub account and its token, kept in the meta
// table under "github:<member>", the token sealed as the secrets' values are.

const githubKey = "github:"

// GitHub is a login's binding: Member, the login; the account's Login, ID, Avatar; At (ms).
type GitHub struct {
	Member string `json:"-"`
	Login  string `json:"login"`
	ID     int64  `json:"id"`
	Avatar string `json:"avatar,omitempty"`
	At     int64  `json:"at"`
	Sealed string `json:"sealed"`
}

// PutGitHub binds member to g's account with token, in place of one it had.
func (s *Store) PutGitHub(g GitHub, token string) error {
	sealed, err := s.seal(githubKey+g.Member, token)
	if err != nil {
		return err
	}
	g.Sealed = base64.StdEncoding.EncodeToString(sealed)
	b, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return s.Keep(githubKey+g.Member, string(b))
}

// GitHubs are the bindings, by member.
func (s *Store) GitHubs() ([]GitHub, error) {
	return githubBindings(s.db)
}

// githubBindings also reads through the transaction that is about to move the bindings.
func githubBindings(db interface {
	Query(string, ...any) (*sql.Rows, error)
}) ([]GitHub, error) {
	rows, err := db.Query(`SELECT key, value FROM meta WHERE key GLOB 'github:*'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GitHub{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		var g GitHub
		if v == "" || json.Unmarshal([]byte(v), &g) != nil {
			continue
		}
		g.Member = strings.TrimPrefix(k, githubKey)
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out, nil
}

// GitHubToken is member's binding and its token; ok false if it has none.
func (s *Store) GitHubToken(member string) (GitHub, string, bool, error) {
	v := s.Kept(githubKey + member)
	if v == "" {
		return GitHub{}, "", false, nil
	}
	var g GitHub
	if err := json.Unmarshal([]byte(v), &g); err != nil {
		return GitHub{}, "", false, err
	}
	g.Member = member
	tok, err := s.openGitHub(member, g.Sealed)
	if err != nil {
		return GitHub{}, "", false, err
	}
	return g, tok, true, nil
}

func (s *Store) openGitHub(member, encoded string) (string, error) {
	sealed, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	return s.open(githubKey+member, sealed)
}

// setGitHubSeal updates only the token in member's row. Its authenticated name will be next.
func (s *Store) setGitHubSeal(tx *sql.Tx, member, next, token string) error {
	sealed, err := s.seal(githubKey+next, token)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE meta SET value = json_set(value, '$.sealed', ?) WHERE key = ?`,
		base64.StdEncoding.EncodeToString(sealed), githubKey+member)
	return err
}

// resealMovedGitHubs runs before the same transaction renames the keys.
func (s *Store) resealMovedGitHubs(tx *sql.Tx, rename func(string) string) error {
	bindings, err := githubBindings(tx)
	if err != nil {
		return err
	}
	for _, g := range bindings {
		next := rename(g.Member)
		if next == g.Member || g.Sealed == "" {
			continue
		}
		token, err := s.openGitHub(g.Member, g.Sealed)
		if err != nil {
			continue // Move the already unreadable binding with its ciphertext intact.
		}
		if err := s.setGitHubSeal(tx, g.Member, next, token); err != nil {
			return err
		}
	}
	return nil
}

// ResealGitHub repairs local bindings whose keys 0.2.126 moved without resealing the token.
// A rebound account already opens under its full name. A token neither name opens is left alone.
func (s *Store) ResealGitHub() (int, error) {
	n := 0
	err := s.Tx(func(tx *sql.Tx) error {
		bindings, err := githubBindings(tx)
		if err != nil {
			return err
		}
		for _, g := range bindings {
			node, login, ok := ident.Login(g.Member)
			if !ok || node != s.Node() || g.Sealed == "" {
				continue
			}
			if _, err := s.openGitHub(g.Member, g.Sealed); err == nil {
				continue
			}
			token, err := s.openGitHub(login, g.Sealed)
			if err != nil {
				continue
			}
			if err := s.setGitHubSeal(tx, g.Member, g.Member, token); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// GitHubTokens are the bound tokens, by account login (to be masked).
func (s *Store) GitHubTokens() map[string]string {
	all, _ := s.GitHubs()
	out := map[string]string{}
	for _, g := range all {
		if _, tok, ok, err := s.GitHubToken(g.Member); ok && err == nil {
			out["GITHUB_"+strings.ToUpper(strings.ReplaceAll(g.Login, "-", "_"))] = tok
		}
	}
	return out
}

// DeleteGitHub unbinds member.
func (s *Store) DeleteGitHub(member string) error {
	_, err := s.db.Exec(`DELETE FROM meta WHERE key = ?`, githubKey+member)
	return err
}
