package desktop

import (
	"strings"

	"github.com/kumoSleeping/iridium/internal/join"
)

// The app logged in to an Iridium joins it as that login's computer, with no code to read and
// nobody to allow it (kumo, 2026-12-04): the Iridium's page in the app's window, logged in, asks
// it for a join code (POST /v1/internal/computers/code) and hands it over the bridge
// (ir:joincode); the runtime pairs with it (Server.Code). Whether this computer joins that
// Iridium at all is the switch here (授权操作), never the page's.

// canJoinCode is what a page that hands join codes says in its hello.
const canJoinCode = "joincode"

// wantsCode: the join to s is on with nothing to come in by: no TOKEN kept here, no join code,
// no card asked for.
func wantsCode(s Server) bool {
	if s.Off || s.Local || s.Code != "" || s.Card {
		return false
	}
	base, err := join.BaseDir()
	return err == nil && !join.HasToken(base, s.URL)
}

// joinCodeLike: s may be a join code (the Iridium says whether it is one).
func joinCodeLike(s string) bool {
	return s != "" && len(s) <= 64 && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

// codeWanted opens, out of sight, the page of each Iridium logged in to whose join wants a code
// and has no page yet to get it one; those with a page are told (their hello again).
// Only with the main window there: none is made for it (the next one made does it).
func (u *ui) codeWanted() {
	u.mu.Lock()
	there := u.main != nil
	u.mu.Unlock()
	if !there {
		return
	}
	c, _ := loadConfig()
	for _, s := range c.Servers {
		if !wantsCode(s) || !s.LoggedIn {
			continue
		}
		if !u.toServerPages(s.URL, u.hello(c, s.URL)) {
			u.openOutOfSight(s.URL)
		}
	}
}
