package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A browser elsewhere than the app's network takes its yes to the app on this computer: the app
// asks at once with the code brought, and leads the browser back to the server's page.
func TestLoginBrought(t *testing.T) {
	defer func(d time.Duration) { pollEvery = d }(pollEvery)
	pollEvery = time.Hour // asked as the code comes, not in time
	var port float64
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch r.URL.Path {
		case "/_ir/api/app/start":
			port, _ = in["port"].(float64)
			_, _ = rw.Write([]byte(`{"id":"1","code":"AB","oneKey":true,"url":"http://` + r.Host + `/_ir/app?id=1"}`))
		case "/_ir/api/app/poll":
			if in["code"] != "the-code" {
				_, _ = rw.Write([]byte(`{"status":"pending"}`))
				return
			}
			_, _ = rw.Write([]byte(`{"status":"allowed","ticket":"t","name":"kumo"}`))
		case "/_ir/app":
			_, _ = io.WriteString(rw, "back "+r.URL.RawQuery)
		}
	}))
	defer srv.Close()
	said, done, back := make(chan map[string]string, 8), make(chan string, 1), make(chan string, 1)
	browserLogin(srv.URL, "pc", func(string) error {
		go func() {
			at := "http://127.0.0.1:" + strconv.Itoa(int(port))
			if res, err := http.Get(at + "/other?code=x"); err == nil {
				res.Body.Close()
				if res.StatusCode != http.StatusNotFound {
					t.Errorf("another path: %d", res.StatusCode)
				}
			}
			res, err := http.Get(at + "/?code=the-code")
			if err != nil {
				back <- err.Error()
				return
			}
			defer res.Body.Close()
			b, _ := io.ReadAll(res.Body)
			back <- string(b)
		}()
		return nil
	}, func(m map[string]string) { said <- m }, func(link, who string) { done <- link })
	if m := <-said; m["allow"] == "" || m["number"] != "" || m["code"] != "" {
		t.Fatalf("said %v, want allow alone", m)
	}
	select {
	case link := <-done:
		if !strings.HasSuffix(link, "/_ir/app/finish?ticket=t") {
			t.Fatalf("link %q", link)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("not done")
	}
	if b := <-back; b != "back done" && b != "back done=" {
		t.Fatalf("the browser was led to %q", b)
	}
}
