package satori

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/ident"
)

// Mentions to apps (kumo, 2026-12-02: a Satori bot framework pulled into a channel reacts as on a
// real platform): what the page and the agents write as "@name" (docs/channels.md: a word by
// itself, outside code and quoted lines, the longest name that fits) reaches an app's connection
// as <at id="…" name="…"/>, so that NoneBot's to_me and Koishi's atSelf see it: a login by its
// user id, an agent by its member ("agent:<session>"), 全体成员 as <at type="all"/>, 全体Agent as
// <at role="agent"/>. The page and the host read the words as they are.

// Mention is a name words may call in a channel, and the user it is.
type Mention = deliver.Mention

// Targets resolves an <at name> against the members visible to the sender.
func (e Element) Targets(ms []Mention) []Mention {
	return deliver.Matches(ms, e.Attr("name"), e.Attr("platform"), e.Has("platform"))
}

// WithIDs gives each unambiguous mention its stable ID, retaining explicit IDs.
func WithIDs(text string, ms []Mention) string {
	return MapAts(text, func(e Element) string {
		if e.Attr("id") == "" && e.Attr("name") != "" {
			if found := e.Targets(ms); len(found) == 1 {
				e = Tag("at", []string{"id", found[0].ID, "name", found[0].Name})
			}
		}
		return String([]Element{e})
	})
}

// Namer is a Backend that says the names words may call in session: its agents' nicks, the
// logins that see it.
type Namer interface {
	Named(session string) []Mention
}

// MemberSeer is a Backend that says whether c, an app's login, is one of channel session's
// people (named, or its app named; everyone does not count): an app's message events are of
// those channels alone (kumo, 2026-12-02).
type MemberSeer interface {
	Member(c Caller, session string) bool
}

// namedCache keeps Named's answers a moment: asked for each event of each app's connection.
type namedCache struct {
	mu sync.Mutex
	m  map[string]namedAt
}

type namedAt struct {
	at time.Time
	ms []Mention
}

// named is Named(session), at most a second old; none when the backend says none.
func (s *Service) named(session string) []Mention {
	n, ok := s.b.(Namer)
	if !ok {
		return nil
	}
	s.names.mu.Lock()
	defer s.names.mu.Unlock()
	if v, ok := s.names.m[session]; ok && time.Since(v.at) < time.Second {
		return v.ms
	}
	ms := n.Named(session)
	if s.names.m == nil || len(s.names.m) > 256 {
		s.names.m = map[string]namedAt{}
	}
	s.names.m[session] = namedAt{time.Now(), ms}
	return ms
}

// forApp is content as app reads it in session: the names it calls as <at>, its own logins by
// their own ids (ownIDs), but for another Iridium (Peers), which maps their whole ids back to its
// own as it does a user's (ownUser); the page's and the host's as they are. ev: of an event's
// words, the event: the names it says of its member are that member (eventAts).
func (s *Service) forApp(app, session, content string, ev *channel.Event) string {
	if s.person(app) {
		return content
	}
	if strings.Contains(content, "@") {
		content = WithAts(content, append(eventAts(ev), s.named(session)...))
	}
	// An agent's <at name/> (docs/inputs.md "@"): by the id of whom it names, as a platform's.
	if strings.Contains(content, "<at ") {
		content = WithIDs(content, s.named(session))
	}
	if s.peer(app) {
		return content
	}
	return strings.ReplaceAll(content, `<at id="`+Escape(s.node()+"/"+app)+`/`, `<at id="`)
}

// eventAts are the names event ev's words call its member by ("@Claude 加入了频道", "@a 改名为
// @b"): that member, by its id, first of all names (another of the same name, a login named
// "claude", is not it).
func eventAts(ev *channel.Event) []Mention {
	if ev == nil {
		return nil
	}
	id := memberID(ev.Member)
	if id == "" {
		return nil
	}
	var out []Mention
	for _, n := range []string{ev.Nick, ev.From} {
		if n != "" {
			out = append(out, Mention{Name: n, ID: id})
		}
	}
	return out
}

// ownUser is u as app sees it: a bot its own login "<node>/<app>/<login>" by the login's id alone
// (its self_id); anyone else as they are (kumo #270), and every user to a node (this one's
// people, another Iridium) whole (docs/node.md "身份").
func (s *Service) ownUser(app string, u *User) *User {
	if u == nil || s.nodeApp(app) {
		return u
	}
	if id, ok := strings.CutPrefix(u.ID, s.node()+"/"+app+"/"); ok {
		v := *u
		v.ID = id
		return &v
	}
	return u
}

// WithAts writes each "@name" of content (a message's, its words escaped, elements in it) that
// names one of ms, or 全体成员 / 全体Agent, as an <at> element: a word by itself (not after a
// letter, digit, _, -, @, / or .; ending where no word goes on), outside elements, code (`…`,
// fenced blocks) and quoted lines (> …), the longest name that fits.
func WithAts(content string, ms []Mention) string {
	type name struct {
		low []rune
		el  string
	}
	var names []name
	add := func(n, el string) {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, name{[]rune(strings.ToLower(Escape(n))), el})
		}
	}
	add("全体成员", `<at type="all"/>`)
	add("全体Agent", `<at role="agent"/>`)
	for _, m := range ms {
		add(m.Name, `<at id="`+Escape(m.ID)+`" name="`+Escape(m.Name)+`"/>`)
	}
	slices.SortStableFunc(names, func(a, b name) int { return cmp.Compare(len(b.low), len(a.low)) })
	word := func(r rune) bool { return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	var b strings.Builder
	fenced := false
	lines := strings.SplitAfter(content, "\n")
	for _, line := range lines {
		t := strings.TrimSpace(line)
		// A line that opens or closes a fence, or is in one or quoted: as it is.
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fenced = !fenced
			b.WriteString(line)
			continue
		}
		if fenced || strings.HasPrefix(t, "&gt;") {
			b.WriteString(line)
			continue
		}
		rs := []rune(line)
		low := []rune(strings.ToLower(line))
		if len(low) != len(rs) {
			low = make([]rune, len(rs))
			for i, r := range rs {
				low[i] = unicode.ToLower(r)
			}
		}
		code, tag := false, false
		for i := 0; i < len(rs); i++ {
			r := rs[i]
			switch {
			case tag:
				tag = r != '>'
			case r == '<':
				tag = true
			case r == '`':
				code = !code
			case r == '@' && !code && (i == 0 || !(word(rs[i-1]) || rs[i-1] == '@' || rs[i-1] == '/' || rs[i-1] == '.')):
				for _, n := range names {
					end := i + 1 + len(n.low)
					if end <= len(rs) && slices.Equal(low[i+1:end], n.low) && (end == len(rs) || !word(rs[end])) {
						b.WriteString(n.el)
						i = end - 1
						goto next
					}
				}
			}
			b.WriteRune(r)
		next:
		}
	}
	return b.String()
}

// PeopleChanged tells each app's login that became one of channel's people, or stopped being
// one, guild-member-added or guild-member-removed (kumo, 2026-12-02): the channel's folder group
// its guild, the channel in channel, the login the user. A login is one by its own name or its
// app's ("<app>/*"); everyone ("*") is no one's. The page's and the host's are not told.
func (s *Service) PeopleChanged(ch string, before, after []string) {
	in := func(people []string) map[[2]string]bool {
		out := map[[2]string]bool{}
		for _, p := range people {
			app, login, ok := s.appLogin(p)
			if !ok || s.person(app) || ident.IsAgent(p) {
				continue
			}
			if login == "*" {
				for _, l := range s.b.Logins(app) {
					out[[2]string{app, l.ID}] = true
				}
				continue
			}
			out[[2]string{app, login}] = true
		}
		return out
	}
	was, now := in(before), in(after)
	if len(was) == 0 && len(now) == 0 {
		return
	}
	ss := s.channelSession(ch)
	tell := func(typ string, k [2]string) {
		name := k[1]
		for _, l := range s.b.Logins(k[0]) {
			if l.ID == k[1] {
				name = l.Name
			}
		}
		u := &User{ID: s.loginID(k[0], k[1]), Name: name}
		if !s.nodeApp(k[0]) {
			u.ID = k[1] // its own login, as the bot sees itself
		}
		ev := Event{Type: typ, Timestamp: time.Now().UnixMilli(), Channel: s.channelMasked(ss), Guild: s.guildOf(ss), User: u,
			Member: &GuildMember{User: u}}
		s.out.add(entry{at: time.Now(), session: ch, ev: ev, app: k[0], login: k[1]})
	}
	for k := range now {
		if !was[k] {
			tell("guild-member-added", k)
		}
	}
	for k := range was {
		if !now[k] {
			tell("guild-member-removed", k)
		}
	}
}

// AgentJoined tells whoever sees channel ch that session's agent became one of its members:
// guild-member-added, as PeopleChanged tells a login (docs/satori.md "和规范不一样的地方"), the
// user the agent ("agent:<session>"), the member's nick its name there. Told as it joins, before
// anything it is called by is said: a client that knows no _data sees who came in by the standard
// event (kumo, 2026-12-07).
func (s *Service) AgentJoined(ch, session string) {
	ss := s.channelSession(ch)
	u := s.agentOf(session)
	m := &GuildMember{User: u}
	if s.log != nil {
		ms, _ := s.log.Members(ch)
		for _, x := range ms {
			if x.Session == session && x.Called() != "" {
				m.Nick = x.Called()
			}
		}
	}
	s.emit(ss, Event{Type: "guild-member-added", User: u, Member: m}, nil, "")
}

// AgentLeft tells only the node running the removed agent. Its last agent
// may have just left, so include no channel content or member profile.
func (s *Service) AgentLeft(ch, session, app string) {
	u := &User{ID: ident.AgentOf(s.node(), session), IsBot: true}
	now := time.Now()
	ev := Event{Type: "guild-member-removed", Timestamp: now.UnixMilli(), Channel: &Channel{ID: ch}, User: u, Member: &GuildMember{User: u}}
	s.out.add(entry{at: now, session: ch, app: app, ev: ev})
}
