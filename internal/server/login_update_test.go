package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/satori"
)

// Registration repeats after reconnect. Only the changed login should produce
// an update, and a metadata-only refresh must still reach the roster.
func TestLinkLoginUpdates(t *testing.T) {
	l := start(t)
	app, token, err := l.s.gate().CreateAppID("bbbbbbbbbbbbbbbb", "east", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	const id = "agent:one"
	for _, login := range []string{id, "agent:two"} {
		if _, err := l.s.st.AddApprovedLogin(app.ID, login, login, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	put := func(name, runs, avatar string) {
		t.Helper()
		l.want(200, token, "PUT", "/v1/internal/me/logins/"+id+"/profile", map[string]any{
			"name": name, "agent": "claude", "runs": runs, "avatar": []byte(avatar),
		}, nil)
	}
	put("Mio", "first", "a")
	put("Mio", "first", "a")
	put("Mio", "second", "")
	put("Ren", "second", "")
	put("Ren", "second", "b")
	actual, ok, err := l.s.st.Login(app.ID, id)
	if err != nil || !ok || actual.Runs != "second" || actual.Agent != "claude" {
		t.Fatalf("roster: %+v, %v", actual, err)
	}
	rows, err := l.s.st.OutboxAfter("satori", 0)
	if err != nil {
		t.Fatal(err)
	}
	var updates []satori.User
	for _, r := range rows {
		if r.Type != "login-updated" {
			continue
		}
		var event struct{ Ev satori.Event }
		if err := json.Unmarshal([]byte(r.Data), &event); err != nil {
			t.Fatal(err)
		}
		if event.Ev.User == nil || event.Ev.User.ID != id {
			t.Fatalf("wrong login: %+v", event.Ev.User)
		}
		updates = append(updates, *event.Ev.User)
	}
	if len(updates) != 3 || updates[0].Name != "Mio" || updates[1].Name != "Ren" || updates[2].Name != "Ren" ||
		updates[0].Avatar == "" || updates[1].Avatar != updates[0].Avatar || updates[2].Avatar == updates[1].Avatar {
		t.Fatalf("login updates: %+v", updates)
	}
}
