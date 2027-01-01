package satori

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/store"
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
	// Brief: of each message's words the part to know it by, and its links apart (excerpt).
	Brief bool `json:"brief"`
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

// picked is f of channel ch for c, as its index is asked (kinds.go).
func (s *Service) picked(c Caller, ch string, f listFilter, chosen map[int64]string) (store.KindFilter, error) {
	out := store.KindFilter{Words: f.Q}
	if len(f.By) > 0 {
		who, err := s.log.Authors(ch)
		if err != nil {
			return out, err
		}
		out.All, out.Who = out.All|kindSpoke, []string{}
		for _, n := range f.By {
			by := s.SaidBy(n)
			for _, w := range who {
				if by(whose(ch, w)) {
					out.Who = append(out.Who, w)
				}
			}
		}
	}
	if len(f.Has) > 0 || len(f.Is) > 0 {
		out.All |= kindSaid
	}
	for _, h := range f.Has {
		out.Any |= kindOf[h]
	}
	for _, i := range f.Is {
		switch i {
		case "reply":
			out.All |= kindReply
		case "wait":
			open, err := s.waits(c, ch, chosen)
			if err != nil {
				return out, err
			}
			out.Among = append(out.Among, open)
		case "chosen":
			out.Among = append(out.Among, seqs(chosen))
		case "marked":
			out.Among = append(out.Among, seqs(s.log.Marks(ch, s.me(c, ch))))
		}
	}
	return out, nil
}

func seqs[V any](m map[int64]V) []int64 {
	out := make([]int64, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	return out
}

// chosen are channel ch's messages with an option picked, each with what was picked, in words.
func (s *Service) chosen(ch string) (map[int64]string, error) {
	out := map[int64]string{}
	for before := int64(0); ; {
		page, err := s.log.Picked(ch, store.KindFilter{All: kindChoice}, before, -1, ListMax)
		if err != nil {
			return nil, err
		}
		for _, m := range slices.Backward(page) {
			if _, later := out[m.D.Choice]; !later {
				out[m.D.Choice] = m.Text
			}
		}
		if len(page) < ListMax {
			return out, nil
		}
		before = page[0].Seq
	}
}

// waits are the messages of ch that wait for c still, as the page has them (web
// chat/channel/actions.tsx replyStatesOf): an agent's that names c, or offers options to no one
// named, none of them picked, c (for one naming no one, any person) having said nothing since.
func (s *Service) waits(c Caller, ch string, chosen map[int64]string) ([]int64, error) {
	rows, err := s.log.Kinds(ch, store.KindFilter{Any: kindUser | kindAsks})
	if err != nil {
		return nil, err
	}
	me, out := s.me(c, ch), []int64{}
	people, person := map[string]*User{}, false
	for _, k := range slices.Backward(rows) {
		if k.Bits&kindUser != 0 {
			u, known := people[k.Who]
			if !known {
				u = s.authorOf(whose(ch, k.Who), nil)
				people[k.Who] = u
			}
			if u != nil && !u.IsBot {
				if u.ID == me {
					return out, nil
				}
				person = true
			}
			continue
		}
		if _, done := chosen[k.Seq]; done {
			continue
		}
		m, ok := s.log.Get(ch, k.Seq)
		if !ok {
			continue
		}
		named, anyone := false, false
		if w := m.D.Wait; w != nil {
			for _, t := range w.Targets {
				named, anyone = named || t.Kind != "agent" && t.ID == me, true
			}
		}
		if named || !anyone && !person && len(m.D.Buttons) > 0 {
			out = append(out, k.Seq)
		}
	}
	return out, nil
}

// filtered is the channels' log's List of the messages f leaves for c, how many there are in all
// (-1 when not asked), and of those with an option picked what it was (where f asks of it).
func (s *Service) filtered(c Caller, ch string, f listFilter) (func(ch string, before, after int64, limit int) ([]channel.Message, error), int, map[int64]string, error) {
	if f.none() {
		return s.log.List, -1, nil, nil
	}
	if err := s.sort(ch); err != nil {
		return nil, 0, nil, err
	}
	var chosen map[int64]string
	if len(f.Is) > 0 {
		var err error
		if chosen, err = s.chosen(ch); err != nil {
			return nil, 0, nil, err
		}
	}
	k, err := s.picked(c, ch, f, chosen)
	if err != nil {
		return nil, 0, nil, err
	}
	n := -1
	if f.Count {
		if n, err = s.log.Count(ch, k); err != nil {
			return nil, 0, nil, err
		}
	}
	return func(ch string, before, after int64, limit int) ([]channel.Message, error) {
		return s.log.Picked(ch, k, before, after, limit)
	}, n, chosen, nil
}

// excerptMax is how many characters an excerpt has; excerptLead, of them those before the words
// looked for.
const (
	excerptMax  = 400
	excerptLead = 60
)

var (
	webLink  = regexp.MustCompile("https?://[^\\s<>\"'`)\\]）】，。]+")
	whole    = regexp.MustCompile(`<[^<>\n]*>|!?\[[^\]\n]*\]\([^)\n]*\)`)
	codeFull = regexp.MustCompile("(?s)```.*?(?:```|$)")
)

// excerpt is the part of text a message is known by in a list: its blocks of code out, from a little
// before the first of words, no tag or link cut in two.
func excerpt(text, words string) string {
	if utf8.RuneCountInString(text) <= excerptMax {
		return text
	}
	r := []rune(codeFull.ReplaceAllString(text, " "))
	from, hit := 0, 0
	if w := strings.Fields(words); len(w) > 0 {
		low := strings.Map(unicode.ToLower, string(r))
		if at := strings.Index(low, strings.Map(unicode.ToLower, w[0])); at >= 0 {
			hit = utf8.RuneCountInString(low[:at])
			from = max(0, hit-excerptLead)
		}
	}
	to := min(len(r), from+excerptMax)
	all := string(r)
	for _, at := range whole.FindAllStringIndex(all, -1) {
		a := utf8.RuneCountInString(all[:at[0]])
		b := a + utf8.RuneCountInString(all[at[0]:at[1]])
		if a < from && from < b {
			if from = b; b > hit {
				from = a
			}
		}
		if from < a && a < to && to < b {
			to = a
		}
	}
	if to == len(r) {
		return string(r[from:])
	}
	return string(r[from:to]) + "…"
}

// links are the pages' addresses in text, each once.
func links(text string) []string {
	var out []string
	for _, u := range webLink.FindAllString(text, -1) {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}
