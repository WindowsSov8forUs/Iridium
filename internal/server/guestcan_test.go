package server

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// A guest adds a new agent to its channel, in the channel's folder; names it, sets what wakes it,
// takes it out, archives it (started for this channel); not the people, not elsewhere, not an
// agent of another folder, a session there is or another Iridium's.
func TestGuestAddsAndRemovesAgent(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	add := func(ch string, m api.NewMember) (int, api.ChannelMembers) {
		b, _ := json.Marshal(m)
		code, raw := w.do('B', "POST", "/v1/internal/channels/"+ch+"/members", b, "")
		var ms api.ChannelMembers
		json.Unmarshal([]byte(raw), &ms)
		return code, ms
	}
	for _, bad := range []api.NewMember{{Agent: api.AgentClaude, Cwd: atHost("/")}, {Session: w.otherAgent}, {Agent: api.AgentClaude, Node: "other"}, {Agent: api.AgentClaude, Mode: "bypassPermissions"}} {
		if code, _ := add(w.a, bad); code < 400 {
			t.Errorf("%+v: %d", bad, code)
		}
	}
	if code, _ := add(w.b, api.NewMember{Agent: api.AgentClaude}); code < 400 {
		t.Fatalf("into a channel it is not in: %d", code)
	}
	code, ms := add(w.a, api.NewMember{Agent: api.AgentClaude, Nick: "pal"})
	if code != 200 {
		t.Fatalf("adding: %d", code)
	}
	id := ""
	for _, m := range ms.Members {
		if m.Nick == "pal" {
			id = m.Session
		}
	}
	st, err := l.s.ss.State(id)
	if err != nil || st.Cwd != l.work {
		t.Fatalf("its agent, in the channel's folder: %v %+v", err, st)
	}
	member := ident.AgentOf(w.l.s.self, id)
	if code, raw := w.do('B', "PATCH", "/v1/internal/channels/"+w.a+"/members/"+member, []byte(`{"nick":"buddy","on":[{"message":{}}]}`), ""); code != 200 {
		t.Fatalf("naming it: %d %s", code, raw)
	}
	if code, _ := w.do('B', "PATCH", "/v1/internal/channels/"+w.a+"/members/"+w.l.s.personID(w.kumo), []byte(`{"nick":"x"}`), ""); code != 403 {
		t.Errorf("a person's member changed: %d", code)
	}
	if code, _ := w.do('B', "DELETE", "/v1/internal/channels/"+w.b+"/members/"+ident.AgentOf(w.l.s.self, w.helperB), nil, ""); code < 400 {
		t.Fatalf("took an agent out of a channel it is not in: %d", code)
	}
	if code, _ := w.do('P', "DELETE", "/v1/internal/channels/"+w.a+"/members/"+member, nil, ""); code < 400 {
		t.Fatalf("an app took it out: %d", code)
	}
	// Archived with it: one started for A, in A alone.
	if code, raw := w.do('B', "DELETE", "/v1/internal/channels/"+w.a+"/members/"+member+"?archive=1", nil, ""); code != 200 {
		t.Fatalf("taking it out: %d %s", code, raw)
	}
	if l.s.ch.In(w.a, id) {
		t.Fatal("still in A")
	}
	if st, _ := l.s.ss.State(id); !st.Archived {
		t.Fatal("not archived")
	}
	// And back.
	if code, raw := w.do('B', "POST", "/v1/internal/channels/"+w.a+"/archived/"+member, nil, ""); code != 200 {
		t.Fatalf("bringing it back: %d %s", code, raw)
	}
	if !l.s.ch.In(w.a, id) {
		t.Fatal("not back in A")
	}
	// One that works in another channel too: taken out, not archived by a guest.
	l.want(200, "socket", "POST", "/v1/internal/channels/"+w.c+"/members", api.NewMember{Session: w.helperA2}, nil)
	if code, _ := w.do('B', "DELETE", "/v1/internal/channels/"+w.a+"/members/"+ident.AgentOf(w.l.s.self, w.helperA2)+"?archive=1", nil, ""); code != 403 {
		t.Errorf("archived an agent not started for it by a guest: %d", code)
	}
}

// A guest sets an agent of its channel's model, effort, name and a mode that asks; never one
// that asks nobody, nor anything of an agent elsewhere.
func TestGuestAgentSettings(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	put := func(id, what, body string) (int, string) {
		return w.do('B', "PUT", "/v1/internal/sessions/"+id+"/"+what, []byte(body), "")
	}
	for _, m := range []string{"bypassPermissions", "dontAsk", "danger-full-access"} {
		code, raw := put(w.helperA, "mode", `{"mode":"`+m+`"}`)
		var e api.Error
		json.Unmarshal([]byte(raw), &e)
		if code != 403 || e.Code != "bypass_mode" {
			t.Errorf("mode %s: %d %s", m, code, raw)
		}
	}
	if code, raw := put(w.helperA, "mode", `{"mode":"plan"}`); code != 200 {
		t.Errorf("mode plan: %d %s", code, raw)
	}
	if code, raw := put(w.helperA, "model", `{"model":"haiku"}`); code != 200 {
		t.Errorf("model: %d %s", code, raw)
	}
	if code, raw := put(w.helperA, "effort", `{"effort":"low"}`); code != 200 {
		t.Errorf("effort: %d %s", code, raw)
	}
	if code, _ := put(w.helperB, "model", `{"model":"haiku"}`); code < 400 {
		t.Errorf("an agent elsewhere's model: %d", code)
	}
	if code, _ := w.do('B', "PATCH", "/v1/internal/sessions/"+w.helperA, []byte(`{"archived":true}`), ""); code != 403 {
		t.Errorf("archived an agent by its row: %d", code)
	}
	// Its colour, as its name (kumo, 2026-12-08); not with anything else. (Tests have no sessions
	// index to keep it: past the guest's check is enough.)
	if code, raw := w.do('B', "PATCH", "/v1/internal/sessions/"+w.helperA, []byte(`{"color":"green"}`), ""); code == 403 || code == 404 {
		t.Errorf("an agent's colour: %d %s", code, raw)
	}
	if code, _ := w.do('B', "PATCH", "/v1/internal/sessions/"+w.helperA, []byte(`{"color":"blue","archived":true}`), ""); code != 403 {
		t.Errorf("an agent's colour and its archiving: %d", code)
	}
	if code, _ := w.do('B', "PATCH", "/v1/internal/sessions/"+w.helperB, []byte(`{"color":"blue"}`), ""); code < 400 {
		t.Errorf("an agent elsewhere's colour: %d", code)
	}
	if code, _ := w.do('P', "PUT", "/v1/internal/sessions/"+w.helperA+"/model", []byte(`{"model":"haiku"}`), ""); code < 400 {
		t.Errorf("an app set its model: %d", code)
	}
	// A new agent with no mode: its own, unless that asks nobody (dsh's): then one that asks.
	for _, c := range []struct {
		kind       api.Agent
		mode, want string
		ok         bool
	}{{api.AgentClaude, "", "", true}, {api.AgentClaude, "plan", "plan", true}, {api.AgentClaude, "bypassPermissions", "", false}, {"dsh", "", "workspace-write", true}} {
		got, err := guestMode(c.kind, c.mode)
		if got != c.want || (err == nil) != c.ok {
			t.Errorf("guestMode(%s, %q): %q %v", c.kind, c.mode, got, err)
		}
	}
}

// A guest makes a channel in a folder group given to it, in its folder or one under it, and sees
// it there; not in another group, another folder, nor with no group. It archives one only guests
// are in.
func TestGuestMakesChannelInGroup(t *testing.T) {
	t.Parallel()
	// Folder groups listed (Satori's guilds): folder discovery.
	w := newAccessWorldWith(t, true, func(s *Server, cfg config.Config) {
		empty := t.TempDir()
		s.Discover = discover.New(discover.Options{ClaudeDir: cfg.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: s.st, Hub: s.hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf})
	})
	l := w.l
	mk := func(guild int64, ext map[string]any) (int, satori.Channel) {
		body := map[string]any{"_data": ext}
		if guild != 0 {
			body["guild_id"] = strconv.FormatInt(guild, 10)
		}
		var ch satori.Channel
		code := w.sat('B', "channel.create", body, &ch)
		return code, ch
	}
	ga := l.work + "/ga"
	if err := os.MkdirAll(ga+"/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	code, ch := mk(w.groupA, map[string]any{})
	if code != 200 {
		t.Fatalf("in its group: %d", code)
	}
	st, err := l.s.ss.State(ch.ID)
	if err != nil || st.Cwd != ga || l.s.st.Overlay(ch.ID).Workspace != w.groupA {
		t.Fatalf("its folder and group: %v %+v", err, st.Session)
	}
	if w.get('B', "/v1/internal/sessions/"+ch.ID, nil) != 200 {
		t.Fatal("not seen by its maker")
	}
	if code, _ := mk(w.groupA, map[string]any{"cwd": atHost(ga + "/sub"), "agent": "claude"}); code != 200 {
		b, _ := json.Marshal(map[string]any{"guild_id": strconv.FormatInt(w.groupA, 10), "_data": map[string]any{"cwd": atHost(ga + "/sub"), "agent": "claude"}})
		_, raw := w.do('B', "POST", "/v1/channel.create", b, "")
		t.Fatalf("under its group's folder, with an agent: %d %s", code, raw)
	}
	for _, bad := range []struct {
		guild int64
		ext   map[string]any
	}{{0, map[string]any{"cwd": atHost(ga)}}, {w.groupA, map[string]any{"cwd": atHost(l.work)}}, {w.groupA, map[string]any{"cwd": atHost(ga + "/../gb")}}, {w.groupB, map[string]any{}},
		{w.groupA, map[string]any{"members": map[string]any{"people": []string{"*"}}}}} {
		if code, _ := mk(bad.guild, bad.ext); code < 400 {
			t.Errorf("%d %v: %d", bad.guild, bad.ext, code)
		}
	}
	if code := w.sat('P', "channel.create", map[string]any{"guild_id": strconv.FormatInt(w.groupA, 10)}, nil); code < 400 {
		t.Errorf("an app made one: %d", code)
	}
	// Renamed, pinned by it; not moved out of its group.
	if code := w.sat('B', "channel.update", map[string]any{"channel_id": ch.ID, "data": map[string]any{"name": "ours"}, "_data": map[string]any{"pinned": true}}, nil); code != 200 {
		t.Fatalf("renaming it: %d", code)
	}
	if code := w.sat('B', "channel.update", map[string]any{"channel_id": ch.ID, "_data": map[string]any{"workspace": w.groupB}}, nil); code != 403 {
		t.Errorf("moved to another group: %d", code)
	}
	// Archived: by it while only guests are in it; A, the host's, not.
	if code := w.sat('B', "channel.delete", map[string]any{"channel_id": w.a}, nil); code != 403 {
		t.Errorf("archived A: %d", code)
	}
	_, other := mk(w.groupA, map[string]any{})
	if code := w.sat('T', "message.create", map[string]any{"channel_id": other.ID, "content": "mine too"}, nil); code != 200 {
		t.Fatalf("kumo speaking: %d", code)
	}
	if code := w.sat('B', "channel.delete", map[string]any{"channel_id": other.ID}, nil); code != 403 {
		t.Errorf("archived one kumo spoke in: %d", code)
	}
	if code := w.sat('B', "channel.delete", map[string]any{"channel_id": ch.ID}, nil); code != 200 {
		t.Fatalf("archiving its own: %d", code)
	}
	if st, _ := l.s.ss.State(ch.ID); !st.Archived {
		t.Fatal("not archived")
	}
	path := "/v1/internal/guilds/" + strconv.FormatInt(w.groupA, 10)
	l.want(200, "socket", "PATCH", path, api.GuildPatch{Path: new("")}, nil)
	code, unbound := mk(w.groupA, nil)
	if code != 200 {
		t.Fatalf("guest in unbound group: %d", code)
	}
	if st, err := l.s.ss.State(unbound.ID); err != nil || st.Cwd != filepath.Join(l.s.Home, api.ScratchDir) || st.Workspace != w.groupA {
		t.Fatalf("guest working directory: %+v %v", st, err)
	}
	if code, _ := mk(w.groupA, map[string]any{"cwd": atHost(l.work)}); code != 403 {
		t.Fatalf("guest chose an outside directory: %d", code)
	}
	_, _, img := attachedFiles(t, l.work)
	l.want(200, "socket", "PUT", path+"/avatar", map[string]string{"avatar": base64.StdEncoding.EncodeToString(img)}, nil)
	if code := w.get('B', path+"/avatar", nil); code != 200 {
		t.Fatalf("guest reading a shared avatar: %d", code)
	}
	if code := w.get('B', "/v1/internal/guilds/"+strconv.FormatInt(w.groupB, 10)+"/avatar", nil); code != 422 {
		t.Fatalf("unshared guild avatar: %d", code)
	}
	if code, _ := w.do('B', "DELETE", path+"/avatar", nil, ""); code != 403 {
		t.Fatalf("guest removed a guild avatar: %d", code)
	}
}

func TestGuestTurnControlsUseWorkingChannel(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	id := w.helperA2
	w.l.want(200, "socket", "POST", "/v1/internal/channels/"+w.c+"/members", api.NewMember{Session: id}, nil)
	router := w.l.s.route
	_, err := router.Add(route.Call{Session: id, Channel: w.c, Seq: 1, Input: "first"})
	if err != nil {
		t.Fatal(err)
	}
	router.Watch(session.Notice{Kind: session.NoticeTurnStart, Session: id, Turn: "turn"})
	router.Take(id, "turn", "first")
	_, err = router.Add(route.Call{Session: id, Channel: w.a, Seq: 2, Input: "later"})
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []byte{'B', 'A'} {
		for _, sub := range []string{"interrupt", "stop", "tasks/task/stop", "continue", "queue/later/steer"} {
			code, raw := w.do(who, "POST", "/v1/internal/sessions/"+id+"/"+sub, nil, "")
			if code != 403 || !strings.Contains(raw, "a guest stops and steers") || strings.Contains(raw, w.c) {
				t.Errorf("%c %s: %d %s", who, sub, code, raw)
			}
		}
	}
	router.Watch(session.Notice{Kind: session.NoticeTurnEnd, Session: id, Turn: "turn"})
	router.Watch(session.Notice{Kind: session.NoticeTurnStart, Session: id, Turn: "next"})
	router.Take(id, "next", "later")
	if code, raw := w.do('B', "POST", "/v1/internal/sessions/"+id+"/interrupt", nil, ""); code == 403 {
		t.Fatalf("guest refused in own channel: %d %s", code, raw)
	}
}
