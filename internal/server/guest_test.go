package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// sat is a Satori method (or one of Iridium's own on /v1/) by caller k of accessWorld: the status
// and the answer into out.
func (w *accessWorld) sat(k byte, method string, body, out any) int {
	b, _ := json.Marshal(body)
	code, raw := w.do(k, "POST", "/v1/"+method, b, "")
	if out != nil {
		json.Unmarshal([]byte(raw), out)
	}
	return code
}

// get is GET path (/v1/…) by caller k: the status, the answer into out.
func (w *accessWorld) get(k byte, path string, out any) int {
	code, raw := w.do(k, "GET", path, nil, "")
	if out != nil {
		json.Unmarshal([]byte(raw), out)
	}
	return code
}

func (w *accessWorld) guestCaller() caller {
	return caller{Identity: gate.Identity{App: gate.WebApp, Login: w.guest, Name: "guest"}}
}

// One not a guest sets a login's 访客模式 and a guest's folder groups, each one there; of the
// channels given by themselves before, it keeps or takes off some, never gives one; the last
// login not a guest does not make itself guest; an agent running unattended in a channel it enters
// is warned of.
func TestGuestRoute(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	path := "/v1/internal/apps/ir_web/logins/" + w.guest + "/guest"
	g, err := l.s.st.CreateWorkspace("gb", l.work+"/gb")
	if err != nil {
		t.Fatal(err)
	}
	l.s.st.Assign(w.b, g, true)
	var st api.GuestState
	l.want(200, "socket", "PUT", path, api.SetGuest{Guest: true, Guilds: []int64{g, g}, Channels: []string{w.a, w.a}}, &st)
	if len(st.Channels) != 1 || len(st.Guilds) != 1 || len(st.Warn) != 2 || st.Warn[0].Mode != "auto" || st.Warn[0].Agent != api.AgentClaude || st.Warn[0].Channel != w.a || st.Warn[0].Nick != l.s.ch.Nick(w.helperA) || st.Warn[1].Channel != w.b {
		t.Fatalf("A by itself and B's group, their agents unattended (Claude's auto): %+v", st)
	}
	for _, bad := range [][]string{{w.helperA}, {"nosuch"}, {w.otherAgent}, {w.b}, {w.c}} {
		l.want(400, "socket", "PUT", path, api.SetGuest{Guest: true, Channels: bad}, nil)
	}
	l.want(400, "socket", "PUT", path, api.SetGuest{Guest: true, Guilds: []int64{g + 100}}, nil)
	l.want(400, "socket", "PUT", path, map[string]any{"guest": "admin"}, nil)
	// The list marks what may be given: A, not an agent's session, not two people's channel.
	var dm struct {
		Channel string `json:"channel"`
	}
	if code, raw := w.do('T', "POST", "/v1/internal/dm", []byte(`{"user":"local"}`), ""); code != 200 || json.Unmarshal([]byte(raw), &dm) != nil {
		t.Fatalf("dm: %d %s", code, raw)
	}
	l.want(400, "socket", "PUT", path, api.SetGuest{Guest: true, Channels: []string{dm.Channel}}, nil)
	row := map[string]api.Session{}
	for _, ss := range l.sessions("socket") {
		row[ss.ID] = ss
	}
	if !row[w.a].Grantable || row[w.a].DM || row[w.helperA].Grantable || !row[dm.Channel].DM || row[dm.Channel].Grantable {
		t.Errorf("the list's marks: A %+v, its agent %+v, two people's %+v", row[w.a].Grantable, row[w.helperA].Grantable, row[dm.Channel])
	}
	if got := w.l.s.loginAccessOf(w.guest); len(got.channels) != 1 || len(got.guilds) != 1 {
		t.Fatalf("a refused change changed it: %+v", got)
	}
	// Seen by who manages; not by the rest.
	var as api.Apps
	l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
	for _, lg := range as.Logins {
		if lg.ID == w.guest && (!lg.Guest || len(lg.Channels) != 1 || len(lg.Guilds) != 1 || lg.Guilds[0] != g) {
			t.Errorf("as listed: %+v", lg)
		}
	}
	as = api.Apps{}
	w.get('B', "/v1/internal/apps", &as)
	for _, lg := range as.Logins {
		if lg.Guest || lg.Channels != nil || lg.Guilds != nil {
			t.Errorf("a guest sees 访客模式: %+v", lg)
		}
	}
	// Not guests: its channels go.
	l.want(200, "socket", "PUT", path, api.SetGuest{Guest: false, Guilds: []int64{g}, Channels: []string{w.a}}, &st)
	if st.Guest || len(st.Channels) != 0 || len(st.Guilds) != 0 || !l.s.nonGuest(w.guestCaller()) {
		t.Fatalf("not a guest: %+v", st)
	}
	// Guest again: A by itself is not given again (it went as it was made not a guest).
	l.want(400, "socket", "PUT", path, api.SetGuest{Guest: true, Channels: []string{w.a}}, nil)
	l.want(200, "socket", "PUT", path, api.SetGuest{Guest: true, Guilds: []int64{g}}, nil)
	// The last login not a guest does not make itself guest; another may make it so.
	self := "/v1/internal/apps/ir_web/logins/" + w.kumo + "/guest"
	b, _ := json.Marshal(api.SetGuest{Guest: true})
	if code, raw := w.do('T', "PUT", "/v1"+strings.TrimPrefix(self, "/v1"), b, ""); code != 409 {
		t.Fatalf("the last login not a guest made itself guest: %d %s", code, raw)
	}
	second := l.addPanel("second")
	_ = second
	if code, raw := w.do('T', "PUT", self, b, ""); code != 200 {
		t.Fatalf("one of two those not guests made itself guest: %d %s", code, raw)
	}
}

// An invite says 访客模式 and folder groups of the login that takes it (a person's gives no
// channel by itself); an agent's invite is guest in the channel it was called in unless the person
// allowing it says otherwise.
func TestInviteAsGuest(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	g, err := l.s.st.CreateWorkspace("ga", l.work+"/ga")
	if err != nil {
		t.Fatal(err)
	}
	l.s.st.Assign(w.a, g, true)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true, Guilds: []int64{g}}, &inv)
	l.want(400, "socket", "POST", "/v1/internal/invites", api.NewInvite{Guest: true, Channels: []string{w.a}}, nil)
	l.want(400, "socket", "POST", "/v1/internal/invites", api.NewInvite{Guest: true, Guilds: []int64{g + 100}}, nil)
	var slot []byte
	for _, i := range l.s.web().Invites() {
		if i.Name == "pad" {
			slot = i.Perms
		}
	}
	info, err := l.s.gate().CreateWebLogin("pad")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: info, Perms: slot})
	if lt := l.s.loginAccessOf(info.ID); lt.nonGuest || len(lt.channels) != 0 || len(lt.guilds) != 1 || lt.guilds[0] != g || !l.s.entersHere(caller{Identity: gate.Identity{App: gate.WebApp, Login: info.ID}}, w.a) {
		t.Fatalf("the invite's 访客模式 and folder groups: %s %+v", slot, lt)
	}
	// An agent's (of a non-guest's turn: a guest's invites none), as it is called in A.
	if code := l.do("agent-in:"+w.helperA, "POST", "/v1/internal/invites", api.NewInvite{Name: "nope"}, nil); code != 403 {
		t.Fatalf("an agent of a guest's turn asks for an invite: %d", code)
	}
	l.s.noteOrigin(caller{Identity: gate.Identity{App: gate.WebApp, Login: w.kumo, Name: "kumo"}}, w.helperA, "")
	l.s.calls.add(w.helperA, called{Channel: w.a, Seq: 1})
	var p api.Pending
	l.want(202, "agent-in:"+w.helperA, "POST", "/v1/internal/invites", api.NewInvite{Name: "pal"}, &p)
	if len(p.Need.Channels) != 1 || p.Need.Channels[0] != w.a {
		t.Fatalf("the need's channels: %+v", p.Need)
	}
	var r api.NeedReply
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true}, &r)
	var got inviteSlot
	for _, i := range l.s.web().Invites() {
		if i.Name == "pal" {
			json.Unmarshal(i.Perms, &got)
		}
	}
	if !got.Guest || len(got.Channels) != 1 || got.Channels[0] != w.a {
		t.Fatalf("allowed as asked: %+v", got)
	}
	l.want(202, "agent-in:"+w.helperA, "POST", "/v1/internal/invites", api.NewInvite{Name: "pam"}, &p)
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true, Guest: new(bool)}, nil)
	for _, i := range l.s.web().Invites() {
		if i.Name == "pam" {
			got = inviteSlot{}
			json.Unmarshal(i.Perms, &got)
		}
	}
	if got.Guest {
		t.Fatalf("allowed as not a guest: %+v", got)
	}
}

// A person's invite, guest with folder groups, taken by its link: the new login a guest in
// exactly those groups from its first request; one not a guest, not.
func TestInviteGuestJoined(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	ga, err := l.s.st.CreateWorkspace("ga", l.work+"/ga")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.st.CreateWorkspace("gb", l.work+"/gb"); err != nil {
		t.Fatal(err)
	}
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true, Guilds: []int64{ga}}, &inv)
	pad := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	kumo := enter(l, inv.URL)
	var pm, km api.Me
	if pad.do("GET", "/v1/internal/me", nil, &pm); !pm.Guest {
		t.Fatalf("pad: %+v", pm)
	}
	if kumo.do("GET", "/v1/internal/me", nil, &km); km.Guest {
		t.Fatalf("kumo: %+v", km)
	}
	var apps api.Apps
	l.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
	seen := 0
	for _, lg := range apps.Logins {
		if lg.Name == "pad" || lg.Name == "kumo" {
			seen++
		}
		if lg.Name == "pad" && (!lg.Guest || !slices.Equal(lg.Guilds, []int64{ga}) || len(lg.Channels) != 0) {
			t.Fatalf("pad's 访客模式 and folder groups: %+v", lg)
		}
		if lg.Name == "kumo" && (lg.Guest || len(lg.Guilds) != 0) {
			t.Fatalf("kumo: %+v", lg)
		}
	}
	if seen != 2 {
		t.Fatalf("logins: %+v", apps.Logins)
	}
}

// An agent of a turn a guest started brings a new agent only into the channel it works for,
// one the login enters; never an existing one, never elsewhere, never a session of its own.
func TestGuestLaunch(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	in := "agent-in:" + w.helperA
	l.want(200, in, "POST", "/v1/internal/channels/"+w.a+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "pal"}, nil)
	l.want(403, in, "POST", "/v1/internal/channels/"+w.a+"/members", api.NewMember{Session: w.otherAgent}, nil)
	l.want(403, in, "POST", "/v1/internal/channels/"+w.a+"/members", api.NewMember{Agent: api.AgentClaude, Cwd: "/"}, nil)
	if code := l.do(in, "POST", "/v1/internal/channels/"+w.b+"/members", api.NewMember{Agent: api.AgentClaude}, nil); code == 200 {
		t.Fatal("into a channel the login does not enter")
	}
	// A session of its own (channel.create) it starts none, called there or not: a channel
	// apart is not the login's to make (kumo, 2026-12-04; put into the channel before).
	body := createBody(api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "hi"})
	if code := l.sat(in, "channel.create", body, nil); code != 403 {
		t.Fatalf("a session of its own, called nowhere: %d", code)
	}
	l.s.calls.add(w.helperA, called{Channel: w.a, Seq: 1})
	if code := l.sat(in, "channel.create", body, nil); code != 403 {
		t.Fatalf("a session of its own, called in A: %d", code)
	}
	// A person a guest makes none.
	if code := w.sat('B', "channel.create", createBody(api.NewSession{Agent: api.AgentClaude, Cwd: l.work}), nil); code != 403 {
		t.Fatalf("a guest makes a session: %d", code)
	}
}

// A guest answers the questions of a turn it started; not a tool approval, not a question
// of another's turn.
func TestGuestAnswers(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	nick := l.s.ch.Nick(w.helperA)
	ask := func(k byte, text string) api.Ask {
		t.Helper()
		if code := w.sat(k, "message.create", map[string]any{"channel_id": w.a, "content": "@" + nick + " " + text}, nil); code != 200 {
			t.Fatalf("said: %d", code)
		}
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if st, err := l.s.m.State(w.helperA); err == nil && len(st.Asks) > 0 {
				return st.Asks[0]
			}
		}
		t.Fatal("no ask")
		return api.Ask{}
	}
	button := func(k byte, a api.Ask, option string) int {
		return w.sat(k, "internal/button", map[string]any{"id": "ask:" + w.helperA + ":" + a.RequestID, "option": option}, nil)
	}
	// A tool approval of its own turn: not its.
	a := ask('B', "please ASK")
	if code := button('B', a, "allow"); code == 200 {
		t.Fatalf("a guest approves a tool: %d", code)
	}
	if err := l.s.mayAnswerAsGuest(w.guestCaller(), w.helperA, a.RequestID); err == nil {
		t.Fatal("may approve a tool")
	}
	if code := button('H', a, "allow"); code != 200 {
		t.Fatalf("the host approves it: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		// Its turn ended: the next words begin a turn of their own (told taken after its end).
		if st, err := l.s.m.State(w.helperA); err == nil && len(st.Asks) == 0 && st.Status == api.StatusIdle && len(st.Queue) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the approved ask still there")
		}
	}
	// A plan of its own turn: not its either (approving it lets the agent act); told in A, where
	// one not a guest answers it.
	p := ask('B', "please PLAN")
	if p.Kind != "plan" || guestAnswers(p.Kind) {
		t.Fatalf("a plan: %+v", p)
	}
	if code := button('B', p, "approve"); code == 200 {
		t.Fatalf("a guest approves a plan: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var raw string
		if w.l.sat("socket", "message.list", map[string]any{"channel_id": w.a}, &raw); strings.Contains(raw, "ask:"+w.helperA+":"+p.RequestID) {
			break
		}
		if time.Now().After(end) {
			st, _ := l.s.m.State(w.helperA)
			t.Fatalf("the plan not told in A (tellIn %v, working for %q, asks %+v)", l.s.tellIn(w.helperA, w.a), l.s.workingFor(w.helperA), st.Asks)
		}
	}
	if code := button('T', p, "approve"); code != 200 {
		t.Fatalf("one not a guest in A approves it: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		// Its turn ended: the next words begin a turn of their own (told taken after its end).
		if st, err := l.s.m.State(w.helperA); err == nil && len(st.Asks) == 0 && st.Status == api.StatusIdle && len(st.Queue) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the approved plan still there")
		}
	}
	// A question of its own turn: its.
	q := ask('B', "please QUESTION")
	if err := l.s.mayAnswerAsGuest(w.guestCaller(), w.helperA, q.RequestID); err != nil {
		t.Fatalf("its own turn's question: %v", err)
	}
	var ns api.Needs
	w.get('B', "/v1/internal/needs", &ns)
	if len(ns.Pending) != 1 || ns.Pending[0].Kind != api.NeedAsk {
		t.Fatalf("its needs: its own turn's question: %+v", ns.Pending)
	}
	// Another speaking to the agent meanwhile: the ask stays of the turn that raised it (kept as
	// the ask is told: waited for here).
	for end := time.Now().Add(5 * time.Second); l.s.st.Kept(askOriginKey(w.helperA, q.RequestID)) == ""; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the ask's origin not kept")
		}
	}
	l.s.noteOrigin(caller{Identity: localIdentity}, w.helperA, "")
	if err := l.s.mayAnswerAsGuest(w.guestCaller(), w.helperA, q.RequestID); err != nil {
		t.Fatalf("its question, after another spoke: %v", err)
	}
	for _, b := range []string{"#0.1", "#1.0", "#submit"} {
		if code := w.sat('H', "internal/button", map[string]any{"id": "ask:" + w.helperA + ":" + q.RequestID + b}, nil); code != 200 {
			t.Fatalf("the host answers it (%s): %d", b, code)
		}
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := l.s.m.State(w.helperA); err == nil && len(st.Asks) == 0 && st.Status == api.StatusIdle && len(st.Queue) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the answered question still there")
		}
	}
	// A question of another's turn (a non-guest's): not its.
	q = ask('T', "please QUESTION")
	if err := l.s.mayAnswerAsGuest(w.guestCaller(), w.helperA, q.RequestID); err == nil {
		t.Fatal("may answer another's turn's question")
	}
	ns = api.Needs{}
	w.get('B', "/v1/internal/needs", &ns)
	if len(ns.Pending) != 0 {
		t.Fatalf("another's turn's ask in its needs: %+v", ns.Pending)
	}
}

// What an agent in a channel with a guest asks or fails at elsewhere is not told there;
// what it was called there for is.
func TestTellIn(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	s := w.l.s
	if !s.restricted(w.a) || s.restricted(w.b) || s.restricted(w.c) {
		t.Fatal("restricted: A (a guest in it) alone")
	}
	if !s.tellIn(w.helperA, w.helperA) || !s.tellIn(w.helperB, w.b) {
		t.Fatal("its own channel, one with no a guest")
	}
	if s.tellIn(w.helperA, w.a) {
		t.Fatal("A, where it was not called")
	}
	s.calls.add(w.helperA, called{Channel: w.a, Seq: 1})
	if !s.tellIn(w.helperA, w.a) {
		t.Fatal("A, where it was called")
	}
}

// Whose turn it is, not in memory (as after a restart), its agent idle: what is kept is of a turn
// that ended meanwhile, not used (and let go of); none, in a channel a guest enters, a guest
// login with no channels, not the host; elsewhere as before.
func TestUnknownOriginFailsClosed(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	s := w.l.s
	if s.st.Kept(originKey(w.helperA)) == "" {
		t.Fatal("the guest's turn not kept")
	}
	s.turns.forget()
	o, ok := s.originOf(w.helperA)
	if !ok || o.Login != unknownOrigin || s.nonGuestID(o) {
		t.Fatalf("A's agent: %+v %v", o, ok)
	}
	if s.st.Kept(originKey(w.helperA)) != "" {
		t.Fatal("kept for a turn not going on")
	}
	if o, _ := s.originOf(w.helperC); !o.Host() {
		t.Fatalf("C's agent: %+v", o)
	}
	if code := w.l.do("agent-in:"+w.helperA, "GET", "/v1/internal/secrets", nil, nil); code != 403 {
		t.Fatalf("a credential's list by an agent of an unknown turn: %d", code)
	}
	if who, _ := s.Owner(w.helperA); who == unknownOrigin {
		t.Fatal("usage counted to no one")
	}
}

// 公网访问 through an agent's ir (docs/public.md): an agent of a non-guest's turn reads its state
// and does nothing else to it; of a guest's turn, not even that. Opening, closing and its
// steps are a non-guest's in person.
func TestPublicByAgents(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	in := "agent-in:" + w.helperA
	changes := []struct{ method, path string }{{"POST", "/v1/internal/public/flow"}, {"POST", "/v1/internal/public/flow/answer"}, {"POST", "/v1/internal/public/flow/retry"}, {"DELETE", "/v1/internal/public"}, {"PUT", "/v1/internal/public"}, {"POST", "/v1/internal/public/tunnel"}, {"POST", "/v1/internal/public/local"}}
	for _, who := range []string{w.guest, w.kumo} {
		l.s.noteOrigin(caller{Identity: gate.Identity{App: gate.WebApp, Login: who}}, w.helperA, "")
		nonGuest := who == w.kumo
		code := l.do(in, "GET", "/v1/internal/public", nil, nil)
		if nonGuest && code != 200 || !nonGuest && code != 403 {
			t.Errorf("its state read by the agent of %s's turn: %d", who, code)
		}
		for _, c := range changes {
			if code := l.do(in, c.method, c.path, map[string]any{}, nil); code != 403 {
				t.Errorf("%s %s by the agent of %s's turn: %d", c.method, c.path, who, code)
			}
		}
	}
}

// A turn of a guest uses a credential only as one not a guest allows it, each time.
func TestGuestSecrets(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	l.want(200, "socket", "PUT", "/v1/internal/secrets/TOKEN", api.SetSecret{Value: "v-123"}, nil)
	in := "agent-in:" + w.helperA
	use := api.UseSecrets{Names: []string{"TOKEN"}, Command: "x"}
	var p api.Pending
	l.want(202, in, "POST", "/v1/internal/secrets/use", use, &p)
	if !p.Need.Always {
		t.Fatalf("not every time: %+v", p.Need)
	}
	if code := w.sat('B', "internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true}, nil); code != 403 {
		t.Fatalf("the guest allows it: %d", code)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true, ForSession: true}, nil)
	once := use
	once.Confirm = p.Need.ID
	l.want(200, in, "POST", "/v1/internal/secrets/use", once, nil)
	l.want(202, in, "POST", "/v1/internal/secrets/use", use, nil) // no "this session"
	// One not a guest's turn: at once, as before.
	l.s.noteOrigin(caller{Identity: gate.Identity{App: gate.WebApp, Login: w.kumo}}, w.helperA, "")
	l.want(200, in, "POST", "/v1/internal/secrets/use", use, nil)
}

// A guest's unread and marks are of the channels it enters now (one it read or was named
// in before it lost it is not told); 全部已读 moves its place in those alone.
func TestGuestUnread(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	s := w.l.s
	for _, ch := range []string{w.a, w.b} {
		for _, words := range []string{"one", "two"} {
			if code := w.sat('H', "message.create", map[string]any{"channel_id": ch, "content": words}, nil); code != 200 {
				t.Fatalf("said: %d", code)
			}
		}
	}
	member := channel.PersonMember(gate.WebApp, w.guest)
	// What it had of B (as before it lost B): a place, a mark.
	if _, err := s.st.SetChannelRead(w.b, member, "guest", 1); err != nil {
		t.Fatal(err)
	}
	if err := s.st.AddChannelAt(w.b, member, 2, false); err != nil {
		t.Fatal(err)
	}
	if code := w.sat('B', "internal/channels/"+w.a+"/read", api.Read{Seq: 1}, nil); code != 200 {
		t.Fatalf("it reads A: %d", code)
	}
	var u api.ChannelUnreads
	if code, raw := w.do('B', "GET", "/v1/internal/unread", nil, ""); code != 200 || json.Unmarshal([]byte(raw), &u) != nil || len(u) != 1 || u[w.a].End == 0 {
		t.Fatalf("its unread: %d %s", code, raw)
	}
	if code, raw := w.do('B', "GET", "/v1/internal/ats", nil, ""); code != 200 || strings.Contains(raw, w.b) {
		t.Fatalf("its marks: %d %s", code, raw)
	}
	var done api.ReadsDone
	if code, raw := w.do('B', "POST", "/v1/internal/reads", nil, ""); code != 200 || json.Unmarshal([]byte(raw), &done) != nil || !slices.Equal(done.Channels, []string{w.a}) {
		t.Fatalf("all read: %d %s", code, raw)
	}
	reads, _ := s.st.ChannelReads(w.b)
	for _, r := range reads {
		if r.Reader == member && r.Seq != 1 {
			t.Fatalf("its place in B moved: %+v", r)
		}
	}
	if u := s.unreadOf(personOf(w.guestCaller())); len(u) != 1 || u[w.a].Read != u[w.a].End {
		t.Fatalf("its unread after: %+v", u)
	}
}

// What a guest is shown: its channel, the people who share it, its own GitHub, no folder
// group, no agent's session, nothing of B.
func TestGuestLists(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	other, err := l.s.gate().CreateWebLogin("stranger")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: other, Perms: []byte(`{"guest":true}`)}) // in none
	// A's people by name: not every login of ir_web.
	l.want(200, "socket", "PUT", "/v1/internal/channels/"+w.a+"/people", api.People{People: []string{"ir_web/" + w.kumo, "ir_web/" + w.guest, "local/local"}}, nil)
	var page satori.List[satori.Channel]
	w.sat('B', "channel.list", map[string]any{"_data": map[string]any{"all": true}}, &page)
	page.Data = slices.DeleteFunc(page.Data, func(c satori.Channel) bool { return c.Type != satori.ChannelText })
	if len(page.Data) != 1 || page.Data[0].ID != w.a {
		t.Fatalf("channel.list: %+v", page.Data)
	}
	var gs satori.List[satori.Guild]
	w.sat('B', "guild.list", nil, &gs)
	if len(gs.Data) != 1 || gs.Data[0].ID != satori.Loose {
		t.Fatalf("guild.list: %+v", gs.Data)
	}
	var ms satori.List[satori.GuildMember]
	w.sat('B', "guild.member.list", map[string]any{"_data": map[string]any{"channel_id": w.a}}, &ms)
	for _, m := range ms.Data {
		if m.User != nil && m.User.ID == other.ID {
			t.Errorf("a login sharing no channel listed: %+v", m)
		}
	}
	if code := w.sat('B', "user.get", map[string]any{"user_id": other.ID}, nil); code != 422 {
		t.Errorf("user.get of one sharing no channel: %d", code)
	}
	if code := w.sat('B', "user.get", map[string]any{"user_id": w.kumo}, nil); code != 200 {
		t.Errorf("user.get of one sharing A: %d", code)
	}
	if code := w.get('B', "/v1/internal/members/"+other.ID, nil); code != 422 {
		t.Errorf("the card of one sharing no channel: %d", code)
	}
	var as api.Apps
	w.get('B', "/v1/internal/apps", &as)
	for _, lg := range as.Logins {
		if lg.ID == other.ID {
			t.Errorf("GET apps lists one sharing no channel: %+v", lg)
		}
	}
	for _, a := range as.Apps {
		if a.ID == w.pc.App.ID || a.Computer != nil {
			t.Errorf("GET apps lists a computer: %+v", a)
		}
	}
	if code := w.get('B', "/v1/internal/sessions/"+w.helperA, nil); code != 422 {
		t.Errorf("A's agent's session: %d", code)
	}
	w.sat('H', "message.create", map[string]any{"channel_id": w.b, "content": "secret words"}, nil)
	var found []api.RecallHit
	w.sat('B', "internal/recall", map[string]any{"q": "secret words"}, &found)
	for _, h := range found {
		if h.Channel != w.a {
			t.Errorf("recall out of A: %+v", h)
		}
	}
	// A file link given elsewhere is not had through A; one A's agent gave is.
	f := filepath.Join(l.work, "note.txt")
	if err := os.WriteFile(f, []byte("note"), 0o600); err != nil {
		t.Fatal(err)
	}
	var elsewhere, here api.FileLink
	l.want(200, "socket", "POST", "/v1/internal/links", map[string]string{"path": f}, &elsewhere)
	l.want(200, "agent-in:"+w.helperA, "POST", "/v1/internal/links", map[string]string{"path": f}, &here)
	byLink := func(k byte, link api.FileLink) int {
		return w.get(k, "/v1/internal/sessions/"+w.a+"/files/"+strings.TrimPrefix(link.Link, "ir:")+"/info", nil)
	}
	if byLink('B', elsewhere) == 200 || byLink('T', elsewhere) != 200 {
		t.Error("a link given elsewhere: to the non-guest alone")
	}
	if here.Link == elsewhere.Link {
		t.Fatal("one link for both")
	}
	if code := byLink('B', here); code != 200 {
		t.Errorf("a link A's agent gave: %d", code)
	}
	// A prefix of an id it does not see is no prefix to it.
	if id, err := l.s.sessionArg(context.Background(), w.guestCaller(), w.b[:8]); err != nil || id != w.b[:8] {
		t.Errorf("B's prefix resolved for the guest: %q %v", id, err)
	}
}

// The states and drafts a guest is carried are A's alone: the list, a session's, its
// reads, who is looking; no one else's needs, no draft of an agent at work; it is not counted looking at B.
func TestGuestStream(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	s := w.l.s
	c := w.guestCaller()
	keys := []string{"list", "session:" + w.a, "session:" + w.b, "session:" + w.helperA, "context:" + w.helperA, "reads:" + w.b, "viewers:" + w.b, "needs", "faces", "ats", "unread", "public", "session:nosuch"}
	// Its place in A and in B (as before it lost B), and the non-guest's in B.
	for _, ch := range []string{w.a, w.b} {
		if code := w.sat('H', "message.create", map[string]any{"channel_id": ch, "content": "one"}, nil); code != 200 {
			t.Fatalf("said: %d", code)
		}
		s.st.SetChannelRead(ch, channel.PersonMember(gate.WebApp, w.guest), "guest", 1)
	}
	s.st.SetChannelRead(w.b, channel.PersonMember(gate.WebApp, w.kumo), "kumo", 1)
	s.unreadChanged()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	got := map[string]string{}
	drafts := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.watchStates(ctx, c, keys, func(kind string, data []byte) error {
			if kind == "draft" {
				drafts++
				return nil
			}
			var st api.StateEvent
			json.Unmarshal(data, &st)
			v, _ := json.Marshal(st.Value)
			if st.Ignored != "" {
				v = []byte("ignored:" + st.Ignored)
			}
			got[st.Key] = string(v)
			return nil
		})
	}()
	time.Sleep(300 * time.Millisecond)
	s.hub.Draft(w.helperA, 1, 1, "working for B")
	s.viewers.mu.Lock()
	_, looking := s.viewers.of[w.b]
	s.viewers.mu.Unlock()
	<-done
	if looking {
		t.Error("counted looking at B")
	}
	if drafts != 0 {
		t.Errorf("%d drafts of an agent's work", drafts)
	}
	var l []api.Session
	json.Unmarshal([]byte(got["list"]), &l)
	if len(l) != 1 || l[0].ID != w.a {
		t.Errorf("list: %s", got["list"])
	}
	for _, k := range []string{"session:" + w.b, "session:" + w.helperA, "context:" + w.helperA, "reads:" + w.b, "session:nosuch"} {
		if got[k] != "null" {
			t.Errorf("%s: %s", k, got[k])
		}
	}
	if got["session:"+w.a] == "null" || got["session:"+w.a] == "" {
		t.Errorf("its channel's state: %q", got["session:"+w.a])
	}
	if got["needs"] != `{"pending":[]}` {
		t.Errorf("needs, none of its own: %s", got["needs"])
	}
	var u api.ChannelUnreads
	if json.Unmarshal([]byte(got["unread"]), &u); len(u) != 1 || u[w.a].End == 0 {
		t.Errorf("unread, A's alone: %s", got["unread"])
	}
	if got["public"] != "ignored:forbidden" {
		t.Errorf("public, a non-guest's: %q", got["public"])
	}
	_ = session.ErrNotFound
}

// The events a guest is sent are of A alone: what is said in B never comes; an ask its
// agent makes for B's work is not told in A.
func TestGuestEvents(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	ws := l.satoriDial(http.Header{"Authorization": {"Bearer " + w.webTok}, HeaderLogin: {w.guest}, satori.HeaderPlatform: {gate.WebApp}})
	ws.send(satori.OpIdentify, satori.Identify{})
	var ready satori.Ready
	if op, err := ws.read(&ready); op != satori.OpReady || err != nil {
		t.Fatalf("READY: %d %v", op, err)
	}
	// An agent of A and of B both at work for B, asking there: told in B, not in A.
	nickB := l.s.ch.Nick(w.helperB)
	l.want(200, "socket", "POST", "/v1/internal/channels/"+w.b+"/members", api.NewMember{Session: w.helperA}, nil)
	w.sat('H', "message.create", map[string]any{"channel_id": w.b, "content": "secret for B"}, nil)
	w.sat('H', "message.create", map[string]any{"channel_id": w.b, "content": "@" + l.s.ch.Nick(w.helperA) + " please ASK"}, nil)
	_ = nickB
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := l.s.m.State(w.helperA); err == nil && len(st.Asks) > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no ask")
		}
	}
	w.sat('H', "message.create", map[string]any{"channel_id": w.a, "content": "for A"}, nil)
	for {
		ev := ws.event(func(satori.Event) bool { return true })
		if ev.Channel != nil && ev.Channel.ID != w.a {
			t.Fatalf("an event of another channel: %+v", ev)
		}
		if ev.Message != nil && strings.Contains(ev.Message.Content, "secret") || ev.Message != nil && strings.Contains(ev.Message.Content, "ls") {
			t.Fatalf("B's words or ask in A: %+v", ev.Message)
		}
		if ev.Message != nil && strings.Contains(ev.Message.Content, "for A") {
			break
		}
	}
	var log satori.BidiList[satori.Message]
	w.sat('B', "message.list", map[string]any{"channel_id": w.a}, &log)
	for _, m := range log.Data {
		if strings.Contains(m.Content, "ls") || strings.Contains(m.Content, "secret") {
			t.Errorf("A's log tells of B's work: %+v", m)
		}
	}
}

// A guest is carried the drafts of what is said in a channel it enters, as it is written:
// an agent's turn called in A, by itself or by one not a guest; not of the same agent's turn called
// in B, nor of one in the channel made for the agent by speaking to its session, nor a call's
// input being written.
func TestGuestDrafts(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	s := l.s
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var text strings.Builder
	tools := 0
	// Drafts go to who watches the agent's session (its state null to it, its drafts not).
	go s.watchStates(ctx, w.guestCaller(), []string{"list", "session:" + w.helperA}, func(kind string, data []byte) error {
		if kind != "draft" {
			return nil
		}
		var d api.DraftEvent
		json.Unmarshal(data, &d)
		mu.Lock()
		defer mu.Unlock()
		if d.Tool != nil {
			tools++
		}
		if d.Session == w.helperA {
			text.WriteString(d.Text)
		}
		return nil
	})
	got := func() string {
		mu.Lock()
		defer mu.Unlock()
		return text.String()
	}
	nick := "@" + l.s.ch.Nick(w.helperA)
	saidIn := func(k byte, ch, words string) {
		t.Helper()
		if code := w.sat(k, "message.create", map[string]any{"channel_id": ch, "content": nick + " " + words}, nil); code != 200 {
			t.Fatalf("said in %s: %d", ch, code)
		}
	}
	idle := func() {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if st, err := s.m.State(w.helperA); err == nil && st.Status == api.StatusIdle && len(st.Queue) == 0 {
				return
			}
			if time.Now().After(end) {
				t.Fatal("not idle")
			}
		}
	}
	drafted := func(words string) bool {
		l.waitSaid("socket", w.a, words, "ok:") // said whole by now: its drafts came before
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if strings.Contains(got(), words) {
				return true
			}
		}
		return false
	}
	time.Sleep(200 * time.Millisecond) // the stream subscribed
	saidIn('B', w.a, "alpha")
	if !drafted("alpha") {
		t.Fatalf("its own call in A not drafted: %q", got())
	}
	idle()
	saidIn('T', w.a, "bravo")
	if !drafted("bravo") {
		t.Fatalf("a non-guest's call in A not drafted: %q", got())
	}
	idle()
	// The same agent called in B, then spoken to by its session (said in a channel made for it,
	// which the guest does not enter): nothing of either.
	l.want(200, "socket", "POST", "/v1/internal/channels/"+w.b+"/members", api.NewMember{Session: w.helperA}, nil)
	saidIn('T', w.b, "charlie")
	l.waitSaid("socket", w.b, "charlie", "ok:")
	idle()
	var told []struct {
		Data api.SendReply `json:"_data"`
	}
	if code := w.sat('H', "message.create", map[string]any{"channel_id": w.helperA, "content": "delta"}, &told); code != 200 || len(told) == 0 {
		t.Fatalf("said to it: %d %+v", code, told)
	}
	own := told[len(told)-1].Data.Session
	if own == "" || own == w.helperA || own == w.a || own == w.b {
		t.Fatalf("said to it: the channel made for it is %q", own)
	}
	// Its answer begins with the number its words have there ("ok: #1 …").
	l.waitSaid("socket", own, "ok: #", "delta")
	idle()
	if strings.Contains(got(), "charlie") || strings.Contains(got(), "delta") {
		t.Fatalf("drafts of a turn not told in A: %q", got())
	}
	if mu.Lock(); tools != 0 {
		t.Errorf("%d drafts of a call's input", tools)
	}
	mu.Unlock()
	// As the agent writes for an input from A: its words drafted, a call's input not; for one
	// from B, nothing; after its turn's end (a turn it begins itself), nothing.
	inputOf := func(ch string) string {
		rows, _ := s.st.Injections(w.helperA, 0)
		for _, in := range rows {
			if in.Channel == ch {
				return in.Input
			}
		}
		t.Fatalf("no input from %s", ch)
		return ""
	}
	f := s.draftsFor(w.guestCaller())
	s.handed.notice(session.Notice{Session: w.helperA, Kind: session.NoticeTaken, Text: inputOf(w.a)})
	if !f(api.DraftEvent{Session: w.helperA, Proc: 9, N: 1, Text: "x"}) || f(api.DraftEvent{Session: w.helperA, Proc: 9, N: 2, Tool: &api.DraftTool{ID: "t", Name: "Bash"}}) {
		t.Error("for A: the words, not a call's input")
	}
	s.handed.notice(session.Notice{Session: w.helperA, Kind: session.NoticeTaken, Text: inputOf(w.b)})
	if f(api.DraftEvent{Session: w.helperA, Proc: 9, N: 3, Text: "x"}) {
		t.Error("for B")
	}
	s.handed.notice(session.Notice{Session: w.helperA, Kind: session.NoticeTurnEnd})
	if f(api.DraftEvent{Session: w.helperA, Proc: 9, N: 4, Text: "x"}) {
		t.Error("its turn over")
	}
}

// A guest's stream carries "needs", as GET needs gives them to it: the questions of turns
// it started, nothing else (no pairing, no one else's ask).
func TestGuestNeedsStream(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	ws := l.satoriDial(http.Header{"Authorization": {"Bearer " + w.webTok}, HeaderLogin: {w.guest}, satori.HeaderPlatform: {gate.WebApp}})
	ws.send(satori.OpIdentify, satori.Identify{})
	if op, err := ws.read(nil); op != satori.OpReady || err != nil {
		t.Fatalf("READY: %d %v", op, err)
	}
	ws.send(satori.OpWatch, map[string]any{"keys": []string{"needs"}})
	// Others' needs: a pairing, the host's question to C's agent.
	if code, _ := w.do('H', "POST", "/v1/internal/pair", []byte(`{"name":"newbot"}`), ""); code != 200 {
		t.Fatalf("pair: %d", code)
	}
	w.sat('H', "message.create", map[string]any{"channel_id": w.c, "content": "@" + l.s.ch.Nick(w.helperC) + " please QUESTION"}, nil)
	// Its own.
	w.sat('B', "message.create", map[string]any{"channel_id": w.a, "content": "@" + l.s.ch.Nick(w.helperA) + " please QUESTION"}, nil)
	for {
		var body satori.State
		op, err := ws.read(&body)
		if err != nil {
			t.Fatalf("no needs with its question: %v", err)
		}
		var st api.StateEvent
		json.Unmarshal(body.Data, &st)
		if op != satori.OpState || body.Type != "state" || st.Key != "needs" {
			continue
		}
		if st.Ignored != "" {
			t.Fatalf("needs %s", st.Ignored)
		}
		b, _ := json.Marshal(st.Value)
		var ns api.Needs
		json.Unmarshal(b, &ns)
		for _, n := range ns.Pending {
			if n.Kind != api.NeedAsk || n.Session != w.helperA || n.Card == nil || n.Card.Kind != "question" {
				t.Fatalf("a need not its own: %+v", n)
			}
		}
		if len(ns.Pending) == 1 {
			break
		}
	}
}

// The public list gives a login its own passkeys' count (no one else's).
func TestOwnPasskeysListed(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	pk := []webapp.Passkey{{Credential: webauthn.Credential{ID: []byte("k1")}}, {Credential: webauthn.Credential{ID: []byte("k2")}}}
	if err := l.s.st.Web().Apply(webapp.Change{Creds: []webapp.Cred{{Login: w.guest, Passkeys: pk}, {Login: w.kumo, Passkeys: pk[:1]}}}); err != nil {
		t.Fatal(err)
	}
	if err := l.s.SetPublicOrigin("https://ir.example.com"); err != nil { // ir_web again, from the store
		t.Fatal(err)
	}
	var as api.Apps
	w.get('B', "/v1/internal/apps", &as)
	for _, lg := range as.Logins {
		switch {
		case lg.ID == w.guest && lg.Passkeys != 2:
			t.Errorf("its own: %+v", lg)
		case lg.ID == w.kumo && lg.Passkeys != 0:
			t.Errorf("another's: %+v", lg)
		}
	}
}

// People and entry agree: one not a guest naming a guest among a channel's people gives it
// the channel, taking the name out takes it away (only its own name counts); the guest route
// giving a channel names it there where it is not taken in already, taking one away takes its
// name out (a channel left with no one keeps the host, not everyone).
func TestPeopleAndEntry(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	d := l.create(200, "socket", api.NewSession{Cwd: l.work})
	people := func(ch string, p ...string) {
		t.Helper()
		l.want(200, "socket", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: p}, nil)
	}
	enters := func(ch string) bool { return slices.Contains(l.s.loginAccessOf(w.guest).channels, ch) }
	guest, kumo := "ir_web/"+w.guest, "ir_web/"+w.kumo
	// People → entry.
	people(d, kumo, "local/local")
	people(d, kumo, "ir_web/*", "local/local")
	if enters(d) {
		t.Fatal("all of ir_web named: an entry")
	}
	people(d, kumo, guest, "local/local")
	if !enters(d) {
		t.Fatal("named by one not a guest: no entry")
	}
	if code := w.get('B', "/v1/internal/sessions/"+d, nil); code != 200 {
		t.Fatalf("its new channel: %d", code)
	}
	people(d, kumo, "local/local")
	if enters(d) {
		t.Fatal("its name taken out: still an entry")
	}
	people(d, kumo, w.kumo+"/x", "local/local") // no login of ir_web's own name: nothing
	// A login not a guest named: no entry.
	people(d, kumo, guest, "local/local")
	l.want(200, "socket", "PUT", "/v1/internal/apps/ir_web/logins/"+w.guest+"/guest", api.SetGuest{Guest: false}, nil)
	if len(l.s.loginAccessOf(w.guest).channels) != 0 || !slices.Contains(l.s.ch.People(d), guest) {
		t.Fatal("made not a guest: no entries, its name where it was")
	}
	// Entry → people.
	people(d, kumo, "local/local")
	// Given A and D by themselves (an agent's invite, or before folder groups: joined).
	if _, err := l.s.setGuest(w.guest, true, nil, []string{w.a, d}, true); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(l.s.ch.People(d), guest) {
		t.Fatalf("given D: not named there: %v", l.s.ch.People(d))
	}
	if slices.Contains(l.s.ch.People(w.a), guest) {
		t.Fatalf("given A, which takes all of ir_web in: named all the same: %v", l.s.ch.People(w.a))
	}
	l.want(200, "socket", "PUT", "/v1/internal/apps/ir_web/logins/"+w.guest+"/guest", api.SetGuest{Guest: true, Channels: []string{w.a}}, nil)
	if slices.Contains(l.s.ch.People(d), guest) || !slices.Contains(l.s.ch.People(d), kumo) {
		t.Fatalf("D taken away: %v", l.s.ch.People(d))
	}
	// The only one named, taken away: the host stays, not everyone.
	people(d, guest)
	l.want(200, "socket", "PUT", "/v1/internal/apps/ir_web/logins/"+w.guest+"/guest", api.SetGuest{Guest: true, Channels: []string{w.a}}, nil)
	if got := l.s.ch.People(d); slices.Contains(got, "*") || len(got) == 0 {
		t.Fatalf("left with: %v", got)
	}
}

// A login's 访客模式 changed while its page is open (kumo, 2026-12-02: made guest, not a guest again
// 16 s later, its page drew what a guest sees till reloaded): its stream goes on, each state
// sent again as 访客模式 now lets it see. The hub sends a state only as it changes, and the
// list itself did not, so the list filtered for what it was before stayed.
func TestGuestChangeOpenStream(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	s := w.l.s
	c := w.guestCaller()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	got := map[string]string{}
	go s.watchStates(ctx, c, []string{"list", "public"}, func(kind string, data []byte) error {
		var st api.StateEvent
		json.Unmarshal(data, &st)
		v, _ := json.Marshal(st.Value)
		if st.Ignored != "" {
			v = []byte("ignored:" + st.Ignored)
		}
		mu.Lock()
		got[st.Key] = string(v)
		mu.Unlock()
		return nil
	})
	seen := func(what string, ok func(list []api.Session, public string) bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			mu.Lock()
			var l []api.Session
			json.Unmarshal([]byte(got["list"]), &l)
			public := got["public"]
			mu.Unlock()
			if ok(l, public) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: list %d rows, public %q", what, len(l), public)
			}
		}
	}
	has := func(l []api.Session, id string) bool {
		return slices.ContainsFunc(l, func(x api.Session) bool { return x.ID == id })
	}
	seen("guest", func(l []api.Session, p string) bool { return len(l) == 1 && has(l, w.a) && p == "ignored:forbidden" })
	if _, err := s.setGuest(w.guest, false, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	seen("made not a guest", func(l []api.Session, p string) bool {
		return has(l, w.b) && has(l, w.helperB) && !strings.HasPrefix(p, "ignored")
	})
	if _, err := s.setGuest(w.guest, true, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	seen("guest again, no channels", func(l []api.Session, p string) bool { return len(l) == 0 && p == "ignored:forbidden" })
	if _, err := s.setGuest(w.guest, true, nil, []string{w.a}, true); err != nil {
		t.Fatal(err)
	}
	seen("given A", func(l []api.Session, p string) bool { return len(l) == 1 && has(l, w.a) })
}

// A guest given a folder group (kumo, 2026-12-02) enters each channel of its own in it,
// one made there later too, and speaks there whoever the channel's people name; not one moved
// out, nor an agent's own session in it; it sees that group and no other. The group gone, the
// grant goes with it.
func TestFolderGrants(t *testing.T) {
	t.Parallel()
	w := newAccessWorldAs(t, true)
	l := w.l
	s := l.s
	c := w.guestCaller()
	e := l.create(200, "socket", api.NewSession{Cwd: l.work})
	sees := func(id string) bool { return w.get('B', "/v1/internal/sessions/"+id, nil) == 200 }
	listed := func(id string) bool {
		ls, _ := s.m.List(context.Background())
		return slices.ContainsFunc(s.filterSessions(c, ls), func(x api.Session) bool { return x.ID == id })
	}
	if sees(e) || listed(e) || s.guestIn(e) {
		t.Fatal("E, in no group of its: seen")
	}
	// Made in A's group later (put there): seen, listed, spoken in though its people name only kumo.
	s.st.Assign(e, w.groupA, true)
	if !sees(e) || !listed(e) || !s.guestIn(e) {
		t.Fatal("E, put in A's group: not seen")
	}
	l.want(200, "socket", "PUT", "/v1/internal/channels/"+e+"/people", api.People{People: []string{"ir_web/" + w.kumo, "local/local"}}, nil)
	if code := w.sat('B', "message.create", map[string]any{"channel_id": e, "content": "hi"}, nil); code != 200 {
		t.Fatalf("spoken in E: %d", code)
	}
	if s.inChannel(c, e) != nil || slices.Contains(s.ch.People(e), "ir_web/"+w.guest) {
		t.Fatal("one of E's people by its group, worked out: not, or written in")
	}
	// An agent's own session in the group: not.
	if sees(w.helperA) || listed(w.helperA) {
		t.Fatal("A's agent's own session, in the group: seen")
	}
	// Moved out: gone; back: there.
	s.st.Assign(e, w.groupB, true)
	if sees(e) || listed(e) {
		t.Fatal("E, moved to B's group: still seen")
	}
	if code := w.sat('B', "message.create", map[string]any{"channel_id": e, "content": "hi"}, nil); code == 200 {
		t.Fatal("spoken in E out of its group")
	}
	s.st.Assign(e, w.groupA, true)
	if !sees(e) {
		t.Fatal("E, moved back: not seen")
	}
	// Its group, no other (the stream's "guilds", Satori's guild.list: guildSeen).
	if !s.guildSeen(c, api.Workspace{ID: w.groupA}) || s.guildSeen(c, api.Workspace{ID: w.groupB}) {
		t.Fatal("its folder groups: not A's alone")
	}
	// Its stream as its sidebar draws it (kumo, 2026-12-03): A's group in "guilds", E's row in
	// "list" in that group.
	filter := s.stateFilter(c)
	all, _ := json.Marshal(api.Guilds{Guilds: []api.Workspace{{ID: w.groupA}, {ID: w.groupB}}, Folders: []api.FolderMark{{Path: l.work, Pinned: true}}})
	var g api.Guilds
	if err := json.Unmarshal(filter("guilds", all), &g); err != nil || len(g.Guilds) != 1 || g.Guilds[0].ID != w.groupA || len(g.Folders) != 0 {
		t.Fatalf("its stream's guilds: %+v (%v)", g, err)
	}
	ls, _ := s.m.List(context.Background())
	raw, _ := json.Marshal(ls)
	var rows []api.Session
	json.Unmarshal(filter("list", raw), &rows)
	if i := slices.IndexFunc(rows, func(x api.Session) bool { return x.ID == e }); i < 0 || rows[i].Workspace != w.groupA {
		t.Fatalf("its stream's list: E not in A's group: %+v", rows)
	}
	// The group gone: the grant with it.
	if err := s.st.DeleteWorkspace(w.groupA); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.st.LoginGuilds(w.guest); len(g) != 0 {
		t.Fatalf("a group gone, still given: %v", g)
	}
}
