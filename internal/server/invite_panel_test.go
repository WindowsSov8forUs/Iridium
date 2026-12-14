package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// as runs handler h for caller c, as the routes would: c in the request's context.
func as(t *testing.T, c caller, h http.HandlerFunc, method, id string, body, out any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "http://ir/x", bytes.NewReader(b))
	r.SetPathValue("id", id)
	r = r.WithContext(context.WithValue(gate.NewContext(r.Context(), c.Identity), callerKey{}, c))
	w := httptest.NewRecorder()
	h(w, r)
	if out != nil {
		json.Unmarshal(w.Body.Bytes(), out)
	}
	return w.Code
}

// Who makes an invite: one that approves (a person at the host, a login of this node not a guest); not a
// guest. An agent's asks, and waits for one that approves to allow it.
func TestInvitesFromPanels(t *testing.T) {
	t.Parallel()
	l := start(t)
	owner := l.addPanel("owner")
	kept, err := l.s.gate().CreateWebLogin("kept")
	if err != nil {
		t.Fatal(err)
	}
	// Joined by an invite that says nothing of it: guest.
	l.s.joined(webapp.Joined{Endpoint: kept})
	who := func(id string) gate.Identity { return l.s.webWho(id, id) }
	full, narrow := caller{Identity: who(owner)}, caller{Identity: who(kept.ID)}
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	invited := func(name string) bool {
		t.Helper()
		var as api.Apps
		l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
		for _, i := range as.Invites {
			if i.Name == name {
				return true
			}
		}
		return false
	}

	if code := as(t, full, l.s.invite, "POST", "", api.NewInvite{Name: "own", Bash: true}, nil); code != 200 || !invited("own") {
		t.Fatalf("an invite from a login that approves: %d", code)
	}
	// A guest makes no slot.
	if code := as(t, narrow, l.s.invite, "POST", "", api.NewInvite{Name: "plain", Bash: true}, nil); code != 403 {
		t.Fatalf("an invite from a login that may not approve: %d", code)
	}

	// An agent's: a confirmation, no secret. The guest may not answer it; it stays waiting.
	var p api.Pending
	l.want(202, "agent", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Bash: true}, &p)
	if code := as(t, narrow, l.s.admin(l.s.answerNeed), "POST", p.Need.ID, api.NeedAnswer{Allow: true}, nil); code != 403 {
		t.Fatalf("a login that may not approve allowed: %d", code)
	}
	var st api.NeedState
	l.want(200, "agent", "GET", "/v1/internal/needs/"+p.Need.ID, nil, &st)
	if st.State != "pending" {
		t.Fatalf("after the refusal: %+v", st)
	}
	var ans api.NeedReply
	if code := as(t, full, l.s.admin(l.s.answerNeed), "POST", p.Need.ID, api.NeedAnswer{Allow: true}, &ans); code != 200 || ans.Invite == nil || !invited("pad") {
		t.Fatalf("a login allowing: %d %+v", code, ans)
	}
	l.want(200, "agent", "GET", "/v1/internal/needs/"+p.Need.ID, nil, &st)
	if st.State != "allowed" {
		t.Fatalf("the agent's view: %+v", st)
	}

	// A login that may not approve may not deny either (decision 15); one that may, does.
	l.want(202, "agent", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad3", Bash: true}, &p)
	if code := as(t, narrow, l.s.admin(l.s.answerNeed), "POST", p.Need.ID, api.NeedAnswer{Allow: false}, &ans); code != 403 {
		t.Fatalf("a login that may not approve denying: %d %+v", code, ans)
	}
	if code := as(t, full, l.s.admin(l.s.answerNeed), "POST", p.Need.ID, api.NeedAnswer{Allow: false}, &ans); code != 200 || ans.State != "denied" {
		t.Fatalf("a login denying: %d %+v", code, ans)
	}
	// The host's ir allows one.
	l.want(202, "agent", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad4", Bash: true}, &p)
	ans = api.NeedReply{}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true}, &ans)
	if ans.Invite == nil || !invited("pad4") {
		t.Fatalf("the host allowing: %+v", ans)
	}
}
