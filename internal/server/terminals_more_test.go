package server

import (
	"regexp"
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
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	agent := l.agentOf(ch)
	l.nameIn(ch, botID)
	every := onFrom("*")
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+agent, api.MemberPatch{On: &every}, nil)
	if code, _ := l.send(bot, ch, api.Send{Text: "hi"}); code != 200 {
		t.Fatalf("the app speaks where it is named: %d", code)
	}
	l.waitReply(bot, ch, "ok: hi")
	// As its login (an app speaks Satori as one): app·login, on the agent's record of the turn
	// (the words under their number, as a channel gives them).
	said := func(words string) func(api.Block) bool {
		re := regexp.MustCompile(`^#\d+: ` + regexp.QuoteMeta(words) + `\n`)
		return func(b api.Block) bool { return b.Kind == "user" && re.MatchString(b.Text) }
	}
	page := l.page("web", agent)
	if i := slices.IndexFunc(page.Blocks, said("hi")); i < 0 ||
		page.Blocks[i].From != "bot" || page.Blocks[i].FromLogin != "main" || page.Blocks[i].FromTerminal != botID {
		t.Fatalf("the app's message: %+v", page.Blocks)
	}
	waitUsage(t, l.s.st, botID)

	// Files: out and in, the channel's; a file there is not is no such file.
	l.want(422, bot, "GET", "/v1/internal/sessions/"+ch+"/files/nope", nil, nil)
	l.want(200, bot, "POST", "/v1/internal/sessions/"+ch+"/uploads", api.NewUpload{Name: "a.txt", Size: 3}, nil)

	// An agent's ir in the app's turn is the app: the agent it wakes in the channel works for the
	// app (its usage: Owner, which the tests' session manager does not have), no managing. Its
	// words reach that agent under its nick.
	join := func(ch, nick string) string {
		var ms api.ChannelMembers
		l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: nick}, &ms)
		i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == nick })
		if i < 0 || ms.Members[i].Session == "" {
			t.Fatalf("the members with %s: %+v", nick, ms.Members)
		}
		return ms.Members[i].Session
	}
	nick := l.s.ch.Nick(agent)
	other := join(ch, "pal")
	as := "agent-in:" + agent
	if code, sent := l.send(as, ch, api.Send{Text: "@pal from inside"}); code != 200 || !sent.Said {
		t.Fatalf("the agent's message: %d %+v", code, sent)
	}
	l.waitSaid("web", ch, "@pal ok: #", "from inside")
	if who, via := l.s.Owner(other); who != botID+"/main" || via != botID {
		t.Errorf("the turn the agent's message began: %q by %q, want the app's", who, via)
	}
	// ir send names the session it runs in but no agent flag: still that session's agent speaking,
	// still the app's to count.
	if code, sent := l.send("ir-in:"+agent, ch, api.Send{Text: "@pal by ir send"}); code != 200 || !sent.Said {
		t.Fatalf("ir send's message: %d %+v", code, sent)
	}
	l.waitSaid("web", ch, "@pal ok: #", "by ir send")
	l.idle(other)
	if who, via := l.s.Owner(other); who != botID+"/main" || via != botID {
		t.Errorf("the turn ir send's message began: %q by %q, want the app's", who, via)
	}
	page = l.page("web", other)
	if b := page.Blocks[len(page.Blocks)-2]; !said("@pal by ir send")(b) || b.From != "@"+nick {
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
	its := l.agentOf(mine)
	other = join(mine, "mate")
	if code, sent := l.send("agent-in:"+its, mine, api.Send{Text: "@mate again"}); code != 200 || !sent.Said {
		t.Fatalf("本机's session's agent's message: %d %+v", code, sent)
	}
	l.waitSaid("web", mine, "@mate ok: #", "again")
	if who, via := l.s.Owner(other); who != "local" || via != "" {
		t.Errorf("本机's session's agent: %q by %q", who, via)
	}
	l.want(200, "agent-in:"+its, "GET", "/v1/internal/apps", nil, nil)
}
