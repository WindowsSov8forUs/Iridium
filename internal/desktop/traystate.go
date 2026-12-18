package desktop

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
)

type requestKey struct{ server, id string }

type trayRequest struct {
	api.SideRequest
	address, server string
}

// description combines the request kind with its summary for native notifications and tray cards.
func (r trayRequest) description() string {
	var kind string
	switch r.Kind {
	case api.NeedLoginJoin:
		kind = say("登录请求")
	case api.NeedComputerLeave:
		kind = say("断开此电脑")
	default:
		return r.Summary
	}
	if r.Summary == "" {
		return kind
	}
	return kind + " · " + r.Summary
}

func serverName(s Server) string {
	if s.Local && s.Title == "" {
		return say("此电脑")
	}
	return s.label()
}

func (u *ui) liveRequests(address string) []api.SideRequest {
	u.side.Lock()
	defer u.side.Unlock()
	at := u.side.sides[address]
	if !at.Up {
		return nil
	}
	return at.Side.Requests
}

func (u *ui) currentRequest(address, id string) (trayRequest, bool) {
	c, _ := loadConfig()
	name := hostOf(address)
	if s := c.server(address); s != nil {
		name = serverName(*s)
	}
	for _, r := range u.liveRequests(address) {
		if r.ID == id {
			return trayRequest{SideRequest: r, address: address, server: name}, true
		}
	}
	return trayRequest{}, false
}

func (u *ui) allRequests(c Config) []trayRequest {
	u.side.Lock()
	sides := make(map[string]sideAt, len(u.side.sides))
	for k, v := range u.side.sides {
		sides[k] = v
	}
	u.side.Unlock()
	var out []trayRequest
	for _, s := range c.Servers {
		at, ok := sides[s.URL]
		if !ok || !at.Up || s.ApprovalReminder == "silent" {
			continue
		}
		name := serverName(s)
		for _, r := range at.Side.Requests {
			out = append(out, trayRequest{SideRequest: r, address: s.URL, server: cmp.Or(at.Side.NodeName, name)})
		}
	}
	slices.SortStableFunc(out, func(a, b trayRequest) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	return out
}

func (u *ui) openRequest(r trayRequest) {
	if id := cmp.Or(r.Channel, r.Session); id != "" && r.Kind == api.NeedAsk {
		u.openRow(r.address, id, "")
		return
	}
	tab := "requests"
	if strings.HasPrefix(string(r.Kind), "secret_") {
		tab = "secrets"
	}
	u.showServer(r.address, r.address+"/#/settings/"+tab)
}

var errInteractive = errors.New("request needs an interactive answer")

func desktopJSON(ctx context.Context, client *http.Client, method, rawURL, cookie string, extra http.Header, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return err
	}
	if u, err := url.Parse(rawURL); err == nil && u.Scheme != "" && u.Host != "" {
		req.Header.Set("Origin", u.Scheme+"://"+u.Host)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	for k, vals := range extra {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s", method, rawURL, res.Status)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(out)
	}
	return nil
}

// sendDecision posts only an option offered on the displayed card, under the same login as its stream.
func sendDecision(ctx context.Context, client *http.Client, cookie string, r trayRequest, allow bool) error {
	opt := r.Deny
	if allow {
		opt = r.Allow
	}
	if opt == "" || r.ID == "" {
		return errInteractive
	}
	if r.Kind == api.NeedAsk {
		return sendCard(ctx, client, cookie, r, api.CardAnswer{Option: opt})
	}
	return desktopJSON(ctx, client, http.MethodPost, r.address+"/v1/internal/needs/"+url.PathEscape(r.ID), cookie, nil, api.NeedAnswer{Allow: allow}, nil)
}

// sendCard answers an ask's card as the session's own panel does (POST /v1/internal/button),
// as the login of the app's stream.
func sendCard(ctx context.Context, client *http.Client, cookie string, r trayRequest, a api.CardAnswer) error {
	var me api.Me
	if err := desktopJSON(ctx, client, http.MethodGet, r.address+"/v1/internal/me", cookie, nil, nil, &me); err != nil {
		return err
	}
	headers := http.Header{"Satori-Platform": {me.App}, "Satori-User-ID": {cmp.Or(me.Login, me.App)}}
	data := map[string]any{"id": r.ID}
	if a.Option != "" {
		data["option"] = a.Option
	}
	if len(a.Choices) > 0 {
		data["choices"] = a.Choices
	}
	if len(a.Words) > 0 {
		data["words"] = a.Words
	}
	if a.Message != "" {
		data["message"] = a.Message
	}
	if _, _, far := ident.Split(r.Session); far {
		data["channel_id"] = r.Session
	}
	return desktopJSON(ctx, client, http.MethodPost, r.address+"/v1/internal/button", cookie, headers, data, nil)
}

var trayClient = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// decideRequest submits allow/deny for r, updates local side cache on success, and refreshes UI.
func (u *ui) decideRequest(r trayRequest, allow bool, done func(error)) {
	go func() {
		err := errInteractive
		if now, ok := u.currentRequest(r.address, r.ID); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			err = sendDecision(ctx, trayClient, u.cookies(r.address), now, allow)
			cancel()
		}
		if err == nil {
			u.requestDone(r)
		}
		if done != nil {
			done(err)
		}
		c, _ := loadConfig()
		u.drawMenu(c)
	}()
}

// requestDone drops an answered request from the side kept here, before the server's next
// snapshot says so, and tells the corner card, the rail and the tray.
func (u *ui) requestDone(r trayRequest) {
	u.side.Lock()
	at := u.side.sides[r.address]
	i := slices.IndexFunc(at.Side.Requests, func(q api.SideRequest) bool { return q.ID == r.ID })
	if i >= 0 {
		at.Side.Requests = slices.Delete(slices.Clone(at.Side.Requests), i, i+1)
		if at.Side.Badge != nil {
			badge := *at.Side.Badge
			badge.Approvals = len(at.Side.Requests)
			at.Side.Badge = &badge
		}
		u.side.sides[r.address] = at
	}
	u.side.Unlock()
	if i >= 0 {
		c, _ := loadConfig()
		u.approvalsSaid(r.address, c)
		u.railRefresh()
		u.todoTell()
	}
}
