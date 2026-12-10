package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Channels across a Link (docs/link.md "重新设计"): each Iridium is an app at the other, its
// agents and people logins of that app there, one each, made as they first speak and approved at
// once (gate.ApprovesLogin). The side that shares folder groups (A) holds such a login to the
// groups its link to the other shares, at its entry (linkOf); the other (B) calls A's Satori over
// its own link to A as the login of the one who asks (Forward, link.Client), and has A's events
// by that link's event stream (remoteEvent). At B, A's channels and groups are "<node>/<id>" (node:
// A's app ID at B); B keeps their rows and its people's read places.

// ---- A: another Iridium's logins here ----

// linkOf is the link whose Iridium c is (its app's TOKEN, or a login of it; a turn's person there,
// link:<ID> where it is no app here: linkPeer.whose), if any: what that link shares is all c
// enters here.
func (s *Server) linkOf(c caller) (serverlink.Link, bool) {
	if s.links == nil || c.App == "" || c.Host() || c.App == s.self || c.agent || c.session != "" || c.socket {
		return serverlink.Link{}, false
	}
	return s.linkOfWhose(c.App)
}

// isLinkCaller: c is another Iridium's app or one of its logins (linkOf).
func (s *Server) isLinkCaller(c caller) bool {
	_, ok := s.linkOf(c)
	return ok
}

// Another Iridium's logins, its people's and its agents' (an agent's words a turn of the person
// it works for there), call every Satori method and read every record one of this one's people
// not a guest does, within what the link shares (nonGuestAt; docs/link.md "Link 互信"); that
// Iridium's guests get none (errSharedGuest there).

// linkRecordKey is the context's key of the session whose record a call of another Iridium's
// reads (linkEntry, satoriBackend.Who): it sees that session, for that call alone.
type linkRecordKey struct{}

// linkEntry takes a Satori call of method by another Iridium's login at the entry: the person
// there it is for (_data.for) kept (keepLinkFor); a record read only of an agent of a channel the
// link shares (linkRecord). It gives r as the call goes on; ok false: it was answered.
func (s *Server) linkEntry(w http.ResponseWriter, r *http.Request, method string) (*http.Request, bool) {
	if strings.HasPrefix(method, "internal/block.") {
		return s.linkRecordEntry(w, r, method)
	}
	if !strings.Contains(method, ".") || strings.Contains(method, "/") {
		return r, true // the event stream, meta: as any app's
	}
	c := callerOf(r)
	if _, ok := s.linkOf(c); !ok {
		return r, true
	}
	if c.Login == "" || r.Body == nil {
		return r, true
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, satori.MaxBody))
	if err != nil {
		refuse(w, http.StatusBadRequest, "bad_request", "the body: "+err.Error())
		return r, false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var req struct {
		Data struct {
			For *linkFor `json:"for"`
		} `json:"_data"`
	}
	_ = json.Unmarshal(body, &req)
	member := s.botUser(c.App, c.Login)
	if req.Data.For != nil {
		s.keepLinkFor(member, *req.Data.For)
	}
	return r, true
}

// linkRecordEntry is linkEntry of a record's method (internal/block.*): another Iridium's login
// reads, read only and its secrets masked as any reader of another's record, the record of an
// agent that is a member of a channel the link shares (linkRecord), by its whole id; any other
// session is none to it.
func (s *Server) linkRecordEntry(w http.ResponseWriter, r *http.Request, method string) (*http.Request, bool) {
	l, ok := s.linkOf(callerOf(r))
	if !ok {
		return r, true
	}
	var body []byte
	if r.Body != nil {
		var err error
		if body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, satori.MaxBody)); err != nil {
			refuse(w, http.StatusBadRequest, "bad_request", "the body: "+err.Error())
			return r, false
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	var req struct {
		ChannelID string `json:"channel_id"`
	}
	_ = json.Unmarshal(body, &req)
	if !s.linkRecord(l, req.ChannelID) {
		refuse(w, http.StatusUnprocessableEntity, "no_such_session", "no such session")
		return r, false
	}
	return r.WithContext(context.WithValue(r.Context(), linkRecordKey{}, req.ChannelID)), true
}

// linkRecord: session id (whole; or one it was cleared into since) is an agent of a channel in
// a folder group link l shares.
func (s *Server) linkRecord(l serverlink.Link, id string) bool {
	if id == "" || s.ch == nil {
		return false
	}
	now := id
	if s.st != nil {
		now = s.st.Now(id)
	}
	for _, ch := range s.ch.Of(now) {
		if g, ok := s.guildOf(ch); ok && l.Shares(g) {
			return true
		}
	}
	return false
}

// linkFor is the person at another Iridium a call of its login was for (_data.for): its ID and
// name there. Kept by login (linkForKey), the latest, with the time.
type linkFor struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	At   int64  `json:"at,omitempty"`
}

func linkForKey(member string) string { return "linkfor:" + member }

// keepLinkFor keeps f as whom member's (a login of another Iridium's) calls are for now.
func (s *Server) keepLinkFor(member string, f linkFor) {
	if f.ID == "" || len(f.ID) > 128 || s.st == nil {
		return
	}
	if r := []rune(f.Name); len(r) > 64 {
		f.Name = string(r[:64])
	}
	was, _ := s.linkForOf(member)
	now := time.Now().UnixMilli()
	if was.ID == f.ID && was.Name == f.Name && now-was.At < time.Minute.Milliseconds() {
		return
	}
	f.At = now
	b, _ := json.Marshal(f)
	if err := s.st.Keep(linkForKey(member), string(b)); err != nil {
		s.logf("server: whom %s calls for: %v", member, err)
	}
}

// linkForOf is whom member's calls were last for (keepLinkFor).
func (s *Server) linkForOf(member string) (linkFor, bool) {
	var f linkFor
	return f, s.st != nil && json.Unmarshal([]byte(s.st.Kept(linkForKey(member))), &f) == nil && f.ID != ""
}

// linkPost says text in channel ch, shared with c's Iridium (link l), as c, one of its logins
// (message.create): its author c's member here ("<app>/<login>"), named as the login is, "-2"
// where one in ch goes by that name (channel.Free); its @ wake the channel's agents as a
// person's words do. Its agent ("agent:<session>") is held to what it has read (o.Seen). Its
// files (refs): uploaded into ch (by that Iridium: linkuploads.go), no file link.
func (s *Server) linkPost(ctx context.Context, c caller, l serverlink.Link, ch, text string, refs []string, o satori.SendOpts) (api.SendReply, error) {
	for _, r := range refs {
		if files.IsLink(r) {
			return api.SendReply{}, fmt.Errorf("%w: attachment %s: a file link is not sent from another Iridium; upload the file into the channel", session.ErrBadRequest, r)
		}
	}
	switch {
	case strings.TrimSpace(text) == "" && len(refs) == 0:
		return api.SendReply{}, fmt.Errorf("%w: an empty message", session.ErrBadRequest)
	case len(text) > satori.MaxBody:
		return api.SendReply{}, fmt.Errorf("%w: a message of at most %d bytes", session.ErrBadRequest, satori.MaxBody)
	case c.Login == "":
		return api.SendReply{}, fmt.Errorf("%w: another Iridium speaks as a login", session.ErrBadRequest)
	}
	name := c.Login
	if row, found, _ := s.st.Login(c.App, c.Login); found && row.Name != "" {
		name = row.Name
	}
	if s.ch != nil {
		name = s.ch.Free(ch, name)
	}
	member := s.botUser(c.App, c.Login)
	agent := strings.HasPrefix(c.Login, "agent:")
	var missed []sharedLine
	if agent {
		var behind bool
		var err error
		missed, behind, err = s.unseenShared(ch, member, name, o.Seen)
		if err != nil {
			return api.SendReply{}, err
		}
		if behind {
			return api.SendReply{}, &relay.BehindError{Text: behindText(missed) + "\n" + sharedLines(missed)}
		}
	}
	node := cmp.Or(s.Tag(c.App), l.Name)
	from := session.FromLogin(c.App, c.Login, sourceTag(satori.Caller{AppName: node, LoginName: name}))
	// A person's command to an agent here ("@nick /compact"): its agent's alone, as one of this
	// one's people gives it (sendAs; docs/link.md "谁"), allowed as it is to a guest of the channel.
	if !agent {
		if to, cmd, ok := s.relay.Command(ch, text, true); ok {
			return s.command(ctx, c, from, ch, to, api.Send{Text: cmd, Attachments: refs, ID: o.ID})
		}
	}
	given, images, err := s.files.Message(ch, text, refs)
	if err != nil {
		return api.SendReply{}, fileErr{err}
	}
	// Whose turn its words begin: its person's; its agent's, the person there it works for
	// (_data.for, keepLinkFor: written whole, one of that Iridium's).
	origin := s.identity(c.App, c.Login, name)
	if f, ok := s.linkForOf(member); agent && ok {
		if login, of := strings.CutPrefix(f.ID, c.App+"/"); of && login != "" {
			origin = s.identity(c.App, login, cmp.Or(f.Name, login))
		}
	}
	r, err := s.relay.Post(ctx, relay.Post{Channel: ch, Text: text, Given: given, Images: images, Files: s.files.Refs(ch, refs), ID: o.ID, Quote: o.Quote,
		From: from,
		User: satori.User{ID: member, Name: name}, Member: member, By: c.App,
		Origin: origin,
		May:    func(string) error { return nil }}) // shared with it: its people and agents wake those here
	if err == nil && agent {
		r.Unseen = sharedLines(missed)
	}
	return r, err
}

// ownLoginProfilePut is PUT /v1/internal/me/logins/{login}/profile {name, avatar?, agent?,
// runs?}: an app names one of its own logins and gives it a face (base64), by its TOKEN (another
// Iridium, its agents and people as they first speak here: link.Client.Register); another
// Iridium's agent's login ("agent:<session>") its kind and what it runs as too, kept with it.
func (s *Server) ownLoginProfilePut(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.App)
	if c.agent || c.App == "" || c.Host() || c.App == s.self || !ok || info.Kind != gate.KindChannel || s.isComputer(info) {
		forbid(w, errors.New("an app's own TOKEN only"))
		return
	}
	login := r.PathValue("login")
	if _, there, err := s.st.Login(c.App, login); err != nil || !there {
		if err != nil {
			s.error(w, err)
		} else {
			refuse(w, http.StatusUnprocessableEntity, "no_such_login", "no such login: "+login)
		}
		return
	}
	var req struct {
		Name   string    `json:"name"`
		Avatar []byte    `json:"avatar,omitempty"`
		Agent  api.Agent `json:"agent,omitempty"`
		Runs   string    `json:"runs,omitempty"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := oneLine(req.Name, 64)
	if name != "" {
		if _, err := s.st.RenameLogin(c.App, login, name); err != nil {
			s.error(w, err)
			return
		}
	}
	if isNode(info) && strings.HasPrefix(login, "agent:") {
		kind := req.Agent
		if !kind.Known() {
			kind = ""
		}
		if _, err := s.st.SetLoginAgent(c.App, login, string(kind), oneLine(req.Runs, 64)); err != nil {
			s.error(w, err)
			return
		}
	}
	if len(req.Avatar) > 0 {
		if len(req.Avatar) > 4<<20 {
			refuse(w, http.StatusRequestEntityTooLarge, "too_large", "avatar: at most 4 MB")
			return
		}
		sum := sha256.Sum256(req.Avatar)
		if err := s.st.PutAvatar(s.loginAvatarKey(c.App, login), req.Avatar, hex.EncodeToString(sum[:6])); err != nil {
			s.fault(w, err)
			return
		}
	}
	s.terminalsChanged()
	go s.botChanged(c.App)
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// oneLine is v on one line, its spaces one, at most n runes.
func oneLine(v string, n int) string {
	v = strings.Join(strings.Fields(v), " ")
	if r := []rune(v); len(r) > n {
		v = string(r[:n])
	}
	return v
}

// ---- B: what the Iridiums linked here share with this one ----

// remoteWait is how long a list waits for each Iridium linked here at most.
const remoteWait = 3 * time.Second

// remoteID is id as "<node>/<id>", node an Iridium linked here by its app's ID: that app, the
// id there.
func (s *Server) remoteID(id string) (app, rest string, ok bool) {
	app, rest, ok = strings.Cut(id, "/")
	if !ok || rest == "" || strings.HasPrefix(id, satori.FolderPrefix) || s.gate() == nil {
		return "", "", false
	}
	info, found := s.gate().Endpoint(app)
	return app, rest, found && isNode(info)
}

// readsShared: c reads and does what Iridium app shares here, forwarded as its login there
// (linkLogin): one of this one's people not a guest, or an agent of a turn of one's (manager), or
// an agent of a turn of that Iridium's own person (its words there woke it: remoteWake). Guests,
// apps and the agents of their turns get nothing of a link.
func (s *Server) readsShared(c caller, app string) bool {
	return s.manager(c) || c.session != "" && app != "" && c.App == app
}

// errSharedGuest: what other Iridiums share is not for this one's guests (docs/node.md "目标").
var errSharedGuest = &access.Denied{Reason: "only the host and people not guests, and agents of their turns, read what linked Iridiums share"}

// Forward makes call method of c with body, of a channel or group of Iridium node (its name, an
// old name or its app ID), there (satori.Forwarder): c one of this Iridium's people not guests,
// or an agent of one's turn (manager), or of a turn of that Iridium's own person (its words there
// woke it: remoteWake), as its own login there (linkLogin); the answer with the node put on its
// ids (fromNode). A person's words that name agents here wake them (wakeSent).
func (b satoriBackend) Forward(ctx context.Context, c satori.Caller, node, method string, body []byte) (json.RawMessage, error) {
	s, cl := b.s, b.s.callerAs(c)
	app, err := s.nodeRef(node)
	if err == nil && app == "" {
		err = fmt.Errorf("%w: %s is this one", errNoNode, node)
	}
	if !s.readsShared(cl, app) {
		return nil, errSharedGuest
	}
	if err != nil {
		return nil, err
	}
	return s.forwardTo(ctx, cl, app, method, body)
}

// forwardTo is Forward to Iridium app (an app ID here), c past its check.
func (s *Server) forwardTo(ctx context.Context, c caller, app, method string, body []byte) (json.RawMessage, error) {
	if s.linkc == nil {
		return nil, fmt.Errorf("%w: %s", errNoNode, app)
	}
	id, ok := s.linkc.Of(app)
	if !ok {
		return nil, fmt.Errorf("%w: %s has no link back here: no channels of its", errNoNode, app)
	}
	var ch struct {
		ChannelID string `json:"channel_id"`
		Next      any    `json:"next"`
		Content   string `json:"content"`
	}
	_ = json.Unmarshal(body, &ch)
	// An agent says only what it has read up to (docs/channels.md "发送检查"): told there.
	if c.session != "" && method == "message.create" {
		body = withData(body, "seen", s.remoteRead(c.session, app, ch.ChannelID))
	}
	as := s.linkLogin(c)
	// The files of this one's it names, sent there first (linkuploads.go).
	if method == "message.create" {
		var err error
		if body, err = s.filesThere(ctx, c, id, as, app, ch.ChannelID, body); err != nil {
			return nil, err
		}
	}
	n := s.nodeIDs(app)
	raw, err := s.linkc.Call(ctx, id, as, method, body)
	if errors.Is(err, serverlink.ErrOffline) {
		return nil, fmt.Errorf("%w: %s", errOffline, s.Tag(app))
	}
	if c.session != "" {
		var e *satori.Error
		switch {
		case errors.As(err, &e) && e.Code == "behind":
			// Refused, what it missed told it: read now.
			s.noteRemoteRead(c.session, app, ch.ChannelID, maxSeq(e.Message))
		case err == nil && (method == "message.list" && ch.Next == nil || method == "message.create"):
			s.noteRemoteRead(c.session, app, ch.ChannelID, newestOf(raw))
		}
	}
	if err != nil {
		return nil, err
	}
	out := s.fromNode(n, method, raw)
	if method == "message.create" {
		s.wakeSent(c, app, ch.ChannelID, ch.Content, out)
	}
	// Into its own work channel in its turn, where its output is said by itself: said, and told
	// so (relay.Post's, docs/inputs.md "工作频道的提醒").
	if c.session != "" && method == "message.create" {
		if wc, ok := s.route.WorkChannel(c.session); ok && wc.Channel == app+"/"+ch.ChannelID {
			out = withUnseen(out, assemble.PostedInWork(assemble.Injection{}).String())
		}
	}
	return out, nil
}

// withUnseen is raw, message.create's answer (its messages, each with its api.SendReply as
// _data), with line after the last one's unseen.
func withUnseen(raw json.RawMessage, line string) json.RawMessage {
	var ms []map[string]json.RawMessage
	if json.Unmarshal(raw, &ms) != nil || len(ms) == 0 {
		return raw
	}
	var d map[string]any
	if json.Unmarshal(ms[len(ms)-1]["_data"], &d) != nil || d == nil {
		d = map[string]any{}
	}
	was, _ := d["unseen"].(string)
	if was != "" && !strings.HasSuffix(was, "\n") {
		was += "\n"
	}
	d["unseen"] = was + line
	ms[len(ms)-1]["_data"], _ = json.Marshal(d)
	out, err := json.Marshal(ms)
	if err != nil {
		return raw
	}
	return out
}

// withData is body with _data.k set to v.
func withData(body []byte, k string, v any) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil || obj == nil {
		obj = map[string]json.RawMessage{}
	}
	var d map[string]json.RawMessage
	if json.Unmarshal(obj["_data"], &d) != nil || d == nil {
		d = map[string]json.RawMessage{}
	}
	d[k], _ = json.Marshal(v)
	obj["_data"], _ = json.Marshal(d)
	out, _ := json.Marshal(obj)
	return out
}

var seqLine = regexp.MustCompile(`(?m)^#(\d+) `)

// maxSeq is the newest "#<seq> " line of text (sharedLines'), 0 none.
func maxSeq(text string) int64 {
	var n int64
	for _, m := range seqLine.FindAllStringSubmatch(text, -1) {
		v, _ := strconv.ParseInt(m[1], 10, 64)
		n = max(n, v)
	}
	return n
}

// newestOf is the newest message's number in raw, message.list's page or message.create's list.
func newestOf(raw json.RawMessage) int64 {
	var page struct {
		Data []satori.Message `json:"data"`
	}
	if json.Unmarshal(raw, &page) != nil || page.Data == nil {
		_ = json.Unmarshal(raw, &page.Data)
	}
	var n int64
	for _, m := range page.Data {
		v, _ := strconv.ParseInt(m.ID, 10, 64)
		n = max(n, v)
	}
	return n
}

// linkLogin is c as one of this Iridium's logins at another (link.Login), by its ID here less
// this node's ("<self>/"): that Iridium has it as "<self>/<login>", the same ID. An agent (its
// session's) by "agent:<session>", its own name and face, its kind of agent beside; a person by
// its login, name and face; each with the person its turn is for (c's identity).
func (s *Server) linkLogin(c caller) serverlink.Login {
	full := c.ID()
	if c.Host() && c.Login != "" {
		full = s.personID(c.Login)
	}
	id := strings.TrimPrefix(full, s.self+"/")
	// A person by their own name, not the app's they came by.
	name := cmp.Or(s.Tag(full), c.Name, id)
	// Whom it is for by its whole ID, as IDs cross a Link.
	as := serverlink.Login{ID: id, Name: name, For: full, ForName: name}
	// An app's login (another Iridium's person, whose words here woke an agent): that login, not
	// its app, which c.ID() is of every login of it.
	if !c.Web() && !c.Host() && c.Login != "" {
		as.For, as.ForName = s.loginID(c.App, c.Login), s.shownName(c.App, c.Login, c.Name)
	}
	if full != gate.HostID {
		if img, v := s.gate().AvatarOf(full); len(img) > 0 {
			as.FaceVersion, as.Face = v, func() []byte { return img }
		}
	}
	if c.session != "" {
		as.ID = ident.AgentPrefix + c.session
		as.Name = s.linkAgentName(c.session)
		as.FaceVersion, as.Face = "", nil
		if st, err := s.ss.State(c.session); err == nil {
			as.Agent, as.Runs = st.Agent, satori.SessionName(*st)
			if st.Face != "" {
				id := c.session
				as.FaceVersion, as.Face = st.Face, func() []byte {
					img, _, _ := s.ss.Face(context.Background(), id)
					return img
				}
			}
		}
	}
	return as
}

// linkAgentName is the name session's agent goes by at another Iridium: its login's there.
func (s *Server) linkAgentName(session string) string {
	return cmp.Or(s.ch.Name(session), s.ch.Display(session), "agent")
}

// fromNode is raw, what Iridium app answered to method (or an event of its, "event"), its ids
// made this one's (docs/link.md "重新设计"): its channels and groups "<app>/<id>", its file links
// "ir:<app>/<id>", its faces read here (nodeFaceURL); its users as they are, written whole;
// folders, and the group of what is in none, left out.
func (s *Server) fromNode(n nodeIDs, method string, raw json.RawMessage) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return raw
	}
	switch method {
	case "channel.get", "channel.create":
		v = n.channel(v)
	case "guild.get":
		v = n.guild(v)
	case "channel.list", "guild.list":
		if m, ok := v.(map[string]any); ok {
			l, _ := m["data"].([]any)
			keep := []any{}
			for _, x := range l {
				xm, _ := x.(map[string]any)
				switch {
				case method == "channel.list" && fmt.Sprint(xm["type"]) == strconv.Itoa(satori.ChannelCategory):
				case method == "guild.list" && xm["id"] == satori.Loose:
				case method == "channel.list":
					keep = append(keep, n.channel(x))
				default:
					keep = append(keep, n.guild(x))
				}
			}
			m["data"] = keep
		}
	default:
		v = n.walk(v)
	}
	n.faces(v)
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

// nodeIDs makes ids of Iridium app this one's (fromNode): its channels, groups and file links
// "<app>/<id>"; a user, written whole on both sides, as it is. self: this Iridium's node.
type nodeIDs struct{ app, self string }

// nodeIDs is nodeIDs of Iridium app.
func (s *Server) nodeIDs(app string) nodeIDs { return nodeIDs{app: app, self: s.self} }

// own: user id is one of this Iridium's.
func (n nodeIDs) own(id string) bool { return ident.Node(id) == n.self }

// nodeOf is the node id is of, as app tells it: its ID's, else app's.
func (n nodeIDs) nodeOf(id string) string { return cmpOr(ident.Node(id), n.app) }

// walk puts app on the ids in v: of a channel, a group, a user, channel_id, guild_id, and on the
// file links and <at> of words (content).
func (n nodeIDs) walk(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = n.walk(x[i])
		}
	case map[string]any:
		for k, e := range x {
			switch k {
			case "channel":
				x[k] = n.channel(e)
			case "guild":
				x[k] = n.guild(e)
			case "user", "operator":
				x[k] = n.userObj(e)
			case "users":
				// A message's reactions, each with who put it on.
				if l, ok := e.([]any); ok {
					for i := range l {
						l[i] = n.userObj(l[i])
					}
				}
			case "channel_id", "guild_id":
				if id, ok := e.(string); ok && id != "" {
					x[k] = n.app + "/" + id
				}
			case "content":
				if t, ok := e.(string); ok {
					x[k] = n.words(t)
				}
			case "login":
				delete(x, k) // this one's app there: nothing here
			default:
				x[k] = n.walk(e)
			}
		}
	}
	return v
}

// userObj is user v as it is here: one not this one's own says its node (_data.node), this
// one's own none (that Iridium says the node its login here is of: this one).
func (n nodeIDs) userObj(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if id, ok := m["id"].(string); ok && id != "" {
		d, _ := m["_data"].(map[string]any)
		switch {
		case !n.own(id):
			if d == nil {
				d = map[string]any{}
			}
			d["node"] = n.nodeOf(id)
			m["_data"] = d
		case d != nil:
			delete(d, "node")
			if len(d) == 0 {
				delete(m, "_data")
			}
		}
	}
	return m
}

// words is text with its file links made those of Iridium app ("ir:<app>/<id>").
func (n nodeIDs) words(text string) string {
	for _, ref := range files.Links(text) {
		text = strings.ReplaceAll(text, "ir:"+ref, "ir:"+n.app+"/"+ref)
	}
	if strings.Contains(text, `src="internal:`) {
		text = fileTags.ReplaceAllStringFunc(text, n.fileTag)
	}
	return text
}

// fileTags are the files a message carries as Satori writes them (fileElements): by internal: URLs.
var fileTags = regexp.MustCompile(`<(?:img|image|video|audio|file)\s[^<>]*\bsrc="internal:[^"]*"[^<>]*/>`)

// fileTag is file tag of Iridium app's words as it is here: said to be app's (node: the web reads
// it there by "<app>/<ref>", linknode.go nodeFile); its path there left out but a link's
// (ir:<app>/<id>, made so by words).
func (n nodeIDs) fileTag(tag string) string {
	els := satori.Parse(tag)
	if len(els) != 1 || len(els[0].Children) > 0 {
		return tag
	}
	e := els[0]
	e.Attrs = slices.DeleteFunc(e.Attrs, func(a satori.Attr) bool {
		return a.Key == "node" || a.Key == "path" && !strings.HasPrefix(a.Value, "ir:"+n.app+"/")
	})
	e.Attrs = append(e.Attrs, satori.Attr{Key: "node", Value: n.app})
	return satori.String([]satori.Element{e})
}

// channel is channel v of Iridium app as it is here: "<app>/<id>", in no folder, its row (_data)
// at app (node).
func (n nodeIDs) channel(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if id, ok := m["id"].(string); ok && id != "" {
		m["id"] = n.app + "/" + id
	}
	delete(m, "parent_id")
	if d, ok := m["_data"].(map[string]any); ok {
		d["id"], d["node"], d["cwd"] = m["id"], n.app, ""
		// Its agents' faces: as app gives them (one it runs for another: channelOf), else asked of
		// app by the session there; read here through it (faces).
		agents, _ := d["agents"].([]any)
		for _, entry := range agents {
			a, _ := entry.(map[string]any)
			if id, _ := a["session"].(string); id != "" && a["avatar"] == nil {
				a["avatar"] = agentFaceURL(id, "")
			}
		}
		if last, ok := d["last"].(map[string]any); ok {
			if t, ok := last["text"].(string); ok {
				last["text"] = n.words(t)
			}
		}
	}
	return m
}

// guild is group v of Iridium app as it is here: "<app>/<id>", its folder not told, its node said
// (_data.node).
func (n nodeIDs) guild(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if id, ok := m["id"].(string); ok && id != "" {
		m["id"] = n.app + "/" + id
	}
	d := map[string]any{"node": n.app, "path": "", "name": m["name"], "id": 0}
	if was, ok := m["_data"].(map[string]any); ok {
		d["id"] = was["id"]
	}
	m["_data"] = d
	return m
}

// nodeApps are the Iridiums linked here with a link to them (remote channels), by their apps' IDs.
func (s *Server) nodeApps() []string {
	if s.gate() == nil || s.linkc == nil {
		return nil
	}
	var out []string
	for _, info := range s.gate().Access().Endpoints {
		if _, ok := s.linkc.Of(info.ID); ok && isNode(info) {
			out = append(out, info.ID)
		}
	}
	return out
}

// nodeOnline: Iridium app's link is up.
func (s *Server) nodeOnline(app string) bool {
	id, ok := s.linkc.Of(app)
	return ok && s.linkc.Online(id)
}

// RemoteChannels are the channels the Iridiums linked here share, for c (satori.Remotes): each
// asked now, at most remoteWait; one not connected or not answering, as last known, offline.
func (b satoriBackend) RemoteChannels(ctx context.Context, c satori.Caller, all bool) []satori.Channel {
	s := b.s
	body, _ := json.Marshal(map[string]any{"_data": map[string]any{"all": all}})
	return remoteLists(s, ctx, c, func(app string, online bool) []satori.Channel {
		if online {
			cctx, cancel := context.WithTimeout(ctx, remoteWait)
			defer cancel()
			raw, err := s.forwardTo(cctx, s.callerAs(c), app, "channel.list", body)
			var l satori.List[satori.Channel]
			if err == nil && json.Unmarshal(raw, &l) == nil {
				if !all {
					s.remotes.update(s, app, func(n *remoteNode) { n.Channels = l.Data })
				}
				return l.Data
			}
		}
		var out []satori.Channel
		s.remotes.update(s, app, func(n *remoteNode) { out = slices.Clone(n.Channels) })
		for i := range out {
			if out[i].Data != nil {
				d := *out[i].Data
				d.Offline = true
				out[i].Data = &d
			}
		}
		return out
	})
}

// RemoteGuilds are the groups the Iridiums linked here share, for c (satori.Remotes), as
// RemoteChannels.
func (b satoriBackend) RemoteGuilds(ctx context.Context, c satori.Caller) []satori.Guild {
	s := b.s
	return remoteLists(s, ctx, c, func(app string, online bool) []satori.Guild {
		if online {
			cctx, cancel := context.WithTimeout(ctx, remoteWait)
			defer cancel()
			raw, err := s.forwardTo(cctx, s.callerAs(c), app, "guild.list", nil)
			var l satori.List[satori.Guild]
			if err == nil && json.Unmarshal(raw, &l) == nil {
				s.remotes.update(s, app, func(n *remoteNode) { n.Guilds = l.Data })
				return l.Data
			}
		}
		var out []satori.Guild
		s.remotes.update(s, app, func(n *remoteNode) { out = slices.Clone(n.Guilds) })
		for i := range out {
			if out[i].Data != nil {
				d := *out[i].Data
				d.Offline = true
				out[i].Data = &d
			}
		}
		return out
	})
}

// remoteLists is what of returns of each Iridium linked here, asked at once, in their order: for
// one who reads what they share (manager) alone.
func remoteLists[T any](s *Server, ctx context.Context, c satori.Caller, of func(app string, online bool) []T) []T {
	if s.linkc == nil || !s.manager(s.callerAs(c)) {
		return nil
	}
	apps := s.nodeApps()
	got := make([][]T, len(apps))
	var wg sync.WaitGroup
	for i, app := range apps {
		wg.Go(func() { got[i] = of(app, s.nodeOnline(app)) })
	}
	wg.Wait()
	var out []T
	for _, l := range got {
		out = append(out, l...)
	}
	return out
}

// remotes are what each Iridium linked here shares with this one, as last known (remoteNode),
// by its app's ID; kept across a restart ("remote:<app>").
type remotes struct {
	mu    sync.Mutex
	nodes map[string]*remoteNode
}

// remoteNode is what one Iridium linked here shares, as last known: its channels and groups as
// listed (ids here), and of each channel (by its id here) the words said there since (for
// unread), the latest maxRemoteSaid.
type remoteNode struct {
	Channels []satori.Channel         `json:"channels,omitempty"`
	Guilds   []satori.Guild           `json:"guilds,omitempty"`
	Said     map[string][]remoteWords `json:"said,omitempty"`
}

// remoteWords are words said in a channel another Iridium shares: their number and author.
type remoteWords struct {
	Seq    int64  `json:"seq"`
	Author string `json:"author,omitempty"`
}

const maxRemoteSaid = 200

// update changes what is known of app's by f, and keeps it.
func (r *remotes) update(s *Server, app string, f func(n *remoteNode)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.node(s, app)
	was, _ := json.Marshal(n)
	f(n)
	if now, _ := json.Marshal(n); !bytes.Equal(was, now) && s.st != nil {
		if err := s.st.Keep("remote:"+app, string(now)); err != nil {
			s.logf("server: what %s shares: %v", app, err)
		}
	}
}

// node is app's, read from where it is kept the first time. Under mu.
func (r *remotes) node(s *Server, app string) *remoteNode {
	if r.nodes == nil {
		r.nodes = map[string]*remoteNode{}
	}
	n := r.nodes[app]
	if n == nil {
		n = &remoteNode{}
		if s.st != nil {
			_ = json.Unmarshal([]byte(s.st.Kept("remote:"+app)), n)
		}
		r.nodes[app] = n
	}
	return n
}

// remoteEvent takes event ev of Iridium app (its link's event stream, link.Client.OnEvent): its
// ids made this one's, kept in this one's outbox for the connections that see it (Sees: those
// who read what is shared), the channel's row and words brought up to date, unread and marks
// told. Its link takes messages live (docs/link.md "边写边显示"): an agent's message as it is
// written goes to the connections here that take them so, and once it is whole (or as it comes
// whole, from an Iridium before that) it is counted, once, and told whole to the others.
func (s *Server) remoteEvent(app string, ev satori.Event) {
	if s.sat != nil && ev.Channel == nil && ev.Guild != nil && strings.HasPrefix(ev.Type, "guild-") {
		s.remoteGuildEvent(app, ev)
		return
	}
	if s.sat == nil || ev.Channel == nil || ev.Channel.ID == "" {
		return
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	var here satori.Event
	if json.Unmarshal(s.fromNode(s.nodeIDs(app), "event", raw), &here) != nil || here.Channel == nil {
		return
	}
	ch := here.Channel.ID
	m := here.Message
	kind, writing, live := remoteKind(&here)
	// Words, whole: a person's, an agent's (said, as it is told: progress, its turn's last reply).
	said := m != nil && here.Type != "message-deleted" && !writing && slices.Contains([]string{channel.KindUser, channel.KindSaid, "progress", "reply"}, kind)
	words := false
	var seq int64
	s.remotes.update(s, app, func(n *remoteNode) {
		if !said {
			return
		}
		var err error
		if seq, err = strconv.ParseInt(m.ID, 10, 64); err != nil {
			return
		}
		if n.Said == nil {
			n.Said = map[string][]remoteWords{}
		}
		l := n.Said[ch]
		// Told again (each change of it, live; whole after live): counted once, its row's words
		// those it has now where it is the newest.
		seen := slices.ContainsFunc(l, func(w remoteWords) bool { return w.Seq == seq })
		if !seen {
			if len(l) >= maxRemoteSaid && seq < slices.MinFunc(l, func(a, b remoteWords) int { return cmp.Compare(a.Seq, b.Seq) }).Seq {
				return // older than all kept: long counted
			}
			author := ""
			if m.User != nil {
				author = m.User.ID
			}
			l = append(l, remoteWords{Seq: seq, Author: author})
			n.Said[ch] = l[max(0, len(l)-maxRemoteSaid):]
			words = true
		}
		if slices.ContainsFunc(l, func(w remoteWords) bool { return w.Seq > seq }) {
			return
		}
		// Its row: the last words, when.
		for i, c := range n.Channels {
			if c.ID == ch && c.Data != nil {
				d := *c.Data
				d.Last = &api.LastSaid{Role: "user", Text: satori.Plain(satori.Parse(m.Content), nil), At: m.CreatedAt}
				if m.User != nil {
					d.Last.Nick = cmp.Or(m.User.Name, m.User.ID)
				}
				if kind != channel.KindUser {
					d.Last.Role = "assistant"
				}
				d.UpdatedAt = max(d.UpdatedAt, m.CreatedAt)
				n.Channels[i].Data = &d
			}
		}
	})
	if live {
		s.sat.PutLive(ch, here, here.Type == "message-updated")
		if words {
			s.sat.PutWhole(ch, wholeOf(here))
		}
	} else {
		s.sat.Put(ch, here)
	}
	if words {
		s.remoteAts(ch, seq, m)
		s.unreadSoon()
		if kind == channel.KindUser {
			go s.remoteWake(app, here.Channel, seq, m)
		}
	}
}

// remoteGuildEvent takes guild-added, guild-updated or guild-removed of Iridium app (a group it
// shares here, made, renamed, moved, gone: satori.Service.Guilds): its ids made this one's, what is
// known of its groups brought up to date, kept in the outbox for those who read what it shares.
func (s *Server) remoteGuildEvent(app string, ev satori.Event) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	var here satori.Event
	if json.Unmarshal(s.fromNode(s.nodeIDs(app), "event", raw), &here) != nil || here.Guild == nil || here.Guild.Data == nil {
		return
	}
	g := *here.Guild
	s.remotes.update(s, app, func(n *remoteNode) {
		i := slices.IndexFunc(n.Guilds, func(x satori.Guild) bool { return x.ID == g.ID })
		switch {
		case here.Type == "guild-removed":
			if i >= 0 {
				n.Guilds = slices.Delete(n.Guilds, i, i+1)
			}
		case i >= 0:
			n.Guilds[i] = g
		default:
			n.Guilds = append(n.Guilds, g)
		}
	})
	s.sat.Put(g.ID, here)
}

// remoteKind is the kind of the message event ev tells of (its _data.kind; the event's where it
// has none), whether it is being written, and whether ev is one an Iridium tells the connections
// that take messages live alone (internal/satori live.go): of an agent's turn (its work, its
// words, an ask) or one being written; a message of that turn taken away (one of no words).
func remoteKind(ev *satori.Event) (kind string, writing, live bool) {
	if ev.Message == nil || !strings.HasPrefix(ev.Type, "message-") {
		return "", false, false
	}
	d, _ := ev.Message.Data.(map[string]any)
	own, _ := d["kind"].(string)
	writing, _ = d["writing"].(bool)
	kind = own
	if kind == "" && ev.XData != nil {
		kind = ev.XData.Kind
	}
	switch {
	case ev.Type == "message-deleted":
		live = own == channel.KindWork
	default:
		live = writing || slices.Contains([]string{channel.KindWork, channel.KindSaid, "progress", "reply", channel.KindAsk}, own)
	}
	return kind, writing, live
}

// workElem is a message's work as it carries it live (satori live.go workElement).
var workElem = regexp.MustCompile(`<` + satori.Adapter + `:work\b[^>]*/>`)

// wholeOf is live event ev of a message now whole as the connections that take messages whole
// are told it: made, its work left out.
func wholeOf(ev satori.Event) satori.Event {
	m := *ev.Message
	m.Content = workElem.ReplaceAllString(m.Content, "")
	m.UpdatedAt = 0
	ev.Type, ev.Message = "message-created", &m
	return ev
}

// remoteWake wakes each agent here that message m, number seq of channel ch of Iridium app (its
// ids this one's), names by its <at id/> (docs/link.md "重新设计"), as its own channel's words
// that name it do (wakeThere): words of that Iridium's own people alone (its logins here,
// "<app>/<login>"). This one's own people's words woke theirs as they were said (wakeSent): the
// echo of them wakes none, nor any other author that Iridium names (it could name anyone here).
// No run of agents passing words on is counted across two Iridiums: an agent's wakes none.
func (s *Server) remoteWake(app string, ch *satori.Channel, seq int64, m *satori.Message) {
	if s.relay == nil || m.User == nil {
		return
	}
	login, theirs := strings.CutPrefix(m.User.ID, app+"/")
	if !theirs || login == "" {
		return
	}
	if _, agent := s.sessionOf(login); agent {
		return
	}
	name := cmp.Or(m.User.Name, m.User.Nick, login)
	o := s.identity(app, login, name)
	src := session.FromLogin(app, login, sourceTag(satori.Caller{AppName: s.Tag(app), LoginName: name}))
	// Counted to whoever used it, that Iridium's person, by its login here ("<app>/<login>", via
	// app; kumo, 2026-12-08), as a session that Iridium drives counts to its caller there
	// (docs/link.md "用量"), never to one of this one's people.
	s.wakeThere(app, ch, seq, m.Content, m.User.ID, o, src, &o)
}

// wakeSent wakes each agent here that c's words (said: as c wrote them, its <at id/> as they are
// here), said by message.create in channel ch of Iridium app (out: its answer, the messages they
// became), name: at once, as c's turn, c one of this one's people (an agent's words wake none:
// remoteWake).
func (s *Server) wakeSent(c caller, app, ch, said string, out json.RawMessage) {
	if s.relay == nil || c.session != "" || !strings.Contains(said, "<at ") {
		return
	}
	var ms []satori.Message
	if json.Unmarshal(out, &ms) != nil || len(ms) == 0 {
		return
	}
	seq, err := strconv.ParseInt(ms[0].ID, 10, 64)
	if err != nil {
		return
	}
	o := c.Identity
	o.Name = cmp.Or(o.Name, s.Tag(c.ID()))
	go s.wakeThere(app, &satori.Channel{ID: app + "/" + ch, Name: s.remoteName(app, ch)}, seq, said, c.ID(), o, s.fromOf(c, ""), nil)
}

// wakeThere gives each agent here that said (message seq of channel ch of Iridium app, by from)
// names its words (relay.DeliverThere), as o's turn, from src, counted to payer (nil: o).
func (s *Server) wakeThere(app string, ch *satori.Channel, seq int64, said, from string, o gate.Identity, src string, payer *gate.Identity) {
	var woken []string
	for _, e := range satori.Ats(said) {
		sid, agent := s.sessionOf(e.Attr("id"))
		if !agent || slices.Contains(woken, sid) {
			continue
		}
		if st, err := s.ss.State(sid); err != nil || st.Archived {
			continue
		}
		woken = append(woken, sid)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		_, err := s.relay.DeliverThere(ctx, relay.There{Channel: ch.ID, Name: cmp.Or(ch.Name, s.channelName(ch.ID)), Ir: s.Tag(app), To: sid, Self: s.linkAgentName(sid),
			Seq: seq, Author: o.Name, From: from, Said: said, Src: src, Origin: &o, Payer: payer})
		cancel()
		if err != nil {
			s.logf("server: %s, named in %s: %v", sid, ch.ID, err)
		}
	}
}

// remoteName is what channel ch (its id here) of Iridium app goes by, as last listed.
func (s *Server) remoteName(app, ch string) string {
	name := ""
	s.remotes.update(s, app, func(n *remoteNode) {
		for _, c := range n.Channels {
			if c.ID == ch {
				name = c.Name
			}
		}
	})
	return name
}

// remoteAts keeps a mark for each person here not a guest that message m, number seq of channel
// ch another Iridium shares, names (<at id/> of its login, or everyone), not its own.
func (s *Server) remoteAts(ch string, seq int64, m *satori.Message) {
	all := strings.Contains(m.Content, `<at type="all"`)
	had := false
	for _, p := range s.persons() {
		c := caller{Identity: s.identity(p.app, p.login, p.name)}
		if !s.manager(c) || m.User != nil && (m.User.ID == p.login || m.User.ID == p.id) {
			continue
		}
		if all || strings.Contains(m.Content, `<at id="`+satori.Escape(p.id)+`"`) {
			if err := s.st.AddChannelAt(ch, p.member, seq, all); err == nil {
				had = true
			}
		}
	}
	if had {
		s.atsChanged()
	}
}

// remoteUnread is how much of channel ch (an id here of another Iridium's) one has not read who
// read it to read, its words those of mine: ok false, nothing known of it.
func (s *Server) remoteUnread(app, ch string, read int64, mine []string) (api.ChannelUnread, bool) {
	var out api.ChannelUnread
	ok := false
	s.remotes.update(s, app, func(n *remoteNode) {
		for _, w := range n.Said[ch] {
			ok = true
			out.End = max(out.End, w.Seq)
			if w.Seq > read && !slices.Contains(mine, w.Author) {
				out.N++
			}
		}
	})
	out.Read = min(read, out.End)
	return out, ok
}

// remoteReadPost is POST internal/channels/{app}/{ch}/read of channel ch of Iridium app (its id
// here, id): the caller, a person here not a guest, has read it up to req.Seq.
func (s *Server) remoteReadPost(w http.ResponseWriter, r *http.Request, app, id string) {
	c := callerOf(r)
	if c.byAgent() || !s.manager(c) {
		forbid(w, errSharedGuest)
		return
	}
	var req api.Read
	if !readJSON(w, r, &req) {
		return
	}
	end, _ := s.remoteUnread(app, id, 0, nil)
	seq := req.Seq
	if end.End > 0 {
		seq = min(seq, end.End)
	}
	if seq < 1 {
		refuse(w, http.StatusBadRequest, "bad_request", "seq: the number of a message of the channel")
		return
	}
	if moved, err := s.st.SetChannelRead(id, s.memberOf(c), s.satoriUser(c).Name, seq); err != nil {
		s.fault(w, err)
		return
	} else if moved {
		s.unreadSoon()
	}
	if had, err := s.st.ClearChannelAts(id, s.readerOf(c), seq); err == nil && had {
		s.atsChanged()
	}
	reply(w, http.StatusOK, api.ChannelReads{Channel: id, End: end.End, Readers: []api.Reader{}})
}

// remoteRead is how far session's agent has read channel ch (its id there) of Iridium app: the
// newest message of the last newest page it read there, or of what it was given as it spoke;
// kept as a person's read place is (channel_reads, by "<app>/<ch>" and its member), so that a
// restart does not lose it.
func (s *Server) remoteRead(session, app, ch string) int64 {
	if s.st == nil || session == "" || ch == "" {
		return 0
	}
	seq, err := s.st.ChannelReadOf(app+"/"+ch, ident.AgentOf(s.self, session))
	if err != nil {
		s.logf("server: how far %s read %s/%s: %v", session, app, ch, err)
	}
	return seq
}

// noteRemoteRead: session's agent has read channel ch of Iridium app up to message seq.
func (s *Server) noteRemoteRead(session, app, ch string, seq int64) {
	if s.st == nil || seq <= 0 || session == "" || ch == "" {
		return
	}
	if _, err := s.st.SetChannelRead(app+"/"+ch, ident.AgentOf(s.self, session), cmp.Or(s.ch.Name(session), session), seq); err != nil {
		s.logf("server: how far %s read %s/%s: %v", session, app, ch, err)
	}
}

var (
	_ satori.Forwarder = satoriBackend{}
	_ satori.Remotes   = satoriBackend{}
)
