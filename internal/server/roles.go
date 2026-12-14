package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Roles (docs/channels.md "角色"): an agent, a model, an effort, dsh's preset, a start key
// (UltraCode) and a card kept to start sessions from (kumo, 2026-12-08: a quick preset for starting
// an agent); no mode, which is the task's (otae, 2026-11-21). A role is only that shortcut
// (kumo, 2026-12-06): a session started from one takes copies of its card and its memory, and is
// none of the role's from then on (no name from it either: it chooses its own); 存为角色 copies
// a session's onto a new card or one chosen.

func (s *Server) roleRoutes(mux *http.ServeMux) {
	// A guest reads the roles and personas to pick an agent to add from; makes and changes none.
	mux.HandleFunc("GET /v1/internal/roles", s.nonGuestOr(s.readsChoices, s.rolesGet))
	mux.HandleFunc("POST /v1/internal/roles", s.nonGuestOnly(s.rolePost))
	mux.HandleFunc("PATCH /v1/internal/roles/{id}", s.nonGuestOnly(s.rolePatch))
	mux.HandleFunc("DELETE /v1/internal/roles/{id}", s.nonGuestOnly(s.roleDelete))
	mux.HandleFunc("GET /v1/internal/roles/{id}/avatar", s.roleFace)
	mux.HandleFunc("GET /v1/internal/personas", s.nonGuestOr(s.readsChoices, s.personasGet))
	mux.HandleFunc("GET /v1/internal/favorites", s.favoritesGet)
	mux.HandleFunc("PUT /v1/internal/favorites", s.favoritesPut)
	mux.HandleFunc("PATCH /v1/internal/favorites", s.favoritesPatch)
}

// roleOut is role r as the API gives it.
func (s *Server) roleOut(r store.Role) api.Role {
	key := store.RoleProfileKey(r.ID)
	out := api.Role{ID: r.ID, Name: r.Name, Agent: api.Agent(r.Agent), Model: r.Model, Effort: r.Effort, Preset: r.Preset, Attach: r.Attach, Color: r.Color}
	out.Persona = s.st.Profile(key).Persona
	info, _ := agents.Get(out.Agent)
	out.ModelName = cmp.Or(info.Name, r.Agent)
	if api.KnownModel(r.Model) {
		out.ModelName += " " + r.Model
	}
	if _, v, ok := s.face(key, roleModelKey(r)); ok {
		out.Avatar = "/v1/internal/roles/" + r.ID + "/avatar?v=" + v
	}
	return out
}

// roleIn finds the role ref names in rs: exact ID first, then case-insensitive Name.
func roleIn[T any](rs []T, ref string, key func(T) (id, name string)) (T, bool) {
	for _, r := range rs {
		if id, _ := key(r); id == ref {
			return r, true
		}
	}
	for _, r := range rs {
		if _, name := key(r); strings.EqualFold(name, ref) {
			return r, true
		}
	}
	var zero T
	return zero, false
}

// roleBy is the role ref names: its id, or its name.
func (s *Server) roleBy(ref string) (store.Role, bool) {
	rs, _ := s.st.Roles()
	return roleIn(rs, ref, func(r store.Role) (string, string) { return r.ID, r.Name })
}

func (s *Server) rolesGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	q := r.URL.Query()
	if q.Get("used") == "recent" {
		reply(w, http.StatusOK, s.recentKindUses(r.Context(), s.memberOf(c)))
		return
	}
	if q.Get("used") == "kinds" {
		uses, err := s.st.RoleUses(s.memberOf(c))
		if err != nil {
			s.fault(w, err)
			return
		}
		out := map[string]int64{}
		for k, at := range uses {
			rest, ok := strings.CutPrefix(k, "far:")
			if !ok {
				continue
			}
			node, kind, ok := strings.Cut(rest, "/kind:")
			if ok && node != "" && kind != "" && at > out[node+"/"+kind] {
				out[node+"/"+kind] = at
			}
		}
		reply(w, http.StatusOK, out)
		return
	}
	// Another Iridium's roles for a local channel (?node= without ?channel=): overlay this
	// caller's local usage timestamps recorded when they opened sessions on that node.
	if q.Get("channel") == "" && q.Get("node") != "" {
		uses, err := s.st.RoleUses(s.memberOf(c))
		if err != nil {
			s.fault(w, err)
			return
		}
		if s.nodeAskFix(w, r, "/v1/internal/roles", func(n nodeIDs, raw []byte) []byte {
			raw = nodeJSON(n, raw)
			var rs []api.Role
			if json.Unmarshal(raw, &rs) != nil {
				return raw
			}
			for i := range rs {
				rs[i].Used = max(rs[i].Used, uses["far:"+n.app+"/role:"+rs[i].ID])
			}
			if b, err := json.Marshal(rs); err == nil {
				return b
			}
			return raw
		}) {
			return
		}
	} else if s.nodeAsk(w, r, "/v1/internal/roles") {
		// Another Iridium's channel's (?channel=): its roles, to add one there.
		return
	}
	rs, err := s.st.Roles()
	if err != nil {
		s.fault(w, err)
		return
	}
	// Each with the caller's own last use of it (the empty channel's hand: the one used last first).
	uses, err := s.st.RoleUses(s.memberOf(c))
	if err != nil {
		s.fault(w, err)
		return
	}
	out := make([]api.Role, 0, len(rs))
	for _, x := range rs {
		o := s.roleOut(x)
		o.Used = uses[x.ID]
		out = append(out, o)
	}
	reply(w, http.StatusOK, out)
}

// roleModelKey is where the face of the sessions of role r's model is kept: a role with no face
// of its own has it, as a session does.
func roleModelKey(r store.Role) string {
	if r.Agent == "" || r.Model == "" || r.Model == "default" {
		return ""
	}
	return "m:" + r.Agent + ":" + r.Model
}

func (s *Server) roleFace(w http.ResponseWriter, r *http.Request) {
	fallback := ""
	if role, ok := s.roleBy(r.PathValue("id")); ok {
		fallback = roleModelKey(role)
	}
	img, v, ok := s.face(store.RoleProfileKey(r.PathValue("id")), fallback)
	if !ok {
		refuse(w, http.StatusNotFound, "not_found", "none")
		return
	}
	serveFace(w, r, img, v)
}

// roleFault answers with an error of a role's.
func (s *Server) roleFault(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrRoleName) {
		refuse(w, http.StatusConflict, "role_name", err.Error())
		return
	}
	s.error(w, err)
}

// roleFrom fills r with what session id runs as now: its agent, model, effort, preset and the key
// it runs with pressed (session.StartPick).
func (s *Server) roleFrom(r *store.Role, id string) error {
	st, err := s.ss.State(id)
	if err != nil {
		return err
	}
	if st.Channel || st.Agent == "" {
		return fmt.Errorf("%w: a channel with no agent of its own is no role", session.ErrBadRequest)
	}
	model := cmp.Or(st.Pick, st.Model)
	if model == "default" {
		model = st.Model
	}
	if !api.KnownModel(model) {
		model = "" // a placeholder (pi's "unknown/unknown"): its default
	}
	r.Agent, r.Model, r.Effort, r.Preset = string(st.Agent), model, st.Effort, st.Preset
	r.Attach = s.m.StartPick(st)
	return nil
}

// roleRuns says whether role r may keep what it starts with, as a start would take it (session
// create): an effort its agent has (any where it names none: dsh's are its models'), a preset only
// for an agent with presets (dsh's own list is asked at the start), a key of its start keys
// (Manager.CheckPick).
func (s *Server) roleRuns(r store.Role) error {
	info, _ := agents.Get(api.Agent(r.Agent))
	if r.Effort != "" && len(info.Caps.Efforts) > 0 && !slices.Contains(info.Caps.Efforts, r.Effort) {
		return fmt.Errorf("%w: %s has no effort %q (%s)", session.ErrBadRequest, info.Name, r.Effort, strings.Join(info.Caps.Efforts, ", "))
	}
	if r.Preset != "" && !info.Presets {
		return fmt.Errorf("%w: %s has no presets", session.ErrBadRequest, cmp.Or(info.Name, r.Agent))
	}
	return s.m.CheckPick(api.Agent(r.Agent), r.Attach)
}

// rolePost keeps a role: from a session (copies of its card, its memory and what it runs, as they
// are now), a new one or over one (req.Over); or as given.
func (s *Server) rolePost(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() {
		forbid(w, errors.New("roles are a person's to keep"))
		return
	}
	var req api.NewRole
	if !readJSON(w, r, &req) {
		return
	}
	role := store.Role{ID: session.NewChannelID(), Name: strings.TrimSpace(req.Name), Agent: string(req.Agent), Model: req.Model, Effort: req.Effort, Preset: req.Preset, Attach: req.Attach, Color: req.Color,
		Sort: float64(s.rolesSeq.Add(1))}
	if rs, err := s.st.Roles(); err == nil && len(rs) > 0 {
		role.Sort = rs[len(rs)-1].Sort + 1
	}
	id := ""
	var was *store.Role
	// An agent of another Iridium's channel: what it runs with and its card as that one says
	// (linknode.go roleFromNode); nothing of it kept here by its session.
	var far *nodeCard
	if req.Session != "" {
		var err error
		if app, sid, ok := s.remoteID(req.Session); ok {
			card, e := s.roleFromNode(r.Context(), c, app, sid, &role)
			if answerNode(w, e) {
				return
			}
			if e != nil {
				s.error(w, e)
				return
			}
			far = &card
		} else if id, err = s.sessionArg(r.Context(), c, req.Session); err != nil {
			s.error(w, err)
			return
		} else if _, err := s.using(c, id); err != nil {
			s.error(w, err)
			return
		}
		if req.Over != "" {
			old, ok := s.roleBy(req.Over)
			if !ok {
				refuse(w, http.StatusNotFound, "not_found", "no such role")
				return
			}
			was = &old
			role.ID, role.Sort, role.Created = old.ID, old.Sort, old.Created
			role.Name = cmp.Or(role.Name, old.Name)
		}
		if far == nil {
			if err := s.roleFrom(&role, id); err != nil {
				s.error(w, err)
				return
			}
		}
		// Over a role: what the session does not say stays the role's (kumo, 2026-12-08): its
		// colour, a model the session names none of, the effort and preset where the session has
		// none set (the effort only while the model is the same), a start key where it has none.
		if was != nil && was.Agent != role.Agent {
			refuse(w, http.StatusBadRequest, "bad_request", "over: a role keeps its agent ("+was.Agent+"), the session is "+role.Agent)
			return
		}
		if was != nil {
			role.Color = cmp.Or(role.Color, was.Color)
			if role.Model == "" {
				role.Model = was.Model
			}
			if role.Effort == "" && role.Model == was.Model {
				role.Effort = was.Effort
			}
			role.Preset = cmp.Or(role.Preset, was.Preset)
			role.Attach = cmp.Or(role.Attach, was.Attach)
		}
		if role.Name == "" && far != nil {
			role.Name = s.freeRoleName(cmp.Or(roleName(far.name), string(role.Agent)))
		}
		if role.Name == "" {
			role.Name = s.freeRoleName(cmp.Or(s.ch.Name(id), string(role.Agent)))
		}
	} else if req.Over != "" {
		refuse(w, http.StatusBadRequest, "bad_request", "over: with session alone")
		return
	}
	if !cardColor(role.Color) {
		refuse(w, http.StatusBadRequest, "bad_request", "color: #rrggbb, or none")
		return
	}
	if !deliver.ValidNick(role.Name) || role.Agent == "" {
		refuse(w, http.StatusBadRequest, "bad_request", "name: letters, digits, _ and -, at most 32; agent: which agent it is")
		return
	}
	if err := s.roleRuns(role); err != nil && req.Session == "" {
		s.error(w, err)
		return
	}
	if err := s.st.PutRole(role); err != nil {
		s.roleFault(w, err)
		return
	}
	key := store.RoleProfileKey(role.ID)
	if far != nil {
		if err := s.keepNodeCard(key, *far, was != nil); err != nil {
			s.fault(w, err)
			return
		}
	} else if id != "" {
		if err := s.keepCard(r.Context(), id, key, was != nil); err != nil {
			s.fault(w, err)
			return
		}
	} else {
		prof := store.Profile{}
		var err error
		if prof.Persona, err = persona(req.Persona); err == nil {
			_, err = s.setFace(c, key, &prof, strp(req.Avatar), place.Place{}, "")
		}
		if err == nil {
			err = s.st.SetProfile(key, prof)
		}
		if err != nil {
			_ = s.st.DeleteRole(role.ID)
			s.error(w, err)
			return
		}
	}
	s.rolesChanged()
	reply(w, http.StatusOK, s.roleOut(role))
}

// keepNodeCard keeps card, of an agent of another Iridium's channel (roleFromNode), under key (a
// role's): its persona and its face; over a role, what the card has none of stays the role's.
func (s *Server) keepNodeCard(key string, card nodeCard, over bool) error {
	prof := s.st.Profile(key)
	if card.persona != "" || !over {
		prof.Persona = card.persona
	}
	switch {
	case len(card.img) > 0:
		if err := s.st.PutAvatar(key, card.img, card.v); err != nil {
			return err
		}
		prof.Avatar = ""
	case card.avatar != "":
		prof.Avatar = card.avatar
	}
	return s.st.SetProfile(key, prof)
}

// roleName is name as a role may go by (deliver.ValidNick), "" where it may not.
func roleName(name string) string {
	if deliver.ValidNick(name) {
		return name
	}
	return ""
}

// keepCard makes session id's card, read where it runs (sessions.Sessions.Card, Face), the one
// kept under key (a role's): its persona and the face it is drawn with, its own or, with none, its
// model's (kumo, 2026-11-17: a role kept from a session that had its model's face had none).
// over: kept over a role, whose persona and face stay where the session has
// none of its own (kumo, 2026-12-08).
func (s *Server) keepCard(ctx context.Context, id, key string, over bool) error {
	card, err := s.ss.Card(ctx, id)
	if err != nil {
		return err
	}
	was := s.st.Profile(key)
	wasImg, wasV, wasFace, err := s.st.Avatar(key)
	if err != nil {
		return err
	}
	if err := s.st.DropProfile(key); err != nil {
		return err
	}
	prof := store.Profile{Persona: card.Persona, Avatar: card.Glyph}
	if over && prof.Persona == "" {
		prof.Persona = was.Persona
	}
	switch {
	case card.Glyph != "":
	case card.Face == "" && over && (wasFace || was.Avatar != ""):
		prof.Avatar = was.Avatar
		if wasFace {
			if err := s.st.PutAvatar(key, wasImg, wasV); err != nil {
				return err
			}
		}
	default:
		// Its own image, else its model's.
		if img, v, err := s.ss.Face(ctx, id); err == nil {
			if err := s.st.PutAvatar(key, img, v); err != nil {
				return err
			}
		}
	}
	return s.st.SetProfile(key, prof)
}

// cardColor is whether v may be a role card's colour: "#rgb", "#rrggbb", or "" (its face's).
func cardColor(v string) bool {
	if v == "" {
		return true
	}
	if len(v) != 4 && len(v) != 7 || v[0] != '#' {
		return false
	}
	for _, c := range v[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// freeRoleName is name, or name-2 (-3…) where a role has it (any case).
func (s *Server) freeRoleName(name string) string {
	rs, _ := s.st.Roles()
	taken := func(n string) bool {
		return slices.ContainsFunc(rs, func(r store.Role) bool { return strings.EqualFold(r.Name, n) })
	}
	out := name
	for k := 2; taken(out); k++ {
		out = name + "-" + strconv.Itoa(k)
	}
	return out
}

// strp is v as a patch's field: nil for none.
func strp(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func (s *Server) rolesChanged() {
	s.hub.Set("roles", s.rolesSeq.Add(1))
	s.cardsChanged(true)
}

func (s *Server) rolePatch(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() {
		forbid(w, errors.New("roles are a person's to keep"))
		return
	}
	role, ok := s.roleBy(r.PathValue("id"))
	if !ok {
		refuse(w, http.StatusNotFound, "not_found", "no such role")
		return
	}
	var p api.RolePatch
	if !readJSON(w, r, &p) {
		return
	}
	key := store.RoleProfileKey(role.ID)
	if p.Name != nil {
		if !deliver.ValidNick(strings.TrimSpace(*p.Name)) {
			refuse(w, http.StatusBadRequest, "bad_request", "name: letters, digits, _ and -, at most 32")
			return
		}
		role.Name = strings.TrimSpace(*p.Name)
	}
	if p.Color != nil && !cardColor(*p.Color) {
		refuse(w, http.StatusBadRequest, "bad_request", "color: #rrggbb, or none")
		return
	}
	for _, f := range []struct {
		to   *string
		from *string
	}{{&role.Model, p.Model}, {&role.Effort, p.Effort}, {&role.Preset, p.Preset}, {&role.Attach, p.Attach}, {&role.Color, p.Color}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	// What is changed of what it starts with, checked; what is not is left as it is.
	chk := store.Role{Agent: role.Agent}
	for _, f := range []struct {
		given bool
		to    *string
		from  string
	}{{p.Effort != nil, &chk.Effort, role.Effort}, {p.Preset != nil, &chk.Preset, role.Preset}, {p.Attach != nil, &chk.Attach, role.Attach}} {
		if f.given {
			*f.to = f.from
		}
	}
	if err := s.roleRuns(chk); err != nil {
		s.error(w, err)
		return
	}
	if p.Sort != nil {
		role.Sort = *p.Sort
	}
	prof := s.st.Profile(key)
	if p.Persona != nil {
		v, err := persona(*p.Persona)
		if err != nil {
			s.error(w, err)
			return
		}
		prof.Persona = v
	}
	if _, err := s.setFace(c, key, &prof, p.Avatar, place.Place{}, ""); err != nil {
		s.error(w, err)
		return
	}
	if err := s.st.SetProfile(key, prof); err != nil {
		s.fault(w, err)
		return
	}
	if err := s.st.PutRole(role); err != nil {
		s.roleFault(w, err)
		return
	}
	s.rolesChanged()
	reply(w, http.StatusOK, s.roleOut(role))
}

func (s *Server) roleDelete(w http.ResponseWriter, r *http.Request) {
	if callerOf(r).byAgent() {
		forbid(w, errors.New("roles are a person's to keep"))
		return
	}
	role, ok := s.roleBy(r.PathValue("id"))
	if !ok {
		refuse(w, http.StatusNotFound, "not_found", "no such role")
		return
	}
	if err := s.st.DeleteRole(role.ID); err != nil {
		s.fault(w, err)
		return
	}
	s.rolesChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// asRole fills what req leaves unsaid from the role it names; the role, if it names one. Its
// effort: req's, else the role's while the start keeps the role's model (another model may have
// other levels), else the agent's own. Its start key (Attach): req's, else the role's while the
// agent still has it (a plugin's keys come and go), given as the + panel gives one (create's
// startPick: Claude's ultracode setting, a dsh pick kept for its launch, dropped there where not
// for its preset). Its mode: req's or the agent's own (a role keeps none). A model, effort, preset
// or key given as "-" (api.NoneOfRole): none of the role's, the agent's own (no key).
func (s *Server) asRole(req *api.NewSession) (*store.Role, error) {
	none := map[*string]bool{}
	for _, f := range []*string{&req.Model, &req.Effort, &req.Preset, &req.Attach} {
		if *f == api.NoneOfRole {
			*f, none[f] = "", true
		}
	}
	if req.Role == "" {
		return nil, nil
	}
	role, ok := s.roleBy(req.Role)
	if !ok {
		return nil, fmt.Errorf("%w: no role %q (ir api GET internal/roles)", session.ErrBadRequest, req.Role)
	}
	if req.Agent != "" && string(req.Agent) != role.Agent {
		return nil, fmt.Errorf("%w: role %s is %s, not %s", session.ErrBadRequest, role.Name, role.Agent, req.Agent)
	}
	req.Agent = api.Agent(role.Agent)
	if req.Effort == "" && !none[&req.Effort] && !none[&req.Model] && (req.Model == "" || req.Model == role.Model) {
		req.Effort = role.Effort
	}
	if req.Model == "" && !none[&req.Model] {
		req.Model = role.Model
	}
	if req.Preset == "" && !none[&req.Preset] {
		req.Preset = role.Preset
	}
	if req.Attach == "" && !none[&req.Attach] && s.m.CheckPick(req.Agent, role.Attach) == nil {
		req.Attach = role.Attach
	}
	return &role, nil
}

// userOf is the member (memberOf) that starts something c asks for: c, or for an agent's ir (via:
// the session it runs in) the one whose turn it runs; false: that is not known.
func (s *Server) userOf(c caller, via string) (string, bool) {
	via = cmp.Or(via, c.session)
	if c.byAgent() || (c.socket && via != "") {
		o, ok := s.originOf(via)
		if !ok {
			return "", false
		}
		return s.memberOf(caller{Identity: o}), true
	}
	return s.memberOf(c), true
}

// carded gives session id, just made and not yet started, the card req asks for: its role's
// card (copy; the role's name is not its name, docs/channels.md "角色"), then what
// req itself gives. Its agent's first system prompt has it.
func (s *Server) carded(c caller, id string, req api.NewSession) error {
	key := store.ChannelProfileKey(id)
	nick := req.Nick
	if req.Role != "" {
		if role, ok := s.roleBy(req.Role); ok {
			if err := s.st.CopyProfile(store.RoleProfileKey(role.ID), key); err != nil {
				return err
			}
			// Its last use by whoever started it, for their empty channel's hand (the one used
			// last first); the roles asked again.
			if who, ok := s.userOf(c, req.Caller); ok {
				if err := s.st.RoleUsed(who, role.ID); err != nil {
					s.logf("server: role %s used: %v", role.ID, err)
				} else {
					s.hub.Set("roles", s.rolesSeq.Add(1))
				}
			}
		}
	}
	if nick != "" {
		if err := s.ch.SetName(id, nick); err != nil {
			return err
		}
	} else if req.ForChannel && s.ch.GiveName == nil {
		s.assignPoolNameAndColor(id, req)
	}
	if req.Persona == "" && req.Avatar == "" {
		return nil
	}
	prof := s.st.Profile(key)
	if req.Persona != "" {
		v, err := persona(req.Persona)
		if err != nil {
			return err
		}
		prof.Persona = v
	}
	if _, err := s.setFace(c, key, &prof, strp(req.Avatar), place.Place{App: req.Computer, Path: req.Cwd}, ""); err != nil {
		return err
	}
	return s.st.SetProfile(key, prof)
}

// cardCaller is the context's key for who asked for a session being made (carded).
type cardCaller struct{}

const kindUsePrefix = "kinduse:"

func kindUseKey(who, node string, agent api.Agent, model string) string {
	scope := cmp.Or(node, "local")
	slot := cmp.Or(model, "default")
	return kindUsePrefix + who + ":" + scope + ":" + string(agent) + ":" + slot
}

// noteKindUse keeps a person's last-used non-role launch configuration (model, effort, preset,
// start key, avatar) keyed by (who, node, agent, model) so the empty channel's hand restores
// exact settings instead of falling back to the agent's default model (kumo, 2026-12-13).
func (s *Server) noteKindUse(who string, u api.KindUse) bool {
	if who == "" || u.Agent == "" {
		return false
	}
	if u.Model == "default" {
		u.Model = ""
	}
	if u.Used == 0 {
		u.Used = time.Now().UnixMilli()
	}
	if u.Avatar == "" && u.Node == "" && u.Model != "" {
		u.Avatar = s.modelFaceURL(u.Agent, u.Model)
	}
	key := kindUseKey(who, u.Node, u.Agent, u.Model)
	if prev := s.st.Kept(key); prev != "" && u.Avatar == "" {
		var old api.KindUse
		if json.Unmarshal([]byte(prev), &old) == nil && old.Avatar != "" {
			u.Avatar = old.Avatar
		}
	}
	b, err := json.Marshal(u)
	if err != nil {
		return false
	}
	if err := s.st.Keep(key, string(b)); err != nil {
		s.logf("server: kind use %s: %v", key, err)
		return false
	}
	return true
}

// recentKindUses returns a person's recent non-role agent launch configurations, combining
// explicitly saved snapshots with a backfill from existing local and linked-node sessions opened
// by that person (so models, efforts and avatars used before this snapshot existed are restored).
func (s *Server) recentKindUses(ctx context.Context, who string) []api.KindUse {
	if who == "" {
		return []api.KindUse{}
	}
	byKey := map[string]api.KindUse{}
	merge := func(u api.KindUse) {
		if u.Agent == "" {
			return
		}
		if u.Model == "default" {
			u.Model = ""
		}
		k := kindUseKey(who, u.Node, u.Agent, u.Model)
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

	if kept, err := s.st.KeptUnder(kindUsePrefix + who + ":"); err == nil {
		for _, raw := range kept {
			var u api.KindUse
			if json.Unmarshal([]byte(raw), &u) == nil && u.Agent != "" {
				if u.Avatar == "" && u.Node == "" && u.Model != "" {
					u.Avatar = s.modelFaceURL(u.Agent, u.Model)
				}
				merge(u)
			}
		}
	}

	// Backfill from existing local sessions opened by this person (skip role-shaped sessions with
	// a custom persona so roles do not duplicate as bare kind cards).
	owned := func(id string) bool {
		op, ok := s.openerOf(id)
		return ok && s.memberOf(caller{Identity: op}) == who
	}

	if list, err := s.m.List(ctx); err == nil {
		for _, x := range list {
			if x.Channel || x.Subagent || x.Node != "" || x.Agent == "" || !owned(x.ID) {
				continue
			}
			if s.st.Profile(store.ChannelProfileKey(x.ID)).Persona != "" {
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
			avatar := s.AgentAvatar(x.ID)
			if avatar == "" && model != "" {
				avatar = s.modelFaceURL(x.Agent, model)
			}
			merge(api.KindUse{
				Agent:  x.Agent,
				Model:  model,
				Effort: cmp.Or(st.Effort, st.EffortNow),
				Preset: st.Preset,
				Avatar: avatar,
				Used:   max(x.CreatedAt, x.UpdatedAt),
			})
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
			if json.Unmarshal([]byte(raw), &row) != nil || row.App == "" || row.Login == "" || row.Role != "" {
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
			merge(api.KindUse{
				Node:   row.App,
				Agent:  api.Agent(row.Login),
				Model:  model,
				Effort: cmp.Or(st.Effort, st.EffortNow),
				Preset: st.Preset,
				Avatar: sessionFaceURL(st),
				Used:   max(st.CreatedAt, st.UpdatedAt),
			})
		}
	}

	out := make([]api.KindUse, 0, len(byKey))
	for _, u := range byKey {
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b api.KindUse) int {
		if b.Used != a.Used {
			return cmp.Compare(b.Used, a.Used)
		}
		if a.Node != b.Node {
			return cmp.Compare(a.Node, b.Node)
		}
		if a.Agent != b.Agent {
			return cmp.Compare(a.Agent, b.Agent)
		}
		return cmp.Compare(a.Model, b.Model)
	})
	return out
}
