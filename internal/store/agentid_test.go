package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/search"
)

func TestUpgradeFarAgentIDs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "iridium.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	self := st.Node()
	peers := []string{"mtpequv7ss2tfzzv", "lukuifh65pnmw5ro", "pxs6zwzlcdkutjmt"}

	const nSessions = 92
	sids := make([]string, nSessions)
	for i := range nSessions {
		sid := fmt.Sprintf("11111111-2222-3333-4444-%012d", i)
		sids[i] = sid
		peer := peers[i%len(peers)]
		if err := st.Keep("far:"+sid, fmt.Sprintf(`{"app":%q,"login":"claude"}`, peer)); err != nil {
			t.Fatal(err)
		}
		legacy := ident.AgentOf(self, sid)
		if err := st.PutChannelMember(ChannelMember{
			Channel:   "ch1",
			Member:    legacy,
			Triggers:  fmt.Sprintf(`[{"message":{"from":[%q]}}]`, ident.AgentOf(self, sids[0])),
			Approvers: fmt.Sprintf(`[%q]`, ident.AgentOf(self, sids[0])),
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.Keep("archived:ch2/"+legacy, fmt.Sprintf(`{"at":1,"nick":"A%d","on":[{"message":{"from":[%q]}}]}`, i, legacy)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`INSERT INTO channel_reads (channel, reader, name, seq, at) VALUES (?, ?, ?, ?, ?)`, "ch1", legacy, "n", i+1, 1); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			canon0 := ident.AgentOf(peer, sid)
			if _, err := st.db.Exec(`INSERT INTO channel_reads (channel, reader, name, seq, at) VALUES (?, ?, ?, ?, ?)`, "ch1", canon0, "n", 10, 2); err != nil {
				t.Fatal(err)
			}
			// Give legacy a higher seq (50) so conflict merge keeps MAX(seq) = 50.
			if _, err := st.db.Exec(`UPDATE channel_reads SET seq = 50 WHERE channel = 'ch1' AND reader = ?`, legacy); err != nil {
				t.Fatal(err)
			}
			// Message with legacy author, <at id>, and searchable word.
			msg := fmt.Sprintf(`<at id="%s" name="Bot0"/> cobalt-beacon-token`, legacy)
			data := fmt.Sprintf(`{"event":{"type":"join","member":%q}}`, legacy)
			res, err := st.db.Exec(`INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone) VALUES ('ch1', 1, ?, 'Bot0', 'said', ?, ?, 'r1', ?, 0, 1, 0, 0)`, legacy, msg, data, legacy)
			if err != nil {
				t.Fatal(err)
			}
			rowid, _ := res.LastInsertId()
			if _, err := st.db.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, rowid, search.Terms(indexed(msg, data))); err != nil {
				t.Fatal(err)
			}
			if _, err := st.db.Exec(`INSERT INTO channel_kinds (channel, seq, bits, who) VALUES ('ch1', 1, 1, ?)`, legacy); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Also keep one local agent untouched.
	localSID := "99999999-8888-7777-6666-555555555555"
	localMember := ident.AgentOf(self, localSID)
	if err := st.PutChannelMember(ChannelMember{Channel: "ch1", Member: localMember, Triggers: "[]"}); err != nil {
		t.Fatal(err)
	}

	// 1. Atomic rollback on mid-way failure: no rows modified.
	boom := errors.New("boom")
	if _, err := st.upgradeFarAgentIDs(func(*sql.Tx) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("expected boom rollback error, got %v", err)
	}
	var stillLegacy int
	if err := st.db.QueryRow(`SELECT count(*) FROM channel_members WHERE member = ?`, ident.AgentOf(self, sids[0])).Scan(&stillLegacy); err != nil || stillLegacy != 1 {
		t.Fatalf("rollback failed: stillLegacy=%d err=%v", stillLegacy, err)
	}

	// 2. Real migration creates backup and rewrites all 92 far sessions.
	rep, err := st.UpgradeFarAgentIDs()
	if err != nil {
		t.Fatal(err)
	}
	if rep.Changed == 0 {
		t.Fatalf("expected changed rows > 0, got %+v", rep)
	}
	if _, err := os.Stat(dbPath + ".pre-agent-id.bak"); err == nil {
		t.Fatalf("unexpected .pre-agent-id.bak created")
	}

	// 3. Zero remaining legacy far IDs across entire database.
	farMap, err := st.farAgentMap(self)
	if err != nil {
		t.Fatal(err)
	}
	pairs := make([]string, 0, len(farMap)*2)
	for sid, app := range farMap {
		pairs = append(pairs, ident.AgentOf(self, sid), ident.AgentOf(app, sid))
	}
	if left, err := st.hasFarAgentIDs(ident.AgentOf(self, ""), strings.NewReplacer(pairs...)); err != nil || left {
		t.Fatalf("remaining legacy far IDs: left=%v err=%v", left, err)
	}
	// Derived channel_kinds index row dropped by the channel_messages update trigger.
	var kindLegacy int
	if err := st.db.QueryRow(`SELECT count(*) FROM channel_kinds WHERE who = ?`, ident.AgentOf(self, sids[0])).Scan(&kindLegacy); err != nil || kindLegacy != 0 {
		t.Fatalf("legacy channel_kinds row remained: count=%d err=%v", kindLegacy, err)
	}
	// Local agent untouched.
	var localCount int
	if err := st.db.QueryRow(`SELECT count(*) FROM channel_members WHERE member = ?`, localMember).Scan(&localCount); err != nil || localCount != 1 {
		t.Fatalf("local agent altered: count=%d err=%v", localCount, err)
	}
	// Read cursor conflict kept MAX(seq) = 50.
	canon0 := ident.AgentOf(peers[0], sids[0])
	var readSeq int
	if err := st.db.QueryRow(`SELECT seq FROM channel_reads WHERE channel = 'ch1' AND reader = ?`, canon0).Scan(&readSeq); err != nil || readSeq != 50 {
		t.Fatalf("channel_reads merge seq=%d err=%v, want 50", readSeq, err)
	}
	// FTS search still finds the migrated message.
	var hits int
	if err := st.db.QueryRow(`SELECT count(*) FROM channel_fts WHERE channel_fts MATCH ?`, search.Query("cobalt-beacon-token")).Scan(&hits); err != nil || hits != 1 {
		t.Fatalf("FTS search hits=%d err=%v, want 1", hits, err)
	}

	// 4. Idempotent on re-run.
	rep2, err := st.UpgradeFarAgentIDs()
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Changed != 0 {
		t.Fatalf("second run not idempotent: %+v", rep2)
	}
}
