package relay

import (
	"context"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/session"
)

// home is what differs by the Iridium that runs a session's agent, for what the relay gives it
// (docs/link.md "会话接口"): this one (ownHome), which keeps its ledger and says Iridium's words
// to it, its files read by their paths here; or another (farHome), which keeps and says them
// itself, its files put there. Which one is asked once (Relay.home, the router's answer through
// Host.Far); each use calls its home, never asks which.
type home interface {
	// words are Iridium's words for session to now, keep keeping its ledger once they were given
	// (ownWords).
	words(to string, call bool, work workAt, evs []string) (w assemble.Iridium, keep func())
	// give is an input of kind (session.CallWords, CallTell) of w, those words, then rest: all of
	// it, as it is kept as given (w written, its <iridium>), and its text: the same here; for
	// another Iridium's, rest alone, w carried by its call c for that one to write with its own
	// (Linked).
	give(w assemble.Iridium, kind string, c *session.Call, rest ...assemble.Part) (given, text assemble.Injection)
	// note keeps line, an event, for session id's next Iridium's words.
	note(id, line string)
	// self: session id's agent changed what of itself (Own).
	self(id string, what []string)
	// started, compacted, quota: notice n of its life, its context, its quota, as its ledger
	// keeps it.
	started(n session.Notice)
	compacted(id string)
	quota(n session.Notice)
	// ir is the Iridium a channel's words name as theirs ("" this one, where it runs).
	ir() string
	// folder gives c, channel ch's words, its folder group where the ledger cl lacks it.
	folder(c *assemble.Channel, ch string, cl *ledger.Channel, had bool)
	// files makes the files of fs named in texts (by their paths here) those its agent reads.
	files(ctx context.Context, to string, fs []api.FileRef, texts []*string)
}

// home is the Iridium that runs session id's agent.
func (r *Relay) home(id string) home {
	if _, far := r.host.Far(id); far {
		return farHome{r}
	}
	return ownHome{r}
}

// ownHome: this Iridium runs it.
type ownHome struct{ r *Relay }

func (h ownHome) words(to string, call bool, work workAt, evs []string) (assemble.Iridium, func()) {
	return h.r.ownWords(to, call, work, evs...)
}
func (h ownHome) give(w assemble.Iridium, _ string, _ *session.Call, rest ...assemble.Part) (assemble.Injection, assemble.Injection) {
	in := assemble.Of(append([]assemble.Part{h.r.compose.Iridium(w)}, rest...)...)
	return in, in
}
func (h ownHome) note(id, line string)          { h.r.noteFor(id, line) }
func (h ownHome) self(id string, what []string) { h.r.own(id, what...) }
func (h ownHome) started(n session.Notice)      { h.r.started(n) }
func (h ownHome) compacted(id string)           { h.r.compacted(id) }
func (h ownHome) quota(n session.Notice)        { h.r.quotaNotice(n) }
func (ownHome) ir() string                      { return "" }
func (h ownHome) folder(c *assemble.Channel, ch string, cl *ledger.Channel, had bool) {
	h.r.folder(c, ch, cl, had)
}
func (ownHome) files(context.Context, string, []api.FileRef, []*string) {} // read where they are

// farHome: another Iridium runs it, which keeps its ledger and says Iridium's words to it (none
// here but the events evs, carried by the call: give); a channel's words name this Iridium, and
// its folder as that one reaches it, written whole (<computer>@<this one's name>:<path>; kumo,
// 2026-12-09); its files are put there (putFiles).
type farHome struct{ r *Relay }

func (farHome) words(_ string, _ bool, _ workAt, evs []string) (assemble.Iridium, func()) {
	return assemble.Iridium{Events: evs}, func() {}
}
func (h farHome) give(w assemble.Iridium, kind string, c *session.Call, rest ...assemble.Part) (assemble.Injection, assemble.Injection) {
	c.Kind, c.Events = kind, w.Events
	body := assemble.Of(rest...)
	c.Parts = body.Record().Parts
	return assemble.Of(append([]assemble.Part{h.r.compose.Iridium(w)}, rest...)...), body
}
func (farHome) note(string, string)    {}
func (farHome) self(string, []string)  {}
func (farHome) started(session.Notice) {}
func (farHome) compacted(string)       {}
func (farHome) quota(session.Notice)   {}
func (h farHome) ir() string           { return h.r.host.OwnName() }
func (h farHome) folder(c *assemble.Channel, ch string, cl *ledger.Channel, had bool) {
	h.r.folder(c, ch, cl, had)
}
func (h farHome) files(ctx context.Context, to string, fs []api.FileRef, texts []*string) {
	h.r.putFiles(ctx, to, fs, texts)
}
