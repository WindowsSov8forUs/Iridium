package server

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/store"
)

func (s *Server) modelUses(w http.ResponseWriter, r *http.Request) {
	if _, _, far := s.remoteID(r.URL.Query().Get("channel")); far && s.nodeAsk(w, r, "/v1/internal/model-uses") {
		return
	}
	c := callerOf(r)
	who := s.memberOf(c)
	var entries []api.KindUse
	if strings.TrimSpace(r.URL.Query().Get("scope")) == "all" && s.nonGuest(c) {
		entries = s.recentKindUsesAll(r.Context(), c, who)
	} else {
		entries = s.recentKindUses(r.Context(), who)
	}
	if r.URL.Query().Get("used") == "kinds" {
		out := map[string]int64{}
		for _, u := range entries {
			if u.Node != "" && !u.Hidden {
				key := u.Node + "/" + string(u.Agent)
				out[key] = max(out[key], u.Used)
			}
		}
		reply(w, 200, out)
		return
	}
	reply(w, 200, entries)
}

const (
	kindUsePrefix     = "kinduse:"
	kindHidePrefix    = "kindhide:"
	kindUseSessPrefix = "kindusesess:"
)

type kindUseSession struct {
	Who string      `json:"who"`
	Use api.KindUse `json:"use"`
}

func normalizeKindUse(u api.KindUse) api.KindUse {
	if u.Model == "default" {
		u.Model = ""
	}
	if u.Template == "" {
		u.TemplateNode = ""
	}
	if u.Appearance == "" {
		u.AppearanceNode = ""
	}
	return u
}

func kindUseSlot(u api.KindUse) string {
	u = normalizeKindUse(u)
	scope := cmp.Or(u.Node, "local")
	slot := cmp.Or(u.Model, "default")
	base := scope + ":" + string(u.Agent) + ":" + slot
	if u.Template == "" && u.Appearance == "" {
		return base
	}
	return base + ":c:" + url.PathEscape(u.TemplateNode) + "|" + url.PathEscape(u.Template) + "|" + url.PathEscape(u.AppearanceNode) + "|" + url.PathEscape(u.Appearance)
}

func kindUseKey(who string, u api.KindUse) string {
	return kindUsePrefix + who + ":" + kindUseSlot(u)
}

func kindHideKey(who string, u api.KindUse) string {
	return kindHidePrefix + who + ":" + kindUseSlot(u)
}

func (s *Server) noteKindUse(who string, u api.KindUse) bool {
	return s.noteKindUseAt(who, "", u)
}

func (s *Server) noteKindUseAt(who, sessionID string, u api.KindUse) bool {
	if who == "" || u.Agent == "" {
		return false
	}
	u = normalizeKindUse(u)
	u.By = ""
	if u.Used == 0 {
		u.Used = time.Now().UnixMilli()
	}
	if u.Avatar == "" && u.Node == "" && u.Model != "" {
		u.Avatar = s.modelFaceURL(u.Agent, u.Model)
	}
	_ = s.st.ForgetKept(kindHideKey(who, u))
	key := kindUseKey(who, u)
	b, err := json.Marshal(u)
	if err != nil {
		return false
	}
	if err := s.st.Keep(key, string(b)); err != nil {
		s.logf("server: kind use %s: %v", key, err)
		return false
	}
	if sessionID != "" {
		if sb, err := json.Marshal(kindUseSession{Who: who, Use: u}); err == nil {
			if err := s.st.Keep(kindUseSessPrefix+sessionID, string(sb)); err != nil {
				s.logf("server: kind use session %s: %v", sessionID, err)
			}
		}
	}
	return true
}

func (s *Server) modelUseDelete(w http.ResponseWriter, r *http.Request) {
	if _, _, far := s.remoteID(r.URL.Query().Get("channel")); far && s.nodeAsk(w, r, "/v1/internal/model-uses") {
		return
	}
	who := s.memberOf(callerOf(r))
	if who == "" {
		refuse(w, fault.BadRequest, "no caller")
		return
	}
	q := r.URL.Query()
	u := normalizeKindUse(api.KindUse{
		Node:           strings.TrimSpace(q.Get("node")),
		Agent:          api.Agent(strings.TrimSpace(q.Get("agent"))),
		Model:          strings.TrimSpace(q.Get("model")),
		Template:       strings.TrimSpace(q.Get("template")),
		TemplateNode:   strings.TrimSpace(q.Get("templateNode")),
		Appearance:     strings.TrimSpace(q.Get("appearance")),
		AppearanceNode: strings.TrimSpace(q.Get("appearanceNode")),
	})
	now := time.Now().UnixMilli()
	if u.Agent == "" {
		refuse(w, fault.BadRequest, "agent required")
		return
	}
	if err := s.st.ForgetKept(kindUseKey(who, u)); err != nil {
		s.error(w, r, err)
		return
	}
	hideKey := kindHideKey(who, u)
	u.Hidden = true
	u.Used = now
	b, err := json.Marshal(u)
	if err != nil {
		s.error(w, r, err)
		return
	}
	if err := s.st.Keep(hideKey, string(b)); err != nil {
		s.error(w, r, err)
		return
	}
	s.hub.Set("modeluses", s.modelUsesSeq.Add(1))
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func compareKindUse(a, b api.KindUse) int {
	if c := cmp.Compare(a.Node, b.Node); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Agent, b.Agent); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Model, b.Model); c != 0 {
		return c
	}
	if c := cmp.Compare(a.TemplateNode, b.TemplateNode); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Template, b.Template); c != 0 {
		return c
	}
	if c := cmp.Compare(a.AppearanceNode, b.AppearanceNode); c != 0 {
		return c
	}
	return cmp.Compare(a.Appearance, b.Appearance)
}

func (s *Server) canUseKindUse(c caller, u api.KindUse) bool {
	if u.Agent == "" {
		return false
	}
	if u.Node == "" {
		use, _ := s.agentRights(c, u.Agent)
		return use
	}
	return s.canUsePeerAgent(c, u.Node, string(u.Agent))
}

func (s *Server) hiddenKindUses(who string) (map[string]bool, []api.KindUse) {
	hiddenKinds := map[string]bool{}
	var hiddenList []api.KindUse
	if who == "" {
		return hiddenKinds, hiddenList
	}
	if kept, err := s.st.KeptUnder(kindHidePrefix + who + ":"); err == nil {
		for _, raw := range kept {
			var u api.KindUse
			if json.Unmarshal([]byte(raw), &u) != nil || !u.Hidden {
				continue
			}
			u = normalizeKindUse(u)
			if u.Agent != "" {
				hiddenKinds[kindUseSlot(u)] = true
			}
			hiddenList = append(hiddenList, u)
		}
	}
	return hiddenKinds, hiddenList
}

// recentKindUses returns a person's recent agent launch configurations, combining
// explicitly saved snapshots with a backfill from existing local and linked-node sessions opened
// by that person (so models, efforts and avatars used before this snapshot existed are restored),
// followed by Hidden tombstones for cards explicitly removed from the recommended hand.
func (s *Server) recentKindUses(ctx context.Context, who string) []api.KindUse {
	if who == "" {
		return []api.KindUse{}
	}
	hiddenKinds, hiddenList := s.hiddenKindUses(who)

	byKey := map[string]api.KindUse{}
	merge := func(u api.KindUse) {
		if u.Agent == "" {
			return
		}
		u = normalizeKindUse(u)
		k := kindUseSlot(u)
		if hiddenKinds[k] {
			return
		}
		if cur, ok := byKey[k]; ok {
			if u.Used > cur.Used {
				if u.Avatar == "" {
					u.Avatar = cur.Avatar
				}
				if u.Effort == "" {
					u.Effort = cur.Effort
				}
				if u.Preset == "" {
					u.Preset = cur.Preset
				}
				if u.Attach == "" {
					u.Attach = cur.Attach
				}
				byKey[k] = u
			} else {
				if cur.Avatar == "" && u.Avatar != "" {
					cur.Avatar = u.Avatar
					byKey[k] = cur
				}
			}
			return
		}
		byKey[k] = u
	}

	faces := s.knownFaces()
	if kept, err := s.st.KeptUnder(kindUsePrefix + who + ":"); err == nil {
		for _, raw := range kept {
			var u api.KindUse
			if json.Unmarshal([]byte(raw), &u) == nil && u.Agent != "" {
				u = normalizeKindUse(u)
				u.Avatar = ""
				if u.Node == "" {
					u.Avatar = modelFaceURLIn(faces, u.Agent, u.Model)
				}
				merge(u)
			}
		}
	}

	// Backfill from existing sessions opened by this person, and upgrade any launch
	// snapshot whose initial Model was empty with the model the session actually ran
	// (or switched to), preserving any template/appearance from the original launch.
	notedSessions := map[string]kindUseSession{}
	if kept, err := s.st.KeptUnder(kindUseSessPrefix); err == nil {
		for k, raw := range kept {
			id, ok := strings.CutPrefix(k, kindUseSessPrefix)
			if !ok || id == "" {
				continue
			}
			var ks kindUseSession
			if json.Unmarshal([]byte(raw), &ks) == nil && ks.Use.Agent != "" {
				ks.Use = normalizeKindUse(ks.Use)
				notedSessions[id] = ks
			}
		}
	}
	owned := func(id string) bool {
		op, ok := s.openerOf(id)
		return ok && s.memberOf(caller{Identity: op}) == who
	}
	applySession := func(id, node string, agent api.Agent, model, effort, preset string, updated int64, legacyLocal bool) {
		if ks, ok := notedSessions[id]; ok {
			if ks.Who != "" && ks.Who != who {
				return
			}
			if ks.Use.Model == "" && model != "" {
				emptySlot := kindUseSlot(ks.Use)
				if cur, exists := byKey[emptySlot]; exists && cur.Used <= ks.Use.Used {
					delete(byKey, emptySlot)
				}
			}
			entry := ks.Use
			entry.Model = cmp.Or(model, ks.Use.Model)
			entry.Effort = cmp.Or(effort, ks.Use.Effort)
			entry.Preset = cmp.Or(preset, ks.Use.Preset)
			entry.Used = max(ks.Use.Used, updated)
			entry.Avatar = ""
			if entry.Node == "" {
				entry.Avatar = modelFaceURLIn(faces, entry.Agent, entry.Model)
			}
			merge(entry)
			return
		}
		// Legacy sessions created with a template/appearance/persona are not bare-model launches.
		if legacyLocal {
			if p := s.st.Profile(store.ChannelProfileKey(id)); p.FaceTemplate != "" || p.FaceAppearance != "" || p.Role != "" || p.Persona != "" || p.Avatar != "" {
				return
			}
		}
		var avatar string
		if node == "" {
			avatar = modelFaceURLIn(faces, agent, model)
		}
		merge(api.KindUse{
			Node:   node,
			Agent:  agent,
			Model:  model,
			Effort: effort,
			Preset: preset,
			Avatar: avatar,
			Used:   updated,
		})
	}

	if list, err := s.m.List(ctx); err == nil {
		for _, x := range list {
			if x.Channel || x.Subagent || x.Node != "" || x.Agent == "" || !owned(x.ID) {
				continue
			}
			st, err := s.ss.State(x.ID)
			if err != nil || st == nil {
				continue
			}
			model := cmp.Or(st.Pick, st.Model)
			if !api.KnownModel(model) {
				model = ""
			}
			applySession(x.ID, "", x.Agent, model, cmp.Or(st.Effort, st.EffortNow), st.Preset, max(x.CreatedAt, x.UpdatedAt), true)
		}
	}

	// Backfill from existing linked-node (far) sessions opened by this person.
	if farRows, err := s.st.KeptUnder(farPrefix); err == nil {
		for k, raw := range farRows {
			id, ok := strings.CutPrefix(k, farPrefix)
			if !ok || id == "" || !owned(id) {
				continue
			}
			var row farRow
			if json.Unmarshal([]byte(raw), &row) != nil || row.App == "" || row.Login == "" {
				continue
			}
			var st *api.SessionState
			if live, ok := s.far.FarLast(id); ok && live != nil {
				st = live
			} else if saved := s.st.Kept(farStatePrefix + id); saved != "" {
				var cp api.SessionState
				if json.Unmarshal([]byte(saved), &cp) == nil {
					st = &cp
				}
			}
			if st == nil || st.Channel || st.Subagent {
				continue
			}
			model := cmp.Or(st.Pick, st.Model)
			if !api.KnownModel(model) {
				model = ""
			}
			applySession(id, row.App, api.Agent(row.Login), model, cmp.Or(st.Effort, st.EffortNow), st.Preset, max(st.CreatedAt, st.UpdatedAt), false)
		}
	}

	out := make([]api.KindUse, 0, len(byKey)+len(hiddenList))
	for _, u := range byKey {
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b api.KindUse) int {
		if b.Used != a.Used {
			return cmp.Compare(b.Used, a.Used)
		}
		return compareKindUse(a, b)
	})
	slices.SortFunc(hiddenList, compareKindUse)
	return append(out, hiddenList...)
}

// recentKindUsesAll merges all users' recent launch configurations visible to caller c.
// Caller's own entries and hide tombstones remain authoritative; other users' entries
// are filtered by c's access rights and annotated with By (display name).
func (s *Server) recentKindUsesAll(ctx context.Context, c caller, who string) []api.KindUse {
	own := s.recentKindUses(ctx, who)
	hiddenKinds, hiddenList := s.hiddenKindUses(who)

	byKey := map[string]api.KindUse{}
	ownKeys := map[string]bool{}
	for _, u := range own {
		if u.Hidden {
			continue
		}
		k := kindUseSlot(u)
		byKey[k] = u
		ownKeys[k] = true
	}

	faces := s.knownFaces()
	if kept, err := s.st.KeptUnder(kindUsePrefix); err == nil {
		for rawKey, raw := range kept {
			var u api.KindUse
			if json.Unmarshal([]byte(raw), &u) != nil || u.Agent == "" || u.Hidden {
				continue
			}
			u = normalizeKindUse(u)
			slot := kindUseSlot(u)
			rest, ok := strings.CutPrefix(rawKey, kindUsePrefix)
			if !ok {
				continue
			}
			owner, ok := strings.CutSuffix(rest, ":"+slot)
			if !ok || owner == "" || owner == who {
				continue
			}
			if hiddenKinds[slot] || ownKeys[slot] || !s.canUseKindUse(c, u) {
				continue
			}
			u.Avatar = ""
			if u.Node == "" {
				u.Avatar = modelFaceURLIn(faces, u.Agent, u.Model)
			}
			u.By = s.loginName(owner)
			if cur, exists := byKey[slot]; !exists || u.Used > cur.Used {
				byKey[slot] = u
			}
		}
	}

	out := make([]api.KindUse, 0, len(byKey)+len(hiddenList))
	for _, u := range byKey {
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b api.KindUse) int {
		if b.Used != a.Used {
			return cmp.Compare(b.Used, a.Used)
		}
		return compareKindUse(a, b)
	})
	slices.SortFunc(hiddenList, compareKindUse)
	return append(out, hiddenList...)
}
