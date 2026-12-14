package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

func TestDesktopLinkConfirmation(t *testing.T) {
	var posted atomic.Int32
	var me = api.Me{ID: "source/alice", Admin: true, Login: "alice"}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "login=b" {
			t.Error("wrong recipient login")
			w.WriteHeader(403)
			return
		}
		if r.Method == "GET" {
			who := me.ID
			if r.URL.Query().Get("code") != "private" {
				who = "source/other"
			}
			if err := json.NewEncoder(w).Encode(api.LinkConfirmation{By: api.PairLogin{ID: who}}); err != nil {
				t.Error(err)
			}
			return
		}
		var answer api.ConfirmLink
		if err := json.NewDecoder(r.Body).Decode(&answer); err != nil || answer.Code != "private" || !answer.Later || answer.Back != nil {
			t.Errorf("unexpected confirmation: %v", err)
		}
		posted.Add(1)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "login=a" {
			t.Error("wrong sender login")
			w.WriteHeader(403)
			return
		}
		var result any = me
		if r.URL.Path == "/v1/internal/serverlinks" {
			result = []api.ServerLink{{ID: "link", URL: target.URL, Code: "private", Confirm: target.URL + "/_ir/link?code=private"}, {ID: "other", URL: target.URL, Code: "other", Confirm: target.URL + "/_ir/link?code=other"}}
		}
		if err := json.NewEncoder(w).Encode(result); err != nil {
			t.Error(err)
		}
	}))
	defer source.Close()
	cfg := Config{Servers: []Server{{URL: source.URL}, {URL: target.URL}}}
	cookies := map[string]string{source.URL: "login=a"}
	pageCookies := func(base string) string { return cookies[base] }
	confirmDesktopLink(cfg, source.URL, "link", pageCookies)
	cookies[target.URL] = "login=b"
	confirmDesktopLink(cfg, source.URL, "other", pageCookies)
	if posted.Load() != 0 {
		t.Fatal("confirmed without matching logins")
	}
	confirmDesktopLink(cfg, source.URL, "link", pageCookies)
	if posted.Load() != 1 {
		t.Fatal("missing desktop confirmation")
	}
}
