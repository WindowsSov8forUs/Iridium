package server

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
)

// The opener can manage an agent in several channels without learning the
// other channels' identities or gaining control of another member.
func TestManagedAgents(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	s := w.l.s
	call := func(as byte, method, path string, status int, body any) string {
		t.Helper()
		var b []byte
		if body != nil {
			var err error
			if b, err = json.Marshal(body); err != nil {
				t.Fatal(err)
			}
		}
		code, raw := w.do(as, method, "/v1/internal/"+path, b, "")
		if code != status {
			t.Fatalf("%c %s: got %d, want %d: %s", as, path, code, status, raw)
		}
		return raw
	}
	list := func(as byte) []api.ManagedAgent {
		t.Helper()
		var l []api.ManagedAgent
		if err := json.Unmarshal([]byte(call(as, "GET", "agents/managed", 200, nil)), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	call('B', "POST", "channels/"+w.a+"/members", 200, api.NewMember{Agent: api.AgentClaude, Nick: "Mika"})
	mine := list('B')
	if len(mine) != 1 || mine[0].Name != "Mika" {
		t.Fatalf("guest: %+v", mine)
	}
	id := mine[0].ID
	who := ident.AgentOf(s.self, id)
	call('H', "POST", "channels/"+w.b+"/members", 200, api.NewMember{Session: id, Nick: "Blue"})
	if l := list('B'); len(l) != 1 || len(l[0].In) != 1 || l[0].In[0].ID != w.a {
		t.Fatalf("guest channels: %+v", l)
	}
	all := list('T')
	if !slices.ContainsFunc(all, func(a api.ManagedAgent) bool { return a.ID == id && len(a.In) == 2 }) ||
		!slices.ContainsFunc(all, func(a api.ManagedAgent) bool { return a.ID == w.helperA }) {
		t.Fatalf("manager: %+v", all)
	}
	on := onFrom(who)
	ap := []string{who}
	call('H', "PATCH", "channels/"+w.a+"/members/"+ident.AgentOf(s.self, w.helperA), 200, api.MemberPatch{On: &on, Approvers: &ap})
	archive := func(as byte, status int, on bool, ids ...string) string {
		t.Helper()
		return call(as, "POST", "agents/archive", status, api.ArchiveAgents{Sessions: ids, Archived: &on})
	}
	// Only a manager can distinguish a missing session from another login's.
	var missing api.Error
	if err := json.Unmarshal([]byte(archive('T', 404, true, id, "missing")), &missing); err != nil || missing.Code != "no_such_session" {
		t.Fatalf("manager missing session: %+v, %v", missing, err)
	}
	denied := archive('B', 403, true, id, w.helperA)
	if unknown := archive('B', 403, true, id, "missing"); unknown != denied {
		t.Fatalf("guest could distinguish unknown and inaccessible sessions: %s vs %s", unknown, denied)
	}
	if st, err := s.ss.State(id); err != nil || st.Archived || len(s.ch.Of(id)) != 2 {
		t.Fatalf("partial change: %+v %v", st, err)
	}
	archive('B', 200, true, id, id)
	if l := list('B'); len(l) != 1 || !l[0].Archived || len(l[0].In) != 0 {
		t.Fatalf("archived: %+v", l)
	}
	if m, ok := s.memberRow(w.a, ident.AgentOf(s.self, w.helperA)); !ok || len(m.Approvers()) != 0 || len(m.On()) != 0 {
		t.Fatalf("remaining member: %+v", m)
	}
	for _, ch := range []string{w.a, w.b} {
		if s.ch.In(ch, id) || !slices.ContainsFunc(s.archivedOf(ch), func(m api.ChannelMember) bool { return m.Session == id }) {
			t.Fatalf("missing archive in %s", ch)
		}
		messages, err := s.ch.List(ch, 0, -1, 100)
		if err != nil {
			t.Fatal(err)
		}
		events := 0
		for _, msg := range messages {
			if ev := msg.D.Event; ev != nil && ev.Type == "leave" && ev.Member == who {
				events++
			}
		}
		if events != 1 {
			t.Fatalf("%s: %d leave events", ch, events)
		}
	}
	archive('B', 200, false, id)
	if st, err := s.ss.State(id); err != nil || st.Archived || len(s.ch.Of(id)) != 0 {
		t.Fatalf("restored: %+v %v", st, err)
	}
	// A child opened by another login cannot be archived through its parent.
	child, err := s.m.Create(t.Context(), api.NewSession{Cwd: w.l.work, Caller: id}, "ir:"+id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.SetOpener(child, s.personID(w.kumo)); err != nil {
		t.Fatal(err)
	}
	call('H', "POST", "channels/"+w.b+"/members", 200, api.NewMember{Session: child})
	archive('B', 403, true, id)
	if st, err := s.ss.State(id); err != nil || st.Archived {
		t.Fatalf("parent changed: %+v %v", st, err)
	}
	archive('T', 200, true, id, w.helperA)
	if st, err := s.ss.State(child); err != nil || !st.Archived || s.ch.In(w.b, child) {
		t.Fatalf("child left active: %+v %v", st, err)
	}
	if st, err := s.ss.State(w.helperA); err != nil || !st.Archived || s.ch.In(w.a, w.helperA) {
		t.Fatalf("manager archive: %+v %v", st, err)
	}
	// w.a still has w.helperA2 and w.b still has w.helperB, so both stay active.
	for _, ch := range []string{w.a, w.b} {
		if st, err := s.ss.State(ch); err != nil || st.Archived {
			t.Fatalf("multi-agent channel %s should remain active: %+v %v", ch, st, err)
		}
	}
	// w.c has only w.helperC: archiving it archives w.c directly without posting a leave event.
	archive('T', 200, true, w.helperC)
	if st, err := s.ss.State(w.c); err != nil || !st.Archived {
		t.Fatalf("lone-agent channel w.c not archived: %+v %v", st, err)
	}
	helperCWho := ident.AgentOf(s.self, w.helperC)
	msgsC, err := s.ch.List(w.c, 0, -1, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range msgsC {
		if ev := msg.D.Event; ev != nil && ev.Type == "leave" && ev.Member == helperCWho {
			t.Fatalf("unexpected leave event in auto-archived channel w.c: %+v", msg)
		}
	}
}

// POST /v1/internal/channels/archive archives and restores channels in one batch
// and enforces channel management permissions before any write.
func TestArchiveChannelsBatch(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	s := w.l.s
	call := func(as byte, status int, on bool, chs ...string) {
		t.Helper()
		b, err := json.Marshal(api.ArchiveChannels{Channels: chs, Archived: &on})
		if err != nil {
			t.Fatal(err)
		}
		code, raw := w.do(as, "POST", "/v1/internal/channels/archive", b, "")
		if code != status {
			t.Fatalf("%c archive channels: got %d, want %d: %s", as, code, status, raw)
		}
	}
	// Guests cannot batch-archive channels.
	call('B', 403, true, w.a)
	// Missing channel fails atomically before any write.
	call('T', 404, true, w.a, "missing-channel")
	if st, err := s.ss.State(w.a); err != nil || st.Archived {
		t.Fatalf("partial archive on error: %+v %v", st, err)
	}
	// Batch archive both channels at once.
	call('T', 200, true, w.a, w.b)
	for _, ch := range []string{w.a, w.b} {
		if st, err := s.ss.State(ch); err != nil || !st.Archived {
			t.Fatalf("channel %s not archived: %+v %v", ch, st, err)
		}
	}
	// Batch restore both channels at once.
	call('T', 200, false, w.a, w.b)
	for _, ch := range []string{w.a, w.b} {
		if st, err := s.ss.State(ch); err != nil || st.Archived {
			t.Fatalf("channel %s not restored: %+v %v", ch, st, err)
		}
	}
}
