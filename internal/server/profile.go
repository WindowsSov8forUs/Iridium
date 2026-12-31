package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/namepool"
	"github.com/kumoSleeping/iridium/internal/satori"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agentcolor"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Profiles (docs/channels.md "资料"): a card for every member and every channel: what it is
// called by, a few words on who it is, a face. An agent's and a channel's are kept under
// "c:<id>" (the channel's id, the agent's session's), a person's and an app's under "u:<its id>". A face
// is an image, or an emoji or a colour drawn as one. No background: a card's banner is drawn
// from its face (kumo, 2026-11-25).

func (s *Server) profileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/self", s.selfGet)
	mux.HandleFunc("PATCH /v1/internal/self", s.selfPatch)
	mux.HandleFunc("POST /v1/internal/self/ran-away", s.ranAway)
	mux.HandleFunc("GET /v1/internal/members/{who...}", s.memberCardGet)
	mux.HandleFunc("PATCH /v1/internal/members/{who...}", s.nonGuestOr(func(c caller, r *http.Request) bool {
		return s.panel(c) || s.itselfOrLinked("who")(c, r) || s.guestColorOnly(c, r)
	}, s.memberCardPatch))
	mux.HandleFunc("GET /v1/internal/channels/{id}/profile", s.channelProfileGet)
	mux.HandleFunc("PATCH /v1/internal/channels/{id}", s.nonGuestOr(func(c caller, r *http.Request) bool {
		return s.guestHere(c, r) || s.itself("id")(c, r) || s.needOnlyInChannel(c, r)
	}, s.channelProfilePatch))
	mux.HandleFunc("POST /v1/internal/recall", s.recall)
	s.cardRoutes(mux)
}

// A guest may tag an agent in a shared channel, without editing the rest of its profile.
func (s *Server) guestColorOnly(c caller, r *http.Request) bool {
	var raw map[string]json.RawMessage
	if !peekJSON(r, &raw) || len(raw) != 1 || raw["color"] == nil {
		return false
	}
	who := r.PathValue("who")
	if _, _, remote := s.remoteID(who); remote {
		return false
	}
	id, _, err := s.who(r.Context(), c, who)
	return err == nil && id != "" && s.guestSteers(c, id)
}

// needOnlyInChannel reports whether r is a need-only channel PATCH ({"need": ...}) by a member
// of the channel (including an agent working on a single-channel guest's turn, or that guest
// marking the channel done). Any other field stays behind nonGuestOr / guestHere.
func (s *Server) needOnlyInChannel(c caller, r *http.Request) bool {
	if _, _, remote := s.remoteID(r.PathValue("id")); remote {
		return false
	}
	var raw map[string]json.RawMessage
	if !peekJSON(r, &raw) || len(raw) != 1 {
		return false
	}
	if _, ok := raw["need"]; !ok {
		return false
	}
	ch, err := s.channelArg(c, r.PathValue("id"))
	return err == nil && s.inChannel(c, ch) == nil
}

// hereOf is the channel c's agent is working for (called there, and a member of it); "" none.
func (s *Server) hereOf(c caller) string {
	if c.session == "" {
		return ""
	}
	if ch := s.route.Current(c.session); ch != "" && s.ch.In(ch, c.session) {
		return ch
	}
	return ""
}

// ---- faces drawn from a glyph ----

var colourRE = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// glyph: v is an emoji or a colour, what a face or a background may be in place of an image.
func glyph(v string) bool {
	if colourRE.MatchString(v) {
		return true
	}
	rs := []rune(v)
	if len(rs) == 0 || len(rs) > 8 {
		return false
	}
	for _, r := range rs {
		if r < 0x80 || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// shortHash names a text: the first 12 hex digits of its SHA-256.
func shortHash(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:6])
}

// ground is the flat colour under an emoji: one of a few, by key.
func ground(key string) string {
	grounds := []string{"#e8eef7", "#f3e9e2", "#e6f1ea", "#f1e8f3", "#f5efd9", "#e3eff1", "#f4e6e9", "#e9e9f4"}
	h := 0
	for _, r := range shortHash(key) {
		h = h*31 + int(r)
	}
	return grounds[h%len(grounds)]
}

// glyphImage draws glyph g (an emoji or a colour) as an SVG of w×h.
func glyphImage(key, g string, w, h int) []byte {
	if colourRE.MatchString(g) {
		return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d"><rect width="%d" height="%d" fill="%s"/></svg>`, w, h, w, h, g))
	}
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d"><rect width="%d" height="%d" fill="%s"/><text x="%d" y="%d" font-size="%d" text-anchor="middle" dominant-baseline="central">%s</text></svg>`,
		w, h, w, h, ground(key), w/2, h/2, min(w, h)*6/10, html.EscapeString(g)))
}

// face is the image under key, or the glyph of the profile there drawn as one (128²), else the
// one under fallback (a model's).
func (s *Server) face(key, fallback string) (img []byte, version string, ok bool) {
	return s.faceSize(key, fallback, false)
}

// faceSize is face, returning the 512px variant when large is true (falling back to 128px).
func (s *Server) faceSize(key, fallback string, large bool) (img []byte, version string, ok bool) {
	return faceIn(liveFaces{st: s.st, large: large}, key, fallback)
}

// faceSrc is where faces are looked up: the store, one at a time (liveFaces), or its faces read
// at once, their versions alone (knownFaces).
type faceSrc interface {
	profile(key string) store.Profile
	// avatar is the image kept under key (nil where only its version is known) and its version.
	avatar(key string) (img []byte, version string, ok bool)
	// drawnSize: pixel size to draw a glyph as (0: version alone).
	drawnSize() int
}

type liveFaces struct {
	st    *store.Store
	large bool
}

func (l liveFaces) profile(key string) store.Profile { return l.st.Profile(key) }
func (l liveFaces) avatar(key string) ([]byte, string, bool) {
	img, v, ok, err := l.st.AvatarSize(key, l.large)
	return img, v, ok && err == nil
}
func (l liveFaces) drawnSize() int {
	if l.large {
		return gate.LargeAvatarSize
	}
	return gate.AvatarSize
}

// knownFaces is the store's faces read at once (store.Faces), their versions alone: a session's
// state's Face, the state "faces".
type knownFaces store.Faces

func (k knownFaces) profile(key string) store.Profile {
	return store.Profile{Avatar: k.Glyphs[key], FaceAppearance: k.Appearances[key], FaceTemplate: k.Templates[key]}
}
func (k knownFaces) avatar(key string) ([]byte, string, bool) {
	v, ok := k.Versions[key]
	return nil, v, ok
}
func (knownFaces) drawnSize() int { return 0 }

// knownFaces is the store's faces as they are now (store.Faces): none where they can't be read.
func (s *Server) knownFaces() knownFaces {
	f, err := s.st.Faces()
	if err != nil {
		s.logf("faces: %v", err)
	}
	return knownFaces(f)
}

// faceIn is face, looked up in src (two layers: own, then fallback).
func faceIn(src faceSrc, key string, fallback string) (img []byte, version string, ok bool) {
	if g := src.profile(key).Avatar; g != "" {
		if sz := src.drawnSize(); sz > 0 {
			img = glyphImage(key, g, sz, sz)
		}
		return img, "g" + shortHash(g), true
	}
	if img, v, ok := src.avatar(key); ok {
		return img, v, true
	}
	if fallback != "" {
		if img, v, ok := src.avatar(fallback); ok {
			return img, v, true
		}
	}
	return nil, "", false
}

// The first layer with a picture wins. Keep the glyph for saving a card
// from the session without rasterising its current avatar.
func agentFaceIn(src faceSrc, id string, st *api.SessionState) (img []byte, version string, from api.FaceFrom, faceGlyph string, ok bool) {
	key := store.ChannelProfileKey(id)
	p := src.profile(key)
	if img, v, ok := faceIn(src, key, ""); ok {
		return img, v, api.FaceFromOwn, p.Avatar, true
	}
	if p.FaceAppearance != "" {
		key = store.AppearanceProfileKey(p.FaceAppearance)
		if img, v, ok := faceIn(src, key, ""); ok {
			return img, v, api.FaceFromAppearance, src.profile(key).Avatar, true
		}
	}
	if p.FaceTemplate != "" {
		key = store.TemplateProfileKey(p.FaceTemplate)
	} else {
		key = store.SessionTemplateProfileKey(id)
	}
	if img, v, ok := faceIn(src, key, ""); ok {
		return img, v, api.FaceFromTemplate, src.profile(key).Avatar, true
	}
	if key := modelAvatarKey(st); key != "" {
		if img, v, ok := src.avatar(key); ok {
			return img, v, api.FaceFromModel, "", true
		}
	}
	return nil, "", api.FaceFromNone, "", false
}

// serveFace answers with an image and its version. Asked for under that version (?v=, as the
// page's address of it has it: faces.go), it is kept for good: another face has another address.
func serveFace(w http.ResponseWriter, r *http.Request, img []byte, v string) {
	h := w.Header()
	ct := http.DetectContentType(img)
	if isSVG(img) {
		ct = "image/svg+xml"
	}
	ext := "jpg"
	switch ct {
	case "image/png":
		ext = "png"
	case "image/webp":
		ext = "webp"
	case "image/svg+xml":
		ext = "svg"
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Disposition", `inline; filename="avatar.`+ext+`"`)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
	h.Set("ETag", `"`+v+`"`)
	h.Set("Cache-Control", cacheFor(r, v))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(img))
}

// cacheFor is how long an answer of version v may be kept: for good when the address carries v
// (?v=), else to be asked again each time.
func cacheFor(r *http.Request, v string) string {
	if v != "" && r.URL.Query().Get("v") == v {
		return "private, max-age=31536000, immutable"
	}
	return "private, no-cache"
}

// faceValue reads what a patch gives for a face: "" none; a glyph; else an
// image: a data: URL or base64, or (from the host's own ir) a file's path: ~/… and a whole one
// here, a relative one in dir (a session's folder, at its computer; none: refused).
func (s *Server) faceValue(c caller, v string, dir place.Place) (glyphOf string, image []byte, err error) {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return "", nil, nil
	case glyph(v):
		return v, nil, nil
	case strings.HasPrefix(v, "data:"):
		_, b64, _ := strings.Cut(v, ",")
		image, err = base64.StdEncoding.DecodeString(b64)
	case c.socket && (strings.HasPrefix(v, "/") || strings.HasPrefix(v, "~/") || strings.HasPrefix(v, "./") || strings.Contains(v, ".")):
		path, at := v, place.Place{}
		if rest, ok := strings.CutPrefix(path, "~/"); ok {
			home, _ := os.UserHomeDir()
			path = filepath.Join(home, rest)
		} else if !filepath.IsAbs(path) {
			if dir.Path == "" {
				return "", nil, fmt.Errorf("%w: %s: give the image's whole path", session.ErrBadRequest, v)
			}
			at = dir
		}
		ctx, cancel := context.WithTimeout(context.Background(), folder.BrowseTimeout)
		defer cancel()
		var fold folder.Folder
		pa, serr := s.placeID(c, at.App)
		if serr == nil {
			fold, serr = s.folder(ctx, c, pa)
		}
		var st api.DirEntry
		if serr == nil {
			if at.Path != "" {
				path = fold.Join(at.Path, path)
			}
			st, serr = fold.Stat(ctx, path)
		}
		if serr != nil || st.Type == "dir" || st.Size > gate.MaxAvatarBytes {
			return "", nil, fmt.Errorf("%w: %s: no image there of at most 2 MB (an image file here, an emoji, or a colour like #2f4f6f)", session.ErrBadRequest, v)
		}
		image, err = readAll(ctx, fold, path, gate.MaxAvatarBytes)
	default:
		image, err = base64.StdEncoding.DecodeString(v)
	}
	if err != nil || len(image) == 0 {
		return "", nil, fmt.Errorf("%w: an image (a file's path, base64), an emoji, or a colour like #2f4f6f", session.ErrBadRequest)
	}
	return "", image, nil
}

// setFace writes the face a patch gives (avatar; nil: none given) into the profile under key
// (p, changed in place). When large is true, both 128px and 512px variants are stored (for agents,
// library cards and models). It says what changed ("avatar").
func (s *Server) setFace(c caller, key string, p *store.Profile, avatar *string, dir place.Place, large bool) (what []string, err error) {
	if avatar == nil {
		return nil, nil
	}
	a, err := s.faceMade(c, *avatar, dir, large)
	if err != nil {
		return nil, err
	}
	if err := s.putFace(key, p, a); err != nil {
		return nil, err
	}
	return []string{"avatar"}, nil
}

// faceMade is the face v gives (faceValue) as it is kept: a glyph, a 128px image, or (when large
// is true) both 128px and 512px variants.
func (s *Server) faceMade(c caller, v string, dir place.Place, large bool) (sessions.Avatar, error) {
	g, img, err := s.faceValue(c, v, dir)
	if err != nil || img == nil {
		return sessions.Avatar{Glyph: g}, err
	}
	if large {
		small, big, ver, err := gate.MakeAvatarLarge(img)
		if err != nil {
			return sessions.Avatar{}, fmt.Errorf("%w: avatar: a PNG, JPEG or WebP image of at most 2 MB", session.ErrBadRequest)
		}
		return sessions.Avatar{Image: small, Large: big, Version: ver}, nil
	}
	img, ver, err := gate.MakeAvatar(img)
	if err != nil {
		return sessions.Avatar{}, fmt.Errorf("%w: avatar: a PNG, JPEG or WebP image of at most 2 MB", session.ErrBadRequest)
	}
	return sessions.Avatar{Image: img, Version: ver}, nil
}

// putFace keeps face a under key (its image and optional 512px large variant; none, none) and in
// the profile there (p, changed in place: its glyph).
func (s *Server) putFace(key string, p *store.Profile, a sessions.Avatar) error {
	if a.Image != nil {
		if len(a.Large) > 0 {
			if err := s.st.PutAvatarLarge(key, a.Image, a.Large, a.Version); err != nil {
				return err
			}
		} else if err := s.st.PutAvatar(key, a.Image, a.Version); err != nil {
			return err
		}
	} else if err := s.st.DeleteAvatar(key); err != nil {
		return err
	}
	p.Avatar = a.Glyph
	return nil
}

// persona is v as a persona is kept: its lines as written (an agent's persona is read as it was
// written into its system prompt), trimmed, at most PersonaMax characters.
func persona(v string) (string, error) {
	v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
	if len([]rune(v)) > api.PersonaMax {
		return "", fmt.Errorf("%w: persona: at most %d characters", session.ErrBadRequest, api.PersonaMax)
	}
	return v, nil
}

// ---- the cards ----

// agentProfile is the card of session id's agent.
func (s *Server) agentProfile(ctx context.Context, id string) api.Profile {
	// Its card where it runs (sessions.Sessions.Card), as its state.
	card, _ := s.ss.Card(ctx, id)
	out := api.Profile{ID: ident.AgentOf(s.self, id), Kind: api.CardKindAgent, Session: id, Name: s.ch.Shown(id), AgentName: s.ch.Name(id), Role: card.Role, Persona: card.Persona, Face: card.FaceInfo}
	st, err := s.ss.State(id)
	if err == nil {
		out.Agent, out.Status, out.Color = st.Agent, st.Status, st.Color
		out.Model = s.sessionName(st)
	}
	out.Avatar = s.AgentAvatar(id)
	return out
}

// channelProfile is the card of channel ch: its name and its own face.
func (s *Server) channelProfile(ch string) api.Profile {
	out := api.Profile{ID: ch, Kind: api.CardKindChannel, Name: s.channelName(ch)}
	if c, ok := s.ch.Channel(ch); ok && len(c.Needs) > 0 { // its newest mark
		out.Need = c.Needs[0].Need
		if len(c.Needs[0].For) > 0 {
			out.NeedFor = c.Needs[0].For
			out.NeedNames = s.needNamesOf(ch, out.NeedFor)
		}
	}
	if _, v, ok := s.channelFace(ch); ok {
		out.Avatar = "/v1/internal/channels/" + ch + "/avatar?of=channel&v=" + v
	}
	return out
}

// personProfile is the card of the login or the app id; ok false if there is none such.
// cardID is the ID a person's or an app's card is by (docs/node.md "身份"): a person or Bot of
// this node "<self>/<login>", an app its own ID, the host "local".
func (s *Server) cardID(info gate.EndpointInfo) string {
	if info.Kind != gate.KindChannel {
		return s.personID(info.ID)
	}
	return info.ID
}

// ownCard: card info is c's own: its person, or the app it speaks by (any login of it).
func (s *Server) ownCard(c caller, info gate.EndpointInfo) bool {
	return s.cardID(info) == c.ID() || info.Kind == gate.KindChannel && !info.Host() && c.App == info.ID && !c.Web()
}

// ownProfile is login id's own name and face here (personProfile: a bound pair's chosen ones).
func (s *Server) ownProfile(id string) (api.Profile, bool) {
	if info, ok := s.gate().Endpoint(id); ok {
		out := api.Profile{ID: id, Kind: api.CardKindPerson, Name: info.Name, Avatar: info.Avatar}
		if info.Kind != gate.KindPanel && !info.Host() {
			out.Kind = api.CardKindApp
		}
		return out, true
	}
	if app, login, ok := s.appLoginOf(id); ok && app != s.self && !ident.IsAgent(id) && s.st != nil {
		if row, found, err := s.st.Login(app, login); err == nil && found {
			return api.Profile{ID: id, Kind: api.CardKindPerson, Name: cmp.Or(row.Name, s.peerBoundName(id), login), Avatar: s.loginAvatarURL(app, login)}, true
		}
		name := cmp.Or(s.peerBoundName(id), s.st.Kept(usageNameKey(api.Sender(app, login))))
		face := s.loginAvatarURL(app, login)
		if name != "" || face != "" {
			return api.Profile{ID: id, Kind: api.CardKindPerson, Name: cmp.Or(name, login), Avatar: face}, true
		}
	}
	return api.Profile{}, false
}

// shares: c is in a channel session id's agent is a member of, or is that agent.
func (s *Server) shares(c caller, id string) bool {
	if c.session == id || (c.Host() && !c.byAgent()) {
		return true
	}
	for _, ch := range s.ch.Of(id) {
		if st, err := s.ss.State(ch); err == nil && s.seenBy(c, st.Session) && s.inChannel(c, ch) == nil {
			return true
		}
	}
	return false
}

// who resolves what names a member for c: an agent (its name, its ID, a session's id or the start
// of one) or a person (its ID, a login's or an app's name); an ID written short (agent:<session>,
// a bare login) a *ident.ShortError (422 bad_id, docs/node.md "身份").
func (s *Server) who(ctx context.Context, c caller, name string) (session string, person string, err error) {
	name, err = s.parseID(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if err != nil {
		return "", "", err
	}
	if id, ok := s.sessionOf(name); ok {
		name = id
	} else {
		// An archived session may still have the same name. It is addressed by ID.
		names, err := s.st.ActiveNames()
		if err != nil {
			return "", "", err
		}
		for _, n := range names {
			if strings.EqualFold(n.Name, name) {
				if id, ok := s.sessionOf(n.Member); ok {
					return id, "", nil
				}
			}
		}
		if info, ok := s.gate().Find(name); ok {
			return "", s.cardID(info), nil
		}
		if app, login, ok := s.appLoginOf(name); ok && app != s.self && !ident.IsAgent(name) && s.st != nil {
			if _, found, err := s.st.Login(app, login); err == nil && found {
				return "", s.loginID(app, login), nil
			}
		}
	}
	id, err := s.sessionArg(ctx, c, name)
	if err != nil {
		return "", "", err
	}
	st, err := s.ss.State(id)
	// An agent of a channel a guest enters: its card, not its session (guest.go).
	if err != nil || st.Channel || !s.seenBy(c, st.Session) && !s.seesUser(c, ident.AgentOf(s.self, id)) {
		return "", "", fmt.Errorf("%w: no member %q (an agent's name, a session's id, a login's name)", errNoSession, name)
	}
	return id, "", nil
}

// ---- changing a card ----

// profileNote says in channel ch that a card changed (a grey line, not counted as unread):
// member's (nick), or the channel's own (member ""). The same one changing the same card again
// before anything else is said there changes the line.
func (s *Server) profileNote(c caller, ch, member, nick string, what []string) {
	if ch == "" || len(what) == 0 {
		return
	}
	names := map[string]string{"nick": "称呼", "name": "名称", "persona": "设定", "avatar": "头像", "role": "角色"}
	var parts []string
	for _, w := range what {
		parts = append(parts, names[w])
	}
	text := "频道资料已更新：" + strings.Join(parts, "、")
	if member != "" {
		text = fmt.Sprintf("@%s 的资料已更新：%s", nick, strings.Join(parts, "、"))
	}
	ev := channel.Event{Type: "profile", Member: member, Nick: nick, What: what}
	by := s.actorOf(c)
	// The line before, if it is of the same card by the same one and nothing came after: one line.
	if end := s.ch.End(ch); end > 0 {
		if last, ok := s.ch.Get(ch, end); ok && last.Kind == channel.KindEvent && last.D.Event != nil && last.D.Event.Type == "profile" &&
			last.D.Event.Member == member && last.Author == by.ID {
			for _, w := range last.D.Event.What {
				if !slices.Contains(what, w) {
					what = append(what, w)
				}
			}
			if len(what) == len(last.D.Event.What) {
				return
			}
			_ = s.ch.Drop(ch, end)
			s.profileNote(c, ch, member, nick, what)
			return
		}
	}
	s.sat.Happened(ch, by, text, c.ID(), &ev)
}

// cardsChanged tells the pages cards changed: the cards again ("cards"), the members again; the
// faces ("avatars", which every face's address carries) only when faces did (kumo, 2026-11-16: a
// name given to one session reloaded every face in the list).
func (s *Server) cardsChanged(faces bool) {
	if faces {
		s.facesChanged()
	}
	s.hub.Set("cards", s.cardsSeq.Add(1))
	s.membersChanged()
}

// patchAgent changes the card of session id's agent as p says, for c; in: the channel it is
// said in ("": none).
var errFixedAgentName = namepool.ErrFixedName

func (s *Server) patchAgent(ctx context.Context, c caller, id, in string, p api.ProfilePatch) error {
	if p.Name != nil {
		return errFixedAgentName
	}
	if !s.shares(c, id) {
		return errNotMember
	}
	st, err := s.ss.State(id)
	if err != nil {
		return err
	}
	// A person or an app must have the right to use the session too (an agent of a channel it
	// is in need not).
	// A guest can tag a member without opening the underlying session.
	colorOnly := p.Color != nil && p == (api.ProfilePatch{Color: p.Color})
	if c.session == "" && !(colorOnly && s.guestSteers(c, id)) {
		if _, err := s.using(c, id); err != nil {
			return err
		}
	}
	var what []string
	// What its card is, where it runs (sessions.Sessions.PatchAgent): its persona and face.
	var patch sessions.AgentPatch
	if p.Color != nil {
		unlock, err := s.prepareRecolor(ctx, c, id, *p.Color, &patch)
		if err != nil {
			return err
		}
		defer unlock()
	}
	if p.Appearance != nil {
		patch.Appearance = p.Appearance
		what = append(what, "avatar")
	}
	if p.Template != nil {
		patch.Template = p.Template
		what = append(what, "role")
	}
	if p.Persona != nil {
		v, err := persona(*p.Persona)
		if err != nil {
			return err
		}
		card, err := s.ss.Card(ctx, id)
		if err != nil {
			return err
		}
		if v != card.Persona || p.Template != nil {
			patch.Persona = &v
			what = append(what, "persona")
		}
	}
	if p.Avatar != nil {
		a, err := s.faceMade(c, *p.Avatar, place.Place{App: st.Computer, Path: st.Cwd}, true)
		if err != nil {
			return err
		}
		patch.Avatar = &a
		what = append(what, "avatar")
	}
	if patch.Color != nil || patch.Template != nil || patch.Appearance != nil || patch.Persona != nil || patch.Avatar != nil {
		if err := s.ss.PatchAgent(ctx, id, patch); err != nil {
			return err
		}
		if patch.Color != nil {
			if c.session == id {
				s.relay.Own(id, "color")
			}
			s.membersChanged()
		}
	}
	if p.Packs != nil {
		if err := s.wearPacks(ident.AgentOf(s.self, id), *p.Packs); err != nil {
			return err
		}
	}
	if len(what) == 0 {
		return nil
	}
	// An agent is not told of what it changed itself.
	if c.session != "" {
		s.toldNow(c.session, ident.AgentOf(s.self, id), what...)
	}
	for _, ch := range s.noteChannels(c, id, in) {
		s.profileNote(c, ch, ident.AgentOf(s.self, id), s.ch.ShownIn(ch, id), what)
	}
	s.cardsChanged(patch.Avatar != nil || patch.Template != nil || patch.Appearance != nil)
	return nil
}

var errColor = fmt.Errorf("%w: color: a preset, #rgb, #rrggbb, rgb(r,g,b) or \"\"", session.ErrBadRequest)

// noteChannels are the channels a change to session id's agent's card is said in: in, if it
// is one the agent is in; else the one c's agent works in, if the agent is there; else every
// channel of several it is in.
func (s *Server) noteChannels(c caller, id, in string) []string {
	for _, ch := range []string{in, s.hereOf(c)} {
		if ch != "" && s.ch.In(ch, id) {
			return []string{ch}
		}
	}
	return s.ch.Of(id)
}

// patchChannel changes the card of channel ch as p says, for c.
func (s *Server) patchChannel(ctx context.Context, c caller, ch string, p api.ChannelPatch) error {
	if err := s.inChannel(c, ch); err != nil {
		return err
	}
	var what []string
	change := api.SessionPatch{Cwd: p.Cwd}
	if name := p.Name; name != nil && strings.TrimSpace(*name) != "" && *name != s.channelName(ch) {
		change.Name = new(strings.TrimSpace(*name))
		what = append(what, "name")
	}
	if change.Cwd != nil || change.Name != nil {
		if err := s.patchAs(ctx, c, ch, change); err != nil {
			return err
		}
	}
	if p.Need != nil {
		// A state said (ir channel need): its work no more going on past its turn.
		if me := cmp.Or(c.session, c.Session); me != "" {
			s.relay.MarkChannelState(me, ch)
			s.goesOn(me, "")
		}
		if err := s.setChannelNeed(c, ch, *p.Need, ""); err != nil {
			return err
		}
	}
	key := store.ChannelProfileKey(ch)
	prof := s.st.Profile(key)
	var dir place.Place
	if st, err := s.ss.State(ch); err == nil {
		dir = place.Place{App: st.Computer, Path: st.Cwd}
	}
	faces, err := s.setFace(c, key, &prof, p.Avatar, dir, false)
	if err != nil {
		return err
	}
	what = append(what, faces...)
	if err := s.st.SetProfile(key, prof); err != nil {
		return err
	}
	if len(what) == 0 {
		return nil
	}
	if c.session != "" {
		s.toldNow(c.session, "channel:"+ch, what...)
	}
	if _, is := s.ch.Channel(ch); is {
		s.profileNote(c, ch, "", "", what)
	}
	s.cardsChanged(len(faces) > 0)
	return nil
}

// setChannelNeedFor sets or clears ch's mark of session by ("" a person's: a clear clears all).
func (s *Server) setChannelNeedFor(ch string, seq int64, need, by string, needFor []string) error {
	changed, err := s.ch.SetNeed(ch, need, by, needFor, &seq)
	if err != nil {
		return err
	}
	if changed {
		s.publishNeedNow()
	}
	return nil
}

func (s *Server) autoNeedRecipients(c caller, ch string) []string {
	var prevSeq int64
	if chInfo, ok := s.ch.Channel(ch); ok {
		prevSeq = chInfo.NeedSeq
	}
	if prevSeq == 0 {
		prevSeq = s.st.ChannelLastSaidBeforeLastUser(ch)
	}
	return s.needRecipients(c, ch, prevSeq)
}

func (s *Server) setChannelNeed(c caller, ch, rawNeed, to string) error {
	need := head(rawNeed, 200)
	var needFor []string
	if need != "" {
		if to != "" {
			if target := s.resolveNeedTarget(to); target != "" {
				needFor = []string{target}
			}
		}
		if len(needFor) == 0 {
			needFor = s.autoNeedRecipients(c, ch)
		}
	}
	return s.setChannelNeedFor(ch, 0, need, cmp.Or(c.session, c.Session), needFor)
}

// resolveNeedTarget matches a target name or member ID against approved people.
func (s *Server) resolveNeedTarget(to string) string {
	to = strings.TrimSpace(to)
	if to == "" {
		return ""
	}
	for _, p := range s.persons() {
		if strings.EqualFold(p.member, to) || strings.EqualFold(p.name, to) || strings.EqualFold(p.login, to) {
			return p.member
		}
	}
	return ""
}

func (s *Server) waitPersonOf(ch, member string) channel.WaitWho {
	who := channel.WaitWho{ID: member, Kind: "person"}
	if names := s.needNamesOf(ch, []string{member}); len(names) > 0 {
		who.Name = names[0]
	}
	if p, ok := s.personProfile(member); ok {
		if who.Name == "" {
			who.Name = p.Name
		}
		who.Avatar = p.Avatar
	} else if !ident.IsAgent(member) {
		if app, login, ok := s.appLoginOf(member); ok {
			if app == s.self {
				if p, ok := s.personProfile(login); ok {
					if who.Name == "" {
						who.Name = p.Name
					}
					who.Avatar = p.Avatar
				}
			} else {
				who.Avatar = s.loginAvatarURL(app, login)
			}
		}
	}
	if who.Name == "" {
		who.Name = member
	}
	return who
}

// planStatus computes recipients without changing a channel. A rejected
// message must not clear a need or mark the current turn complete.
func (s *Server) planStatus(ch, session, body string, st satori.TurnStatus) relay.StatusPlan {
	c := caller{session: session}
	need := head(st.Need, 200)
	var needFor []string
	plan := relay.StatusPlan{Apply: func(seq int64) {
		if err := s.setChannelNeedFor(ch, seq, need, session, needFor); err != nil {
			s.logf("channel %s: set turn need: %v", ch, err)
		}
	}}
	if need == "" && len(st.Waits) == 0 {
		if st.Working {
			plan.Wait = &channel.WaitNote{Working: true}
		}
		return plan
	}
	var agents []deliver.Agent
	if s.relay != nil {
		allAgents, _ := s.relay.Agents(ch)
		for _, a := range allAgents {
			if a.Session != session {
				agents = append(agents, a)
			}
		}
	}
	people := s.persons()
	var inChPeople []person
	if chState, err := s.ss.State(ch); err == nil {
		for _, p := range people {
			if _, in := s.personSees(p, chState.Session); in {
				inChPeople = append(inChPeople, p)
			}
		}
	}

	agentByMember := map[string]deliver.Agent{}
	var agentMentions []deliver.Mention
	for _, a := range agents {
		agentByMember[a.Member] = a
		agentMentions = append(agentMentions, deliver.Mention{Name: a.Call, ID: a.Member, Platform: a.Platform})
	}
	personByMember := map[string]person{}
	buildPersonMentions := func(ps []person) []deliver.Mention {
		ms := make([]deliver.Mention, 0, len(ps))
		for _, p := range ps {
			personByMember[p.member] = p
			plat := ""
			if s.relay != nil {
				plat = s.relay.Platform(p.member)
			}
			ms = append(ms, deliver.Mention{Name: p.name, ID: p.member, Platform: plat})
		}
		return ms
	}
	inChPersonMentions := buildPersonMentions(inChPeople)
	allPersonMentions := buildPersonMentions(people)

	var targets []channel.WaitWho
	targetIdx := map[string]int{}
	appendSummary := func(prev, add string) string {
		add = head(strings.TrimSpace(add), 200)
		if add == "" {
			return prev
		}
		if prev == "" || prev == add {
			return cmp.Or(prev, add)
		}
		for _, part := range strings.Split(prev, "；") {
			if part == add {
				return prev
			}
		}
		return head(prev+"；"+add, 200)
	}
	joinDistinct := func(items []string) string {
		var joined string
		for _, it := range items {
			joined = appendSummary(joined, it)
		}
		return joined
	}

	addAgent := func(a deliver.Agent, summary string) {
		if a.Session == "" || a.Session == session {
			return
		}
		if idx, ok := targetIdx[a.Member]; ok {
			targets[idx].Text = appendSummary(targets[idx].Text, summary)
			return
		}
		targetIdx[a.Member] = len(targets)
		plan.Agents = append(plan.Agents, a.Session)
		w := channel.WaitWho{
			ID:     a.Member,
			Name:   cmp.Or(a.Call, a.Session),
			Kind:   "agent",
			Avatar: s.AgentAvatar(a.Session),
			Text:   head(strings.TrimSpace(summary), 200),
		}
		if ast, err := s.ss.State(a.Session); err == nil {
			w.Color = string(ast.Color)
		}
		targets = append(targets, w)
	}
	addPerson := func(p person, summary string) {
		if p.member == "" {
			return
		}
		if idx, ok := targetIdx[p.member]; ok {
			targets[idx].Text = appendSummary(targets[idx].Text, summary)
			return
		}
		targetIdx[p.member] = len(targets)
		needFor = append(needFor, p.member)
		w := s.waitPersonOf(ch, p.member)
		w.Text = head(strings.TrimSpace(summary), 200)
		targets = append(targets, w)
	}
	addMention := func(m deliver.Mention, summary string) {
		if a, ok := agentByMember[m.ID]; ok {
			addAgent(a, summary)
			return
		}
		if p, ok := personByMember[m.ID]; ok {
			addPerson(p, summary)
		}
	}

	inChMentions := append(slices.Clone(agentMentions), inChPersonMentions...)
	allMentions := append(slices.Clone(agentMentions), allPersonMentions...)

	resolveByID := func(id string) (*deliver.Agent, *person) {
		for i := range agents {
			if agents[i].Member == id || agents[i].Session == id {
				return &agents[i], nil
			}
		}
		// A bound pair is one person, by its login here (persons): the other's ID names it too.
		one := s.oneID(id)
		for i := range people {
			p := &people[i]
			if p.member == id || p.member == one || p.id == id || (p.login != "" && p.login == id) {
				return nil, p
			}
		}
		return nil, nil
	}
	resolveByName := func(name, plat string, hasPlat bool) (deliver.Mention, bool, int) {
		found := deliver.Matches(inChMentions, name, plat, hasPlat)
		if len(found) == 0 {
			found = deliver.Matches(allMentions, name, plat, hasPlat)
		}
		if len(found) == 0 && !hasPlat {
			for _, p := range people {
				if strings.EqualFold(p.login, name) || strings.EqualFold(p.member, name) {
					found = append(found, deliver.Mention{ID: p.member})
				}
			}
		}
		if len(found) == 1 {
			return found[0], true, 1
		}
		if !hasPlat {
			var locals []deliver.Mention
			for _, m := range found {
				if m.Platform == "" {
					locals = append(locals, m)
				}
			}
			if len(locals) == 1 {
				return locals[0], true, 1
			}
		}
		return deliver.Mention{}, false, len(found)
	}

	var unsure []string // those missing as people are told of them
	var missingSummaries, namelessSummaries []string
	for _, wt := range st.Waits {
		if wt.ID != "" {
			if a, p := resolveByID(wt.ID); a != nil {
				addAgent(*a, wt.Wait)
			} else if p != nil {
				addPerson(*p, wt.Wait)
			} else {
				plan.Missing, unsure = append(plan.Missing, wt.ID), append(unsure, wt.ID)
				if wt.Wait != "" {
					missingSummaries = append(missingSummaries, wt.Wait)
				}
			}
			continue
		}
		if wt.Name == "" {
			if wt.Wait != "" {
				namelessSummaries = append(namelessSummaries, wt.Wait)
			}
			continue
		}
		if m, ok, nFound := resolveByName(wt.Name, wt.Platform, wt.HasPlatform); ok {
			addMention(m, wt.Wait)
		} else {
			who := wt.Name
			if wt.HasPlatform && nFound == 0 {
				// Told where the channel has that name, never handed on there by guess.
				who += "（平台 " + cmp.Or(wt.Platform, "本机") + " 无此成员"
				var at []string
				for _, m := range deliver.Matches(inChMentions, wt.Name, "", false) {
					at = append(at, cmp.Or(m.Platform, "本机"))
				}
				if len(at) > 0 {
					who += "，频道内同名成员：" + strings.Join(at, "、")
				}
				who += "）"
			}
			plan.Missing, unsure = append(plan.Missing, wt.Name), append(unsure, who)
			if wt.Wait != "" {
				missingSummaries = append(missingSummaries, wt.Wait)
			}
		}
	}
	namelessText := cmp.Or(joinDistinct(namelessSummaries), head(st.Need, 200))
	// If a status tag omitted name/id, bind the handoff to the member(s) addressed with <at .../>
	// in the message body before falling back to historical speakers.
	if len(targets) == 0 && len(plan.Missing) == 0 && body != "" {
		var bodyAgents []deliver.Agent
		var bodyPeople []person
		for _, el := range satori.Ats(body) {
			if el.Attr("type") == "all" || el.Attr("role") != "" {
				continue
			}
			if id := strings.TrimSpace(el.Attr("id")); id != "" {
				if a, p := resolveByID(id); a != nil {
					bodyAgents = append(bodyAgents, *a)
				} else if p != nil {
					bodyPeople = append(bodyPeople, *p)
				}
				continue
			}
			if name := strings.TrimSpace(el.Attr("name")); name != "" {
				if m, ok, _ := resolveByName(name, strings.TrimSpace(el.Attr("platform")), el.Has("platform")); ok {
					if a, isAgent := agentByMember[m.ID]; isAgent {
						bodyAgents = append(bodyAgents, a)
					} else if p, isPerson := personByMember[m.ID]; isPerson {
						bodyPeople = append(bodyPeople, p)
					}
				}
			}
		}
		for _, p := range bodyPeople {
			addPerson(p, namelessText)
		}
		for _, a := range bodyAgents {
			addAgent(a, namelessText)
		}
	}
	var personTexts, agentTexts []string
	for _, t := range targets {
		if t.Text == "" {
			continue
		}
		if t.Kind == "agent" {
			agentTexts = append(agentTexts, t.Text)
		} else {
			personTexts = append(personTexts, t.Text)
		}
	}
	humanNeed := joinDistinct(personTexts)
	if humanNeed == "" && len(targets) == 0 {
		humanNeed = namelessText
	}
	// The final reply has no sender to retry a misspelled handoff. Tell
	// the people following the turn and make the intended target explicit.
	if len(plan.Missing) > 0 {
		extra := cmp.Or(joinDistinct(missingSummaries), humanNeed, namelessText)
		msg := "未能确定交接对象 " + strings.Join(unsure, "、")
		if extra != "" {
			msg += "。" + extra
		}
		need = head(msg, 200)
	} else if len(needFor) > 0 {
		need = head(cmp.Or(humanNeed, "等待回复"), 200)
	} else if len(targets) == 0 {
		need = head(cmp.Or(humanNeed, "等待回复"), 200)
	} else {
		need = ""
	}
	if len(targets) == 0 || len(plan.Missing) > 0 {
		for _, m := range s.autoNeedRecipients(c, ch) {
			if _, exists := targetIdx[m]; !exists {
				targetIdx[m] = len(targets)
				needFor = append(needFor, m)
				w := s.waitPersonOf(ch, m)
				if len(plan.Missing) == 0 {
					w.Text = need
				}
				targets = append(targets, w)
			}
		}
		if len(needFor) > 0 && need == "" {
			need = "等待回复"
		}
	}
	waitText := need
	if waitText == "" && len(agentTexts) > 0 {
		waitText = head(agentTexts[0], 200)
	}
	plan.Wait = &channel.WaitNote{Text: waitText, Targets: targets}
	return plan
}

func (s *Server) patchPerson(c caller, p api.ProfilePatch) error {
	if p.Color != nil {
		return agentcolor.ErrInvalidColor
	}
	if !s.inPerson(c) {
		return &access.Denied{What: "changing another person's card", Rule: "a person's card is their own to change"}
	}
	if p.Packs != nil {
		return s.wearPacks(s.memberOf(c), *p.Packs)
	}
	return nil
}

// ---- handlers ----

func (s *Server) selfGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.session == "" {
		p, _ := s.personProfile(c.ID())
		p.Mine = true
		reply(w, http.StatusOK, api.Self{Profile: p})
		return
	}
	reply(w, http.StatusOK, s.selfOf(c.session))
}

// ranAway is POST /v1/internal/self/ran-away: a build or a test ran on the computer the calling
// agent runs at (its hook: cli.runClaudeHook). Where the folder of the channel its turn is for is
// on another, as the channel's words name it (relayFacts.Guild), it is told so once a turn.
func (s *Server) ranAway(w http.ResponseWriter, r *http.Request) {
	id, out := callerOf(r).session, api.RanAway{}
	if call, ok := s.route.WorkChannel(id); ok && call.Ir == "" {
		app, _ := relayHost{s}.Far(id)
		if app == "" {
			app, _, _ = s.base(callerOf(r))
		}
		g, _ := relayFacts{s}.Guild(call.Channel)
		if at, _, ok := place.Split(g.Folder); ok && at != s.placePrefix(app) {
			if told, _ := s.toldAway.Swap(id, call.Turn); told != call.Turn {
				out.Line = assemble.RanAway(at)
			}
		}
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) selfPatch(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	var p api.ProfilePatch
	if !readJSON(w, r, &p) {
		return
	}
	if c.session == "" {
		if p.Name != nil && s.agentAsks(c) {
			s.error(w, r, errFixedAgentName)
			return
		}
		if err := s.patchPerson(c, p); err != nil {
			s.error(w, r, err)
			return
		}
		out, _ := s.personProfile(c.ID())
		out.Mine = true
		reply(w, http.StatusOK, out)
		return
	}
	if err := s.patchAgent(r.Context(), c, c.session, r.URL.Query().Get("channel"), p); err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, s.agentProfile(r.Context(), c.session))
}

// profileFault answers with an error of a card's change.

// memberAccessOf returns person's effective access on this node ("host" for a local login, or
// "link:<id>" for a linked peer's login), plus whether c may change it in place on the card.
func (s *Server) memberAccessOf(c caller, person string) *api.MemberAccess {
	node, _, ok := ident.Login(person)
	if !ok || s.st == nil {
		return nil
	}
	if node == s.self {
		m, err := s.st.AccessList(store.Host)
		if err != nil {
			return nil
		}
		isMaster := m.Master != "" && person == m.Master
		a, row := m.Users[person]
		if isMaster {
			a = fullAccess
		} else if !row {
			a = hostDefault
		}
		return &api.MemberAccess{
			Machine: store.Host,
			Master:  isMaster,
			Admin:   a.Admin,
			Bash:    a.Bash,
			All:     a.All,
			Guilds:  a.Guilds,
			Harness: a.Harness,
			Manage:  s.canManageAccess(c, store.Host, person, m),
		}
	}
	l, ok := s.linkOfWhose(node)
	if !ok || l.App != node {
		return nil
	}
	machine := "link:" + l.ID
	m, err := s.st.AccessList(machine)
	if err != nil {
		return nil
	}
	a, exact := m.Users[person]
	if !exact {
		a = m.Users[ident.People(node)]
	}
	return &api.MemberAccess{
		Machine: machine,
		Admin:   a.Admin,
		Bash:    a.Bash,
		All:     a.All,
		Guilds:  a.Guilds,
		Harness: a.Harness,
		Manage:  s.canManageAccess(c, machine, person, m),
	}
}

func (s *Server) memberCardGet(w http.ResponseWriter, r *http.Request) {
	if s.nodeMember(w, r) {
		return
	}
	c := callerOf(r)
	id, person, err := s.who(r.Context(), c, r.PathValue("who"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	// A guest: a card of who shares a channel with it alone (guest.go).
	if who := cmp.Or(person, ident.AgentOf(s.self, id)); !s.nonGuest(c) && !s.seesUser(c, who) {
		s.error(w, r, errNoSession)
		return
	}
	if person != "" {
		p, _ := s.personProfile(person)
		p.Mine = !c.byAgent() && person == c.ID()
		reply(w, http.StatusOK, api.MemberCard{Profile: p, Said: s.saidBy(c, person, ""), Access: s.memberAccessOf(c, person)})
		return
	}
	p := s.agentProfile(r.Context(), id)
	p.Mine = s.shares(c, id)
	out := api.MemberCard{Profile: p, Said: s.saidBy(c, ident.AgentOf(s.self, id), id)}
	for _, mc := range s.selfChannels(id, 8) {
		if st, err := s.ss.State(mc.Channel); err == nil && s.seenBy(c, st.Session) {
			out.Channels = append(out.Channels, mc)
		}
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) memberCardPatch(w http.ResponseWriter, r *http.Request) {
	if s.nodeMember(w, r) {
		return
	}
	c := callerOf(r)
	id, person, err := s.who(r.Context(), c, r.PathValue("who"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	var p api.ProfilePatch
	if !readJSON(w, r, &p) {
		return
	}
	if person != "" {
		if !s.inPerson(c) || person != c.ID() {
			s.forbid(w, r, &access.Denied{What: "changing another person's card", Rule: "a person's card is their own to change"})
			return
		}
		if err := s.patchPerson(c, p); err != nil {
			s.error(w, r, err)
			return
		}
		out, _ := s.personProfile(person)
		out.Mine = true
		reply(w, http.StatusOK, out)
		return
	}
	in := r.URL.Query().Get("channel")
	if err := s.patchAgent(r.Context(), c, id, in, p); err != nil {
		s.error(w, r, err)
		return
	}
	out := s.agentProfile(r.Context(), id)
	out.Mine = true
	reply(w, http.StatusOK, out)
}

// channelArg is the channel {id} names for c, as seeingChannel.
func (s *Server) channelArg(c caller, id string) (string, error) {
	ch, _, err := s.seeingChannel(c, id)
	return ch, err
}

func (s *Server) channelProfileGet(w http.ResponseWriter, r *http.Request) {
	if s.nodeChannel(w, r, "profile") {
		return
	}
	c := callerOf(r)
	ch, err := s.channelArg(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	p := s.channelProfile(ch)
	p.Mine = s.inChannel(c, ch) == nil
	reply(w, http.StatusOK, p)
}

func (s *Server) channelProfilePatch(w http.ResponseWriter, r *http.Request) {
	if s.nodeChannel(w, r, "") {
		return
	}
	c := callerOf(r)
	ch, err := s.channelArg(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	var p api.ChannelPatch
	if !readJSON(w, r, &p) {
		return
	}
	if err := s.patchChannel(r.Context(), c, ch, p); err != nil {
		s.error(w, r, err)
		return
	}
	out := s.channelProfile(ch)
	out.Mine = true
	reply(w, http.StatusOK, out)
}

// ---- what an agent is told of itself ----

func head(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

// selfChannels are the channels session id's agent is a member of, those it spoke in last first,
// at most limit: when it last spoke there, who else spoke around then, the head of what it said.
func (s *Server) selfChannels(id string, limit int) []api.MeChannel {
	me := ident.AgentOf(s.self, id)
	var out []api.MeChannel
	for _, ch := range s.ch.Of(id) {
		mc := api.MeChannel{Channel: ch, Name: s.channelName(ch)}
		if seq := s.st.ChannelLastBy(ch, me); seq > 0 {
			if m, ok := s.ch.Get(ch, seq); ok {
				mc.At, mc.Last = m.At, head(satori.AtWords(m.Text, s.nameOfID), 60)
			}
			_, by := s.relay.Agents(ch)
			around, _ := s.ch.Between(ch, max(0, seq-12), seq+6, 40)
			for _, m := range around {
				if m.Author == me || (m.Kind != channel.KindUser && m.Kind != channel.KindSaid) {
					continue
				}
				if w := relay.WhoOf(m, by); !slices.Contains(mc.With, w) && len(mc.With) < 4 {
					mc.With = append(mc.With, w)
				}
			}
		}
		out = append(out, mc)
	}
	slices.SortStableFunc(out, func(a, b api.MeChannel) int { return cmp.Compare(b.At, a.At) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// selfBefore are the contexts session id had before it was cleared, the latest first.
func (s *Server) selfBefore(id string, limit int) []api.MeBefore {
	var out []api.MeBefore
	for _, b := range s.st.Before(id, limit) {
		mb := api.MeBefore{Session: b.Session, At: b.At}
		if ms, err := s.ch.List(b.Session, 0, 0, 2000); err == nil {
			for _, m := range ms {
				if m.Kind != channel.KindUser {
					continue
				}
				if mb.Turns == 0 {
					mb.First = head(satori.AtWords(m.Text, s.nameOfID), 60)
				}
				mb.Turns++
			}
		}
		out = append(out, mb)
	}
	return out
}

// selfOf is what session id's agent is told of itself.
func (s *Server) selfOf(id string) api.Self {
	p := s.agentProfile(context.Background(), id)
	p.Mine = true
	return api.Self{Profile: p, Channels: s.selfChannels(id, 8), Before: s.selfBefore(id, 3)}
}

// ---- recall ----

// recallChannels are the channels recall reads for session id's agent: those it is a member
// of; all (or no session): every channel c sees, of the list as it was last told to the pages
// (state "list"; made again it took a tenth of a second at 300 channels, at each key typed).
func (s *Server) recallChannels(c caller, id string, all bool) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(ch string) {
		if !seen[ch] {
			seen[ch] = true
			out = append(out, ch)
		}
	}
	if id != "" {
		for _, ch := range s.ch.Of(id) {
			add(ch)
		}
	}
	if all || id == "" {
		var list []api.Session
		if json.Unmarshal(s.hub.Get("list"), &list) == nil {
			for _, ss := range list {
				// A session is no channel: its words are in those that called it (docs/route.md).
				if _, is := s.ch.Channel(ss.ID); is && ss.Channel && !seen[ss.ID] && s.seenBy(c, ss) {
					add(ss.ID)
				}
			}
		}
	}
	return out
}

// recall is POST /v1/internal/recall: what an agent's ir recall and the page's search ask
// (api.Recall). The messages are one query over the index (channel.Find), not one for each
// channel.
func (s *Server) recall(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	var req api.Recall
	if !readJSON(w, r, &req) {
		return
	}
	q := strings.TrimSpace(req.Q)
	if q == "" {
		refuse(w, fault.BadRequest, "q: the words to look for")
		return
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 12
	}
	limit = min(limit, api.RecallMax)
	out := []api.RecallHit{}
	found, err := s.findBy(s.recallChannels(c, c.session, req.All), q, req.By, req.Before, limit)
	if err != nil {
		s.error(w, r, err)
		return
	}
	// Each channel's name and agents once, however many of its messages are found.
	type about struct {
		name string
		by   map[string]channel.Member
	}
	chans := map[string]about{}
	for _, m := range found {
		a, ok := chans[m.Channel]
		if !ok {
			_, by := s.relay.Agents(m.Channel)
			a = about{s.channelName(m.Channel), by}
			chans[m.Channel] = a
		}
		out = append(out, api.RecallHit{Kind: "message", Channel: m.Channel, Name: a.name, Seq: m.Seq, Who: relay.WhoOf(m.Message, a.by), At: m.At, Head: excerpt(s.MaskText(m.Text), q, 120),
			Get: fmt.Sprintf("ir read %s %d", m.Channel, m.Seq), Key: m.Key})
	}
	reply(w, http.StatusOK, out)
}

// findBy is channel.Find of the messages said by by (satori.Service.SaidBy; "" anyone).
func (s *Server) findBy(channels []string, q, by string, before int64, limit int) ([]channel.Found, error) {
	if by = strings.TrimSpace(by); by == "" {
		return s.ch.Find(channels, q, before, limit)
	}
	const page = 200
	is, out := s.sat.SaidBy(by), []channel.Found{}
	for {
		found, err := s.ch.Find(channels, q, before, page)
		if err != nil {
			return nil, err
		}
		for _, m := range found {
			if is(m.Message) {
				if out = append(out, m); len(out) == limit {
					return out, nil
				}
			}
		}
		if len(found) < page {
			return out, nil
		}
		before = found[len(found)-1].Key
	}
}

// excerpt is text in one line, at most n characters of it, around the first of the words of q
// it has (the first of a word's characters, for one of CJK it has only in part): its start
// where none is found; "…" where it is cut.
func excerpt(text, q string, n int) string {
	rs := []rune(strings.Join(strings.Fields(text), " "))
	if len(rs) <= n {
		return string(rs)
	}
	low := make([]rune, len(rs))
	for i, r := range rs {
		low[i] = unicode.ToLower(r)
	}
	at := -1
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		ws := []rune(w)
		i := runeIndex(low, ws)
		if i < 0 && len(ws) > 2 && unicode.Is(unicode.Han, ws[0]) {
			i = runeIndex(low, ws[:2]) // found by two of its characters (search.Query)
		}
		if i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	from := 0
	if at > n/4 {
		from = min(at-n/4, len(rs)-n)
	}
	cut := string(rs[from : from+n])
	if from > 0 {
		cut = "…" + cut
	}
	if from+n < len(rs) {
		cut += "…"
	}
	return cut
}

// runeIndex is where w first is in rs; -1 nowhere.
func runeIndex(rs, w []rune) int {
	for i := 0; i+len(w) <= len(rs); i++ {
		if slices.Equal(rs[i:i+len(w)], w) {
			return i
		}
	}
	return -1
}

// saidBy are the last things member said in the channels c sees: an agent's (session id: the
// channels it is a member of), a person's (the channels c's agent is a member of, else none).
func (s *Server) saidBy(c caller, member, id string) []api.RecallHit {
	var chs []string
	if id != "" {
		chs = s.ch.Of(id)
	} else if c.session != "" {
		chs = s.ch.Of(c.session)
	}
	var out []api.RecallHit
	for _, ch := range chs {
		st, err := s.ss.State(ch)
		if err != nil || !s.seenBy(c, st.Session) {
			continue
		}
		ms, err := s.ch.List(ch, 0, 0, 200)
		if err != nil {
			continue
		}
		n := 0
		for i := len(ms) - 1; i >= 0 && n < 2; i-- {
			m := ms[i]
			if m.Gone || (m.Kind != channel.KindUser && m.Kind != channel.KindSaid) {
				continue
			}
			if m.Author != member && !strings.HasSuffix(member, "/"+m.Author) && m.Author != strings.TrimSuffix(member, "/*") {
				continue
			}
			out = append(out, api.RecallHit{Kind: "message", Channel: ch, Name: s.channelName(ch), Seq: m.Seq, At: m.At, Head: head(s.MaskText(m.Text), 120)})
			n++
		}
	}
	slices.SortStableFunc(out, func(a, b api.RecallHit) int { return cmp.Compare(b.At, a.At) })
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

// ---- what an agent was told of the cards ----

// toldNow: session's agent changed what of the card key ("agent:<id>", "channel:<id>") itself:
// what it knows already, kept in its ledgers so that it is not told it back (docs/inputs.md).
func (s *Server) toldNow(session, key string, what ...string) {
	if key == ident.AgentOf(s.self, session) {
		s.relay.Own(session, what...)
	} else if ch, ok := strings.CutPrefix(key, "channel:"); ok {
		s.relay.OwnChannel(session, ch)
	}
}
