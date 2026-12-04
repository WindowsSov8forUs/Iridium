package server

import (
	"os"
	"path/filepath"

	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// MoveOwn moves the sessions that were their own channel to channels of their own (docs/relay.md
// "旧会话", store.MoveOwn): once, as the daemon starts, with the sessions it hosts known (m.Load)
// and none taken up, no server made: nothing else reads or writes what it moves. The report is
// kept as text in the state folder (iridium.own.txt) and a line of the log says what was moved.
// A move that failed left the database as it was: the daemon starts all the same, and tries
// again at its next start.
func MoveOwn(cfg config.Config, m *session.Manager, logf func(string, ...any)) {
	d := store.OwnDefaults{Everyone: channel.Everyone, PersonRow: channel.PersonRow, AgentOn: channel.EncodeTriggers(channel.EveryoneOn)}
	rep, err := m.Store().MoveOwn(d, session.NewChannelID, func(id string) store.OwnInfo {
		title, cwd, machine := m.Told(id)
		return store.OwnInfo{Name: title, Cwd: cwd, Machine: machine}
	})
	if rep == nil {
		if err != nil {
			logf("server: moving the sessions that were their own channel: %v", err)
		}
		return
	}
	text := rep.Text()
	if err != nil {
		text += "not moved: " + err.Error() + "\n"
	}
	if werr := os.WriteFile(filepath.Join(cfg.StatePath(), "iridium.own.txt"), []byte(text), 0o600); werr != nil {
		logf("server: the report of the sessions' move: %v", werr)
	}
	moved, copied := 0, 0
	for _, x := range rep.Moved {
		moved, copied = moved+x.Moved, copied+x.Copied
	}
	if err != nil {
		logf("server: the sessions that were their own channel were not moved, the database is as it was: %v (the report: iridium.own.txt)", err)
		return
	}
	logf("server: %d sessions that were their own channel moved to channels: %d messages moved, %d copied, %d checks failed, %d ms (the copy before: %s)", len(rep.Moved), moved, copied, len(rep.Failed), rep.Ms, rep.Backup)
}
