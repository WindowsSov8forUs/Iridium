package server

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A 200 alone cannot tell whether the wrong person's sessions, usage or approvals leaked.
func TestAccessRoles(t *testing.T) {
	w := newAccessWorldAs(t, true)
	w.roles()
	s := w.l.s
	id := func(k byte) string { return s.personID(w.login(k)) }
	for _, k := range []byte("DS") {
		if err := s.st.AddUsage(store.Usage{At: time.Now().UnixMilli(), Terminal: id(k), Agent: "claude", Model: "roles", Input: 12}); err != nil {
			t.Fatal(err)
		}
	}
	mine, err := s.m.Create(t.Context(), api.NewSession{Cwd: w.l.work}, id('D'))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.SetOpener(mine, id('D')); err != nil {
		t.Fatal(err)
	}
	get := func(k byte, path string, out any) {
		t.Helper()
		code, raw := w.do(k, "GET", "/v1/internal/"+path, nil, "")
		if code != 200 {
			t.Fatalf("%c GET %s: %d", k, path, code)
		}
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []byte("DS") {
		var usage api.Usage
		get(k, "usage", &usage)
		for _, who := range []byte("DS") {
			seen := slices.ContainsFunc(usage.Rows, func(u api.UsageRow) bool { return u.Terminal == id(who) })
			if seen != (k == 'S' || k == who) {
				t.Errorf("usage by %c: %c visible=%v", k, who, seen)
			}
		}
		var agents []api.ManagedAgent
		get(k, "agents/managed", &agents)
		if !slices.ContainsFunc(agents, func(a api.ManagedAgent) bool { return a.ID == mine }) || slices.ContainsFunc(agents, func(a api.ManagedAgent) bool { return a.ID == w.helperB }) != (k == 'S') {
			t.Errorf("managed scope by %c", k)
		}
	}
	on := true
	archive, err := json.Marshal(api.ArchiveAgents{Archived: &on, Sessions: []string{w.helperB}})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []byte("DS") {
		code, _ := w.do(k, "POST", "/v1/internal/agents/archive", archive, "")
		if k == 'D' && code != 403 || k == 'S' && code != 200 {
			t.Errorf("archive another's agent by %c: %d", k, code)
		}
	}
	for _, tc := range []struct {
		kind    api.NeedKind
		yes, no byte
	}{
		{api.NeedInvite, 'D', 'S'}, {api.NeedAppJoin, 'D', 'S'}, {api.NeedLoginJoin, 'D', 'S'},
		{api.NeedSecretSet, 'S', 'D'}, {api.NeedSecretUse, 'S', 'D'}, {api.NeedAppMake, 'S', 'D'}, {api.NeedAppToken, 'S', 'D'}, {api.NeedComputerJoin, 'S', 'D'}, {api.NeedComputerLeave, 'S', 'D'},
	} {
		req := api.Need{Kind: tc.kind, Name: "test", Asker: "tester"}
		if tc.kind == api.NeedLoginJoin {
			req.App = &w.bot.App
			req.Login = "pending"
		}
		n := s.asks.addNeed(req)
		path := "/v1/internal/needs/" + n.ID
		frame, err := json.Marshal(api.Needs{Pending: []api.Need{n}})
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []byte{tc.no, tc.yes} {
			allowed := k == tc.yes
			c := caller{Identity: s.webWho(w.login(k), "")}
			if !s.watchesNeeds(c) {
				t.Errorf("WATCH needs blocked for %c", k)
			}
			var web, ws api.Needs
			get(k, "needs", &web)
			if err := json.Unmarshal(s.streamFilter(c)("needs", frame), &ws); err != nil {
				t.Fatal(err)
			}
			for _, l := range []api.Needs{web, ws} {
				if slices.ContainsFunc(l.Pending, func(v api.Need) bool { return v.ID == n.ID }) != allowed {
					t.Errorf("%s visibility by %c", tc.kind, k)
				}
			}
			for _, method := range []string{"GET", "POST"} {
				code, _ := w.do(k, method, path, []byte(`{"allow":false}`), "")
				if allowed && code != 200 || !allowed && code != 403 {
					t.Errorf("%s %s by %c: %d", method, tc.kind, k, code)
				}
			}
		}
		if code, _ := w.do(tc.no, "GET", path, nil, ""); code != 403 {
			t.Errorf("answered %s leaked: %d", tc.kind, code)
		}
	}
}
