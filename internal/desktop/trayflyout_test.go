package desktop

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

func TestBuildTrayPanelAndFlyoutOpts(t *testing.T) {
	c := Config{
		Theme:   "light",
		Current: "https://b.example",
		Servers: []Server{
			{URL: "http://127.0.0.1:7810", Local: true},
			{URL: "https://b.example", Title: "Beta", LoggedIn: true},
			{URL: "https://c.example", Title: "Gamma", LoggedIn: false},
		},
	}
	u := &ui{
		lamps: map[string]railLamps{
			"https://b.example": {Running: true, Asks: 2, Unread: true},
		},
		side: sideState{sides: map[string]sideAt{
			"https://b.example": {
				Up: true,
				Side: api.Side{
					Requests: []api.SideRequest{{ID: "ask:s1:r1", Kind: api.NeedAsk, Name: "dev", Summary: "Run tests", Allow: "allow", Deny: "deny"}},
				},
			},
		}},
		todo: trayTodoState{n: 3},
	}
	st := u.buildTrayPanel(c)
	if !st.localOn || st.todo != 3 || len(st.requests) != 1 || st.requests[0].ID != "ask:s1:r1" {
		t.Fatalf("header/todo/requests state: localOn=%v todo=%d requests=%+v", st.localOn, st.todo, st.requests)
	}
	if len(st.servers) != 3 {
		t.Fatalf("servers count: %d", len(st.servers))
	}
	if !st.servers[0].local || st.servers[1].url != "https://b.example" || !st.servers[1].active || !st.servers[1].running || st.servers[1].asks != 2 || st.servers[2].loggedIn {
		t.Fatalf("server rows: %+v", st.servers)
	}

	c.NoServer = true
	stopped := u.buildTrayPanel(c)
	if stopped.localOn || stopped.localStatus != "已停止" {
		t.Fatalf("stopped local state: localOn=%v status=%q", stopped.localOn, stopped.localStatus)
	}

	opts := trayFlyoutOpts(nil, nil)
	if opts.MinWidth != 320 || opts.MaxWidth != 320 || !opts.FitContent || opts.CornerRadius != 12 {
		t.Fatalf("flyout opts: %+v", opts)
	}
}
