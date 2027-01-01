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

// Chosen are channel's messages with an option picked, each with what was picked, in words.
func (s *Service) Chosen(channel string) (map[int64]string, error) {
	rows, err := s.st.ChannelChoices(channel)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, r := range rows {
		if m := read(r); m.D.Choice > 0 {
			out[m.D.Choice] = m.Text
		}
	}
	return out, nil
}

// Said tells whether m is words or files someone put in the channel: no event, no line of work.
func Said(m Message) bool { return m.Kind != KindEvent && hasPreview(m) }
