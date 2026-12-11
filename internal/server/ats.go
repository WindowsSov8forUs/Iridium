package server

import (
	"cmp"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Who was named (docs/channels.md "有人 @ 我"): a message that names a login ("@name", Satori's
// <at id/>) or all the members ("@全体成员", <at type="all"/>) is kept as that login's mark on
// the channel (store "channel_ats": the first it has not read), till it reads that far; a quote
// of its words is not (kumo, 2026-11-21). The pages carry their own marks (the state "ats").

// person is a login as words may name it. member: what its place in a channel is kept under
// (readerOf: "<app>/<login>", a person's "<node>/<login>"); id: its Satori user id, a message's author.
type person struct {
	member, app, login, id, name string
	// local: this machine's way in as that login (gate.Identity.Local): the host's rights kept,
	// what it sees more than the login alone, a guest, sees (otae-c #524: a guest's local login
	// read its 收藏 as empty).
	local bool
}

// personCaller is p as the one asking.
func (s *Server) personCaller(p person) caller {
	id := s.identity(p.app, p.login, p.name)
	id.Local = p.local
	return caller{Identity: id}
}

// persons are the logins there are: this node's, the other apps' approved ones.
func (s *Server) persons() []person {
	var out []person
	g := s.gate()
	if g == nil {
		return out
	}
	for _, e := range g.Access().Endpoints {
		if e.Kind == gate.KindPanel {
			out = append(out, person{member: s.personID(e.ID), app: s.self, login: e.ID, id: s.personID(e.ID), name: e.Name})
		}
	}
	ls, err := s.st.Logins()
	if err != nil {
		s.logf("server: logins: %v", err)
	}
	shown := s.shownNames()
	for _, l := range ls {
		if !l.ApprovedAt.IsZero() {
			name := cmp.Or(shown[l.App+"/"+l.ID], l.Name)
			out = append(out, person{member: s.loginID(l.App, l.ID), app: l.App, login: l.ID, id: s.botUser(l.App, l.ID), name: name})
		}
	}
	return out
}

// peopleNames are the names channel ch's people go by: each login (persons) of a row of its own,
// of its app's row or of everyone's row there.
func (s *Server) peopleNames(ch string) []string {
	var out []string
	for _, p := range s.persons() {
		if s.has(ch, p.app, p.login) {
			out = append(out, p.name)
		}
	}
	return out
}

// sees: p sees channel ch; in: it is one of its people too.
func (s *Server) personSees(p person, ch api.Session) (sees, in bool) {
	c := s.personCaller(p)
	if !s.seenBy(c, ch) {
		return false, false
	}
	return true, s.inChannel(c, ch.ID) == nil
}

// namedIn are the names (of those given, lower case) that text calls: "@name" standing by
// itself, outside code and quoted lines, as an agent's nick is called (deliver.Mentions); a
// person's name may have what a nick may not (a space, a dot), so the longest that fits is the
// one named (web/src/chat/channel/lib.ts nickSpans).
func namedIn(text string, names []string) map[string]bool {
	out := map[string]bool{}
	if len(names) == 0 || !strings.Contains(text, "@") {
		return out
	}
	low := make([][]rune, 0, len(names))
	for _, n := range names {
		if n != "" {
			low = append(low, []rune(strings.ToLower(n)))
		}
	}
	slices.SortFunc(low, func(a, b []rune) int { return cmp.Compare(len(b), len(a)) })
	word := func(r rune) bool { return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || strings.HasPrefix(t, ">") {
			continue
		}
		rs := []rune(strings.ToLower(line))
		code := false
		for i := 0; i < len(rs); i++ {
			if rs[i] == '`' {
				code = !code
			}
			if code || rs[i] != '@' || (i > 0 && (word(rs[i-1]) || rs[i-1] == '@' || rs[i-1] == '/' || rs[i-1] == '.')) {
				continue
			}
			for _, n := range low {
				end := i + 1 + len(n)
				if end <= len(rs) && slices.Equal(rs[i+1:end], n) && (end == len(rs) || !word(rs[end])) {
					out[string(n)] = true
					i = end - 1
					break
				}
			}
		}
	}
	return out
}

// names notes whom message seq of channel ch names, among the logins that see it: text, its
// words; author, the member that said it ("": an agent), which its own words do not name. The
// message it answers names no one (kumo, 2026-11-21: a quote is no @). The pages are told. It gives
// the members noted, for unnames. Called as the message is said, ahead of what answers it: the
// first that names a login is the one kept.
func (s *Server) names(ch string, seq int64, text string, author string) []string {
	if seq <= 0 || (!strings.Contains(text, "@") && !strings.Contains(text, "<at")) {
		return nil
	}
	st, err := s.ss.State(ch)
	if err != nil {
		return nil
	}
	people := s.persons()
	var all bool
	ids, called := map[string]bool{}, []string{}
	for _, e := range satori.Ats(text) {
		switch {
		case e.Attr("type") == "all":
			all = true
		case e.Attr("id") != "":
			ids[e.Attr("id")] = true
		case e.Attr("name") != "":
			called = append(called, e.Attr("name"))
		}
	}
	words := satori.AtWords(satori.ForwardCalls(text), s.ch.Name)
	for _, n := range called {
		words += "\n@" + n
	}
	names := []string{deliver.AllMembers}
	for _, p := range people {
		names = append(names, p.name)
	}
	said := namedIn(words, names)
	all = all || said[strings.ToLower(deliver.AllMembers)]
	var told []person
	for _, p := range people {
		if p.member == author {
			continue
		}
		// An <at id> by the login's own id too (an app that knows it so, from before kumo #270).
		one := ids[p.id] || ids[p.member] || p.login != "" && ids[p.login] || (p.name != "" && said[strings.ToLower(p.name)])
		if !one && !all {
			continue
		}
		sees, in := s.personSees(p, st.Session)
		if !sees || (!one && !in) {
			continue
		}
		if err := s.st.AddChannelAt(ch, p.member, seq, !one); err != nil {
			s.logf("server: channel %s: message %d names %s: %v", ch, seq, p.member, err)
			continue
		}
		told = append(told, p)
	}
	if len(told) == 0 {
		return nil
	}
	s.atsChanged()
	out := make([]string, len(told))
	for i, p := range told {
		out[i] = p.member
	}
	return out
}

// namesPerson: text names a person Iridium knows, by "@name" or by <at> (id or name); @全体成员
// is none.
func (s *Server) namesPerson(text string) bool {
	if !strings.Contains(text, "@") && !strings.Contains(text, "<at") {
		return false
	}
	people := s.persons()
	ids, called := map[string]bool{}, []string{}
	for _, e := range satori.Ats(text) {
		switch {
		case e.Attr("id") != "":
			ids[e.Attr("id")] = true
		case e.Attr("name") != "":
			called = append(called, e.Attr("name"))
		}
	}
	words := satori.AtWords(satori.ForwardCalls(text), s.ch.Name)
	for _, n := range called {
		words += "\n@" + n
	}
	var names []string
	for _, p := range people {
		names = append(names, p.name)
	}
	said := namedIn(words, names)
	for _, p := range people {
		if ids[p.id] || ids[p.member] || p.login != "" && ids[p.login] || (p.name != "" && said[strings.ToLower(p.name)]) {
			return true
		}
	}
	return false
}

// unnames takes back what names noted for message seq of channel ch: it was not said after
// all (not sent). A mark of an earlier message stays.
func (s *Server) unnames(ch string, seq int64, members []string) {
	any := false
	for _, m := range members {
		if a, ok := s.marksOf(m)[ch]; ok && a.Seq == seq {
			had, _ := s.st.ClearChannelAts(ch, m, seq)
			any = any || had
		}
	}
	if any {
		s.atsChanged()
	}
}

// readTo: reader has read channel ch up to message seq; what named it up to there is no mark
// any more. end: that is all of the channel, so nothing left names it (a message taken back).
func (s *Server) readTo(ch, reader string, seq int64, end bool) {
	if end {
		seq = math.MaxInt64
	}
	had, err := s.st.ClearChannelAts(ch, reader, seq)
	if err != nil {
		s.logf("server: channel %s: marks of %s: %v", ch, reader, err)
	}
	if had {
		s.atsChanged()
	}
}

// atsOf are p's marks, by channel.
func (s *Server) atsOf(p person) api.ChannelAts {
	out := s.marksOf(p.member)
	// Of the channels it sees now: a guest keeps no mark of a channel it was taken out of.
	c := s.personCaller(p)
	if !s.nonGuest(c) {
		for ch := range out {
			if !s.seesID(c, ch) {
				delete(out, ch)
			}
		}
	}
	return out
}

// marksOf are reader's marks as kept, of whatever channel.
func (s *Server) marksOf(reader string) api.ChannelAts {
	out := api.ChannelAts{}
	rows, err := s.st.ChannelAts(reader)
	if err != nil {
		s.logf("server: marks of %s: %v", reader, err)
	}
	for _, a := range rows {
		out[a.Channel] = api.ChannelAt{Seq: a.Seq, Everyone: a.Everyone}
	}
	return out
}

// atsChanged tells the pages the marks: the carried state "ats", every login's by its member;
// a stream carries its caller's alone (atsFor).
func (s *Server) atsChanged() {
	all := map[string]api.ChannelAts{}
	for _, p := range s.persons() {
		if a := s.atsOf(p); len(a) > 0 {
			all[p.member] = a
		}
	}
	s.hub.Set("ats", all)
}

// atsFor is the state "ats" as c's stream carries it: its own marks; an agent has none.
func (s *Server) atsFor(c caller, v []byte) []byte {
	var all map[string]json.RawMessage
	if c.byAgent() || json.Unmarshal(v, &all) != nil || all[s.readerOf(c)] == nil {
		return []byte("{}")
	}
	return all[s.readerOf(c)]
}

// atsGet is GET /v1/internal/ats: the caller's marks.
func (s *Server) atsGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() {
		reply(w, http.StatusOK, api.ChannelAts{})
		return
	}
	reply(w, http.StatusOK, s.atsOf(s.personOf(c)))
}
