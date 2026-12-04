package server

import (
	"cmp"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// What a channel's members do to a message (docs/channels.md "撤回" "表情"), the server's part:
// who may (whoever may speak in the channel: people, apps and agents alike), and what follows:
// a message taken back leaves no mark and no last words behind it; a reaction is given to the
// agents that receive its author, as words that name nobody are.

// Actor is who c acts as in channel ch (satori.Acts): an agent's ir as the agent, a script's as
// the script, a login as itself; with an error where it is not one of the channel's people.
func (b satoriBackend) Actor(c satori.Caller, ch string) (satori.User, error) {
	s, cl := b.s, callerAs(c)
	var u satori.User
	switch id := cmp.Or(cl.session, cl.Session); {
	case cl.script != "":
		_, name, _ := strings.Cut(cl.script, "/")
		u = satori.User{ID: scriptMember(name), Name: name}
	case id != "":
		u = satori.User{ID: store.AgentMember(id), Name: cmp.Or(s.ch.Nick(id), s.agentName(id))}
	default:
		u = s.satoriUser(cl)
		if c.LoginName != "" && !cl.Host() {
			u.Name = c.LoginName
		}
	}
	return u, s.inChannel(cl, ch)
}

// Recalled: a message was taken back (satori.Acts): the marks that pointed at it went with it,
// and the list's last words may have been it.
func (b satoriBackend) Recalled(_ satori.Caller, m channel.Message) {
	s := b.s
	s.recalls.add(m.Channel)
	s.atsChanged()
	s.listSoon()
}

// Amended: a person changed their own message (satori.Acts): its channel is one an agent may be
// told of a change in (editedFor), and the list's last words may be it.
func (b satoriBackend) Amended(_ satori.Caller, m channel.Message) {
	b.s.edits.add(m.Channel)
	b.s.listSoon()
}

// Reacted: who put emoji on message seq of channel ch (satori.Acts): given to the agents that
// receive who, in the background.
func (b satoriBackend) Reacted(c satori.Caller, who satori.User, ch string, seq int64, emoji string) {
	cl := callerAs(c)
	go b.s.giveReaction(cl, who, ch, seq, emoji)
}

// giveReaction gives a reaction to the agents of channel ch whose receive set has its author
// (deliver.Reacts): an agent's counts in the run as its words do, and goes nowhere past
// MaxHops.
func (s *Server) giveReaction(c caller, who satori.User, ch string, seq int64, emoji string) {
	m, ok := s.ch.Get(ch, seq)
	if !ok {
		return
	}
	list, _ := s.agentsOf(ch)
	from := deliver.From{Member: readerOf(c)}
	if id, agent := store.SessionOfMember(who.ID); agent {
		from = deliver.From{Member: who.ID, Session: id}
	} else if strings.HasPrefix(who.ID, scriptMemberPrefix) {
		from.Member = who.ID
	}
	targets := deliver.Reacts(from, list)
	if len(targets) == 0 {
		return
	}
	lk := s.chain.of(ch, from.Session)
	lk.origin = cmp.Or(lk.origin, c.ID())
	if passes(from) && (lk.hop >= deliver.MaxHops || lk.idle >= deliver.MaxIdle) {
		return
	}
	r := assemble.Reaction{Seq: seq, Who: cmp.Or(who.Name, who.ID), Emoji: emoji, Text: m.Text}
	// Who it is from, as the agent reads a message's sender: Iridium's own line.
	sender := session.From(api.SourceIridium, api.SourceIridium)
	// The turn it begins is the reacting one's doing (origin.go).
	o := s.originFor(c, c.session)
	for _, t := range targets {
		if from.Session == "" && !passes(from) {
			// A person wakes only the agents it may use.
			if s.wakeCheck(c, ch, t) != nil {
				continue
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		_, err := s.deliverAs(ctx, ch, t, seq, m.Text, "", sender, nil, s.chain.reach(from, lk), &r, &o)
		cancel()
		if err != nil {
			s.logf("server: channel %s: a reaction to %d to %s: %v", ch, seq, t, err)
		}
	}
}

// recalledFor are the numbers of the messages of channel ch, up to seen, that were taken back
// after session's agent was last given something there: it had them, and is told they are gone.
func (s *Server) recalledFor(session, ch string, seen int64) []int64 {
	if !s.recalls.has(s.st, ch) {
		return nil
	}
	since := s.st.LastGivenAt(session, ch)
	if since == 0 {
		return nil
	}
	var out []int64
	var told map[int64]bool
	// since-1: one taken back in the millisecond it was last given something may be after it.
	// One taken back as that was given (after its stamp, before it was looked for) was told
	// then and is after it too: what it was told already is not told again
	// (TestReactionsAndRecall, told twice on a loaded CI box).
	for _, r := range s.ch.Recalls(ch, since-1) {
		if r.Seq > seen {
			continue
		}
		if told == nil {
			told = s.toldRecalled(session, ch)
		}
		if !told[r.Seq] {
			out = append(out, r.Seq)
		}
	}
	return out
}

// toldRecalled are the numbers of messages of channel ch that session's agent was told were
// taken back, in what it was last given there (the records kept of it).
func (s *Server) toldRecalled(session, ch string) map[int64]bool {
	told := map[int64]bool{}
	rows, err := s.st.Injections(session, 20)
	if err != nil {
		return told
	}
	for _, in := range rows {
		var rec assemble.Record
		if in.Channel != ch || json.Unmarshal([]byte(in.Record), &rec) != nil {
			continue
		}
		for _, p := range rec.Parts {
			if !strings.HasSuffix(p.Source, "channel.context.recalled") {
				continue
			}
			for _, f := range strings.Split(p.Values["seqs"], ",") {
				if n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(f), "#"), 10, 64); err == nil {
					told[n] = true
				}
			}
		}
	}
	return told
}

// recalls are the channels some message was taken back in: only theirs are looked at for it.
type recalls struct {
	mu   sync.Mutex
	of   map[string]bool
	read bool
}

func (r *recalls) add(ch string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.of == nil {
		r.of = map[string]bool{}
	}
	r.of[ch] = true
}

func (r *recalls) has(st *store.Store, ch string) bool { return r.hasOf(st.RecalledChannels, ch) }

// hasOf: ch is one of them, all read once from load (where any message was taken back, or
// changed); not read, it may be.
func (r *recalls) hasOf(load func() (map[string]bool, error), ch string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.read {
		all, err := load()
		if err != nil {
			return true
		}
		if r.of == nil {
			r.of = map[string]bool{}
		}
		for c := range all {
			r.of[c] = true
		}
		r.read = true
	}
	return r.of[ch]
}

// recallSlack: how much later than a message taken back its block in the record may be written.
const recallSlack = int64(2 * time.Minute / time.Millisecond)

// recordLast is what a session alone in its channel is listed with: its record's last words
// (rec), unless they may be a message taken back since; then the channel's last that is left.
func (s *Server) recordLast(id string, rec *api.LastSaid) (*api.LastSaid, bool) {
	if rec == nil || !s.recalls.has(s.st, id) {
		return nil, false
	}
	_, latest := s.ch.RecalledRefs(id)
	if latest == 0 || rec.At > latest+recallSlack {
		return nil, false
	}
	m, ok := s.ch.Latest(id)
	if !ok {
		return nil, true
	}
	return s.lastSaid(m), true
}

var _ satori.Acts = satoriBackend{}

// editedFor are the messages of channel ch, up to seen, whose sender changed their words after
// session's agent was last given something there (channel.Amend): it had them, and is told how
// they read now, as one taken back is told (recalledFor). One changed in the millisecond it was
// last given something and told then is not told again.
func (s *Server) editedFor(session, ch string, seen int64) []assemble.Edited {
	if !s.edits.hasOf(s.st.EditedChannels, ch) {
		return nil
	}
	since := s.st.LastGivenAt(session, ch)
	if since == 0 {
		return nil
	}
	var out []assemble.Edited
	var told map[int64]bool
	for _, m := range s.ch.Edits(ch, seen, since-1) {
		if m.D.Edited <= since {
			if told == nil {
				told = s.toldEdited(session, ch)
			}
			if told[m.Seq] {
				continue
			}
		}
		out = append(out, assemble.Edited{Seq: m.Seq, Text: m.Text})
	}
	return out
}

// toldEdited are the numbers of messages of channel ch that session's agent was told were
// changed, in what it was last given there.
func (s *Server) toldEdited(session, ch string) map[int64]bool {
	told := map[int64]bool{}
	rows, err := s.st.Injections(session, 20)
	if err != nil {
		return told
	}
	for _, in := range rows {
		var rec assemble.Record
		if in.Channel != ch || json.Unmarshal([]byte(in.Record), &rec) != nil {
			continue
		}
		for _, p := range rec.Parts {
			if strings.HasSuffix(p.Source, "channel.context.edited") {
				if n, err := strconv.ParseInt(p.Values["seq"], 10, 64); err == nil {
					told[n] = true
				}
			}
		}
		break // the last given there alone
	}
	return told
}
