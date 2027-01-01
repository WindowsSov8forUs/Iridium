package channel

// Mark marks message seq of channel for member (docs/channels.md "书签"), or takes the mark off.
func (s *Service) Mark(channel string, seq int64, member string, on bool) error {
	if _, ok := s.Get(channel, seq); on && !ok {
		return ErrNoMessage
	}
	return s.st.SetMark(channel, seq, member, on)
}

// Marks are the messages of channel member marked.
func (s *Service) Marks(channel, member string) map[int64]bool {
	by, err := s.st.Marks(channel, member)
	if err != nil {
		s.logf("channel %s: marks: %v", channel, err)
	}
	return by
}

// Said tells whether m is words or files someone put in the channel: no event, no line of work.
func Said(m Message) bool { return m.Kind != KindEvent && hasPreview(m) }
