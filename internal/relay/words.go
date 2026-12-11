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
	// RecentNames are the latest names agents of this Iridium chose, at most n (none: not known).
	RecentNames(n int) []string
	// AgentColors are the colours of channel ch's agents that have one, by session; false: ch is
	// not known here (another Iridium's).
	AgentColors(ch string) (map[string]string, bool)
	// Computers are the computers the turns of person may use, as session's agent is told them
	// (docs/inputs.md "电脑"): whom (their name), which; false: none to tell (not a person of
	// this Iridium's: no one, an app's login, another Iridium's person).
	Computers(session string, person gate.Identity) (who string, cs []assemble.Computer, ok bool)
}

// SessionFacts are what a session's agent knows of itself: its system prompt's (Self), its model
// and mode, and its colour (its session's colour tag, "" none; not in its system prompt).
type SessionFacts struct {
	Self        assemble.Self
	Model, Mode string
	Color       string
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
func (f logFacts) Guild(string) (assemble.Guild, bool)          { return assemble.Guild{}, false }
func (f logFacts) Session(string) (SessionFacts, bool)          { return SessionFacts{}, false }
func (f logFacts) RecentNames(int) []string                     { return nil }
func (f logFacts) AgentColors(string) (map[string]string, bool) { return nil, false }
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

// table is a channel's members table with what reads it: by id, by name (any case; the first
// of those that go by it), how many go by each name.
type table struct {
	rows   []assemble.Member
	byID   map[string]string
	byName map[string]string
	ofName map[string][]string
}

func tableOf(rows []assemble.Member) *table {
	t := &table{byID: map[string]string{}, byName: map[string]string{}, ofName: map[string][]string{}}
	for _, m := range rows {
		t.add(m)
	}
	return t
}

func (t *table) add(m assemble.Member) {
	if m.ID == "" || t.byID[m.ID] != "" {
		return
	}
	t.rows = append(t.rows, m)
	t.byID[m.ID] = m.Name
	l := strings.ToLower(m.Name)
	if t.byName[l] == "" {
		t.byName[l] = m.ID
	}
	t.ofName[l] = append(t.ofName[l], m.ID)
}

// ambiguous is the first <at name/> of text that more than one member of t goes by (agents with
// no name yet, shown by their model's: docs/channels.md "称呼"), and those members, by name and
// id; none if each names one.
func (t *table) ambiguous(text string) (string, []string) {
	for _, e := range satori.Ats(satori.ForwardCalls(text)) {
		name := e.Attr("name")
		if e.Attr("id") != "" || name == "" {
			continue
		}
		if ids := t.ofName[strings.ToLower(name)]; len(ids) > 1 {
			var out []string
			for _, id := range ids {
				out = append(out, fmt.Sprintf(`%s (%s)`, t.byID[id], id))
			}
			return name, out
		}
	}
	return "", nil
}

// names are the table's names, for a refusal that lists them.
func (t *table) names() []string {
	var out []string
	for _, m := range t.rows {
		out = append(out, m.Name)
	}
	return out
}

// mentions are the table's names as satori.WithAts takes them: what a person's plain "@name"
// is read as.
func (t *table) mentions() []satori.Mention {
	var out []satori.Mention
	for _, m := range t.rows {
		out = append(out, satori.Mention{Name: m.Name, ID: m.ID})
	}
	return out
}

// tableOfCh is channel ch's members table.
func (r *Relay) tableOfCh(ch string) *table { return tableOf(r.facts.Members(ch)) }

// named are the sessions of list's agents that words text names (docs/inputs.md "@"): its <at>
// elements, by id or by name, <at type="all"/> and <at role="agent"/> all of them; a person's
// plain "@name" too (person: not an agent's words; the composers write a mention so). Each once,
// in the order named. A forward's words name no one: only an <at> put in it does.
func (r *Relay) named(text string, person bool, list []deliver.Agent) []string {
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
			for _, a := range list {
				if strings.EqualFold(a.Call, e.Attr("name")) {
					add(a.Session)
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
	if all {
		for _, a := range list {
			add(a.Session)
		}
	}
	return out
}

// unknownAts are the <at> elements of an agent's words that name none of t's members: by a name
// none goes by, or an id none has.
func unknownAts(text string, t *table) []string {
	var out []string
	for _, e := range satori.Ats(satori.ForwardCalls(text)) {
		id, name := e.Attr("id"), e.Attr("name")
		switch {
		case e.Attr("type") != "" || e.Attr("role") != "":
		case id != "":
			if t.byID[id] == "" {
				out = append(out, `<at id="`+satori.Escape(id)+`"/>`)
			}
		case name != "":
			if t.byName[strings.ToLower(name)] == "" {
				out = append(out, `<at name="`+satori.Escape(name)+`"/>`)
			}
		}
	}
	return out
}

// idsOf is an agent's words with each <at name/> it wrote as Satori's <at id name/> of that
// member (kept so: docs/inputs.md "@"; a page names an agent's by its name now, its id).
func idsOf(text string, t *table) string {
	return satori.MapAts(text, func(e satori.Element) string {
		name := e.Attr("name")
		id := t.byName[strings.ToLower(name)]
		if e.Attr("id") != "" || name == "" || id == "" || len(t.ofName[strings.ToLower(name)]) > 1 {
			return satori.String([]satori.Element{e})
		}
		return satori.String([]satori.Element{satori.Tag("at", []string{"id", id, "name", t.byID[id]})})
	})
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
		text = satori.WithAts(text, t.mentions())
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
			name := cmp.Or(t.byID[e.Attr("id")], e.Attr("name"))
			if name == "" {
				if ident.IsAgent(e.Attr("id")) {
					name = "agent"
				} else {
					name = e.Attr("id")
				}
			}
			b.WriteString(assemble.At(name))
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
	self := []deliver.Agent{{Session: to, Member: me.Member, Call: me.Shown()}}
	run := runBefore(rows, o.Run)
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
		// By the name the members table has for it (one name an input through).
		who := WhoOf(m, by)
		t.add(assemble.Member{Name: who, ID: m.Author})
		who = cmp.Or(t.byID[m.Author], who)
		body := fileNames(satori.ForwardWords(m.Text), m.D.Files, m.Seq)
		if run > 0 && m.Seq >= run {
			body = filesWhole(satori.ForwardWords(m.Text), m.D.Files)
			if o.Files != nil {
				*o.Files = append(*o.Files, m.D.Files...)
			}
		}
		msgs = append(msgs, assemble.Msg{Seq: m.Seq, Author: who, Quote: m.D.Quote, Body: agentWords(body, person, t)})
		if m.At < me.Joined {
			continue
		}
		if slices.Contains(r.named(m.Text, person, self), to) {
			named = true
		}
		if Weighs(m) {
			count++
		}
	}
	if o.Calling != nil {
		call := *o.Calling
		if n := t.byID[call.From]; n != "" {
			call.Author = n
		}
		msgs = append(msgs, call)
	}
	at := r.home(to)
	c = assemble.Channel{ID: ch, Pull: r.host.HasIR(to), Ir: at.ir()}
	c.Msgs, c.More = assemble.Fit(msgs, o.Calling != nil)
	cl, had := r.ledger.ChannelLedger(to, ch)
	// Its process started since it was given this channel: what it was given is gone with it.
	if proc := r.procOf(to); had && cl.Proc != proc {
		cl, had = ledger.Channel{Calls: cl.Calls, TitleAt: cl.TitleAt}, false
	}
	cl.Proc = r.procOf(to)
	if o.Only {
		return c, cl, upTo, count, named, nil
	}
	cl.Calls++
	// The members table and the channel's name: where the ledger lacks them or they changed.
	// The calling message's author too (the others' are in already).
	if m := o.Calling; m != nil && m.From != "" && t.byID[m.From] == "" {
		t.add(assemble.Member{Name: m.Author, ID: m.From})
	}
	// Given again where the facts' rows changed, or an author not among them (a person of
	// everyone's row) speaks for the first time; those given before stay in it.
	if !had {
		cl.Extra = nil
	}
	h, fresh := hashMembers(t.rows[:base]), false
	for _, m := range t.rows[base:] {
		if _, ok := cl.Extra[m.ID]; !ok {
			fresh = true
		}
	}
	if !had || cl.Members != h || fresh {
		rows := slices.Clone(t.rows)
		for _, id := range slices.Sorted(maps.Keys(cl.Extra)) {
			if t.byID[id] == "" {
				rows = append(rows, assemble.Member{Name: cl.Extra[id], ID: id})
			}
		}
		if cl.Extra == nil {
			cl.Extra = map[string]string{}
		}
		for _, m := range t.rows[base:] {
			cl.Extra[m.ID] = m.Name
		}
		c.Members, cl.Members = rows, h
		if c.Members == nil {
			c.Members = []assemble.Member{}
		}
	}
	if name, by := r.facts.ChannelName(ch); name != "" && name != ch && (!had || cl.Name != name) {
		// Who named it, as the members table names them.
		c.Name, c.NamedBy, cl.Name = name, cmp.Or(t.byID[by.ID], by.Name), name
	}
	at.folder(&c, ch, &cl, had)
	if o.Title && c.Pull && ledger.Due(cl.TitleAt, cl.Calls) {
		c.TodoTitle, cl.TitleAt = true, cl.Calls
	}
	return c, cl, upTo, count, named, nil
}

// eventOf is event m (of ch, its members table t, its agents by) as an agent is given it: who
// did it by the name the table has (added to it, as an author is), the member it is of by the
// name it went by then; one joined by the name it goes by now, to be called by.
func (r *Relay) eventOf(m channel.Message, t *table, by map[string]channel.Member) *assemble.Event {
	ev := m.D.Event
	e := &assemble.Event{Type: ev.Type, Nick: ev.Nick, From: ev.From}
	if m.Author != "" {
		who := WhoOf(m, by)
		t.add(assemble.Member{Name: who, ID: m.Author})
		e.By = cmp.Or(t.byID[m.Author], who)
	}
	if ev.Type == "join" {
		e.Nick = cmp.Or(t.byID[ev.Member], ev.Nick)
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

// hashMembers names a members table as given.
func hashMembers(rows []assemble.Member) string {
	var b strings.Builder
	for _, m := range rows {
		b.WriteString(m.Name + "\x00" + m.ID + "\x00")
	}
	return assemble.Hash(b.String())
}

// ---- Iridium's words ----

// snapshot is what a session's ledger holds of f: what the agent was last told of itself.
func snapshot(f SessionFacts, l ledger.Session) ledger.Session {
	l.Name, l.Model, l.Mode = f.Self.Name, f.Model, f.Mode
	l.Persona, l.Memory = assemble.Hash(f.Self.Persona), assemble.Hash(f.Self.Section("memory"))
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
	if had && l.Prompt < namesSince {
		l.Name = f.Self.Name
	}
	if had && !fresh {
		s := f.Self
		if s.Name != l.Name {
			w.Changed = append(w.Changed, assemble.ChangedName(s.Name))
		}
		// A model or mode not known when it was last told (its agent says it once it runs) is no
		// change.
		if f.Model != l.Model && f.Model != "" && l.Model != "" {
			w.Changed = append(w.Changed, assemble.ChangedModel(f.Model))
		}
		if f.Mode != l.Mode && f.Mode != "" && l.Mode != "" {
			w.Changed = append(w.Changed, assemble.ChangedMode(f.Mode))
		}
		if assemble.Hash(s.Persona) != l.Persona {
			w.Changed = append(w.Changed, assemble.ChangedPersona(s))
		}
		if assemble.Hash(s.Section("memory")) != l.Memory {
			w.Changed = append(w.Changed, assemble.ChangedMemory(s))
		}
	}
	// Its colour, which no system prompt gives: told however it starts. None in a ledger of before
	// agents had one: what it knew is not known, no change.
	if had && l.Color != nil && *l.Color != f.Color {
		w.Changed = append(w.Changed, assemble.ChangedColor(f.Color))
	}
	color := f.Color
	l.Color = &color
	// The system prompt changed since it was given its own (a release): the reasons of
	// its changes, and the sections as they are now (its process holds the older ones: a
	// process started since was given them, l.Prompt then Latest). One kept before the ledger was is told all of them once.
	if l.Prompt < assemble.Latest() && !fresh {
		w.Changed = append(w.Changed, assemble.ChangedSince(f.Self, l.Prompt)...)
		w.Prompt = assemble.PromptNow(f.Self, l.Prompt)
	}
	l = snapshot(f, l)
	l.Prompt = assemble.Latest()
	// A name and a colour to choose, where it lacks either (asked together, at one cadence).
	if call {
		l.Calls++
		if (f.Self.Name == "" || f.Color == "") && f.Self.IR {
			if ledger.Due(l.NameAt, l.Calls) {
				w.TodoName, w.TodoColor, l.NameAt = f.Self.Name == "", f.Color == "", l.Calls
				if w.TodoName {
					w.Avoid = assemble.NameStarts(r.facts.RecentNames(25))
				}
				if w.TodoColor {
					w.Free = r.freeColors(to, work.Channel)
				}
			}
		} else {
			l.NameAt = 0
		}
	}
	// Its work channel, where it may take it for one to post in with message.create (agents
	// posted their replies there twice): after a compaction, the first input of a turn; a turn
	// whose channel is another than its last's (none for its first turn). Only to one with ir.
	var mine []string
	compacted := 0
	if work.Channel != "" {
		ir := r.host.HasIR(to)
		if compacted = l.Compacted; compacted > 0 && ir {
			mine = append(mine, assemble.Compacted(r.channelName(work.Channel)))
		}
		if work.New {
			if l.Work != "" && l.Work != work.Channel && ir {
				mine = append(mine, assemble.WorkMoved(r.channelName(work.Channel), r.channelName(l.Work), r.idAt(l.Work, work.Node)))
			}
			l.Work = work.Channel
		}
	}
	// The computers of the person the input is for, that it need not look them up (kumo,
	// 2026-12-08): once for each person, again after a compaction or where they changed.
	if p := work.For; p != nil {
		if who, cs, ok := r.facts.Computers(to, *p); ok {
			line := assemble.ComputersLine(who, cs)
			if h := assemble.Hash(line); l.Computers[p.ID()] != h {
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
		// Its quota's wait as it is now (quotaNotice may have kept one meanwhile), and the notes
		// kept since these words were made: told next time.
		if cur, ok := r.ledger.SessionLedger(to); ok {
			l.Back = cur.Back
			// Compacted again meanwhile: told next time, the computers too.
			l.Compacted = max(0, cur.Compacted-compacted)
			if l.Compacted > 0 {
				l.Computers = nil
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

// freeColors are the colours session to may choose, in their order: those no agent of channel ch
// but to has; all of them where ch is not known (none given, another Iridium's) or every one is
// taken.
func (r *Relay) freeColors(to, ch string) []string {
	all := make([]string, len(api.Colors))
	for i, c := range api.Colors {
		all[i] = string(c)
	}
	if ch == "" {
		return all
	}
	taken, ok := r.facts.AgentColors(ch)
	if !ok {
		return all
	}
	used := map[string]bool{}
	for id, c := range taken {
		used[c] = used[c] || id != to
	}
	var out []string
	for _, c := range all {
		if !used[c] {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// procOf is the number of session's agent process the words given now reach: the one running,
// else the next one, which they start.
func (r *Relay) procOf(id string) int {
	st, err := r.ss.State(id)
	if err != nil {
		return 0
	}
	if st.Live {
		return st.Proc
	}
	return st.Proc + 1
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

// Own: session id's agent changed what of itself ("nick", "name", "persona", "memory", "color"): what it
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
		case "nick", "name":
			l.Name = now.Name
		case "persona":
			l.Persona = now.Persona
		case "memory":
			l.Memory = now.Memory
		case "color":
			color := f.Color
			l.Color = &color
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
// channels' words given again; started, its system prompt given anew (unless it was kept), the
// channels' too. Told for a session another Iridium runs as well (it forwards its notices): the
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
	// Started: the channels' ledgers hold the process they were given to (procOf), so a channel's
	// words are given again whole however late this is told.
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
	l.Prompt = assemble.Latest()
	if err := r.ledger.PutSessionLedger(n.Session, snapshot(f, l)); err != nil {
		r.logf("relay: keeping the ledger of %s: %v", n.Session, err)
	}
}

// compacted: session id's context was compacted, one this Iridium runs (ownHome): its next input
// says where its output goes (ownWords). One with no ledger yet was never told anything.
func (r *Relay) compacted(id string) {
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, had := r.ledger.SessionLedger(id)
	if !had {
		return
	}
	l.Compacted++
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
	if c, ok := r.route.Of(id, turn, nil); ok && turn != "" {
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
	if call.Kind == "" {
		return text, func() {}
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
	own := assemble.Of(r.compose.Iridium(w)).String()
	if own == "" || text == "" {
		return own + text, keep
	}
	return own + "\n" + text, keep
}
