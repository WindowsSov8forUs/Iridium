package satori

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/activity"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
)

// names is a name or several, as JSON: "a" or ["a", "b"].
type names []string

func (n *names) UnmarshalJSON(raw []byte) error {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		*n = nil
		if one = strings.TrimSpace(one); one != "" {
			*n = names{one}
		}
		return nil
	}
	return json.Unmarshal(raw, (*[]string)(n))
}

// listFilter is what message.list's _data narrows a channel's log by (docs/channels.md "聊天记录"):
// all of it together; of By and of Has, any.
type listFilter struct {
	Q  string `json:"q"`
	By names  `json:"by"`
	// Has: image, video, file (any other), link, change (files an agent's tools changed).
	Has names `json:"has"`
	// Is: said (words or files, no event), reply (an agent's last words of a turn), wait (it waits
	// for the caller still), chosen (an option of it was picked), marked (by the caller).
	Is names `json:"is"`
	// Count: the page says how many there are in all.
	Count bool `json:"count"`
}

func (f *listFilter) check() error {
	f.Q = strings.TrimSpace(f.Q)
	for _, h := range f.Has {
		if !slices.Contains([]string{"image", "video", "file", "link", "change"}, h) {
			return bad("_data.has: image, video, file, link or change")
		}
	}
	for _, i := range f.Is {
		if !slices.Contains([]string{"said", "reply", "wait", "chosen", "marked"}, i) {
			return bad("_data.is: said, reply, wait, chosen or marked")
		}
	}
	return nil
}

// none: the whole log is asked for.
func (f listFilter) none() bool {
	return f.Q == "" && len(f.By)+len(f.Has)+len(f.Is) == 0
}

// keeps tells whether a message of channel ch is one f leaves, for c; chosen: what was picked of
// each (channel.Chosen), where f asks of it.
func (s *Service) keeps(c Caller, ch string, f listFilter, chosen map[int64]string) (func(channel.Message) bool, error) {
	var all []func(channel.Message) bool
	if len(f.By) > 0 {
		var by []func(channel.Message) bool
		for _, n := range f.By {
			by = append(by, s.SaidBy(n))
		}
		all = append(all, func(m channel.Message) bool {
			return slices.ContainsFunc(by, func(is func(channel.Message) bool) bool { return is(m) })
		})
	}
	if len(f.Has) > 0 || len(f.Is) > 0 {
		all = append(all, channel.Said)
	}
	for _, i := range f.Is {
		switch i {
		case "reply":
			all = append(all, func(m channel.Message) bool { return m.Kind == channel.KindSaid && m.D.Final })
		case "wait":
			open, err := s.waits(c, ch, chosen)
			if err != nil {
				return nil, err
			}
			all = append(all, func(m channel.Message) bool { return open[m.Seq] })
		case "chosen":
			all = append(all, func(m channel.Message) bool { _, ok := chosen[m.Seq]; return ok })
		case "marked":
			marks := s.log.Marks(ch, s.me(c, ch))
			all = append(all, func(m channel.Message) bool { return marks[m.Seq] })
		}
	}
	if len(f.Has) > 0 {
		all = append(all, func(m channel.Message) bool { return s.has(m, f.Has) })
	}
	return func(m channel.Message) bool {
		for _, is := range all {
			if !is(m) {
				return false
			}
		}
		return true
	}, nil
}

func (s *Service) has(m channel.Message, kinds []string) bool {
	var files []api.FileRef
	if slices.ContainsFunc(kinds, func(k string) bool { return k == "image" || k == "video" || k == "file" }) {
		files = s.logFiles(m)
	}
	return slices.ContainsFunc(kinds, func(k string) bool {
		switch k {
		case "link":
			return strings.Contains(m.Text, "https://") || strings.Contains(m.Text, "http://")
		case "change":
			if a := m.D.Activity; a != nil && len(a.Files) > 0 {
				return true
			}
			w := m.D.Work
			return w != nil && slices.ContainsFunc(append(strings.Fields(w.Tools), w.Tool), activity.Edits)
		}
		return slices.ContainsFunc(files, func(f api.FileRef) bool {
			switch f.Kind {
			case api.FileKindImage, api.FileKindVideo:
				return string(f.Kind) == k
			}
			return k == "file"
		})
	})
}

// waits are the messages of ch that wait for c still, as the page has them (web
// chat/channel/actions.tsx replyStatesOf): an agent's that names c, or offers options to no one
// named, none of them picked, c (for one naming no one, any person) having said nothing since.
func (s *Service) waits(c Caller, ch string, chosen map[int64]string) (map[int64]bool, error) {
	me, out := s.me(c, ch), map[int64]bool{}
	person := false
	for before := int64(0); ; {
		page, err := s.log.List(ch, before, -1, ListMax)
		if err != nil || len(page) == 0 {
			return out, err
		}
		for _, m := range slices.Backward(page) {
			if m.Kind == channel.KindUser {
				if u := s.authorOf(m, nil); u != nil && !u.IsBot {
					if u.ID == me {
						return out, nil
					}
					person = true
				}
				continue
			}
			if _, done := chosen[m.Seq]; done {
				continue
			}
			named, anyone := false, false
			if w := m.D.Wait; w != nil {
				for _, t := range w.Targets {
					named, anyone = named || t.Kind != "agent" && t.ID == me, true
				}
			}
			if named || !anyone && !person && len(m.D.Buttons) > 0 {
				out[m.Seq] = true
			}
		}
		if len(page) < ListMax {
			return out, nil
		}
		before = page[0].Seq
	}
}

// filtered is the channels' log's List of the messages f leaves for c, and how many there are in
// all (-1 when not asked).
func (s *Service) filtered(c Caller, ch string, f listFilter, chosen map[int64]string) (func(ch string, before, after int64, limit int) ([]channel.Message, error), int, error) {
	list := s.log.List
	if f.Q != "" {
		list = func(ch string, before, after int64, limit int) ([]channel.Message, error) {
			return s.log.Search(ch, f.Q, before, after, limit)
		}
	}
	if f.none() {
		return list, -1, nil
	}
	is, err := s.keeps(c, ch, f, chosen)
	if err != nil {
		return nil, 0, err
	}
	n := -1
	if f.Count {
		n = 0
		for before := int64(0); ; {
			page, err := list(ch, before, -1, ListMax)
			if err != nil {
				return nil, 0, fmt.Errorf("counting: %w", err)
			}
			for _, m := range page {
				if is(m) {
					n++
				}
			}
			if len(page) < ListMax {
				break
			}
			before = page[0].Seq
		}
	}
	return sifted(list, is), n, nil
}

// sifted is list of the messages is holds for alone.
func sifted(list func(ch string, before, after int64, limit int) ([]channel.Message, error), is func(channel.Message) bool) func(ch string, before, after int64, limit int) ([]channel.Message, error) {
	return func(ch string, before, after int64, limit int) ([]channel.Message, error) {
		out := []channel.Message{}
		for {
			page, err := list(ch, before, after, ListMax)
			if err != nil {
				return nil, err
			}
			kept := slices.DeleteFunc(slices.Clone(page), func(m channel.Message) bool { return !is(m) })
			if after >= 0 {
				out = append(out, kept...)
				out = out[:min(len(out), limit)]
			} else {
				out = append(kept, out...)
				out = out[max(0, len(out)-limit):]
			}
			if len(out) == limit || len(page) < ListMax {
				return out, nil
			}
			if after >= 0 {
				after = page[len(page)-1].Seq
			} else {
				before = page[0].Seq
			}
		}
	}
}
