package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kumoSleeping/iridium/internal/satori"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/access"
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
	mux.HandleFunc("GET /v1/internal/members/{who}", s.memberCardGet)
	mux.HandleFunc("PATCH /v1/internal/members/{who}", s.nonGuestOr(s.itselfOrLinked("who"), s.memberCardPatch))
	mux.HandleFunc("GET /v1/internal/channels/{id}/profile", s.channelProfileGet)
	mux.HandleFunc("PATCH /v1/internal/channels/{id}", s.nonGuestOr(s.guestHereOr(s.itself("id")), s.channelProfilePatch))
	mux.HandleFunc("POST /v1/internal/recall", s.recall)
	mux.HandleFunc("POST /v1/internal/remember", s.remember)
	mux.HandleFunc("GET /v1/internal/memory", s.nonGuestOr(s.ownMemory, s.memoryGet))
	mux.HandleFunc("DELETE /v1/internal/memory/{id}", s.nonGuestOr(s.anAgent, s.memoryDelete))
	s.roleRoutes(mux)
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
	return faceIn(liveFaces{s.st}, key, fallback)
}

// faceSrc is where faces are looked up: the store, one at a time (liveFaces), or its faces read
// at once, their versions alone (knownFaces).
type faceSrc interface {
	profile(key string) store.Profile
	// avatar is the image kept under key (nil where only its version is known) and its version.
	avatar(key string) (img []byte, version string, ok bool)
	// drawn: a glyph is drawn as an image (else its version alone).
	drawn() bool
}

type liveFaces struct{ st *store.Store }

func (l liveFaces) profile(key string) store.Profile { return l.st.Profile(key) }
func (l liveFaces) avatar(key string) ([]byte, string, bool) {
	img, v, ok, err := l.st.Avatar(key)
	return img, v, ok && err == nil
}
func (liveFaces) drawn() bool { return true }

// knownFaces is the store's faces read at once (store.Faces), their versions alone: a session's
// state's Face, the state "faces".
type knownFaces store.Faces

func (k knownFaces) profile(key string) store.Profile { return store.Profile{Avatar: k.Glyphs[key]} }
func (k knownFaces) avatar(key string) ([]byte, string, bool) {
	v, ok := k.Versions[key]
	return nil, v, ok
}
func (knownFaces) drawn() bool { return false }

// knownFaces is the store's faces as they are now (store.Faces): none where they can't be read.
func (s *Server) knownFaces() knownFaces {
	f, err := s.st.Faces()
	if err != nil {
		s.logf("faces: %v", err)
	}
	return knownFaces(f)
}

// faceIn is face, looked up in src.
func faceIn(src faceSrc, key string, fallback string) (img []byte, version string, ok bool) {
	if g := src.profile(key).Avatar; g != "" {
		if src.drawn() {
			img = glyphImage(key, g, gate.AvatarSize, gate.AvatarSize)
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

// serveFace answers with an image and its version. Asked for under that version (?v=, as the
// page's address of it has it: faces.go), it is kept for good: another face has another address.
func serveFace(w http.ResponseWriter, r *http.Request, img []byte, v string) {
	h := w.Header()
	ct := http.DetectContentType(img)
	if bytes.HasPrefix(img, []byte("<svg")) {
		ct = "image/svg+xml"
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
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
		pa, serr := s.placeID(caller{}, at.App)
		if serr == nil {
			fold, serr = s.folder(ctx, caller{}, pa)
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
// (p, changed in place); extra: another key its image is kept under too (a session's model's).
// It says what changed ("avatar").
func (s *Server) setFace(c caller, key string, p *store.Profile, avatar *string, dir place.Place, extra string) (what []string, err error) {
	if avatar == nil {
		return nil, nil
	}
	a, err := s.faceMade(c, *avatar, dir)
	if err != nil {
		return nil, err
	}
	if err := s.putFace(key, p, a, extra); err != nil {
		return nil, err
	}
	return []string{"avatar"}, nil
}

// faceMade is the face v gives (faceValue) as it is kept: a glyph, or an image made a face.
func (s *Server) faceMade(c caller, v string, dir place.Place) (sessions.Avatar, error) {
	g, img, err := s.faceValue(c, v, dir)
	if err != nil || img == nil {
		return sessions.Avatar{Glyph: g}, err
	}
	img, ver, err := gate.MakeAvatar(img)
	if err != nil {
		return sessions.Avatar{}, fmt.Errorf("%w: avatar: a PNG, JPEG or WebP image of at most 2 MB", session.ErrBadRequest)
	}
	return sessions.Avatar{Image: img, Version: ver}, nil
}

// putFace keeps face a under key (its image; none, none) and in the profile there (p, changed in
// place: its glyph); extra: another key its image is kept under too (a session's model's).
func (s *Server) putFace(key string, p *store.Profile, a sessions.Avatar, extra string) error {
	if a.Image != nil {
		for _, at := range []string{key, extra} {
			if at == "" {
				continue
			}
			if err := s.st.PutAvatar(at, a.Image, a.Version); err != nil {
				return err
			}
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
	out := api.Profile{ID: store.AgentMember(id), Kind: api.CardKindAgent, Session: id, Name: s.ch.Shown(id), AgentName: s.ch.Name(id), Persona: card.Persona}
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
	if _, v, ok := s.channelFace(ch); ok {
		out.Avatar = "/v1/internal/channels/" + ch + "/avatar?of=channel&v=" + v
	}
	return out
}

// personProfile is the card of the login or the app id; ok false if there is none such.
func (s *Server) personProfile(id string) (api.Profile, bool) {
	info, ok := s.gate().Endpoint(id)
	if !ok {
		return api.Profile{}, false
	}
	out := api.Profile{ID: id, Kind: api.CardKindPerson, Name: info.Name, Avatar: info.Avatar}
	if info.Kind != gate.KindPanel && !info.Host() {
		out.Kind = api.CardKindApp
	}
	return out, true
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

// who resolves what names a member for c: an agent (its name, "agent:<session>", a session's
// id or the start of one) or a person (a login's or an app's id or name).
func (s *Server) who(ctx context.Context, c caller, name string) (session string, person string, err error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	if id, ok := store.SessionOfMember(name); ok {
		name = id
	} else {
		// An agent by its name: one alone (two may have one name).
		names, _ := s.st.AgentNames()
		var by []string
		for id, n := range names {
			if strings.EqualFold(n, name) {
				by = append(by, id)
			}
		}
		if len(by) > 1 {
			slices.Sort(by)
			for i, id := range by {
				by[i] = store.AgentMember(id)
			}
			return "", "", fmt.Errorf("%w: %d agents go by %q: %s; name one by its id", errNoSession, len(by), name, strings.Join(by, ", "))
		}
		if len(by) == 1 {
			return by[0], "", nil
		}
		if _, login, ok := strings.Cut(name, "/"); ok && login != "*" {
			name = login
		}
		if info, ok := s.gate().Find(name); ok {
			return "", info.ID, nil
		}
	}
	id, err := s.sessionArg(ctx, c, name)
	if err != nil {
		return "", "", err
	}
	st, err := s.ss.State(id)
	// An agent of a channel a guest enters: its card, not its session (guest.go).
	if err != nil || st.Channel || !s.seenBy(c, st.Session) && !s.seesUser(c, store.AgentMember(id)) {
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
	names := map[string]string{"nick": "称呼", "name": "名称", "persona": "设定", "avatar": "头像"}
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
func (s *Server) patchAgent(ctx context.Context, c caller, id, in string, p api.ProfilePatch) error {
	if !s.shares(c, id) {
		return errNotMember
	}
	st, err := s.ss.State(id)
	if err != nil {
		return err
	}
	// A person or an app must have the right to use the session too (an agent of a channel it
	// is in need not).
	if c.session == "" {
		if _, err := s.using(c, id); err != nil {
			return err
		}
	}
	if err := s.colorAgent(ctx, c, id, p.Color); err != nil {
		return err
	}
	var what []string
	// Its own name (docs/channels.md "称呼").
	name := p.Name
	was := s.ch.Name(id)
	wasIn := map[string]string{}
	for _, ch := range s.noteChannels(c, id, in) {
		wasIn[ch] = s.ch.ShownIn(ch, id)
	}
	// What its card is, where it runs (sessions.Sessions.PatchAgent): its name (its state carries
	// it), its persona and its face, as the one who asks has given them.
	var patch sessions.AgentPatch
	if name != nil && *name != was {
		if *name != "" && !deliver.ValidNick(*name) {
			return channel.ErrNick
		}
		patch.Name = name
		what = append(what, "nick")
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
		if v != card.Persona {
			patch.Persona = &v
			what = append(what, "persona")
		}
	}
	if p.Avatar != nil {
		a, err := s.faceMade(c, *p.Avatar, place.Place{App: st.Computer, Path: st.Cwd})
		if err != nil {
			return err
		}
		a.Model = !c.byAgent() // a person's choice of face is its model's too, as before
		patch.Avatar = &a
		what = append(what, "avatar")
	}
	if patch.Name != nil || patch.Persona != nil || patch.Avatar != nil {
		if err := s.ss.PatchAgent(ctx, id, patch); err != nil {
			return err
		}
	}
	if len(what) == 0 {
		return nil
	}
	// An agent is not told of what it changed itself.
	if c.session != "" {
		s.toldNow(c.session, store.AgentMember(id), what...)
	}
	if slices.Contains(what, "nick") {
		for ch, from := range wasIn {
			now := s.ch.ShownIn(ch, id)
			if now == from {
				continue
			}
			// Its first name (it had none, shown by its model's): its join's line says it, no line
			// of its own (kumo, 2026-12-07).
			if was == "" && s.firstNamed(ch, id, now) {
				continue
			}
			s.tellMembers(c, ch, fmt.Sprintf("@%s 改名为 @%s", from, now), channel.Event{Type: "rename", Member: store.AgentMember(id), Nick: now, From: from})
		}
		what = slices.DeleteFunc(what, func(w string) bool { return w == "nick" })
	}
	for _, ch := range s.noteChannels(c, id, in) {
		s.profileNote(c, ch, store.AgentMember(id), s.ch.ShownIn(ch, id), what)
	}
	s.cardsChanged(patch.Avatar != nil)
	return nil
}

// errColor: a colour that is none of api.Colors.
var errColor = fmt.Errorf("%w: color: red, orange, yellow, green, blue, purple, or \"\"", session.ErrBadRequest)

// colorAgent gives session id's agent the colour color (nil: none asked; "" takes it off): its
// session's colour tag, set as the list's row sets it (patchAs: who may, the list carried again;
// where it runs: Sessions.PatchAgent; docs/channels.md "称呼"). Not a line in its channels (a
// row's tag is none); its own change it is not told back (relay.Own), a person's it is
// (<changed>).
func (s *Server) colorAgent(ctx context.Context, c caller, id string, color *api.Color) error {
	if color == nil {
		return nil
	}
	if *color != "" && !slices.Contains(api.Colors, *color) {
		return errColor
	}
	if st, err := s.ss.State(id); err == nil && st.Color == *color {
		return nil
	}
	if err := s.patchAs(ctx, c, id, api.SessionPatch{Color: color}); err != nil {
		return err
	}
	if c.session == id {
		s.relay.Own(id, "color")
	}
	return nil
}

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
func (s *Server) patchChannel(ctx context.Context, c caller, ch string, p api.ProfilePatch) error {
	if err := s.inChannel(c, ch); err != nil {
		return err
	}
	var what []string
	if name := p.Name; name != nil && strings.TrimSpace(*name) != "" && *name != s.channelName(ch) {
		n := strings.TrimSpace(*name)
		if err := s.patch(ctx, ch, api.SessionPatch{Name: &n}); err != nil {
			return err
		}
		what = append(what, "name")
	}
	key := store.ChannelProfileKey(ch)
	prof := s.st.Profile(key)
	var dir place.Place
	if st, err := s.ss.State(ch); err == nil {
		dir = place.Place{App: st.Computer, Path: st.Cwd}
	}
	faces, err := s.setFace(c, key, &prof, p.Avatar, dir, "")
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

// patchPerson changes c's own card: nothing is changed of it here now (its name and its face are
// the gate's: the profile page; no background, kumo 2026-11-25), only who may is said. A person
// has no colour: an agent's is its session's.
func (s *Server) patchPerson(c caller, p api.ProfilePatch) error {
	if c.byAgent() {
		return &access.Denied{Reason: "a person's card is the person's own to change"}
	}
	if p.Color != nil {
		return fmt.Errorf("%w: color: an agent's alone", session.ErrBadRequest)
	}
	return nil
}

// ---- handlers ----

func (s *Server) selfGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	var out api.Self
	if c.session == "" {
		out.Profile, _ = s.personProfile(c.ID())
		out.Mine = true
	} else {
		out = s.selfOf(c.session)
	}
	out.ActsAs = s.selfActor(c)
	node := s.ownName()
	out.Computers = []api.CallComputer{}
	if s.usesComputer(c, gate.HostID) == nil || s.termsAt(c, "") == nil {
		out.Computers = append(out.Computers, api.CallComputer{Name: place.At("", node), OS: hostOS})
	}
	for _, computer := range s.usable(c) {
		computer.Name = place.At(computer.Name, node)
		out.Computers = append(out.Computers, computer)
	}
	reply(w, http.StatusOK, out)
}

// selfActor describes the identity already resolved by the request middleware.
func (s *Server) selfActor(c caller) api.SelfActor {
	a := api.SelfActor{App: c.App, Guest: !s.nonGuest(c), Local: c.Local, Unknown: c.Web() && c.Login == unknownOrigin}
	if a.Unknown {
		return a
	}
	a.Login, a.Name = c.Login, c.Name
	if a.Guest {
		if c.Web() {
			grants := s.loginAccessOf(c.Login)
			a.Guilds = grants.guilds
			for _, ch := range grants.channels {
				if s.grantable(ch) {
					a.Channels = append(a.Channels, ch)
				}
			}
		} else {
			a.Channels = s.enteredChannels(c)
			if link, ok := s.linkOf(c); ok {
				a.Guilds = link.Groups
			}
		}
	}
	return a
}

func (s *Server) selfPatch(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	var p api.ProfilePatch
	if !readJSON(w, r, &p) {
		return
	}
	if c.session == "" {
		if err := s.patchPerson(c, p); err != nil {
			s.profileFault(w, err)
			return
		}
		out, _ := s.personProfile(c.ID())
		out.Mine = true
		reply(w, http.StatusOK, out)
		return
	}
	if err := s.patchAgent(r.Context(), c, c.session, r.URL.Query().Get("channel"), p); err != nil {
		s.profileFault(w, err)
		return
	}
	reply(w, http.StatusOK, s.agentProfile(r.Context(), c.session))
}

// profileFault answers with an error of a card's change.
func (s *Server) profileFault(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, channel.ErrNick), errors.Is(err, channel.ErrNickTaken), errors.Is(err, channel.ErrFarNick):
		s.memberFault(w, err)
	default:
		s.error(w, err)
	}
}

func (s *Server) memberCardGet(w http.ResponseWriter, r *http.Request) {
	if s.nodeMember(w, r) {
		return
	}
	c := callerOf(r)
	id, person, err := s.who(r.Context(), c, r.PathValue("who"))
	if err != nil {
		s.error(w, err)
		return
	}
	// A guest: a card of who shares a channel with it alone (guest.go).
	if who := cmp.Or(person, store.AgentMember(id)); !s.nonGuest(c) && !s.seesUser(c, who) {
		s.error(w, errNoSession)
		return
	}
	if person != "" {
		p, _ := s.personProfile(person)
		p.Mine = !c.byAgent() && person == c.ID()
		reply(w, http.StatusOK, api.MemberCard{Profile: p, Said: s.saidBy(c, person, "")})
		return
	}
	p := s.agentProfile(r.Context(), id)
	p.Mine = s.shares(c, id)
	out := api.MemberCard{Profile: p, Said: s.saidBy(c, store.AgentMember(id), id)}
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
		s.error(w, err)
		return
	}
	var p api.ProfilePatch
	if !readJSON(w, r, &p) {
		return
	}
	if person != "" {
		if c.byAgent() || person != c.ID() {
			forbid(w, errors.New("a person's card is the person's own to change"))
			return
		}
		if err := s.patchPerson(c, p); err != nil {
			s.profileFault(w, err)
			return
		}
		out, _ := s.personProfile(person)
		out.Mine = true
		reply(w, http.StatusOK, out)
		return
	}
	in := r.URL.Query().Get("channel")
	if err := s.patchAgent(r.Context(), c, id, in, p); err != nil {
		s.profileFault(w, err)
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
		s.error(w, err)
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
		s.error(w, err)
		return
	}
	var p api.ProfilePatch
	if !readJSON(w, r, &p) {
		return
	}
	if err := s.patchChannel(r.Context(), c, ch, p); err != nil {
		s.profileFault(w, err)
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
	me := store.AgentMember(id)
	var out []api.MeChannel
	for _, ch := range s.ch.Of(id) {
		mc := api.MeChannel{Channel: ch, Name: s.channelName(ch)}
		if seq := s.st.ChannelLastBy(ch, me); seq > 0 {
			if m, ok := s.ch.Get(ch, seq); ok {
				mc.At, mc.Last = m.At, head(satori.AtWords(m.Text, s.ch.Shown), 60)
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
					mb.First = head(satori.AtWords(m.Text, s.ch.Shown), 60)
				}
				mb.Turns++
			}
		}
		out = append(out, mb)
	}
	return out
}

// memoriesOf are what session id's agent remembers here, the latest first, at most limit.
func (s *Server) memoriesOf(id string, limit int) []api.Memory {
	return s.memoriesUnder(store.ChannelProfileKey(id), limit)
}

// memoriesUnder are what the card under key remembers (a session's, a role's), the latest first,
// at most limit; each with the name of the channel it is from.
func (s *Server) memoriesUnder(key string, limit int) []api.Memory {
	rows, _ := s.st.Memories(key, limit)
	out := make([]api.Memory, 0, len(rows))
	for _, m := range rows {
		am := api.Memory{ID: m.ID, Text: m.Text, Session: m.Session, Channel: m.Channel, Seq: m.Seq, At: m.At}
		if m.Channel != "" {
			am.Name = s.channelName(m.Channel)
		}
		out = append(out, am)
	}
	return out
}

// selfOf is what session id's agent is told of itself.
func (s *Server) selfOf(id string) api.Self {
	p := s.agentProfile(context.Background(), id)
	p.Mine = true
	return api.Self{Profile: p, Channels: s.selfChannels(id, 8), Before: s.selfBefore(id, 3), Memory: s.memoriesOf(id, 0)}
}

// ---- memory ----

func (s *Server) remember(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.session == "" {
		refuse(w, http.StatusBadRequest, "bad_request", "an agent's own: from inside a session")
		return
	}
	var req api.Remember
	if !readJSON(w, r, &req) {
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" || len([]rune(text)) > api.MemoryMax {
		refuse(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("text: one short note, at most %d characters", api.MemoryMax))
		return
	}
	ch := s.hereOf(c)
	id, err := s.st.AddMemory(store.Memory{Owner: store.ChannelProfileKey(c.session), Text: s.MaskText(text), Session: c.session, Channel: ch, Seq: s.ch.End(ch)})
	if err != nil {
		s.fault(w, err)
		return
	}
	s.hub.Set("memory", s.memorySeq.Add(1))
	// What it remembered itself it is not told back (docs/inputs.md "账").
	s.relay.Own(c.session, "memory")
	reply(w, http.StatusOK, map[string]any{"id": id})
}

// memoryOwner is whose memory a request is of: ?role= (its card's key), else a session's (one the
// caller shares a channel with, ?session=, else the calling agent's own).
func (s *Server) memoryOwner(c caller, r *http.Request) (role, id string, err error) {
	if role := r.URL.Query().Get("role"); role != "" && !c.byAgent() {
		return store.RoleProfileKey(role), "", nil
	}
	id = cmp.Or(r.URL.Query().Get("session"), c.session)
	if id == "" {
		return "", "", fmt.Errorf("%w: whose: session=<id>", session.ErrBadRequest)
	}
	id, err = s.sessionArg(r.Context(), c, id)
	if err != nil {
		return "", "", err
	}
	if !s.shares(c, id) {
		return "", "", errNotMember
	}
	return "", id, nil
}

// memoryGet: what a role's card remembers, or a session's agent, where it runs
// (sessions.Sessions.Memories).
func (s *Server) memoryGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	role, id, err := s.memoryOwner(c, r)
	if err != nil {
		s.error(w, err)
		return
	}
	if id != "" {
		ms, err := s.ss.Memories(r.Context(), id)
		if err != nil {
			s.error(w, err)
			return
		}
		if ms == nil {
			ms = []api.Memory{}
		}
		reply(w, http.StatusOK, ms)
		return
	}
	reply(w, http.StatusOK, s.memoriesUnder(role, 0))
}

// memoryDelete forgets a memory of a role's card, or of a session's agent where it runs
// (sessions.Sessions.ForgetMemory).
func (s *Server) memoryDelete(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	role, id, err := s.memoryOwner(c, r)
	if err != nil {
		s.error(w, err)
		return
	}
	mem, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id != "" {
		err = s.ss.ForgetMemory(r.Context(), id, mem)
	} else {
		var ok bool
		if ok, err = s.st.DeleteMemory(role, mem); err == nil && !ok {
			err = session.ErrNotFound
		}
	}
	if errors.Is(err, session.ErrNotFound) {
		refuse(w, http.StatusNotFound, "not_found", "no such memory")
		return
	}
	if err != nil {
		s.error(w, err)
		return
	}
	s.hub.Set("memory", s.memorySeq.Add(1))
	reply(w, http.StatusOK, map[string]any{"ok": true})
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
		refuse(w, http.StatusBadRequest, "bad_request", "q: the words to look for")
		return
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 12
	}
	limit = min(limit, api.RecallMax)
	out := []api.RecallHit{}
	// What it chose to remember first: fewest, and written to be found. On the first page only.
	if c.session != "" && req.Before <= 0 {
		rows, _ := s.st.Memories(store.ChannelProfileKey(c.session), 0)
		words := strings.Fields(strings.ToLower(q))
		for _, m := range rows {
			low := strings.ToLower(m.Text)
			if slices.ContainsFunc(words, func(w string) bool { return strings.Contains(low, w) }) {
				out = append(out, api.RecallHit{Kind: "memory", ID: m.ID, At: m.At, Head: excerpt(m.Text, q, 200), Channel: m.Channel, Seq: m.Seq})
			}
		}
	}
	found, err := s.ch.Find(s.recallChannels(c, c.session, req.All), q, req.Before, limit)
	if err != nil {
		s.error(w, err)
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
			Get: fmt.Sprintf("ir api message.get channel_id=%s message_id=%d", m.Channel, m.Seq), Key: m.Key})
	}
	reply(w, http.StatusOK, out)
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
	if key == store.AgentMember(session) {
		s.relay.Own(session, what...)
	} else if ch, ok := strings.CutPrefix(key, "channel:"); ok {
		s.relay.OwnChannel(session, ch)
	}
}

// firstNamed: agent id, named now for the first time, in channel ch: the line of its joining
// there (among the latest) says it by that name, as if it had joined so. false: none found.
func (s *Server) firstNamed(ch, id, now string) bool {
	ms, err := s.ch.List(ch, 0, -1, 200)
	if err != nil {
		return false
	}
	member := store.AgentMember(id)
	for i := len(ms) - 1; i >= 0; i-- {
		e := ms[i].D.Event
		if e == nil || e.Type != "join" || e.Member != member {
			continue
		}
		text := strings.Replace(ms[i].Text, "@"+e.Nick, "@"+now, 1)
		got, ok := s.ch.Revise(ch, ms[i].Seq, &text, func(d *channel.Data) { d.Event.Nick = now })
		if ok {
			s.sat.Live("message-updated", got, false, "")
		}
		return ok
	}
	return false
}
