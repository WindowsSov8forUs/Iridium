package server

import (
	"context"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/ownership"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/satori"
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
func (h relayHost) Spawned(id string) *api.Spawned {
	if h.s.own != nil {
		by := h.s.createdBySession(id)
		if by == "" {
			return nil
		}
		_, ch, _ := ownership.SplitChannel(h.s.own.HomeOf(id))
		return &api.Spawned{By: by, Channel: ch}
	}
	return h.s.spawnedOf(id)
}
func (h relayHost) TellIn(id, ch string) bool { return h.s.tellIn(id, ch) }
func (h relayHost) ReadsChanged(ch string)    { h.s.readsChanged(ch) }
func (h relayHost) PlanStatus(ch, session, body string, st satori.TurnStatus) relay.StatusPlan {
	return h.s.planStatus(ch, session, body, st)
}
func (h relayHost) HandoffNeed(ch, session string, seq int64, previous, need string) {
	var recipients []string
	if need != "" {
		recipients = h.s.autoNeedRecipients(caller{session: session}, ch)
	}
	changed, err := h.s.ch.SetHandoffNeed(ch, session, seq, head(previous, 200), head(need, 200), recipients)
	if err != nil {
		h.s.logf("channel %s: handoff #%d: %v", ch, seq, err)
	} else if changed {
		h.s.publishNeedNow()
	}
}
func (h relayHost) GoesOn(session, ch string)   { h.s.goesOn(session, ch) }
func (h relayHost) WaitsChanged(session string) { h.s.waitsChanged(session) }

func (h relayHost) Embed(session, text string) string { return h.s.embedSaid(session, "", text) }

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
func (h relayHost) Drives(id string) string { return h.s.drives(id) }

func (h relayHost) Far(id string) (string, bool) {
	app := h.s.far.Far(id)
	return app, app != ""
}

func (h relayHost) FarCounts(id string) (bool, bool)       { return h.s.farCounts(id) }
func (h relayHost) FarGone(id string) (string, bool, bool) { return h.s.farGone(id) }

func (h relayHost) ArchivedAgents(ch string) []deliver.Agent {
	var out []deliver.Agent
	seen := map[string]bool{}
	add := func(session, member, nick string) {
		if session == "" || seen[session] {
			return
		}
		st, ok := h.s.knownState(session)
		if !ok || !st.Archived || st.Gone {
			return
		}
		seen[session] = true
		out = append(out, deliver.Agent{Session: session, Member: member, Call: nick, Platform: h.s.relay.Platform(member)})
	}
	for _, m := range h.s.archivedOf(ch) {
		add(m.Session, m.Member, m.Nick)
	}
	if ms, err := h.s.ch.Named(ch); err == nil {
		for _, m := range ms {
			if m.Agent() {
				add(m.Session, m.Member, m.Shown())
			}
		}
	}
	return out
}

func (h relayHost) InputState(ctx context.Context, id, input string) (string, error) {
	if h.s.far == nil {
		return "unknown", nil
	}
	app := h.s.far.Far(id)
	if app == "" {
		return "unknown", nil
	}
	return h.s.far.Remote(app).InputState(ctx, id, input)
}

func (h relayHost) NoteInput(id, input string, o gate.Identity) bool {
	return h.s.noteInput(id, input, o)
}
func (h relayHost) CallBy(c session.Call, o *gate.Identity) session.Call { return h.s.callBy(c, o) }

func (h relayHost) SaidOrigin(id string) (gate.Identity, bool) {
	if o, ok := h.s.saidOrigin(id); ok {
		return o, true
	}
	o, ok := h.s.selfBegun(id)
	if ok || o.Host() {
		return o, true // no opener recorded: the host, as before openers were (kumo #80)
	}
	return h.s.noOne(), true // its opener's app is gone
}
func (h relayHost) OriginOfInput(id, input, turn string) (gate.Identity, bool) {
	if turn != "" {
		if o, ok := h.s.keptOriginOf(turnOriginKey(id, turn)); ok {
			return o, true
		}
	}
	if o, ok := h.s.inputOrigin(id, input); ok {
		return o, true
	}
	if input == "" && turn == "" {
		return gate.Identity{}, false
	}
	return h.s.noOne(), true
}

func (h relayHost) JoinedOrigin(id string, o gate.Identity) gate.Identity {
	return h.s.joinedOrigin(id, o)
}
func (h relayHost) TurnPermLine(id string, speaker gate.Identity) string {
	return h.s.turnPermLine(id, speaker)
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

// Same is the one person author is with its bound login (binds.go): the login here, its name.
func (h relayHost) Same(author string) (string, string, bool) {
	b, ok := h.s.boundOf(author)
	if !ok {
		return "", "", false
	}
	name, _ := h.s.bindShown(b)
	return b.Here, name, true
}

// Pairs are the bound sets' logins, each to its others (binds.go boundPairs).
func (h relayHost) Pairs() map[string][]string { return h.s.boundPairs() }

// Person is the person or the Bot message author (the log's author ID) is: a login of this node or
// an app (its endpoint), a login of another app ("<app>/<login>"); not the host, no one.
func (h relayHost) Person(author string) (gate.Identity, bool) {
	s := h.s
	switch {
	case ident.KindOf(author) == ident.Bot:
		return s.identityOf(author)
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

// NameOf is the name member id goes by here now (nameOfID).
func (h relayHost) NameOf(id string) string { return h.s.nameOfID(id) }
