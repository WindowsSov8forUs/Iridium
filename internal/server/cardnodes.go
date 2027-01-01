package server

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A library address is relative to the node accepting the request. For a
// shared channel the second hop goes through its host, like the picker GET.
type cardSource struct {
	app, peer string
}

func (s *Server) sourceOf(ref, host, channel string) (cardSource, error) {
	at, peer, two := strings.Cut(ref, "/")
	app, err := s.nodeRef(at)
	if err != nil {
		return cardSource{}, err
	}
	if two && (app == "" || app != host || channel == "" || peer == "" || strings.Contains(peer, "/")) {
		return cardSource{}, fmt.Errorf("%w: a second card source must be reached through the channel's node", session.ErrBadRequest)
	}
	return cardSource{app, peer}, nil
}

func (src cardSource) path(kind, host, channel string) string {
	p := "/v1/internal/" + kind
	q := url.Values{}
	if kind == "appearances" || kind == "templates" {
		q.Set("glyph", "1")
	}
	if src.app == host && channel != "" {
		q.Set("channel", channel)
		if src.peer != "" {
			q.Set("node", src.peer)
		}
	}
	if len(q) == 0 {
		return p
	}
	return p + "?" + q.Encode()
}

// Names are local to the channel host. UI requests already carry stable IDs.
func (s *Server) cardNodeID(ctx context.Context, c caller, host, ch, ref string) (string, error) {
	if host == "" || ref == "" || ident.ValidNode(ref) {
		return ref, nil
	}
	var apps api.Apps
	path := "/v1/internal/apps"
	if ch != "" {
		path += "?channel=" + url.QueryEscape(ch)
	}
	if err := s.nodeGet(ctx, c, host, path, &apps); err != nil {
		return "", err
	}
	for _, a := range apps.Apps {
		if a.Type == linkAppType && gate.NameKey(a.Name) == gate.NameKey(ref) {
			return a.ID, nil
		}
	}
	return ref, nil
}

func (s *Server) localCardAvatar(key string) (string, error) {
	img, _, ok, err := s.st.AvatarSize(key, true)
	if err != nil {
		return "", err
	}
	if !ok {
		return s.st.Profile(key).Avatar, nil
	}
	return cardImage(img), nil
}

func cardImage(img []byte) string {
	return "data:" + http.DetectContentType(img) + ";base64," + base64.StdEncoding.EncodeToString(img)
}

func (s *Server) cardAvatar(ctx context.Context, app, key, avatar string) (string, error) {
	if app == "" {
		return s.localCardAvatar(key)
	}
	if !strings.HasPrefix(avatar, "/") {
		return avatar, nil
	}
	u, err := url.Parse(avatar)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("size", "large")
	u.RawQuery = q.Encode()
	img, _, ok := s.nodeFace(ctx, app, u.String())
	if !ok {
		img, _, ok = s.nodeFace(ctx, app, avatar)
	}
	if !ok {
		return "", fault.New(fault.NotFound, "no card avatar")
	}
	return cardImage(img), nil
}

// prepareAgent runs before a local invite, including before a message with
// cards is written. The resolved member is reused when that message lands.
func (s *Server) prepareAgent(ctx context.Context, c caller, ch string, req *api.NewMember) error {
	if err := s.memberNode(req); err != nil {
		return err
	}
	if req.Template != "" {
		req.UsedTemplate = req.Template
		if req.TemplateNode != "" && !s.isSelf(req.TemplateNode) {
			req.UsedTemplateNode = req.TemplateNode
		}
	}
	if req.Appearance != "" {
		req.UsedAppearance = req.Appearance
		if req.AppearanceNode != "" && !s.isSelf(req.AppearanceNode) {
			req.UsedAppearanceNode = req.AppearanceNode
		}
	}
	return s.prepareMemberCards(ctx, c, "", ch, req)
}

func (s *Server) sourceTemplate(ctx context.Context, c caller, src cardSource, host, ch, id string) (api.Template, error) {
	if src.app == "" {
		return s.templateBy(id)
	}
	var list []api.Template
	if err := s.nodeGet(ctx, c, src.app, src.path("templates", host, ch), &list); err != nil {
		return api.Template{}, err
	}
	for _, t := range list {
		if t.ID == id {
			return t, nil
		}
	}
	return api.Template{}, fault.New(fault.NotFound, "no such template")
}

func (s *Server) sourceAppearance(ctx context.Context, c caller, src cardSource, host, ch, id string) (api.Appearance, error) {
	if src.app == "" {
		return s.appearanceBy(id)
	}
	var list []api.Appearance
	if err := s.nodeGet(ctx, c, src.app, src.path("appearances", host, ch), &list); err != nil {
		return api.Appearance{}, err
	}
	for _, a := range list {
		if a.ID == id {
			return a, nil
		}
	}
	return api.Appearance{}, fault.New(fault.NotFound, "no such appearance")
}

// App IDs are the nodes' own IDs, including a local node seen by a peer.
// Keep a live reference only if the library belongs to the model's node.
func (s *Server) runtimeLibrary(ctx context.Context, c caller, src cardSource, host, ch, node string) (string, error) {
	if node == "" {
		return "", nil
	}
	origin, err := s.cardNodeID(ctx, c, host, ch, cmp.Or(src.peer, src.app, s.self))
	if err != nil {
		return "", err
	}
	model, err := s.cardNodeID(ctx, c, host, ch, node)
	if err != nil || model != origin {
		return "", err
	}
	return origin, nil
}

// The channel host resolves its own IDs. Keep a live appearance on the model's
// node, otherwise send its current picture as the agent's own avatar.
func (s *Server) prepareAppearance(ctx context.Context, c caller, host, ch string, m *api.NewMember) error {
	src, err := s.sourceOf(m.AppearanceNode, host, ch)
	if err != nil {
		return err
	}
	m.AppearanceNode = ""
	if src.app == host && src.peer == "" {
		if host == "" {
			_, err = s.appearanceBy(m.Appearance)
		}
		return err
	}
	a, err := s.sourceAppearance(ctx, c, src, host, ch, m.Appearance)
	if err != nil {
		return err
	}
	m.AppearanceNode, err = s.runtimeLibrary(ctx, c, src, host, ch, m.Node)
	if err != nil || m.AppearanceNode != "" {
		return err
	}
	if m.Avatar == "" {
		m.Avatar, err = s.cardAvatar(ctx, src.app, store.AppearanceProfileKey(a.ID), a.Avatar)
	}
	m.Appearance = ""
	return err
}

// Copy the template picture even when another layer currently covers it.
func (s *Server) prepareMemberCards(ctx context.Context, c caller, host, ch string, m *api.NewMember) error {
	if m.Appearance != "" {
		if err := s.prepareAppearance(ctx, c, host, ch, m); err != nil {
			return err
		}
	}
	if m.Template == "" {
		return nil
	}
	src, err := s.sourceOf(m.TemplateNode, host, ch)
	if err != nil {
		return err
	}
	m.TemplateNode = ""
	if src.app == host && src.peer == "" {
		if host == "" {
			_, err = s.templateBy(m.Template)
		}
		return err
	}
	tpl, err := s.sourceTemplate(ctx, c, src, host, ch, m.Template)
	if err != nil {
		return err
	}
	m.TemplateNode, err = s.runtimeLibrary(ctx, c, src, host, ch, m.Node)
	if err != nil || m.TemplateNode != "" {
		return err
	}
	m.RoleLabel = cmp.Or(m.RoleLabel, tpl.Name)
	m.Persona = cmp.Or(m.Persona, tpl.Persona)
	m.TemplateAvatar, err = s.cardAvatar(ctx, src.app, store.TemplateProfileKey(tpl.ID), tpl.Avatar)
	m.Template = ""
	return err
}

// Rewrite only card fields. In particular, an explicit empty wake list must
// survive forwarding, and unknown fields still reach the host's decoder.
func (s *Server) forwardCard(ctx context.Context, c caller, host, ch string, obj map[string]json.RawMessage) (api.NewSession, error) {
	var used api.NewSession
	if obj["template"] == nil && obj["appearance"] == nil {
		return used, nil
	}
	var m api.NewMember
	raw, err := json.Marshal(obj)
	if err != nil {
		return used, err
	}
	if err = json.Unmarshal(raw, &m); err != nil {
		return used, fmt.Errorf("%w: %v", session.ErrBadRequest, err)
	}
	if m.Session != "" {
		return used, nil
	}
	if s.isSelf(m.TemplateNode) {
		used.Template = m.Template
	}
	if s.isSelf(m.AppearanceNode) {
		used.Appearance = m.Appearance
	}
	if err := s.prepareMemberCards(ctx, c, host, ch, &m); err != nil {
		return used, err
	}
	for key, value := range map[string]string{
		"template": m.Template, "templateNode": m.TemplateNode, "appearance": m.Appearance, "appearanceNode": m.AppearanceNode,
		"roleLabel": m.RoleLabel, "persona": m.Persona, "avatar": m.Avatar, "templateAvatar": m.TemplateAvatar,
	} {
		if value == "" {
			delete(obj, key)
		} else {
			obj[key], _ = json.Marshal(value)
		}
	}
	return used, nil
}

// Both channel.create and message.create carry a list under _data.members.
// The former may also start a first agent directly under _data.
func (s *Server) forwardCards(ctx context.Context, c caller, host, ch, method string, body []byte) ([]byte, []api.NewSession, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil || obj["_data"] == nil {
		return body, nil, nil
	}
	var data, setup map[string]json.RawMessage
	var agents []map[string]json.RawMessage
	if json.Unmarshal(obj["_data"], &data) != nil {
		return body, nil, nil
	}
	if json.Unmarshal(data["members"], &setup) == nil && setup["agents"] != nil {
		if err := json.Unmarshal(setup["agents"], &agents); err != nil {
			return nil, nil, fmt.Errorf("%w: %v", session.ErrBadRequest, err)
		}
	}
	var used []api.NewSession
	apply := func(fields map[string]json.RawMessage) error {
		u, err := s.forwardCard(ctx, c, host, ch, fields)
		if u.Template != "" || u.Appearance != "" {
			used = append(used, u)
		}
		return err
	}
	if method == "channel.create" {
		if err := apply(data); err != nil {
			return nil, nil, err
		}
	} else if len(agents) == 0 {
		return body, nil, nil
	}
	for _, a := range agents {
		if err := apply(a); err != nil {
			return nil, nil, err
		}
	}
	if len(agents) > 0 {
		setup["agents"], _ = json.Marshal(agents)
		data["members"], _ = json.Marshal(setup)
	}
	obj["_data"], _ = json.Marshal(data)
	out, err := json.Marshal(obj)
	return out, used, err
}
