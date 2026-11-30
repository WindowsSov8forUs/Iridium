package server

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// A person's settings for the page are its login's own (nested at first); an agent and an app
// with no login have none to change. A change moves the state "prefs".
func TestPrefsPerLogin(t *testing.T) {
	t.Parallel()
	l := start(t)
	var p api.Prefs
	l.want(200, "web", "GET", "/v1/internal/prefs", nil, &p)
	if p.Sidebar != api.SidebarNested {
		t.Fatalf("at first: %+v", p)
	}
	l.want(200, "web", "PATCH", "/v1/internal/prefs", map[string]any{"sidebar": "flat"}, &p)
	if p.Sidebar != api.SidebarFlat {
		t.Fatalf("set: %+v", p)
	}
	if len(l.s.hub.Get("prefs")) == 0 {
		t.Error("the state prefs not moved")
	}
	l.want(400, "web", "PATCH", "/v1/internal/prefs", map[string]any{"sidebar": "tree"}, nil)

	app := l.newApp("qq")
	l.asLogin(app.Token, "u1", "GET", "/v1/internal/me", nil, nil)
	l.want(200, "socket", "POST", "/v1/internal/needs/"+l.pending().ID, api.NeedAnswer{Allow: true}, nil)
	p = api.Prefs{}
	if code := l.asLogin(app.Token, "u1", "GET", "/v1/internal/prefs", nil, &p); code != 200 || p.Sidebar != api.SidebarNested {
		t.Fatalf("another login's: %d %+v", code, p)
	}
	if code := l.asLogin(app.Token, "u1", "PATCH", "/v1/internal/prefs", map[string]any{"sidebar": "flat"}, &p); code != 200 || p.Sidebar != api.SidebarFlat {
		t.Fatalf("another login sets its own: %d %+v", code, p)
	}
	l.want(200, "web", "PATCH", "/v1/internal/prefs", map[string]any{"sidebar": "nested"}, nil)
	p = api.Prefs{}
	if l.asLogin(app.Token, "u1", "GET", "/v1/internal/prefs", nil, &p); p.Sidebar != api.SidebarFlat {
		t.Fatalf("another's change took this one's: %+v", p)
	}

	if code := l.asLogin(app.Token, "", "PATCH", "/v1/internal/prefs", map[string]any{"sidebar": "flat"}, nil); code != 403 {
		t.Errorf("the app itself: %d, want 403", code)
	}
	l.want(403, "agent", "PATCH", "/v1/internal/prefs", map[string]any{"sidebar": "flat"}, nil)
	p = api.Prefs{}
	if l.want(200, "agent", "GET", "/v1/internal/prefs", nil, &p); p.Sidebar != api.SidebarNested {
		t.Errorf("an agent's: %+v", p)
	}
}
