package server

import (
	"net/http"
	"strings"
)

// A person's ir at a terminal (ir login; docs/web.md "命令行"): the chat there is a device's login
// of that person's, allowed by another device of theirs as 添加设备 is. Its key lies in a file on
// that computer, where the agents and programs running there read it too: such a login is let
// to what the chat uses alone (chatRoutes, webapp.Config.Chat): Satori (messages, channels,
// reactions, its event stream) and a few of Iridium's own routes. Not the rest (credentials,
// approvals, invites, settings, devices).
//
// Before 2026-12-04 a person's computer's own TOKEN spoke so, as its owner, with nobody asked
// (kumo, 2026-12-03): taken away (kumo: 可以撤掉). A computer is a place, and its TOKEN is its
// executor's alone (withLogin).

// chatRoutes are the routes a terminal's login may use.
var chatRoutes = func() *http.ServeMux {
	m := http.NewServeMux()
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for _, p := range []string{
		"POST /v1/meta",
		"GET /v1/events",
		"GET /v1/internal/me",
		"GET /v1/internal/apps",
		"GET /v1/internal/agents",
		"GET /v1/internal/roles",
		"POST /v1/internal/button",
		"POST /v1/internal/block.list",
		"POST /v1/internal/block.get",
		"POST /v1/internal/block.outline",
		"GET /v1/internal/sessions/{id}",
		"PUT /v1/internal/sessions/{id}/model",
		"PUT /v1/internal/sessions/{id}/effort",
		"PUT /v1/internal/sessions/{id}/mode",
		"POST /v1/internal/sessions/{id}/interrupt",
		"GET /v1/internal/sessions/{id}/files/{ref}",
		"GET /v1/internal/channels/{id}/members",
		"POST /v1/internal/channels/{id}/members",
		"DELETE /v1/internal/channels/{id}/members/{member...}",
		"PUT /v1/internal/channels/{id}/people",
	} {
		m.Handle(p, ok)
	}
	return m
}()

// chatRoute: r is the chat's: a Satori method (/v1/<resource>.<action>) or one of chatRoutes.
func chatRoute(r *http.Request) bool {
	if name, ok := strings.CutPrefix(r.URL.Path, "/v1/"); ok && r.Method == http.MethodPost &&
		strings.Contains(name, ".") && !strings.Contains(name, "/") {
		return true
	}
	_, pattern := chatRoutes.Handler(r)
	return pattern != ""
}
