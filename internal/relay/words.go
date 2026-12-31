package relay

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// What the relay gives an agent (docs/inputs.md): Iridium's words of its session and a channel's
// words, each only what its ledger says the agent lacks. The facts come from the Satori layer
// (Facts), the words are written by a Composer, what was told is kept in a Ledger: the three are
// injected (Deps), the server wires them.

// Facts are what the Satori layer knows that the words are made of.
type Facts interface {
	// Members are channel ch's members table: each agent by the name it goes by in this Iridium
	// (channel.Service.Names), each person of a row of its own by theirs.
	Members(ch string) []assemble.Member
	// ChannelName is ch's name as agents are given it ("" none yet) and who gave it (none: not
	// known).
	ChannelName(ch string) (name string, by assemble.Member)
	// Guild is the folder group ch is in, or its own folder if in none; false: none known.
	Guild(ch string) (assemble.Guild, bool)
	// Session is what session's agent is told of itself, for the session's ledger to be held to;
	// false: not known here (another Iridium runs it).
	Session(session string) (SessionFacts, bool)
	// Computers are the computers the turns of person may use, as session's agent is told them
	// (docs/inputs.md "电脑"): whom (their name), which; false: none to tell (not a person of
	// this Iridium's: no one, an app's login, another Iridium's person).
	Computers(session string, person gate.Identity) (who string, cs []assemble.Computer, ok bool)
}

// ProcFacts is an optional extension of Facts implemented by the server to inject live
// managed-process metadata when a message hands a process to an agent via [name](ir:proc/<id>).
type ProcFacts interface {
	ProcRef(session, id string, person *gate.Identity) (assemble.ProcRef, bool)
}

// SessionFacts are what a session's agent knows of itself: its system prompt's (Self), its model
// and mode.
type SessionFacts struct {
	Self        assemble.Self
	Model, Mode string
}

// Composer writes the words (internal/ctx/assemble's, unless a test has its own).
type Composer interface {
	Iridium(w assemble.Iridium) assemble.Part
	Channel(c assemble.Channel) assemble.Part
}

// Assembler is the Composer of internal/ctx/assemble.
type Assembler struct{}

func (Assembler) Iridium(w assemble.Iridium) assemble.Part { return assemble.IridiumPart(w) }
func (Assembler) Channel(c assemble.Channel) assemble.Part { return assemble.ChannelPart(c) }

// logFacts are Facts read from the log and the host alone, for a relay given none (tests): the
// people by their ids, no session's own facts.
type logFacts struct{ r *Relay }

func (f logFacts) Members(ch string) []assemble.Member { return f.r.agentMembers(ch) }
func (f logFacts) ChannelName(ch string) (string, assemble.Member) {
	return f.r.host.ChannelName(ch), assemble.Member{}
}
func (f logFacts) Guild(string) (assemble.Guild, bool) { return assemble.Guild{}, false }
func (f logFacts) Session(string) (SessionFacts, bool) { return SessionFacts{}, false }
func (f logFacts) Computers(string, gate.Identity) (string, []assemble.Computer, bool) {
	return "", nil, false
}

// agentMembers are ch's agents as its members table has them.
func (r *Relay) agentMembers(ch string) []assemble.Member {
	ms, _ := r.log.Named(ch)
	var out []assemble.Member
	for _, m := range ms {
		if m.Agent() {
			out = append(out, assemble.Member{Name: m.Shown(), ID: ident.AgentOf(r.st.Node(), m.Session)})
		}
	}
	return out
}

// memLedger is a Ledger kept in memory, for a relay given none (tests).
type memLedger struct {
	mu sync.Mutex
	s  map[string]ledger.Session
	c  map[[2]string]ledger.Channel
}

func newMemLedger() *memLedger {
	return &memLedger{s: map[string]ledger.Session{}, c: map[[2]string]ledger.Channel{}}
}

func (m *memLedger) SessionLedger(s string) (ledger.Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.s[s]
	return l, ok
}

func (m *memLedger) PutSessionLedger(s string, l ledger.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s[s] = l
	return nil
}

func (m *memLedger) ChannelLedger(s, ch string) (ledger.Channel, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.c[[2]string{s, ch}]
	return l, ok
}

func (m *memLedger) PutChannelLedger(s, ch string, l ledger.Channel) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.c[[2]string{s, ch}] = l
	return nil
}

func (m *memLedger) ResetChannels(s string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.c {
		if k[0] == s {
			delete(m.c, k)
		}
	}
	return nil
}

func (m *memLedger) Backs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for id, l := range m.s {
		if l.Back != nil {
			out = append(out, id)
		}
	}
	return out
}

// ---- mentions (docs/inputs.md "@") ----

// table holds the members as they are shown to a channel's agents.
type table struct {
	rows     []assemble.Member
	byID     map[string]assemble.Member
	platform func(string) string
	same     func(string) (string, string, bool)
}

func (t *table) add(m assemble.Member) {
	// A bound pair's two logins are one member, by the ID and name it is one by (Host.Same).
	if t.same != nil {
		if one, name, ok := t.same(m.ID); ok {
			m.ID, m.Name = one, name
		}
	}
	if m.ID == "" || t.byID[m.ID].ID != "" {
		return
	}
	m.Platform = t.platform(m.ID)
	t.rows = append(t.rows, m)
	t.byID[m.ID] = m
}

// checkAts rejects unknown and ambiguous names before an agent's message is posted.
func (t *table) checkAts(text string, strict bool) error {
	for _, e := range satori.Ats(satori.ForwardCalls(text)) {
		if e.Attr("type") != "" || e.Attr("role") != "" {
			continue
		}
		if id := e.Attr("id"); id != "" {
			if !strict || t.byID[id].ID != "" {
				continue
			}
		} else if e.Attr("name") != "" {
			found := e.Targets(t.rows)
			if len(found) == 1 || len(found) == 0 && !strict && !e.Has("platform") {
				continue
			}
			if len(found) > 1 {
				return fmt.Errorf("%w: ambiguous mention, choose one of %s", ErrNoMention, t.choices(e.Attr("name")))
			}
		} else {
			continue
		}
		return fmt.Errorf("%w: %s names no member of the channel, members: %s", ErrNoMention, satori.String([]satori.Element{e}), t.choices(e.Attr("name")))
	}
	return nil
}

// names are the table's names.
func (t *table) names() []string {
	var out []string
	for _, m := range t.rows {
		out = append(out, m.Name)
	}
	return out
}

// choices are, for a refusal, the members who go by one of names, each as it is addressed and its
// ID; where none does, the names of all.
func (t *table) choices(names ...string) string {
	var out []string
	for _, m := range t.rows {
		if m.Name != "" && slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, m.Name) }) {
			out = append(out, fmt.Sprintf("%s (%s)", assemble.At(m.Name, m.Platform, true), m.ID))
		}
	}
	if len(out) == 0 {
		out = t.names()
	}
	return strings.Join(out, ", ")
}

func (r *Relay) tableOfCh(ch string) *table {
	t := &table{byID: make(map[string]assemble.Member), platform: r.Platform, same: r.host.Same}
	for _, m := range r.facts.Members(ch) {
		t.add(m)
	}
	return t
}

func agentMentions(list []deliver.Agent) []satori.Mention {
	ms := make([]satori.Mention, 0, len(list))
	for _, a := range list {
		ms = append(ms, satori.Mention{Name: a.Call, ID: a.Member, Platform: a.Platform})
	}
	return ms
}

// named are the sessions of list's agents that words text names (docs/inputs.md "@"): its <at>
// elements, by id or by name, <at type="all"/> and <at role="agent"/> all of them; a person's
// plain "@name" too (person: not an agent's words; the composers write a mention so). Each once,
// in the order named. A forward's words name no one: only an <at> put in it does.
func (r *Relay) named(text string, person bool, list []deliver.Agent) []string {
	return r.namedWith(text, person, list, true)
}

func (r *Relay) namedWith(text string, person bool, list []deliver.Agent, includeAll bool) []string {
	text = satori.ForwardCalls(text)
	var out []string
	all := false
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, e := range satori.Ats(text) {
		switch {
		case e.Attr("type") == "all" || e.Attr("role") == "agent":
			all = true
		case e.Attr("id") != "":
			if s, ok := r.sessionOf(e.Attr("id")); ok {
				add(s)
			}
		case e.Attr("name") != "":
			if found := e.Targets(agentMentions(list)); len(found) == 1 {
				if id, ok := r.sessionOf(found[0].ID); ok {
					add(id)
				}
			}
		}
	}
	if person {
		for _, s := range deliver.Called(text, list) {
			add(s)
		}
		all = all || len(deliver.Mentions(text, []string{deliver.AllMembers, deliver.AllAgents})) > 0
	}
	if includeAll && all {
		for _, a := range list {
			add(a.Session)
		}
	}
	return out
}

// plainAts are the names of t's members an agent's words call with a plain "@" (outside its
// <at> elements and code), which calls no one.
func plainAts(text string, t *table) []string {
	var words strings.Builder
	for i, p := range satori.SplitAts(text) {
		if i%2 == 0 {
			words.WriteString(p)
		}
	}
	return deliver.Mentions(words.String(), t.names())
}

// agentWords are words said in a channel as an agent is given them (docs/inputs.md): & and <
// escaped, each mention <at name="…"/> by the name the table has (a person's plain "@name" read
// as one: person), <at type="all"/> and <at role="agent"/> as they are.
func agentWords(text string, person bool, t *table) string {
	if person && strings.Contains(text, "@") {
		text = satori.WithAts(text, t.rows)
	}
	var b strings.Builder
	for i, p := range satori.SplitAts(text) {
		if i%2 == 0 {
			b.WriteString(assemble.Escape(p))
			continue
		}
		els := satori.Parse(p)
		if len(els) != 1 {
			b.WriteString(assemble.Escape(p))
			continue
		}
		e := els[0]
		switch {
		case e.Attr("type") == "all":
			b.WriteString(`<at type="all"/>`)
		case e.Attr("role") == "agent":
			b.WriteString(`<at role="agent"/>`)
		default:
			m := t.byID[e.Attr("id")]
			if m.ID == "" && e.Attr("name") != "" {
				if found := e.Targets(t.rows); len(found) == 1 {
					m = found[0]
				}
			}
			name := cmp.Or(m.Name, e.Attr("name"))
			if name == "" {
				if ident.IsAgent(e.Attr("id")) {
					name = "agent"
				} else {
					name = e.Attr("id")
				}
			}
			platform := cmp.Or(m.Platform, e.Attr("platform"))
			qualified := e.Has("platform") || len(deliver.Matches(t.rows, name, "", false)) > 1
			b.WriteString(assemble.At(name, platform, qualified))
		}
	}
	return b.String()
}

// isPerson: a message by author is a person's or an app's, not an agent's.
func isPerson(author string) bool {
	return !ident.IsAgent(author)
}

// ---- a channel's words ----

// Weighs is whether message m counts toward BehindMax: a person's words, an agent's reply (its
// turn's last) or what it sent with ir; not the lines it writes on its way.
func Weighs(m channel.Message) bool {
	return m.Kind == channel.KindUser || (m.Kind == channel.KindSaid && (m.D.Final || m.D.Sent))
}

// wordsOf is what composing a channel's words asks for. Before: the messages before this number
// (0: all there are); Calling: the message that calls the agent, last (nil: none, timings 3 and
// 4); Only: the messages alone, no members, name, to-do or work (timings 3 and 4); Title: the
// channel's title is this agent's to give and it has none. Run: the calling message's author,
// whose messages right before it (no one else's between) are part of the call: their files
// given whole, as the call's are (kumo, 2026-12-08: a picture, then "@Mio" alone); Files: their
// files are added to it.
type wordsOf struct {
	Before  int64
	Calling *assemble.Msg
	Only    bool
	Title   bool
	Run     string
	Files   *[]api.FileRef
}

// runBefore is the first of the messages of rows (in order, all before the call) by author
// right before the call, with no one else's words between them (an event, a work card, an ask
// are no one's words); 0 none.
func runBefore(rows []channel.Message, author string) int64 {
	if author == "" {
		return 0
	}
	var first int64
	for i := len(rows) - 1; i >= 0; i-- {
		m := rows[i]
		if m.Kind != channel.KindUser && m.Kind != channel.KindSaid {
			continue
		}
		if m.Author != author || m.D.Writing {
			break
		}
		first = m.Seq
	}
	return first
}

// repliedAt is, by agent, the last reply among rows that ended a turn of its: 0 none.
func repliedAt(rows []channel.Message) map[string]int64 {
	at := map[string]int64{}
	for _, m := range rows {
		if m.D.Final {
			at[m.Author] = m.Seq
		}
	}
	return at
}

// channelWords are what channel ch gives agent me (of by, list) now, its ledger as it is once
// given (to keep after it was given), upTo: the number of the last message looked at (me's place
// if none), count: how many it had not seen that weigh, named: one of them mentions it. Only what
// was said since it joined counts or names it: what was there before is given all the same, but is
// no news that holds back its first words there (kumo, 2026-12-07: joined again, it was refused
// once).
func (r *Relay) channelWords(ch string, me channel.Member, by map[string]channel.Member, list []deliver.Agent, o wordsOf) (c assemble.Channel, cl ledger.Channel, upTo int64, count int, named bool, err error) {
	to := me.Session
	rows, err := r.log.Between(ch, me.Seen, o.Before, 2000)
	if err != nil {
		return c, cl, 0, 0, false, err
	}
	t := r.tableOfCh(ch)
	base := len(t.rows) // the facts' rows; after them, authors the facts have not
	upTo = me.Seen
	run := runBefore(rows, o.Run)
	over := repliedAt(rows)
	if o.Calling != nil {
		if m, ok := r.log.Get(ch, o.Calling.Seq); ok && m.D.Final {
			over[m.Author] = m.Seq
		}
	}
	var msgs []assemble.Msg
	for _, m := range rows {
		// One an agent is writing now is not said yet: it, and what came after it, is given once
		// it is whole.
		if m.D.Writing && m.Author != me.Member {
			break
		}
		upTo = max(upTo, m.Seq)
		if m.Author == me.Member {
			continue
		}
		// Who joined, left or was renamed: among the messages, in order (docs/inputs.md "事件").
		if ev := m.D.Event; m.Kind == channel.KindEvent && ev != nil && assemble.EventGiven[ev.Type] {
			msgs = append(msgs, assemble.Msg{Seq: m.Seq, Event: r.eventOf(m, t, by)})
			continue
		}
		if m.Kind != channel.KindUser && m.Kind != channel.KindSaid {
			continue
		}
		// An ask of an agent of another Iridium, carried here before 0.2.108: a card, not words.
		if m.D.Far && m.D.Asked != nil {
			continue
		}
		person := isPerson(m.Author)
		// What an agent said on the way to a reply since is in that reply.
		passing := !Weighs(m)
		if passing && m.Seq < over[m.Author] && len(m.D.Files) == 0 && !slices.Contains(r.named(m.Text, person, list), to) {
			continue
		}
		// By the name the members table has for it (one name an input through); a bound pair's
		// login by the one it is with the other (Host.Same).
		who, author := WhoOf(m, by), m.Author
		if one, name, ok := r.host.Same(author); ok {
			who, author = name, one
		}
		t.add(assemble.Member{Name: who, ID: author})
		who = cmp.Or(t.byID[author].Name, who)
		body := fileNames(satori.ForwardWords(m.Text), m.D.Files, m.Seq)
		if run > 0 && m.Seq >= run {
			body = filesWhole(satori.ForwardWords(m.Text), m.D.Files)
			if o.Files != nil {
				*o.Files = append(*o.Files, m.D.Files...)
			}
		}
		msgs = append(msgs, assemble.Msg{Seq: m.Seq, Author: who, Platform: r.Platform(author), From: author, Quote: m.D.Quote, Choice: m.D.Choice, ChoiceBy: r.choiceAuthor(ch, m.D.Choice, by), Body: agentWords(body, person, t), Passing: passing})
		if m.At < me.Joined {
			continue
		}
		if slices.Contains(r.named(m.Text, person, list), to) {
			named = true
		}
		if Weighs(m) {
			count++
		}
	}
	if o.Calling != nil {
		call := *o.Calling
		if one, name, ok := r.host.Same(call.From); ok {
			call.From, call.Author = one, name
		}
		if n := t.byID[call.From].Name; n != "" {
			call.Author = n
		}
		if call.Platform == "" && call.From != "" {
			call.Platform = r.Platform(call.From)
		}
		msgs = append(msgs, call)
	}
	at := r.home(to)
	c = assemble.Channel{ID: ch, Pull: r.host.HasIR(to), Ir: at.ir()}
	c.Msgs, c.More = assemble.Fit(msgs, o.Calling != nil)
	cl, had := r.ledger.ChannelLedger(to, ch)
	if o.Only {
		return c, cl, upTo, count, named, nil
	}
	cl.Calls++
	// The members table lists only this channel's agents (given once, or when agents change).
	// Human and other non-agent speakers carry id="..." inline on their first <author> tag
	// in this uncompacted context (tracked in cl.Extra), never triggering a full table resend.
	if !had {
		cl.Extra = nil
	}
	var agentRows []assemble.Member
	agentSet := map[string]bool{}
	for _, m := range t.rows[:base] {
		if ident.KindOf(m.ID) == ident.Agent {
			agentRows = append(agentRows, m)
			agentSet[m.ID] = true
		}
	}
	h := hashMembers(agentRows)
	if !had || cl.Members != h {
		c.Members, cl.Members = agentRows, h
		if c.Members == nil {
			c.Members = []assemble.Member{}
		}
	}
	for i := range c.Msgs {
		m := &c.Msgs[i]
		if m.Event != nil || m.From == "" || agentSet[m.From] {
			continue
		}
		if cl.Extra[m.From] != m.Author {
			m.AuthorID = m.From
			if cl.Extra == nil {
				cl.Extra = map[string]string{}
			}
			cl.Extra[m.From] = m.Author
		}
	}
	if name, by := r.facts.ChannelName(ch); name != "" && name != ch && (!had || cl.Name != name) {
		// Who named it, as the members table names them.
		c.Name, c.NamedBy, cl.Name = name, cmp.Or(t.byID[by.ID].Name, by.Name), name
	}
	at.folder(&c, ch, &cl, had)
	if o.Title && c.Pull && ledger.Due(cl.TitleAt, cl.Calls) {
		c.TodoTitle, cl.TitleAt = true, cl.Calls
	}
	return c, cl, upTo, count, named, nil
}

// Platform returns the linked node's name for speakers not native to this node (<otherNode>/...);
// empty for this node's own people, Bots and agents.
func (r *Relay) Platform(author string) string {
	if _, _, ok := r.host.Same(author); ok {
		return "" // one person with a login here (docs/link.md "账号绑定")
	}
	app := ident.Node(author)
	if id, ok := r.sessionOf(author); ok {
		app, _ = r.host.Far(id)
	}
	if app == "" || app == r.st.Node() {
		return ""
	}
	return cmp.Or(r.host.EndpointName(app), app)
}

// eventOf is event m (of ch, its members table t, its agents by) as an agent is given it: who
// did it by the name the table has (added to it, as an author is), the member it is of by the
// name it went by then; one joined by the name it goes by now, to be called by.
func (r *Relay) eventOf(m channel.Message, t *table, by map[string]channel.Member) *assemble.Event {
	ev := m.D.Event
	e := &assemble.Event{Type: ev.Type, Nick: ev.Nick, From: ev.From, Platform: r.Platform(ev.Member)}
	if m.Author != "" {
		who := WhoOf(m, by)
		t.add(assemble.Member{Name: who, ID: m.Author})
		e.By = cmp.Or(t.byID[m.Author].Name, who)
	}
	if ev.Type == "join" {
		e.Nick = cmp.Or(t.byID[ev.Member].Name, ev.Nick)
	}
	return e
}

// folder gives c, channel ch's words to an agent this Iridium runs, its folder group, as the
// members table: where the ledger cl lacks it or it changed (ownHome).
func (r *Relay) folder(c *assemble.Channel, ch string, cl *ledger.Channel, had bool) {
	if g, ok := r.facts.Guild(ch); ok {
		if k := g.ID + "\x00" + g.Name + "\x00" + g.Folder; !had || cl.Guild != k {
			c.Guild, cl.Guild = &g, k
		}
	}
}

// choiceAuthor returns the display name of the author of message seq in ch, for <choice of by/>.
func (r *Relay) choiceAuthor(ch string, seq int64, by map[string]channel.Member) string {
	if seq <= 0 {
		return ""
	}
	cm, ok := r.log.Get(ch, seq)
	if !ok {
		return ""
	}
	who := WhoOf(cm, by)
	if _, name, ok := r.host.Same(cm.Author); ok && name != "" {
		who = name
	}
	return who
}

// hashMembers names a members table as given.
func hashMembers(rows []assemble.Member) string {
	var b strings.Builder
	for _, m := range rows {
		b.WriteString(m.Name + "\x00" + m.ID + "\x00" + m.Platform + "\x00")
	}
	return assemble.Hash(b.String())
}

// ---- Iridium's words ----

// snapshot is what a session's ledger holds of f: what the agent was last told of itself.
func snapshot(f SessionFacts, l ledger.Session) ledger.Session {
	l.Dir, l.Name, l.Model, l.Mode = f.Self.Dir, f.Self.Name, f.Model, f.Mode
	l.Persona = f.Self.RoleHash()
	return l
}

// workAt is the work channel of the turn an input goes to (Channel, as this Iridium names it; ""
// not known), whether the input begins that turn (New), whose the input is (For; nil no one's),
// and the node of the Iridium that called it ("" this one): the agent's ir is that one's in its
// turn (TakesIr), the channels it is told of written as that one names them (idAt).
type workAt struct {
	Channel string
	New     bool
	For     *gate.Identity
	Node    string
}

// ownWords are Iridium's words for session to, one this Iridium runs, now (docs/inputs.md): what
// changed since its ledger, a name to choose (call: it is called; asked again every
// ledger.TodoEvery calls), and events (those waiting for it, what its work channel is where it
// was compacted or the channel is another than its last turn's (work), then evs); the computers
// of the person the input is for (work.For) where it was not told them as they are since its last
// compaction; keep keeps its ledger once they were given. One another Iridium runs is told them by
// that one (farHome).
func (r *Relay) ownWords(to string, call bool, work workAt, evs ...string) (w assemble.Iridium, keep func()) {
	keep = func() {}
	f, ok := r.facts.Session(to)
	if hs, ok := r.host.TakeHints(to); ok {
		evs = append(hs, evs...)
	}
	if !ok {
		return assemble.Iridium{Events: evs}, keep
	}
	l, had := r.ledger.SessionLedger(to)
	// No ledger: it began after the ledgers were (those before have one, store migration 69),
	// with its system prompt as it is now. Not running: it starts with this, given its system
	// prompt as it is now (unless its agent keeps the first one). Either way nothing changed since.
	fresh := !had
	if st, err := r.ss.State(to); err == nil && !st.Live && had {
		info, _ := agents.Get(st.Agent)
		fresh = !(had && info.KeepsPrompt)
	}
	// What it was told of itself (none in a ledger of before: what it had is not known). Its name
	// in one of before names were its own (namesSince) was another thing: no change.
	if had && l.BaseSystem == "" && l.Prompt < namesSince {
		l.Name = f.Self.Name
	}
	if had && l.BasePersona == "" && l.Persona != "" {
		l.BasePersona = l.Persona
	}
	sysHash := assemble.SystemHash(f.Self)
	personaHash := f.Self.RoleHash()
	personaChanged := false
	if had && !fresh {
		s := f.Self
		if s.Dir != "" && l.Dir != "" && s.Dir != l.Dir {
			w.Changed = append(w.Changed, assemble.Changed{Cwd: s.Dir})
		}
		// A model or mode not known when it was last told (its agent says it once it runs) is no
		// change.
		if f.Model != l.Model && f.Model != "" && l.Model != "" {
			w.Changed = append(w.Changed, assemble.ChangedModel(f.Model))
		}
		if f.Mode != l.Mode && f.Mode != "" && l.Mode != "" {
			w.Changed = append(w.Changed, assemble.ChangedMode(f.Mode))
		}
		if personaHash != l.Persona {
			w.Changed = append(w.Changed, assemble.ChangedPersona(s))
			personaChanged = true
		}
	}
	// A restore may assign a new name while the process is stopped.
	if had && f.Self.Name != l.Name {
		w.Changed = append(w.Changed, assemble.ChangedName(f.Self.Name))
	}
	if had && l.Color != nil && *l.Color != f.Self.Color {
		w.Changed = append(w.Changed, assemble.ChangedColor(f.Self.Color))
	}
	l.Color = new(f.Self.Color)
	compacted := l.Compacted
	// Re-inject <role> after compaction if the persona was edited since the process's system prompt
	// was created (KeepsPrompt sessions keep their initial system prompt across resumes).
	if compacted > 0 && !fresh && !personaChanged && l.BasePersona != personaHash {
		w.Changed = append(w.Changed, assemble.ChangedPersona(f.Self))
	}
	chName := ""
	if work.Channel != "" {
		chName = r.channelName(work.Channel)
	}
	ir := f.Self.IR && r.host.HasIR(to)
	if fresh {
		l.BaseSystem, l.BasePersona, l.ToldUpdate = sysHash, personaHash, ""
	}
	// Its system prompt outlives a compaction, whichever agent it is (docs/inputs.md "账"): told
	// where its words go alone. One that holds older instructions is given them whole as they are
	// now: once, and again when a compaction took them.
	u := assemble.Update{Reason: "updated", IR: ir, Channel: chName}
	if compacted > 0 {
		u.Reason = "compacted"
	}
	if cmp.Or(l.ToldUpdate, l.BaseSystem) != sysHash {
		u.Prompt = assemble.Instructions(f.Self)
		l.ToldUpdate = sysHash
	}
	if u.Prompt != "" || compacted > 0 && ir {
		w.Update = assemble.UpdateBlock(u)
	}
	l = snapshot(f, l)
	if call {
		l.Calls++
	}
	// A turn whose work channel changed from its previous turn's (none for its first turn).
	var mine []string
	if work.Channel != "" && work.New {
		if l.Work != "" && l.Work != work.Channel && ir {
			mine = append(mine, assemble.WorkMoved(chName, r.channelName(l.Work), r.idAt(l.Work, work.Node)))
		}
		l.Work = work.Channel
	}
	// The computers of the person the input is for, that it need not look them up (kumo,
	// 2026-12-08): once for each person, again after a compaction or where they changed.
	// Omitted when the person has no computers joined here.
	if p := work.For; p != nil {
		if who, cs, ok := r.facts.Computers(to, *p); ok {
			line := assemble.ComputersLine(who, cs)
			if line == "" {
				if _, had := l.Computers[p.ID()]; had {
					l.Computers = maps.Clone(l.Computers)
					delete(l.Computers, p.ID())
				}
			} else if h := assemble.Hash(line); l.Computers[p.ID()] != h {
				w.Computers = line
				l.Computers = maps.Clone(l.Computers)
				if l.Computers == nil {
					l.Computers = map[string]string{}
				}
				l.Computers[p.ID()] = h
			}
		}
	}
	told := l.Notes
	w.Events = append(append(append(w.Events, told...), mine...), evs...)
	l.Notes = nil
	return w, func() {
		r.lmu.Lock()
		defer r.lmu.Unlock()
		// A continuation or note may have been recorded while these words were delivered.
		if cur, ok := r.ledger.SessionLedger(to); ok {
			l.Back, l.Tasks, l.StoppedAt = cur.Back, cur.Tasks, cur.StoppedAt
			// Compacted again meanwhile: told next time, the computers and update digest too.
			l.Compacted = max(0, cur.Compacted-compacted)
			if l.Compacted > 0 {
				l.Computers = nil
				l.ToldUpdate = ""
			}
			for _, n := range cur.Notes {
				if !slices.Contains(told, n) {
					l.Notes = append(l.Notes, n)
				}
			}
		}
		if err := r.ledger.PutSessionLedger(to, l); err != nil {
			r.logf("relay: keeping the ledger of %s: %v", to, err)
		}
	}
}

// namesSince is the change of the system prompt (prompts/changes.json) since which an agent's
// name is the one it chose (0.2.113; docs/channels.md "称呼"): a ledger of before kept another.
const namesSince = 5

// Note keeps line, an event, for session id's next Iridium's words (a name it was given in a
// channel: docs/channels.md "称呼"), where it runs.
func (r *Relay) Note(id, line string) { r.home(id).note(id, line) }

// noteFor keeps line for session's next Iridium's words, one this Iridium runs (ownHome).
func (r *Relay) noteFor(id, line string) {
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, _ := r.ledger.SessionLedger(id)
	if slices.Contains(l.Notes, line) {
		return
	}
	l.Notes = append(l.Notes, line)
	if err := r.ledger.PutSessionLedger(id, l); err != nil {
		r.logf("relay: keeping a note for %s: %v", id, err)
	}
}

// Own: session id's agent changed what of itself ("persona", "color"): what it
// knows already, kept in its ledger so that it is not told it back, where it runs.
func (r *Relay) Own(id string, what ...string) { r.home(id).self(id, what) }

// own is Own of a session this Iridium runs (ownHome).
func (r *Relay) own(id string, what ...string) {
	f, ok := r.facts.Session(id)
	if !ok {
		return
	}
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, had := r.ledger.SessionLedger(id)
	if !had {
		return
	}
	// Only what it changed: what a person changed before is still to be told.
	now := snapshot(f, l)
	for _, w := range what {
		switch w {
		case "persona":
			l.Persona = now.Persona
		case "color":
			l.Color = new(f.Self.Color)
		}
	}
	if err := r.ledger.PutSessionLedger(id, l); err != nil {
		r.logf("relay: keeping the ledger of %s: %v", id, err)
	}
}

// OwnChannel: session id's agent changed channel ch's card itself (its name): kept in that
// channel's ledger of it, so that it is not told it back.
func (r *Relay) OwnChannel(id, ch string) {
	l, had := r.ledger.ChannelLedger(id, ch)
	if !had {
		return
	}
	if name, _ := r.facts.ChannelName(ch); name != "" && name != ch {
		l.Name = name
	}
	if err := r.ledger.PutChannelLedger(id, ch, l); err != nil {
		r.logf("relay: channel %s: keeping the ledger of %s: %v", ch, id, err)
	}
}

// lifeNotice keeps the ledgers to what session n is of lost (docs/inputs.md "账"): compacted, its
// channels' words given again; started, its system prompt given anew (unless it was kept): its
// conversation goes on, the channels' words in it. Told for a session another Iridium runs as well (it forwards its notices): the
// channels here are this Iridium's, its own ledger that one's (home).
func (r *Relay) lifeNotice(n session.Notice) {
	h := r.home(n.Session)
	if n.Kind == session.NoticeCompacted {
		if err := r.ledger.ResetChannels(n.Session); err != nil {
			r.logf("relay: clearing the channels' ledgers of %s: %v", n.Session, err)
		}
		h.compacted(n.Session)
		return
	}
	h.started(n)
}

// started: session n.Session, one this Iridium runs, started (ownHome): its ledger takes its
// system prompt as given anew.
func (r *Relay) started(n session.Notice) {
	f, ok := r.facts.Session(n.Session)
	if !ok {
		return
	}
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, had := r.ledger.SessionLedger(n.Session)
	if !had {
		return // a new one: its first call takes its ledger, as it is then (ownWords)
	}
	if n.Kept {
		return // its first system prompt holds: told what changed since, at its next call
	}
	l.BaseSystem, l.BasePersona, l.ToldUpdate = assemble.SystemHash(f.Self), f.Self.RoleHash(), ""
	if err := r.ledger.PutSessionLedger(n.Session, snapshot(f, l)); err != nil {
		r.logf("relay: keeping the ledger of %s: %v", n.Session, err)
	}
}

// compacted: session id's context was compacted, one this Iridium runs (ownHome): clears the
// live update digest and computers cache so the next input re-injects <update> (ownWords).
func (r *Relay) compacted(id string) {
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, had := r.ledger.SessionLedger(id)
	if !had {
		return
	}
	l.Compacted++
	l.ToldUpdate = ""
	l.Computers = nil
	if err := r.ledger.PutSessionLedger(id, l); err != nil {
		r.logf("relay: keeping the ledger of %s: %v", id, err)
	}
}

// channelName is channel ch's name as an event names it: its id where it has none.
func (r *Relay) channelName(ch string) string { return cmp.Or(r.host.ChannelName(ch), ch) }

// workNow is the channel the turn session's agent is at now answers, as this Iridium names it
// (another Iridium's call's "<its node>/<channel>"); "" at rest, or in a turn it began itself,
// which a call joining makes that call's channel's.
func (r *Relay) workNow(id string) string {
	c, ok := r.route.WorkChannel(id)
	switch {
	case !ok:
		return ""
	case c.Ir != "":
		return r.host.IrNode(c.Ir) + "/" + c.Channel
	}
	return c.Channel
}

// idAt is channel ch, as this Iridium names it, as the Iridium of node ("" this one) names it: a
// node's ID is the same on every one (docs/node.md "身份"), and each names its own channels bare.
func (r *Relay) idAt(ch, node string) string {
	if node == "" {
		return ch
	}
	if rest, ok := strings.CutPrefix(ch, node+"/"); ok {
		return rest
	}
	if !strings.Contains(ch, "/") {
		return r.st.Node() + "/" + ch
	}
	return ch
}

// Joins: a call of Iridium ir ("" this one) to session id joins the turn its agent is at now
// (steered into it, as each message says its channel: kumo, 2026-12-07), where that turn is that
// Iridium's (Whose); another's it waits for the end of (queued: docs/link.md "排队"), so that
// neither's turn takes the other's words. At rest it begins one.
func (r *Relay) Joins(id, ir string) bool {
	turn := r.route.Now(id)
	return turn == "" || r.Whose(id, turn, "") == ir
}

// Whose is the Iridium (as a call's Ir: a link's ID; "" this one) turn of session id ("" the one
// it is at now) or its input input is of: that of the call it answers or came with (route.Router
// Of: one a turn took; for one the agent began itself, the held call it reports on, its home
// channel); else, a turn of none (or none at rest), the Iridium that drives the session
// (Host.Drives: the one it is run for, else this one).
func (r *Relay) Whose(id, turn, input string) string {
	if input != "" {
		for _, c := range r.route.Open(id) {
			if c.Input == input {
				return c.Ir
			}
		}
		return r.host.Drives(id)
	}
	if turn == "" {
		turn = r.route.Now(id)
	}
	if c, ok := r.route.Of(id, turn); ok && turn != "" {
		return c.Ir
	}
	return r.host.Drives(id)
}

// Linked is the input text another Iridium gives session id here with call (docs/inputs.md "跨
// Ir"), as it is given: that one writes its channel's words, this one, which runs the agent, its
// own words of the session, as for an input here (ownWords) of call's Kind (a channel's words
// calling it, of person's, nil no one's; a Tell), in one <iridium> with that one's events (the
// call's Events), before the channel's words. Steer: it joins the turn its agent is at (Joins),
// else it begins the next. A call of no Kind (a person's own words to the session) as it is.
// Keep keeps the ledger once it was given.
func (r *Relay) Linked(id string, call session.Call, text string, person *gate.Identity, steer bool) (string, func()) {
	full, _, keep := r.LinkedRecord(id, call, text, person, steer)
	return full, keep
}

// LinkedRecord is Linked along with its structured assemble.Record so the host node keeps the
// per-part and per-section sizes of both its own <iridium> words and the caller's <channel> words.
func (r *Relay) LinkedRecord(id string, call session.Call, text string, person *gate.Identity, steer bool) (string, *assemble.Record, func()) {
	if call.Kind == "" {
		return text, nil, func() {}
	}
	node, words := r.host.IrNode(call.Ir), call.Kind == session.CallWords
	work := workAt{Channel: r.workNow(id), Node: node}
	if call.Channel != "" && (!words || !steer || work.Channel == "") {
		work.Channel, work.New = node+"/"+call.Channel, true
	}
	if words {
		work.For = person
	}
	w, keep := r.home(id).words(id, words, work, call.Events)
	ownIn := assemble.Of(r.compose.Iridium(w))
	own := ownIn.String()
	full := own + text
	if own != "" && text != "" {
		full = own + "\n" + text
	}
	var parts []assemble.PartSize
	if own != "" {
		parts = append(parts, ownIn.Record().Parts...)
	}
	if text != "" {
		if len(call.Parts) > 0 {
			parts = append(parts, call.Parts...)
		} else if parsed, ok := assemble.ParseFramed(text); ok {
			parts = append(parts, parsed...)
		} else {
			parts = append(parts, assemble.PartSize{
				Kind:     assemble.KindMessage,
				Sections: []assemble.SectionSize{{Name: "words", Chars: assemble.Chars(text)}},
				Chars:    assemble.Chars(text),
			})
		}
	}
	var kind assemble.Kind
	if len(parts) > 0 {
		kind = parts[0].Kind
	}
	rec := &assemble.Record{Kind: kind, Parts: parts, Chars: assemble.Chars(full), Text: full}
	return full, rec, keep
}

var errAgentArchived = fault.New(fault.AgentArchived, "已归档，恢复后才能叫醒")

// noteArchived posts one undelivered notice per archived agent explicitly
// mentioned in text, reusing namedWith (excluding @all broadcasts) and undelivered.
func (r *Relay) noteArchived(ch string, seq int64, text, sender string, who deliver.From, origin string, active []deliver.Agent) {
	archived := r.host.ArchivedAgents(ch)
	if len(archived) == 0 {
		return
	}
	bySession := make(map[string]deliver.Agent, len(archived))
	combined := slices.Clone(active)
	for _, a := range archived {
		if a.Session == "" || slices.ContainsFunc(active, func(x deliver.Agent) bool { return x.Session == a.Session }) {
			continue
		}
		if _, dup := bySession[a.Session]; dup {
			continue
		}
		bySession[a.Session] = a
		combined = append(combined, a)
	}
	if len(bySession) == 0 {
		return
	}
	person := sender == "" && !ident.IsAgent(who.Member)
	for _, id := range r.namedWith(text, person, combined, false) {
		if a, ok := bySession[id]; ok {
			r.undelivered(ch, seq, cmp.Or(a.Call, deliver.IDCall(a)), errAgentArchived, origin)
		}
	}
}
