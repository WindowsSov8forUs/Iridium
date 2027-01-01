package server

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Folder groups shared over a Link (docs/link.md "共享"): the Iridium that shares them (A) keeps
// them with its link to the other (B) and holds B to them here, at the entry of B's logins
// (linkremote.go); B reads and speaks in them by A's own Satori over its link to A.

// sharedPage is how many messages an agent of B is told at most of what it missed.
const sharedPage = 50

// checkGroups: each of gs is a folder group here.
func (s *Server) checkGroups(gs []int64) error {
	for _, g := range gs {
		if !s.guildThere(g) {
			return fmt.Errorf("groups: %d: no such folder group", g)
		}
	}
	return nil
}

// sharedLine is a message of a shared channel as an agent of B is told it: its number, who
// said it, its words.
type sharedLine struct {
	Seq  int64
	Who  string
	Text string
}

// unseenShared is what of channel ch, after message seen, an agent of B (author, named who) has
// not read as B reads it, not its own words (the newest page of them at most); behind: it may not
// speak before it has read them (docs/channels.md "发送检查"): more than relay.BehindMax of those
// that weigh (relay.Weighs: not the lines an agent writes on its way), or one that names it, said
// since it joined, as of an agent here (relay.Relay.channelWords).
func (s *Server) unseenShared(ch, author, who string, seen int64) (missed []sharedLine, behind bool, err error) {
	rows, err := s.ch.Between(ch, seen, 0, 2000)
	if err != nil {
		return nil, false, err
	}
	rows = slices.DeleteFunc(rows, func(m channel.Message) bool { return !sharedShown(m) || m.Author == author })
	// A member here by this one's ID for it, its words by its own Iridium's (docs/link.md "加入").
	_, sid, _ := ident.Session(author)
	me, _ := s.memberRow(ch, s.agentID(sid))
	call := "@" + strings.ToLower(who)
	named := slices.ContainsFunc(rows, func(m channel.Message) bool {
		return m.At >= me.Joined && strings.Contains(strings.ToLower(satori.AtWords(m.Text, s.nameOfID)), call)
	})
	weigh := 0
	for _, m := range rows {
		if m.At >= me.Joined && relay.Weighs(m) {
			weigh++
		}
	}
	behind = named || weigh > relay.BehindMax
	for _, m := range rows[max(0, len(rows)-sharedPage):] {
		missed = append(missed, sharedLine{Seq: m.Seq, Who: s.MaskText(m.Name), Text: s.MaskText(satori.AtWords(m.Text, s.nameOfID))})
	}
	return missed, behind, nil
}

// namedIn: a message of channel ch as B reads it (sharedShown) names file link ref.
func (s *Server) namedIn(ch, ref string) bool {
	ms, err := s.ch.Search(ch, ref, 0, -1, 50)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(ms, func(m channel.Message) bool { return sharedShown(m) && slices.Contains(files.Links(m.Text), ref) })
}

// carriedIn is the session file ref is of where a message of channel ch as B reads it
// (sharedShown) carries it (its files: the channel's, or the agent's whose words it is).
func (s *Server) carriedIn(ch, ref string) (string, bool) {
	ms, err := s.ch.WithFile(ch, ref, 20)
	if err != nil {
		return "", false
	}
	for _, m := range slices.Backward(ms) {
		if !sharedShown(m) {
			continue
		}
		at := ch
		if !m.D.Sent && m.D.Session != "" {
			at = m.D.Session
		}
		return at, true
	}
	return "", false
}

// channelFileSession is the session file ref is of where a non-gone message of channel ch
// carries it (the channel's, or the agent's whose words it is), including drafts in progress.
func (s *Server) channelFileSession(ch, ref string) (string, bool) {
	if s.ch == nil {
		return "", false
	}
	ms, err := s.ch.WithFile(ch, ref, 20)
	if err != nil {
		return "", false
	}
	for _, m := range slices.Backward(ms) {
		if !channelShown(m) {
			continue
		}
		at := ch
		if !m.D.Sent && m.D.Session != "" {
			at = m.D.Session
		}
		return at, true
	}
	return "", false
}

// channelHasLink reports whether a non-gone message of channel ch carries or names file link ref.
func (s *Server) channelHasLink(ch, ref string) bool {
	if s.ch == nil {
		return false
	}
	if _, ok := s.channelFileSession(ch, ref); ok {
		return true
	}
	ms, err := s.ch.Search(ch, ref, 0, -1, 50)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(ms, func(m channel.Message) bool { return channelShown(m) && slices.Contains(files.Links(m.Text), ref) })
}

func channelShown(m channel.Message) bool {
	return (m.Kind == channel.KindUser || m.Kind == channel.KindSaid) && !m.Gone
}

// sharedShown: m is one B reads: what a person or an agent said, whole, not taken back.
func sharedShown(m channel.Message) bool {
	return channelShown(m) && !m.D.Writing
}

// behindText tells an agent refused for what it has not read (missed) what to do.
func behindText(missed []sharedLine) string {
	return fmt.Sprintf("not said: %d message(s) there you had not read, or one naming you (missed); read them, then say it again if it still fits", len(missed))
}

// sharedLines are messages ms as lines an agent reads: "#<seq> <who>: <words>".
func sharedLines(ms []sharedLine) string {
	var b strings.Builder
	for _, m := range ms {
		fmt.Fprintf(&b, "#%d %s: %s\n", m.Seq, m.Who, m.Text)
	}
	return b.String()
}

// Decline: B takes no more of group g (kumo #440, 2026-12-16: B turns off A's share of it over
// the Link, not only out of its own sight). Adds g to Link.Declined; an Admin clearing Declined
// re-enables it.
func (p linkPeer) Decline(ctx context.Context, g int64) error {
	l := p.now()
	if p.s.links == nil || !l.Shares(g) {
		return nil
	}
	d := append(slices.Clone(l.Declined), g)
	if err := p.s.links.SetScope(l.ID, api.ServerLinkPatch{Declined: &d}); err != nil {
		return err
	}
	p.s.accessUpdated("link:"+l.ID, "")
	p.s.logf("server: link %s declined group %d: shared no more", l.ID, g)
	return nil
}
