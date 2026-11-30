package store

import (
	"encoding/json"

	"github.com/kumoSleeping/iridium/internal/api"
)

// prefsKey is where a member's settings for the page are kept (the meta table), by member.
const prefsKey = "prefs:"

// Prefs are member's settings for the page, as kept: none set, the zero value.
func (s *Store) Prefs(member string) api.Prefs {
	var p api.Prefs
	if v := s.Kept(prefsKey + member); v != "" {
		_ = json.Unmarshal([]byte(v), &p)
	}
	return p
}

// SetPrefs keeps p as member's settings for the page.
func (s *Store) SetPrefs(member string, p api.Prefs) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.Keep(prefsKey+member, string(b))
}
