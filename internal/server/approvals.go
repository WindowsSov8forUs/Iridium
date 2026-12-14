package server

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Approvals (kumo, 2026-12-01; api.Approval): what waits on a person's yes or no, of the turns
// that person began (the caller's own: whose turn raised each, origin.go), or explicitly routed to
// them via channel_members.approvers, in one list: the desktop app pops each up in turn, in the
// corner where the system's notifications are; a page shows the same as its session's card.

func (s *Server) approvalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/approvals", s.approvals)
	mux.HandleFunc("POST /v1/internal/sessions/{id}/confirm", s.use(s.askApproval))
}

// askApproval: Claude, a step its auto mode denied, is put in manual mode for that one step
// (session.AskApproval); only the session's own agent asks it.
func (s *Server) askApproval(w http.ResponseWriter, r *http.Request) {
	c, id := callerOf(r), r.PathValue("id")
	if c.session != id {
		forbid(w, errors.New("only the session's own agent asks for its step (internal/sessions/<id>/confirm)"))
		return
	}
	var req api.ApprovalAsk
	if !readJSON(w, r, &req) {
		return
	}
	st, err := s.ss.AskApproval(r.Context(), id, req.Reason)
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, st)
}

// approvals lists what waits on the caller: the steps its own turns raised (or routed to it via
// approvers), in the sessions it may answer, by sessions as the list has them; then those of the
// sessions another Iridium runs for this one, whose asks that one says are of the caller's turns
// (api.Ask.For: askOriginOf).
func (s *Server) approvals(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		forbid(w, errors.New("a person's: what waits on them"))
		return
	}
	out := api.Approvals{Pending: []api.Approval{}}
	list, err := s.m.List(r.Context())
	if err != nil {
		s.error(w, err)
		return
	}
	for _, ss := range list {
		if ss.Status != api.StatusWaiting {
			continue
		}
		st, err := s.ss.State(ss.ID)
		if err != nil {
			continue
		}
		out.Pending = append(out.Pending, s.approvalsOf(c, ss, st.Asks)...)
	}
	if s.far != nil {
		far := s.far.FarStates()
		slices.SortFunc(far, func(a, b api.SessionState) int { return cmp.Compare(a.ID, b.ID) })
		for _, st := range far {
			if !st.Offline && len(st.Asks) > 0 {
				out.Pending = append(out.Pending, s.approvalsOf(c, st.Session, st.Asks)...)
			}
		}
	}
	reply(w, http.StatusOK, out)
}

// approvalsOf are the asks of session ss that wait on c: steps its turns raised (or explicitly
// routed to c via approvers, or escalated by an agent approver), where c may answer them.
func (s *Server) approvalsOf(c caller, ss api.Session, asks []api.Ask) []api.Approval {
	var out []api.Approval
	approvers, configured := s.askApproversFor(ss.ID)
	me := s.memberOf(c)
	for _, a := range asks {
		if a.Kind != "permission" {
			continue
		}
		esc, routed := s.routedAsk(c, ss.ID, a.RequestID, approvers, configured, me)
		if !routed {
			continue
		}
		if a.Card == nil {
			a.Card = session.CardOf(ss.ID, a)
		}
		ask := a
		ask.Escalated = esc
		chID, chName := "", ""
		if chs := s.askScopeChannels(ss.ID); len(chs) > 0 {
			chID = chs[0]
			chName = s.channelName(chID)
		}
		out = append(out, api.Approval{
			ID:          "step:" + ss.ID + ":" + a.RequestID,
			Kind:        "step",
			Session:     ss.ID,
			Name:        s.askerName(ss),
			Agent:       ss.Agent,
			Cwd:         ss.Cwd,
			Channel:     chID,
			ChannelName: chName,
			Summary:     approvalSummary(ask),
			Ask:         &ask,
		})
	}
	return out
}

// routedAsk applies the same recipient and answer checks to the approvals endpoint and the side feed.
func (s *Server) routedAsk(c caller, sessionID, requestID string, approvers []string, configured bool, me string) (*api.AskEscalated, bool) {
	if s.mayAnswerAsk(c, sessionID, requestID) != nil {
		return nil, false
	}
	o, hasOrigin := s.askOriginOf(sessionID, requestID)
	originMatch := hasOrigin && o.App == c.App && o.Login == c.Login
	esc, escalated := s.escalatedOf(sessionID, requestID)
	if !configured {
		if !originMatch {
			return nil, false
		}
	} else {
		personHit := me != "" && approverMatchesPerson(approvers, me)
		if !personHit && !(escalated && originMatch) {
			return nil, false
		}
	}
	if escalated {
		x := esc
		return &x, true
	}
	return nil, true
}

// approverMatchesPerson reports whether person member ID me matches any non-agent entry in
// approvers ("*", "<node>/*", or exact "<node>/<login>").
func approverMatchesPerson(approvers []string, me string) bool {
	for _, a := range approvers {
		if ident.IsAgent(a) {
			continue
		}
		if deliver.Receives([]string{a}, me) {
			return true
		}
	}
	return false
}

// askScopeChannels returns the channels whose approvers apply to asker session id: its active
// work channel when known (so an approver configured in another channel cannot cross-approve),
// falling back to all channels id is a member of.
func (s *Server) askScopeChannels(id string) []string {
	if s.ch == nil || id == "" {
		return nil
	}
	chs := s.ch.Of(id)
	if len(chs) == 0 {
		return nil
	}
	if s.route != nil {
		if c, ok := s.route.WorkChannel(id); ok && c.Ir == "" && slices.Contains(chs, c.Channel) {
			return []string{c.Channel}
		}
	}
	return chs
}

// askApproversFor returns the configured approvers for asker session id in its active work
// channel (or the first channel it is in that configures approvers), and whether any are set.
func (s *Server) askApproversFor(id string) ([]string, bool) {
	for _, ch := range s.askScopeChannels(id) {
		ms, err := s.ch.Members(ch)
		if err != nil {
			continue
		}
		for _, m := range ms {
			if m.Agent() && m.Session == id {
				if ap := m.Approvers(); len(ap) > 0 {
					return ap, true
				}
			}
		}
	}
	return nil, false
}

// isAgentApprover reports whether agentSession is explicitly designated in askerSession's
// approvers list in the active work channel (or shared channels when no work channel is set),
// never self.
func (s *Server) isAgentApprover(agentSession, askerSession string) bool {
	if s.ch == nil || agentSession == "" || askerSession == "" || agentSession == askerSession {
		return false
	}
	for _, ch := range s.askScopeChannels(askerSession) {
		ms, err := s.ch.Members(ch)
		if err != nil {
			continue
		}
		var asker, agent channel.Member
		var hasAsker, hasAgent bool
		for _, m := range ms {
			if !m.Agent() {
				continue
			}
			if m.Session == askerSession {
				asker, hasAsker = m, true
			}
			if m.Session == agentSession {
				agent, hasAgent = m, true
			}
		}
		if hasAsker && hasAgent && slices.Contains(asker.Approvers(), agent.Member) {
			return true
		}
	}
	return false
}

// askerName is what an ask of session ss is told as: its agent's shown name (channel.Shown: its
// name, else its model's), never its first input (kumo, 2026-12-08: an agent's session's title
// is the channel's words that woke it); a row of no agent, as the list has it.
func (s *Server) askerName(ss api.Session) string {
	if ss.Agent != "" && !ss.Channel && s.ch != nil {
		return s.ch.Shown(ss.ID)
	}
	return cmp.Or(ss.Name, ss.Title)
}

// mayAnswerAsk: c may answer session id's ask request. An agent's ir may ONLY answer a permission
// ask of another session where it is explicitly listed in approvers (never self, never questions
// or plans). Non-agents follow mayAnswer / mayAnswerAsGuest.
func (s *Server) mayAnswerAsk(c caller, id, request string) error {
	if c.byAgent() {
		if s.ss.AskKind(id, request) != "permission" {
			return &access.Denied{Reason: "an agent may only decide permission asks it is designated to approve"}
		}
		if c.session == "" || c.session == id {
			return &access.Denied{Reason: "an agent cannot approve its own permission ask"}
		}
		if !s.isAgentApprover(c.session, id) {
			return &access.Denied{Reason: "only a designated approver may decide this permission ask"}
		}
		return nil
	}
	if !s.nonGuestAt(c, id) {
		return s.mayAnswerAsGuest(c, id, request)
	}
	return s.mayAnswer(c, id)
}

// escalatedOf returns the escalation metadata for an open ask, if an agent approver escalated it.
func (s *Server) escalatedOf(id, request string) (api.AskEscalated, bool) {
	s.escMu.Lock()
	defer s.escMu.Unlock()
	e, ok := s.escalated[session.AskCardID(id, request)]
	return e, ok
}

// clearEscalated forgets escalation metadata once an ask closes.
func (s *Server) clearEscalated(id, request string) {
	s.escMu.Lock()
	delete(s.escalated, session.AskCardID(id, request))
	s.escMu.Unlock()
}

// clearEscalatedSession forgets any escalated asks of session id (e.g. if its process ends).
func (s *Server) clearEscalatedSession(id string) {
	prefix := "ask:" + id + ":"
	s.escMu.Lock()
	for k := range s.escalated {
		if strings.HasPrefix(k, prefix) {
			delete(s.escalated, k)
		}
	}
	s.escMu.Unlock()
}

// escalateAsk marks open permission ask request of session id as escalated to people by agent c:
// leaves the ask open in Claude, updates channel ask cards, and triggers immediate desktop popup.
func (s *Server) escalateAsk(c caller, id, request, reason string) error {
	st, err := s.ss.State(id)
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(st.Asks, func(a api.Ask) bool { return a.RequestID == request })
	if idx < 0 {
		return fmt.Errorf("%w: the card is no longer open", session.ErrGone)
	}
	if st.Asks[idx].Kind != "permission" {
		return fmt.Errorf("%w: only permission asks may be escalated", session.ErrBadRequest)
	}
	reason = strings.TrimSpace(reason)
	if r := []rune(reason); len(r) > 300 {
		reason = string(r[:300]) + "…"
	}
	shown := c.session
	if s.ch != nil {
		if chs := s.askScopeChannels(id); len(chs) > 0 {
			shown = s.ch.ShownIn(chs[0], c.session)
		} else {
			shown = s.ch.Shown(c.session)
		}
	}
	esc := api.AskEscalated{
		By:     ident.AgentOf(s.self, c.session),
		Name:   "@" + shown,
		Reason: reason,
		At:     time.Now().UnixMilli(),
	}
	s.escMu.Lock()
	if s.escalated == nil {
		s.escalated = map[string]api.AskEscalated{}
	}
	s.escalated[session.AskCardID(id, request)] = esc
	s.escMu.Unlock()
	if prev := s.escAt.Load(); esc.At <= prev {
		s.escAt.Store(prev + 1)
	} else {
		s.escAt.Store(esc.At)
	}
	if s.sat != nil {
		s.sat.AskEscalated(id, request, c.session, reason)
	}
	if s.asks != nil {
		s.asks.poke()
	}
	return nil
}

// validateApprovers checks a proposed approvers list for agent member in channel ch: valid full
// IDs, no self, no agent:*, every agent entry present in ch, no guest login of this node, and no
// agent-to-agent approval cycle (A↔B or multi-hop).
func (s *Server) validateApprovers(ch, member string, list []string) error {
	clean, err := s.ch.CleanApprovers(list, member)
	if err != nil {
		return err
	}
	ms, err := s.ch.Named(ch)
	if err != nil {
		return nil
	}
	agentsByMember := map[string]channel.Member{}
	for _, m := range ms {
		if m.Agent() {
			agentsByMember[m.Member] = m
		}
	}
	for _, entry := range clean {
		if ident.IsAgent(entry) {
			if _, ok := agentsByMember[entry]; !ok {
				return fmt.Errorf("%w: %s is not an agent member of this channel", channel.ErrApprovers, entry)
			}
			continue
		}
		if node, login, ok := ident.Login(entry); ok && node == s.self && s.guestLogin(login) {
			return fmt.Errorf("%w: %s is a guest and cannot approve tools", channel.ErrApprovers, entry)
		}
	}
	return s.approverRing(ms, member, clean)
}

// approverRing refuses approvers for agent member that close any agent-to-agent approval cycle
// (A↔B or A→B→…→A).
func (s *Server) approverRing(ms []channel.Member, member string, approvers []string) error {
	type node struct {
		member, nick string
		approvers    []string
	}
	var nodes []node
	first := -1
	for _, m := range ms {
		if !m.Agent() {
			continue
		}
		n := node{member: m.Member, nick: m.Shown(), approvers: m.Approvers()}
		if m.Member == member {
			n.approvers, first = approvers, len(nodes)
		}
		nodes = append(nodes, n)
	}
	if first < 0 {
		return nil
	}
	seen := map[int]bool{}
	var path []int
	var walk func(i int) bool
	walk = func(i int) bool {
		path = append(path, i)
		seen[i] = true
		for j := range nodes {
			if i == j || !slices.Contains(nodes[i].approvers, nodes[j].member) {
				continue
			}
			if j == first || (!seen[j] && walk(j)) {
				return true
			}
		}
		path = path[:len(path)-1]
		return false
	}
	if !walk(first) {
		return nil
	}
	var names []string
	for _, k := range path {
		names = append(names, "@"+nodes[k].nick)
	}
	return fmt.Errorf("%w: approval loop: %s → %s", channel.ErrApprovers, strings.Join(names, " → "), names[0])
}

// approverWords formats an approvers list for a channel event line.
func (s *Server) approverWords(list []string) string {
	if len(list) == 0 {
		return "默认"
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		out = append(out, s.senderWords(e, true))
	}
	return strings.Join(out, "、")
}

// approvalSummary returns a single-line summary for an approval popup: escalation reason first,
// then ask description, then the primary tool target (command/path/url/query/question/plan),
// falling back to the tool name.
func approvalSummary(a api.Ask) string {
	if a.Escalated != nil {
		if s := oneLineSummary(a.Escalated.Reason); s != "" {
			return s
		}
	}
	if s := oneLineSummary(a.Description); s != "" {
		return s
	}
	if target := askInputSummary(a.Input); target != "" {
		if a.Tool != "" && !strings.EqualFold(a.Tool, target) {
			return oneLineSummary(a.Tool + ": " + target)
		}
		return target
	}
	return oneLineSummary(a.Tool)
}

func askInputSummary(in any) string {
	m, ok := in.(map[string]any)
	if !ok {
		return ""
	}
	for _, key := range []string{"command", "cmd", "file_path", "path", "pattern", "url", "query", "prompt", "plan"} {
		if v, ok := m[key].(string); ok {
			if s := oneLineSummary(v); s != "" {
				return s
			}
		}
	}
	if qs, ok := m["questions"].([]any); ok && len(qs) > 0 {
		if q0, ok := qs[0].(map[string]any); ok {
			if q, ok := q0["question"].(string); ok {
				if s := oneLineSummary(q); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func oneLineSummary(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		r := []rune(line)
		if len(r) > 120 {
			return string(r[:120]) + "…"
		}
		return line
	}
	return ""
}
