package server

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A 200 alone cannot tell whether the wrong person's sessions, usage or approvals leaked.
func TestAccessRoles(t *testing.T) {
	w := newAccessWorldAs(t, true)
	w.roles()
	s := w.l.s
	id := func(k byte) string { return s.personID(w.login(k)) }
	if err := s.st.PutSecret(store.Secret{Name: "ROLES"}, "roles-fixture-value"); err != nil {
		t.Fatal(err)
	}
	if err := s.st.ChangeAccess(store.SecretMachine("ROLES"), s.self+"/*", "", &store.Access{Bash: true}); err != nil {
		t.Fatal(err)
	}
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
			// Admin[Bash] is merged into Admin, so D and S both see all host usage and managed agents.
			if !seen {
				t.Errorf("usage by %c: %c visible=%v", k, who, seen)
			}
		}
		var agents []api.ManagedAgent
		get(k, "agents/managed", &agents)
		if !slices.ContainsFunc(agents, func(a api.ManagedAgent) bool { return a.ID == mine }) || !slices.ContainsFunc(agents, func(a api.ManagedAgent) bool { return a.ID == w.helperB }) {
			t.Errorf("managed scope by %c", k)
		}
	}
	on := true
	archive, err := json.Marshal(api.ArchiveAgents{Archived: &on, Sessions: []string{w.helperB}})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []byte("DSG") {
		code, _ := w.do(k, "POST", "/v1/internal/agents/archive", archive, "")
		if k == 'G' && code != 403 || k != 'G' && code != 200 {
			t.Errorf("archive another's agent by %c: %d", k, code)
		}
	}
	for _, tc := range []struct {
		kind    api.NeedKind
		yes, no []byte
	}{
		{api.NeedInvite, []byte{'D', 'S'}, []byte{'G'}}, {api.NeedAppJoin, []byte{'D', 'S'}, []byte{'G'}}, {api.NeedLoginJoin, []byte{'D', 'S'}, []byte{'G'}},
		{api.NeedSecretSet, []byte{'D', 'S'}, []byte{'G'}}, {api.NeedSecretUse, []byte{'D', 'S'}, []byte{'G'}}, {api.NeedAppMake, []byte{'D', 'S'}, []byte{'G'}}, {api.NeedAppToken, []byte{'D', 'S'}, []byte{'G'}}, {api.NeedComputerJoin, []byte{'D', 'S'}, []byte{'G'}}, {api.NeedComputerLeave, []byte{'D', 'S'}, []byte{'G'}},
	} {
		req := api.Need{Kind: tc.kind, Name: "test", Asker: "tester"}
		if tc.kind == api.NeedSecretUse {
			// One every login with host bash uses, in the host's turn.
			req.Secrets, req.Origin = []string{"ROLES"}, gate.HostID
		}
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
		for _, k := range append(slices.Clone(tc.no), tc.yes...) {
			allowed := slices.Contains(tc.yes, k)
			c := caller{Identity: s.webWho(w.login(k), "")}
			if allowed && !s.watchesNeeds(c) {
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
			code, _ := w.do(k, "GET", path, nil, "")
			if allowed && code != 200 || !allowed && code != 403 {
				t.Errorf("GET %s by %c: %d", tc.kind, k, code)
			}
		}
		for _, k := range tc.no {
			if code, _ := w.do(k, "POST", path, []byte(`{"allow":false}`), ""); code != 403 {
				t.Errorf("POST %s by %c: %d", tc.kind, k, code)
			}
		}
		if code, _ := w.do(tc.yes[0], "POST", path, []byte(`{"allow":false}`), ""); code != 200 {
			t.Errorf("POST %s by %c: %d", tc.kind, tc.yes[0], code)
		}
		for _, k := range tc.no {
			if code, _ := w.do(k, "GET", path, nil, ""); code != 403 {
				t.Errorf("answered %s leaked to %c: %d", tc.kind, k, code)
			}
		}
	}
}
