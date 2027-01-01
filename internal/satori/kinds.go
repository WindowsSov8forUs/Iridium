package satori

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/activity"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/store"
)

// What a message is and carries, as 聊天记录's index keeps it (store/kinds.go).
const (
	kindAny   = 1 << iota // every one not gone
	kindSpoke             // no event
	kindSaid              // words or files (channel.Said)
	kindReply             // an agent's last words of a turn
	kindImage
	kindVideo
	kindFile // any other
	kindLink
	kindChange // files its agent's tools changed
	kindAsks   // it waits for someone, or offers options
	kindUser   // a person's or an app's
	kindChoice // it picks an option of another
)

var kindOf = map[string]int{"image": kindImage, "video": kindVideo, "file": kindFile, "link": kindLink, "change": kindChange}

// kindsOf is m's row of the index.
func (s *Service) kindsOf(m channel.Message) store.MessageKind {
	k := kindAny
	on := func(is bool, bit int) {
		if is {
			k |= bit
		}
	}
	on(!isEvent(m), kindSpoke)
	on(channel.Said(m), kindSaid)
	on(m.Kind == channel.KindSaid && m.D.Final, kindReply)
	on(m.Kind == channel.KindUser, kindUser)
	on(m.D.Choice > 0, kindChoice)
	on(m.Kind != channel.KindUser && (m.D.Wait != nil || len(m.D.Buttons) > 0), kindAsks)
	on(strings.Contains(m.Text, "https://") || strings.Contains(m.Text, "http://"), kindLink)
	file := func(f api.FileKind) {
		switch f {
		case api.FileKindImage:
			k |= kindImage
		case api.FileKindVideo:
			k |= kindVideo
		default:
			k |= kindFile
		}
	}
	for _, f := range m.D.Files {
		file(f.Kind)
	}
	if m.Kind == channel.KindSaid {
		for _, f := range s.b.LinkKinds(m.Text) {
			file(f)
		}
	}
	if a := m.D.Activity; a != nil && len(a.Files) > 0 {
		k |= kindChange
	}
	if w := m.D.Work; w != nil {
		on(slices.ContainsFunc(append(strings.Fields(w.Tools), w.Tool), activity.Edits), kindChange)
	}
	return store.MessageKind{Bits: k, Who: strings.Join([]string{m.Author, m.Name, m.D.Script}, "\n")}
}

// whose is a message of channel ch by who, as the index has it: for SaidBy and authorOf alone.
func whose(ch, who string) (m channel.Message) {
	p := append(strings.SplitN(who, "\n", 3), "", "")
	m.Channel, m.Author, m.Name, m.D.Script = ch, p[0], p[1], p[2]
	return m
}

// sortPage is how many messages are put in the index at once.
const sortPage = 200

// sort puts channel ch's messages the index has not into it.
func (s *Service) sort(ch string) error {
	for {
		n, err := s.sortSome(ch)
		if err != nil || n < sortPage {
			return err
		}
	}
}

func (s *Service) sortSome(ch string) (int, error) {
	s.sorting.Lock()
	defer s.sorting.Unlock()
	return s.log.Sort(ch, sortPage, s.kindsOf)
}

// SortAll puts what was said in every channel into the index a little at a time, so that no one
// waits for it: once, after a start; what is said later is put in as its channel is looked through.
func (s *Service) SortAll(ctx context.Context) {
	rest := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	if !rest(5 * time.Second) {
		return
	}
	chs, err := s.log.Spoken()
	if err != nil {
		s.logf("satori: sorting the channels' messages: %v", err)
	}
	for _, ch := range chs {
		for {
			began := time.Now()
			n, err := s.sortSome(ch)
			if err != nil {
				s.logf("satori: sorting %s: %v", ch, err)
			}
			if !rest(3 * time.Since(began)) {
				return
			}
			if err != nil || n < sortPage {
				break
			}
		}
	}
}
