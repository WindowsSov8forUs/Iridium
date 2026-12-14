package server

import (
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// relayHost is the server as the relay asks it (relay.Host): what the middle layer needs of the
// rest of Iridium.
type relayHost struct{ s *Server }

var _ relay.Host = relayHost{}

func (h relayHost) TakeHints(id string) ([]string, bool) { return h.s.m.TakeHints(id) }
func (h relayHost) ChannelName(ch string) string         { return h.s.channelName(ch) }
func (h relayHost) Title(ch string) string               { return h.s.m.Called(ch) }
func (h relayHost) Mask(text string) string              { return h.s.MaskText(text) }
func (h relayHost) OwnName() string                      { return h.s.ownName() }
func (h relayHost) TriggerWords(on []api.Trigger) string { return h.s.triggerWords(on) }
func (h relayHost) OnText(ts []api.Trigger) string       { return h.s.onText(ts) }
func (h relayHost) UnnoteInput(input string)             { h.s.unnoteInput(input) }
func (h relayHost) Spawned(id string) *api.Spawned       { return h.s.spawnedOf(id) }
func (h relayHost) TellIn(id, ch string) bool            { return h.s.tellIn(id, ch) }
func (h relayHost) ReadsChanged(ch string)               { h.s.readsChanged(ch) }
func (h relayHost) ApplyTurnStatus(ch, session, need, to string) {
	h.s.applyTurnStatus(ch, session, need, to)
}

// HasIR: session id's agent has an ir that reaches this Iridium: one hosted here, or one another
// Iridium runs that sends its ir on here in the turns this one calls (sessions.TakesIr).
func (h relayHost) HasIR(id string) bool {
	return h.s.m.HasIR(id) || h.s.far.Gives(id, sessions.TakesIr)
}

func (h relayHost) EndpointName(id string) string {
	info, _ := h.s.gate().Endpoint(id)
	return info.Name
}

// Far is the router's (sessions.Router.Far): the relay's home of each session (relay.home).
func (h relayHost) IrNode(ir string) string { return h.s.callerApp(ir) }

// Drives: the link of the Iridium session id is run here for (session.DrivenKey), as a call's Ir.
func (h relayHost) Drives(id string) string {
	if whose := h.s.remoteHolder(id); whose != "" {
		if l, ok := h.s.linkOfWhose(whose); ok {
			return l.ID
		}
	}
	return ""
}

func (h relayHost) Far(id string) (string, bool) {
	app := h.s.far.Far(id)
	return app, app != ""
}

func (h relayHost) NoteInput(id, input string, o gate.Identity)          { h.s.noteInput(id, input, o) }
func (h relayHost) CallBy(c session.Call, o *gate.Identity) session.Call { return h.s.callBy(c, o) }

func (h relayHost) SaidOrigin(id string) (gate.Identity, bool) { return h.s.saidOrigin(id) }
func (h relayHost) OriginOfInput(id, input string) (gate.Identity, bool) {
	return h.s.inputOrigin(id, input)
}

func (h relayHost) JoinedOrigin(id string, o gate.Identity) gate.Identity {
	return h.s.joinedOrigin(id, o)
}

func (h relayHost) Names(ch string, seq int64, text, author string) []string {
	return h.s.names(ch, seq, text, author)
}

func (h relayHost) NamesPerson(text string) bool { return h.s.namesPerson(text) }

func (h relayHost) Unnames(ch string, seq int64, members []string) { h.s.unnames(ch, seq, members) }

func (h relayHost) Heard(ch string, seq int64, text, member, name string, lk relay.Link) {
	h.s.heard(ch, seq, text, member, name, lk)
}

// Settled waits till what the agents said before is written (satori.Channels).
func (b satoriBackend) Settled(wait time.Duration) { b.s.relay.Settled(wait) }

// Opener is the person who opened session id, or whose agent started it (api.Spawned.By, that
// session's opener), as far as known.
func (h relayHost) Opener(id string) (gate.Identity, bool) { return h.s.openerOf(id) }

// Person is the person message author (the log's author ID) is: a login of this node or an app (its
// endpoint), a login of another app ("<app>/<login>"); not the host, no one.
func (h relayHost) Person(author string) (gate.Identity, bool) {
	s := h.s
	switch {
	case author == "" || author == api.SystemID || author == gate.HostID || strings.Contains(author, ":"):
		return gate.Identity{}, false // Iridium's, an agent's, a script's
	}
	if app, login, ok := strings.Cut(author, "/"); ok {
		return gate.Identity{App: app, Login: login}, app != "" && login != ""
	}
	if info, ok := s.gate().Endpoint(author); ok && !info.Host() {
		return s.gate().IdentityOf(info), true
	}
	return gate.Identity{}, false
}
