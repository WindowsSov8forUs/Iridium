package server

import (
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
)

// An app's requests are its own, by its TOKEN, in a channel that names it (it makes none,
// kumo 2026-12-04): Claude as any agent; its tag, its usage; files in and out. What an agent does
// through ir in a turn the app started is the app's too, limited as a guest's agent is.
func TestAppSessionsAndAgents(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, cfg config.Config, work string) {
		empty := t.TempDir()
		s.Discover = discover.New(discover.Options{ClaudeDir: cfg.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: s.st, Hub: s.hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf})
		s.Folders = discover.DefaultFolders("/")
	})
	tok := l.newApp("bot")
	bot, botID := tok.Token, tok.App.ID
	l.create(403, bot, api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "hi"})
	sid := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", sid, "ok: first")
	l.nameIn(sid, botID)
	every := onFrom("*")
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+sid+"/members/agent:"+sid, api.MemberPatch{On: &every}, nil)
	if code, _ := l.send(bot, sid, api.Send{Text: "hi"}); code != 200 {
		t.Fatalf("the app speaks where it is named: %d", code)
	}
	l.waitReply(bot, sid, "ok: hi")
	page := l.page("web", sid)
	// As its login (an app speaks Satori as one): app·login.
	if i := slices.IndexFunc(page.Blocks, func(b api.Block) bool { return b.Text == "hi" }); i < 0 ||
		page.Blocks[i].From != "bot" || page.Blocks[i].FromLogin != "main" || page.Blocks[i].FromTerminal != botID {
		t.Fatalf("the app's message: %+v", page.Blocks)
	}
	waitUsage(t, l.s.st, botID)

	// Files: out and in; a file there is not is no such file.
	l.want(422, bot, "GET", "/v1/internal/sessions/"+sid+"/files/nope", nil, nil)
	l.want(200, bot, "POST", "/v1/internal/sessions/"+sid+"/uploads", api.NewUpload{Name: "a.txt", Size: 3}, nil)

	// An agent's ir in the app's session is the app: its usage, no managing.
	as := "agent-in:" + sid
	_, sent := l.send(as, sid, api.Send{Text: "from inside"})
	if id, tag, ok := l.s.st.Source(sent.Input); !ok || id != botID || tag != "ir:"+sid {
		t.Errorf("the agent's message: %q %q %v", id, tag, ok)
	}
	// ir send names the session it runs in but no agent flag: still a letter from that session,
	// still the app's to count.
	_, sent = l.send("ir-in:"+sid, sid, api.Send{Text: "by ir send"})
	if id, tag, ok := l.s.st.Source(sent.Input); !ok || id != botID || tag != "ir:"+sid {
		t.Errorf("ir send's message: %q %q %v", id, tag, ok)
	}
	l.waitReply(bot, sid, "ok: by ir send")
	page = l.page("web", sid)
	if b := page.Blocks[len(page.Blocks)-2]; b.From != "ir:"+sid || b.FromTerminal != botID {
		t.Errorf("ir send's block: %+v", b)
	}
	// The list is public; what manages it is not.
	var pub api.Apps
	if l.want(200, as, "GET", "/v1/internal/apps", nil, &pub); pub.Full || pub.Apps[0].UsedToday != 0 {
		t.Errorf("the public list: %+v", pub)
	}
	l.want(403, as, "DELETE", "/v1/internal/apps/nobot", nil, nil)
	l.want(403, as, "GET", "/v1/internal/files?path="+l.work, nil, nil)
	l.want(403, as, "PATCH", "/v1/internal/guilds/1", api.GuildPatch{Name: new("x")}, nil)
	// One in a session 本机 opened stays 本机.
	mine := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "mine"})
	l.waitReply("socket", mine, "ok: mine")
	_, sent = l.send("agent-in:"+mine, mine, api.Send{Text: "again"})
	if id, tag, _ := l.s.st.Source(sent.Input); id != "local" || tag != "ir:"+mine {
		t.Errorf("本机's session's agent: %q %q", id, tag)
	}
	l.want(200, "agent-in:"+mine, "GET", "/v1/internal/apps", nil, nil)
}
