package server

import (
	"cmp"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/relay"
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
	s, cl := b.s, b.s.callerAs(c)
	var u satori.User
	switch id := cmp.Or(cl.session, cl.Session); {
	case cl.script != "":
		_, name, _ := strings.Cut(cl.script, "/")
		u = satori.User{ID: s.scriptMember(name), Name: name}
	case id != "":
		u = satori.User{ID: s.agentID(id), Name: s.ch.Shown(id)}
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
	s.cancelBotMessage(m.Channel, m.Seq)
	s.recalls.add(m.Channel)
	s.atsChanged()
	s.unreadSoon(m.Channel)
	s.listSoon()
}

// Amended: a person changed their own message (satori.Acts): its channel is one an agent may be
// told of a change in (editedFor), and the list's last words may be it.
func (b satoriBackend) Amended(_ satori.Caller, m channel.Message) {
	b.s.cancelBotMessage(m.Channel, m.Seq)
	b.s.edits.add(m.Channel)
	b.s.listSoon()
}

// Reacted: who put emoji on message seq of channel ch (satori.Acts): given to the agents that
// receive who, in the background.
func (b satoriBackend) Reacted(c satori.Caller, who satori.User, ch string, seq int64, emoji string) {
	cl := b.s.callerAs(c)
	go b.s.giveReaction(cl, who, ch, seq, emoji)
}

// giveReaction gives a reaction to the agents of channel ch whose receive set has its author
// (deliver.Reacts): an agent's counts in the run as its words do, and goes nowhere past
// MaxIdle.
func (s *Server) giveReaction(c caller, who satori.User, ch string, seq int64, emoji string) {
	m, ok := s.ch.Get(ch, seq)
	if !ok {
		return
	}
	list, _ := s.relay.Agents(ch)
	from := deliver.From{Member: s.readerOf(c)}
	if id, agent := s.sessionOf(who.ID); agent {
		from = deliver.From{Member: who.ID, Session: id}
	} else if ident.KindOf(who.ID) == ident.Script {
		from.Member = who.ID
	}
	targets := deliver.Reacts(from, list)
	if len(targets) == 0 {
		return
	}
	lk := s.relay.Chain.Of(ch, from.Session)
	lk.Origin = cmp.Or(lk.Origin, c.ID())
	if relay.Passes(from) && lk.Idle >= deliver.MaxIdle {
		return
	}
	r := relay.Reaction{Seq: seq, Who: cmp.Or(who.Name, who.ID), By: from.Member, Emoji: emoji, Text: m.Text}
	// Who it is from, as the agent reads a message's sender: Iridium's own line.
	sender := session.From(api.SourceIridium, "")
	// The turn it begins is the reacting one's doing (origin.go).
	o := s.originFor(c, c.session)
	for _, t := range targets {
		if from.Session == "" && !relay.Passes(from) {
			// A person wakes only the agents it may use.
			if s.wakeCheck(c, ch, t) != nil {
				continue
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		_, err := s.relay.Deliver(ctx, relay.Delivery{Channel: ch, To: t, Seq: seq, Said: m.Text, From: sender, Link: s.relay.Chain.Reach(from, lk), React: &r, Origin: &o})
		cancel()
		if err != nil {
			s.logf("server: channel %s: a reaction to %d to %s: %v", ch, seq, t, err)
		}
	}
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
	return s.lastSaid(m, nil), true
}

var _ satori.Acts = satoriBackend{}
