package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Read both logins directly from configured servers. The web view supplies
// only the local Link ID, never a destination, cookie or code.
func confirmDesktopLink(cfg Config, source, id string, pageCookies func(string) string) {
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(base, path string, body any, result any) bool {
		cookie := pageCookies(base)
		if cookie == "" {
			return false
		}
		method := http.MethodGet
		var rd io.Reader
		if body != nil {
			method = http.MethodPost
			data, err := json.Marshal(body)
			if err != nil {
				return false
			}
			rd = bytes.NewReader(data)
		}
		req, err := http.NewRequest(method, strings.TrimSuffix(base, "/")+path, rd)
		if err != nil {
			return false
		}
		req.Header.Set("Cookie", cookie)
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode == 200 && (result == nil || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(result) == nil)
	}
	var links []api.ServerLink
	var me api.Me
	if !call(source, "/v1/internal/me", nil, &me) || !me.Admin || me.Login == "" || !call(source, "/v1/internal/serverlinks", nil, &links) {
		return
	}
	for _, l := range links {
		if l.ID != id || l.Confirm == "" || l.Code == "" || originOf(l.Confirm) != originOf(l.URL) {
			continue
		}
		target := serverOf(cfg, originOf(l.URL))
		if target == "" || target == source {
			return
		}
		var preview api.LinkConfirmation
		if !call(target, "/v1/internal/link/confirm?code="+url.QueryEscape(l.Code), nil, &preview) || preview.By.ID != me.ID {
			return
		}
		// Two-way Link confirmation by an admin requires explicit scope selection on the target.
		if preview.Back != nil && preview.Admin {
			return
		}
		// Returning machine capabilities always requires a decision on the target.
		call(target, "/v1/internal/link/confirm", api.ConfirmLink{Code: l.Code, Later: true}, nil)
		return
	}
}
