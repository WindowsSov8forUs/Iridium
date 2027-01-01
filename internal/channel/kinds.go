package channel

import "github.com/kumoSleeping/iridium/internal/store"

// The index 聊天记录 is narrowed by (store/kinds.go), its messages as they are read here.

// Sort puts up to limit of channel's messages the index has not into it, each as kind has it, and
// says how many there were.
func (s *Service) Sort(channel string, limit int, kind func(Message) store.MessageKind) (int, error) {
	rows, err := s.st.UnsortedMessages(channel, limit)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return len(rows), s.st.SortMessages(rows, func(r store.ChannelMessage) store.MessageKind {
		if r.Gone {
			return store.MessageKind{}
		}
		return kind(read(r))
	})
}

// Spoken are the channels with messages.
func (s *Service) Spoken() ([]string, error) { return s.st.MessageChannels() }

// Kinds are the rows of channel's index f picks, in order; Count, how many.
func (s *Service) Kinds(channel string, f store.KindFilter) ([]store.MessageKind, error) {
	return s.st.Kinds(channel, f)
}
func (s *Service) Count(channel string, f store.KindFilter) (int, error) {
	return s.st.CountKinds(channel, f)
}

// Authors are those whose messages channel's index has.
func (s *Service) Authors(channel string) ([]string, error) { return s.st.KindAuthors(channel) }

// Picked are the messages of channel f picks, paged as List.
func (s *Service) Picked(channel string, f store.KindFilter, before, after int64, limit int) ([]Message, error) {
	rows, err := s.st.KindMessages(channel, f, before, after, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Message, len(rows))
	for i, r := range rows {
		out[i] = read(r)
	}
	return out, nil
}
