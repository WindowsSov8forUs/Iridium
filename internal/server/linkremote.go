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

// turnLink is the link of c's person and that person as a caller (for an agent's ir, the login
// its turn is for; nonGuestAt, guestChannel, guildSeen). linkOf itself excludes agents so Post
// and inChannel still treat a local agent as one here.
func (s *Server) turnLink(c caller) (serverlink.Link, caller, bool) {
	p := caller{Identity: c.Identity, linkFor: c.linkFor}
	if c.byAgent() && !ident.IsPerson(p.ID()) {
		p.Login = gate.HostID
	}
	l, ok := s.linkOf(p)
	return l, p, ok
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
	if !s.linkRights(callerOf(r)).Bash || !s.linkRecord(l, req.ChannelID) {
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
// (message.create): its author c's member here ("<app>/<login>"), named as the login is, by its
// own name, no suffix (kumo, 2026-12-11: its node tells it apart); its @ wake the channel's
// agents as a person's words do. Its agent ("agent:<session>") is held to what it has read (o.Seen). Its
// files (refs): uploaded into ch (by that Iridium: linkuploads.go), no file link.
func (s *Server) linkPost(ctx context.Context, c caller, l serverlink.Link, ch, text string, refs []string, o satori.SendOpts, beforeWake func()) (api.SendReply, error) {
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
	origin.Limited = c.Limited
	r, err := s.relay.Post(ctx, relay.Post{Channel: ch, Text: text, Given: given, Images: images, Files: s.files.Refs(ch, refs), ID: o.ID, Quote: o.Quote,
		From: from,
		User: satori.User{ID: member, Name: name}, Member: member, By: c.App,
		Origin: origin,
		May:    func(string) error { return nil }, BeforeWake: beforeWake}) // shared with it: its people and agents wake those here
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
	change := loginChange{name: oneLine(req.Name, 64), avatar: req.Avatar}
	if isNode(info) && strings.HasPrefix(login, "agent:") {
		change.setAgent = true
		if req.Agent.Known() {
			change.agent = string(req.Agent)
		}
		change.runs = oneLine(req.Runs, 64)
	}
	if len(req.Avatar) > 0 {
		if len(req.Avatar) > 4<<20 {
			refuse(w, http.StatusRequestEntityTooLarge, "too_large", "avatar: at most 4 MB")
			return
		}
		sum := sha256.Sum256(req.Avatar)
		change.version = hex.EncodeToString(sum[:6])
	}
	if err := s.changeLogin(c.App, login, change); err != nil {
		s.error(w, err)
		return
	}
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

// remoteWait limits a foreground list request to one peer, per page.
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
// an agent of a turn of that Iridium's own person (a call from there). Else why not: another
// Iridium's (its person's login, a turn it called) going on to a third by this one's link
// (errThirdHop: one hop, never passed on, docs/link.md "Link 互信"); a guest, an app or an agent
// of their turns (errSharedGuest).
func (s *Server) readsShared(c caller, app string) error {
	if c.Web() {
		if a, known := s.receivedGrant(c, app); known {
			if a.Bash || len(a.Guilds) > 0 || s.nonGuest(c) && s.offersTo(app) {
				return nil
			}
			return errSharedGuest
		}
	}
	if s.nonGuest(c) {
		return nil
	}
	if ir := s.calledAt(c); ir != "" {
		if app != "" && app == s.callerApp(ir) {
			return nil
		}
		return errThirdHop
	}
	if s.isLinkCaller(c) || s.viaLink(c) {
		return errThirdHop
	}
	// A session on this host or its Computer may reply to the visiting
	// login's own node. Forwarded Link requests were handled above.
	if c.session != "" && app != "" && app == c.App {
		return nil
	}
	return errSharedGuest
}

// errSharedGuest: what other Iridiums share is not for this one's guests (docs/node.md "目标").
var errSharedGuest = &access.Denied{Reason: "only the host and people not guests, and agents of their turns, read what linked Iridiums share"}

// errThirdHop: another Iridium's call goes no further than this one: not on to a third by this
// one's link.
var errThirdHop = &access.Denied{Reason: "another Iridium's call goes no further than this one: not on to a third Iridium by this one's Link"}

// errOwnAgent: another Iridium tried to enter as login "agent:<sid>" where sid is a session this
// Iridium itself runs (withLogin).
var errOwnAgent = &access.Denied{Reason: "this is an agent of this Iridium: it cannot come in as a login of another Iridium"}

// ownAgentLogin reports whether app (another Iridium) names login "agent:<sid>" where sid is an
// agent session in this Iridium's local session manager (s.m: hosted or discovered, not a channel
// and never a far session).
func (s *Server) ownAgentLogin(app, login string) bool {
	info, ok := s.gate().Endpoint(app)
	if !ok || !isNode(info) {
		return false
	}
	sid, ok := strings.CutPrefix(login, ident.AgentPrefix)
	if !ok || sid == "" || s.m == nil {
		return false
	}
	st, err := s.m.State(sid)
	return err == nil && !st.Channel
}

// Forward makes call method of c with body, of a channel or group of Iridium node (its name, an
// old name or its app ID), there (satori.Forwarder): c one of this Iridium's people not guests,
// or an agent of one's turn (manager), or of a turn of that Iridium's own person (a call from
// there), as its own login there (linkLogin); the answer with the node put on its ids
// (fromNode).
func (b satoriBackend) Forward(ctx context.Context, c satori.Caller, node, method string, body []byte) (json.RawMessage, error) {
	s, cl := b.s, b.s.callerAs(c)
	app, err := s.nodeRef(node)
	if err == nil && app == "" {
		return nil, fmt.Errorf("%w: %s is this one", errNoNode, node)
	}
	if err != nil && (s.nonGuest(cl) || s.calledAt(cl) != "" || s.isLinkCaller(cl) || s.viaLink(cl)) {
		return nil, err
	}
	if err := s.readsShared(cl, app); err != nil {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	out, err := s.forwardTo(ctx, cl, app, method, body)
	if err != nil {
		return nil, err
	}
	// The caller may list again before the corresponding Link event arrives.
	wrote := (strings.HasPrefix(method, "channel.") || strings.HasPrefix(method, "guild.")) &&
		!strings.HasSuffix(method, ".get") && !strings.HasSuffix(method, ".list")
	if wrote {
		s.applyRemoteWrite(app, method, body)
		s.invalidateRemoteViews(app, nil)
	}
	// Direct requests for one channel or one group do not replace the
	// node's list. Consume peer metadata before replying to the caller.
	switch method {
	case "channel.get", "channel.create":
		var ch satori.Channel
		if err := json.Unmarshal(out, &ch); err != nil {
			return nil, err
		}
		rows := []satori.Channel{ch}
		s.acceptChannels(app, rows, method == "channel.create", false)
		if wrote {
			s.publishNodeRows()
			s.warmRemoteWatchers(app)
		}
		return json.Marshal(rows[0])
	case "channel.list":
		var page satori.List[satori.Channel]
		if err := json.Unmarshal(out, &page); err != nil {
			return nil, err
		}
		s.acceptChannels(app, page.Data, false, false)
		return json.Marshal(page)
	}
	if wrote {
		s.publishNodeRows()
		s.warmRemoteWatchers(app)
	}
	return out, nil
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
	as := s.linkLogin(c, app)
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
// session's) by "agent:<session>", its own name and face, its kind of agent beside — except when
// forwarding to the Iridium app that runs that session, where it goes as the person its turn is
// for; a person by its login, name and face; each with the person its turn is for (c's identity).
func (s *Server) linkLogin(c caller, app string) serverlink.Login {
	full, limited := s.linkPerson(c.Identity)
	if full == "" {
		full = gate.HostID
	}
	id := strings.TrimPrefix(full, s.self+"/")
	// A person by their own name, not the app's they came by.
	name := cmp.Or(s.Tag(full), c.Name, id)
	// Whom it is for by its whole ID, as IDs cross a Link.
	as := serverlink.Login{ID: id, Name: name, For: full, ForName: name, Limited: limited}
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
	// Never send a session back to the Iridium that runs it as "agent:<session>": there it acts
	// as the person its turn is for (c.Identity, as linkAgent set it).
	ownHost := false
	if c.session != "" && app != "" {
		r, ok := s.farOf(c.session)
		ownHost = ok && r.App == app
	}
	if c.session != "" && !ownHost {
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
	return s.ch.Shown(session)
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
		if avatar, ok := m["avatar"].(string); ok {
			d["avatar"] = avatar
		}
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
	if s.links != nil && s.links.PeerUp(app) {
		return true // their connection (docs/link.md "连接"), dialed by either side
	}
	id, ok := s.linkc.Of(app)
	return ok && s.linkc.Online(id)
}

const (
	remoteRefreshWait = 15 * time.Second
	remoteFresh       = 15 * time.Second
	remoteRetryBase   = time.Second
	remoteRetryMax    = 30 * time.Second
)

func retryableRemoteErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errNoNode) || errors.Is(err, serverlink.ErrNoLink) || access.IsDenied(err) {
		return false
	}
	var se *satori.Error
	if errors.As(err, &se) && se.Status >= 400 && se.Status < 500 {
		return false
	}
	return true
}

// Finish all pages before publishing a snapshot. A slow peer gets a longer
// budget per page in the background, without extending the interactive wait.
func fetchRemoteList[T any](s *Server, ctx context.Context, cl caller, app, method string, all bool, wait time.Duration) ([]T, error) {
	var rows []T
	for next := ""; ; {
		body, _ := json.Marshal(map[string]any{"next": next, "_data": map[string]any{"all": all}})
		pageCtx, cancel := context.WithTimeout(ctx, wait)
		raw, err := s.forwardTo(pageCtx, cl, app, method, body)
		cancel()
		if err != nil {
			return nil, err
		}
		var page satori.List[T]
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		rows = append(rows, page.Data...)
		if page.Next == "" {
			return rows, nil
		}
		next = page.Next
	}
}

// The stored rows are the union of all logins' lists. Only the positions
// returned to this reader, in the peer's order, constitute a live page set.
type remoteListKey struct {
	method, who, session string
	limited, returns     bool
}

type remoteView struct {
	order      []int
	until      time.Time     // zero until the first complete listing
	reading    chan struct{} // joined by concurrent foreground readers
	refreshing bool          // one background read or retry loop per view
}

func (s *Server) listKey(cl caller, app, method string) remoteListKey {
	who, limited := s.linkPerson(cl.Identity)
	return remoteListKey{method: method, who: who, session: cl.session, limited: limited, returns: !limited && s.offersTo(app)}
}

const nodeRowsKey = "noderows"

// nodeWatchers tracks active SSE callers watching "noderows" so the server can proactively
// prewarm linked node lists on connect, access changes, writes, and structural events.
type nodeWatchers struct {
	mu      sync.Mutex
	next    uint64
	callers map[uint64]caller
}

func (w *nodeWatchers) add(c caller) func() {
	w.mu.Lock()
	if w.callers == nil {
		w.callers = map[uint64]caller{}
	}
	w.next++
	id := w.next
	w.callers[id] = c
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		delete(w.callers, id)
		w.mu.Unlock()
	}
}

func (w *nodeWatchers) snapshot() []caller {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.callers) == 0 {
		return nil
	}
	out := make([]caller, 0, len(w.callers))
	for _, c := range w.callers {
		out = append(out, c)
	}
	return out
}

func (s *Server) peerGone(app string) <-chan struct{} {
	if s.links == nil {
		return nil
	}
	return s.links.PeerGone(app)
}

func (s *Server) publishNodeRows() {
	if s.hub != nil && !s.closed.Load() {
		s.hub.Set(nodeRowsKey, s.nodeRowsSeq.Add(1))
	}
}

// applyRemoteWrite updates the cached remote channel slice immediately after a successful
// forwarded write so SSE "noderows" reflects archive/rename/pin/delete without waiting for a
// full peer re-listing.
func (s *Server) applyRemoteWrite(app, method string, body []byte) {
	switch method {
	case "channel.delete":
		var req struct {
			ChannelID string `json:"channel_id"`
		}
		if json.Unmarshal(body, &req) != nil || req.ChannelID == "" {
			return
		}
		ch := app + "/" + req.ChannelID
		s.remotes.update(s, app, func(n *remoteNode) {
			n.Channels = slices.DeleteFunc(n.Channels, func(c satori.Channel) bool { return c.ID == ch })
			delete(n.Said, ch)
			delete(n.Audiences, ch)
		})
	case "channel.update":
		var req struct {
			ChannelID string `json:"channel_id"`
			Data      struct {
				Name *string `json:"name"`
			} `json:"data"`
			Extra *api.SessionPatch `json:"_data"`
		}
		if json.Unmarshal(body, &req) != nil || req.ChannelID == "" {
			return
		}
		ch := app + "/" + req.ChannelID
		s.remotes.update(s, app, func(n *remoteNode) {
			if req.Extra != nil && req.Extra.Archived != nil && *req.Extra.Archived {
				n.Channels = slices.DeleteFunc(n.Channels, func(c satori.Channel) bool { return c.ID == ch })
				delete(n.Said, ch)
				delete(n.Audiences, ch)
				return
			}
			for i := range n.Channels {
				if n.Channels[i].ID != ch || n.Channels[i].Data == nil {
					continue
				}
				d := *n.Channels[i].Data
				if req.Data.Name != nil {
					n.Channels[i].Name = *req.Data.Name
					d.Name = *req.Data.Name
				}
				if req.Extra != nil {
					if req.Extra.Name != nil {
						n.Channels[i].Name = *req.Extra.Name
						d.Name = *req.Extra.Name
					}
					if req.Extra.Pinned != nil {
						d.Pinned = *req.Extra.Pinned
					}
					if req.Extra.Order != nil {
						d.Order = *req.Extra.Order
					}
					if req.Extra.Color != nil {
						d.Color = *req.Extra.Color
					}
					if req.Extra.Workspace != nil {
						d.Workspace = *req.Extra.Workspace
					}
				}
				n.Channels[i].Data = &d
				return
			}
		})
	}
}

// Only a cold view waits for the peer. Expiry starts a background refresh
// while readers keep using the last complete listing. Only readers without
// a complete listing fall back to the offline rows while retrying.
func remoteRows[T any](s *Server, ctx context.Context, cl caller, app string, online, all bool, method string,
	table func(*remoteNode) []T, accept func(*remoteNode, []T) []int) ([]T, bool) {
	r := &s.remotes
	var n *remoteNode
	var conn <-chan struct{}
	var key remoteListKey
	// A canceled reader drops its unfinished view. Wake up as a new reader:
	// take over the fetch or join the caller that already did.
	for {
		key = s.listKey(cl, app, method)
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, false
		}
		n = r.node(s, app)
		conn = s.peerGone(app)
		if !online || n.conn != conn {
			n.conn, n.views, n.synced = conn, nil, nil
		}
		v := n.views[key]
		if all || v == nil || v.reading == nil {
			break
		}
		ready := v.reading
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, false
		case <-ready:
		}
		if ctx.Err() != nil || s.readsShared(cl, app) != nil {
			return nil, false
		}
		online = s.nodeOnline(app)
	}
	cached := func() ([]T, bool) {
		defer r.mu.Unlock()
		rows := table(n)
		if v := n.views[key]; !all && v != nil && !v.until.IsZero() {
			out := make([]T, 0, len(v.order))
			for _, j := range v.order {
				if j >= 0 && j < len(rows) {
					out = append(out, rows[j])
				}
			}
			return out, true
		}
		return slices.Clone(rows), false
	}
	if !online {
		return cached()
	}
	if all {
		// The archive has a different scope and must not populate the sidebar.
		r.mu.Unlock()
		rows, err := fetchRemoteList[T](s, ctx, cl, app, method, true, remoteWait)
		if err == nil {
			r.update(s, app, func(n *remoteNode) { accept(n, rows) })
			return rows, true
		}
		r.mu.Lock()
		return cached()
	}
	// A scope or membership event may have overtaken an in-flight page.
	// Revalidate once under the new scope instead of showing an empty list.
	for attempt := 0; ; attempt++ {
		v := n.views[key]
		if v != nil && (v.refreshing || time.Now().Before(v.until)) {
			return cached()
		}
		if v == nil {
			if n.views == nil {
				n.views = make(map[remoteListKey]*remoteView)
			}
			v = &remoteView{reading: make(chan struct{})}
			n.views[key] = v
		}

		// Never install a reply from before a disconnect or permission change.
		read := func(ctx context.Context, wait time.Duration) error {
			rows, err := fetchRemoteList[T](s, ctx, cl, app, method, false, wait)
			if err != nil {
				return err
			}
			r.update(s, app, func(current *remoteNode) {
				if current.views[key] != v || s.peerGone(app) != conn || key != s.listKey(cl, app, method) {
					err = serverlink.ErrNoLink
					return
				}
				v.order = accept(current, rows)
				v.until = time.Now().Add(remoteFresh)
				if current.synced == nil {
					current.synced = map[remoteListKey]bool{}
				}
				current.synced[key] = true
			})
			return err
		}
		if !v.until.IsZero() {
			if s.lctx != nil {
				s.refreshRemoteSoon(app, cl, key, v, 0, read)
			}
			return cached()
		}
		r.mu.Unlock()
		err := read(ctx, remoteWait)
		r.mu.Lock()
		close(v.reading)
		v.reading = nil
		if n.views[key] != v {
			if attempt > 0 || ctx.Err() != nil || r.closed || r.nodes[app] != n || n.views[key] != nil {
				return cached()
			}
			if s.peerGone(app) != conn || s.readsShared(cl, app) != nil {
				return cached()
			}
			continue
		}
		if err != nil {
			if ctx.Err() == nil && retryableRemoteErr(err) && !r.closed && s.lctx != nil {
				s.refreshRemoteSoon(app, cl, key, v, remoteRetryBase, read)
			} else {
				delete(n.views, key)
			}
			return cached()
		}
		out, live := cached()
		s.publishNodeRows()
		return out, live
	}
}

// Called under remotes.mu. The refresh belongs to the server, not to
// the page that timed out. Publish once the fresh rows can be read.
func (s *Server) refreshRemoteSoon(app string, cl caller, key remoteListKey, v *remoteView, initialDelay time.Duration, read func(context.Context, time.Duration) error) {
	r := &s.remotes
	v.refreshing = true
	delay := initialDelay
	r.wg.Go(func() {
		updated := false
		defer func() {
			r.mu.Lock()
			v.refreshing = false
			if n := r.nodes[app]; !updated && n != nil && n.views[key] == v {
				delete(n.views, key)
			}
			r.mu.Unlock()
		}()
		for {
			if delay > 0 {
				select {
				case <-s.lctx.Done():
					return
				case <-time.After(delay):
				}
			}
			r.mu.Lock()
			n := r.nodes[app]
			current := n != nil && n.views[key] == v && n.conn == s.peerGone(app)
			r.mu.Unlock()
			if !current || !s.nodeOnline(app) || s.readsShared(cl, app) != nil || key != s.listKey(cl, app, key.method) {
				return
			}
			if err := read(s.lctx, remoteRefreshWait); err != nil {
				if !retryableRemoteErr(err) {
					return
				}
				delay = min(max(2*delay, remoteRetryBase), remoteRetryMax)
				continue
			}
			updated = true
			s.hub.Set("channels", s.channelsSeq.Add(1))
			s.publishNodeRows()
			return
		}
	})
}

func warmRemoteMethod[T any](s *Server, cl caller, app, method string, accept func(*remoteNode, []T) []int) {
	if s.lctx == nil || s.linkc == nil || !s.nodeOnline(app) || s.readsShared(cl, app) != nil {
		return
	}
	r := &s.remotes
	key := s.listKey(cl, app, method)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	conn := s.peerGone(app)
	n := r.node(s, app)
	if n.conn != conn {
		n.conn, n.views, n.synced = conn, nil, nil
	}
	v := n.views[key]
	if v != nil && (v.reading != nil || v.refreshing || time.Now().Before(v.until)) {
		return
	}
	if v == nil {
		if n.views == nil {
			n.views = make(map[remoteListKey]*remoteView)
		}
		v = &remoteView{}
		n.views[key] = v
	}
	read := func(ctx context.Context, wait time.Duration) error {
		rows, err := fetchRemoteList[T](s, ctx, cl, app, method, false, wait)
		if err != nil {
			return err
		}
		r.update(s, app, func(current *remoteNode) {
			if current.views[key] != v || s.peerGone(app) != conn || key != s.listKey(cl, app, method) {
				err = serverlink.ErrNoLink
				return
			}
			v.order = accept(current, rows)
			v.until = time.Now().Add(remoteFresh)
			if current.synced == nil {
				current.synced = map[remoteListKey]bool{}
			}
			current.synced[key] = true
		})
		return err
	}
	s.refreshRemoteSoon(app, cl, key, v, 0, read)
}

// warmRemoteFor schedules immediate non-blocking background refreshes of guild.list and
// channel.list for caller cl on linked node app whenever its cached views are cold or expired.
func (s *Server) warmRemoteFor(app string, cl caller) {
	if s.lctx == nil || s.linkc == nil || (!cl.Web() && !cl.Host()) {
		return
	}
	warmRemoteMethod(s, cl, app, "guild.list", func(n *remoteNode, rows []satori.Guild) []int {
		return mergeRemote(&n.Guilds, rows, func(g satori.Guild) string { return g.ID })
	})
	warmRemoteMethod(s, cl, app, "channel.list", func(n *remoteNode, rows []satori.Channel) []int {
		return n.acceptChannels(rows, true, s.nonGuest(cl) && s.offersTo(app))
	})
}

// warmRemoteWatchers proactively prewarms app for every active SSE "noderows" watcher,
// deduplicated by reader scope.
func (s *Server) warmRemoteWatchers(app string) {
	if s.lctx == nil || s.linkc == nil || !s.nodeOnline(app) {
		return
	}
	watchers := s.nodeWatch.snapshot()
	if len(watchers) == 0 {
		return
	}
	seen := make(map[remoteListKey]bool, len(watchers))
	for _, cl := range watchers {
		if s.readsShared(cl, app) != nil {
			continue
		}
		key := s.listKey(cl, app, "channel.list")
		if seen[key] {
			continue
		}
		seen[key] = true
		s.warmRemoteFor(app, cl)
	}
}

func cachedRemoteView[T any](s *Server, cl caller, app string, online bool, now time.Time, method string, table func(*remoteNode) []T) (rows []T, live, warm bool) {
	r := &s.remotes
	key := s.listKey(cl, app, method)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, false, false
	}
	n := r.node(s, app)
	conn := s.peerGone(app)
	if !online || n.conn != conn {
		n.conn, n.views, n.synced = conn, nil, nil
	}
	all := table(n)
	if v := n.views[key]; online && v != nil && !v.until.IsZero() {
		out := make([]T, 0, len(v.order))
		for _, j := range v.order {
			if j >= 0 && j < len(all) {
				out = append(out, all[j])
			}
		}
		return out, true, now.Before(v.until)
	}
	live = online && n.conn == conn && n.synced[key]
	return slices.Clone(all), live, false
}

// nodeRowsFor builds the carried SSE state "noderows" for caller c strictly from the server's
// in-memory remote caches (never blocking on peer RPC). Cold or expired views for online peers
// trigger an immediate background refresh that publishes again as soon as it lands.
func (s *Server) nodeRowsFor(c caller) []byte {
	out := api.NodeRows{Guilds: []api.Workspace{}, Channels: []api.Session{}}
	if s.linkc == nil || (!c.Web() && !c.Host()) {
		b, _ := json.Marshal(out)
		return b
	}
	now := time.Now()
	for _, app := range s.nodeApps() {
		if s.readsShared(c, app) != nil {
			continue
		}
		online := s.nodeOnline(app)
		gs, gLive, gWarm := cachedRemoteView(s, c, app, online, now, "guild.list", func(n *remoteNode) []satori.Guild { return n.Guilds })
		cs, cLive, cWarm := cachedRemoteView(s, c, app, online, now, "channel.list", func(n *remoteNode) []satori.Channel { return n.Channels })
		if online && (!gWarm || !cWarm) {
			s.warmRemoteFor(app, c)
		}
		for _, g := range gs {
			if g.Data == nil || !s.seesRemote(c, app, satori.Audience{Guild: s.cachedGuild(app, g.Data.ID)}) {
				continue
			}
			w := *g.Data
			if w.Name == "" {
				w.Name = g.Name
			}
			w.Offline = !gLive
			out.Guilds = append(out.Guilds, w)
		}
		for _, ch := range cs {
			if ch.Data == nil || !s.remoteVisible(c, app, ch.ID) {
				continue
			}
			row := *ch.Data
			if row.ID == "" {
				row.ID = ch.ID
			}
			row.Offline = !cLive
			out.Channels = append(out.Channels, row)
		}
	}
	b, _ := json.Marshal(out)
	return b
}

// RemoteChannels and RemoteGuilds still check the current audience on every
// cache hit. A local page can be read under a different grant from the first.
func (b satoriBackend) RemoteChannels(ctx context.Context, c satori.Caller, all bool) []satori.Channel {
	s := b.s
	cl := s.callerAs(c)
	return remoteLists(s, cl, func(app string, online bool) []satori.Channel {
		out, live := remoteRows(s, ctx, cl, app, online, all, "channel.list",
			func(n *remoteNode) []satori.Channel { return n.Channels },
			func(n *remoteNode, rows []satori.Channel) []int {
				return n.acceptChannels(rows, !all, !all && s.nonGuest(cl) && s.offersTo(app))
			})
		out = slices.DeleteFunc(out, func(ch satori.Channel) bool { return ch.Data == nil || !s.remoteVisible(cl, app, ch.ID) })
		for i := range out {
			d := *out[i].Data
			d.Offline = !live
			out[i].Data = &d
		}
		return out
	})
}

func (b satoriBackend) RemoteGuilds(ctx context.Context, c satori.Caller) []satori.Guild {
	s := b.s
	cl := s.callerAs(c)
	return remoteLists(s, cl, func(app string, online bool) []satori.Guild {
		out, live := remoteRows(s, ctx, cl, app, online, false, "guild.list",
			func(n *remoteNode) []satori.Guild { return n.Guilds },
			func(n *remoteNode, rows []satori.Guild) []int {
				return mergeRemote(&n.Guilds, rows, func(g satori.Guild) string { return g.ID })
			})
		out = slices.DeleteFunc(out, func(g satori.Guild) bool {
			return g.Data == nil || !s.seesRemote(cl, app, satori.Audience{Guild: s.cachedGuild(app, g.Data.ID)})
		})
		for i := range out {
			d := *out[i].Data
			d.Offline = !live
			out[i].Data = &d
		}
		return out
	})
}

// remoteLists is what of returns of each Iridium linked here, asked at once, in their order: for
// one who reads what they share (manager) alone.
func remoteLists[T any](s *Server, cl caller, of func(app string, online bool) []T) []T {
	if s.linkc == nil || !cl.Web() && !cl.Host() {
		return nil
	}
	apps := s.nodeApps()
	got := make([][]T, len(apps))
	var wg sync.WaitGroup
	for i, app := range apps {
		if s.readsShared(cl, app) == nil {
			wg.Go(func() { got[i] = of(app, s.nodeOnline(app)) })
		}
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
	mu     sync.Mutex
	nodes  map[string]*remoteNode
	closed bool
	wg     sync.WaitGroup
}

func (r *remotes) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.wg.Wait()
}

// remoteNode is what one Iridium linked here shares, as last known: its channels and groups as
// listed (ids here), and of each channel (by its id here) the words said there since (for
// unread), the latest maxRemoteSaid.
type remoteNode struct {
	// A live view belongs to one connection. Restarted nodes always revalidate.
	conn      <-chan struct{}
	views     map[remoteListKey]*remoteView
	synced    map[remoteListKey]bool
	Audiences map[string]satori.Audience `json:"audiences,omitempty"`
	Channels  []satori.Channel           `json:"channels,omitempty"`
	Guilds    []satori.Guild             `json:"guilds,omitempty"`
	Said      map[string][]remoteWords   `json:"said,omitempty"`
}

// A grant can change which rows exist without changing a login's own
// permissions. Wake the lists after invalidating reads under the old scope.
func (s *Server) receiveLinkAccess(app string, a api.LinkAccess) {
	s.invalidateRemoteViews(app, &a)
	s.hub.Set("channels", s.channelsSeq.Add(1))
	s.publishNodeRows()
	s.warmRemoteWatchers(app)
}

// Drop all readers' live views, including unfinished reads, but keep the
// offline rows. A new grant and its invalidation must be applied together.
func (s *Server) invalidateRemoteViews(app string, grant *api.LinkAccess) {
	s.remotes.mu.Lock()
	defer s.remotes.mu.Unlock()
	if grant != nil {
		s.receivedAccess.Store(app, *grant)
	}
	if n := s.remotes.nodes[app]; n != nil {
		n.views = nil
	}
}

// A structural event may change both the order and membership of a list.
// Message events update the shared rows in place without invalidating it.
func (n *remoteNode) invalidate(method string) {
	for k := range n.views {
		if k.method == method {
			delete(n.views, k)
		}
	}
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
		if g := s.gate(); g != nil {
			if _, ok := g.Endpoint(app); !ok {
				return
			}
		}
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
	structural := false
	var seq int64
	s.remotes.update(s, app, func(n *remoteNode) {
		if strings.HasPrefix(here.Type, "channel-") || strings.HasPrefix(here.Type, "guild-member-") ||
			here.Type == "message-deleted" || here.Audience != nil && n.Audiences[ch] != *here.Audience {
			n.invalidate("channel.list")
			structural = true
		}
		if here.Type == "channel-removed" {
			n.Channels = slices.DeleteFunc(n.Channels, func(c satori.Channel) bool { return c.ID == ch })
			delete(n.Said, ch)
			delete(n.Audiences, ch)
			return
		}
		if here.Type == "channel-updated" && here.Channel != nil {
			for i := range n.Channels {
				if n.Channels[i].ID == ch {
					if here.Channel.Name != "" {
						n.Channels[i].Name = here.Channel.Name
						if n.Channels[i].Data != nil {
							d := *n.Channels[i].Data
							d.Name = here.Channel.Name
							n.Channels[i].Data = &d
						}
					}
					if here.Channel.Data != nil {
						d := *here.Channel.Data
						if d.ID == "" {
							d.ID = ch
						}
						if d.Last == nil && n.Channels[i].Data != nil {
							d.Last = n.Channels[i].Data.Last
						}
						n.Channels[i].Data = &d
					}
					break
				}
			}
		} else if here.Type == "channel-added" && here.Channel != nil && here.Channel.Data != nil {
			mergeRemote(&n.Channels, []satori.Channel{*here.Channel}, func(c satori.Channel) string { return c.ID })
		}
		n.rememberAudience(ch, here.Audience)
		here.Audience = nil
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
				} else {
					d.Needs = ""
					d.NeedsFor = nil
					d.NeedsNames = nil
				}
				d.UpdatedAt = max(d.UpdatedAt, m.CreatedAt)
				n.Channels[i].Data = &d
			}
		}
	})
	if here.Type == "guild-member-removed" || here.Type == "channel-removed" {
		s.atsChanged()
		s.unreadSoon()
		s.hub.Set("channels", s.channelsSeq.Add(1))
	}
	if structural {
		s.publishNodeRows()
		s.warmRemoteWatchers(app)
	} else if words {
		s.publishNodeRows()
	}
	if live {
		s.sat.PutLive(ch, here, here.Type == "message-updated")
		if words {
			s.sat.PutWhole(ch, wholeOf(here))
		}
	} else {
		s.sat.Put(ch, here)
	}
	if words {
		s.remoteAts(app, ch, seq, m)
		s.unreadSoon()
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
		n.invalidate("guild.list")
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
	s.publishNodeRows()
	s.warmRemoteWatchers(app)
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
func (s *Server) remoteAts(app, ch string, seq int64, m *satori.Message) {
	all := strings.Contains(m.Content, `<at type="all"`)
	had := false
	for _, p := range s.persons() {
		c := caller{Identity: s.identity(p.app, p.login, p.name)}
		if !s.remoteVisible(c, app, ch) || m.User != nil && (m.User.ID == p.login || m.User.ID == p.id) {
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
	if c.byAgent() || !s.remoteVisible(c, app, id) {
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

// A page lists only the rows its login may see. Deletion events, not an
// omission in another login's list, remove rows from the node cache.
func mergeRemote[T any](target *[]T, rows []T, key func(T) string) []int {
	old := *target
	order := make([]int, 0, len(rows))
	at := make(map[string]int, len(old))
	for i, row := range old {
		at[key(row)] = i
	}
	for _, row := range rows {
		k := key(row)
		if i, ok := at[k]; ok {
			old[i] = row
		} else {
			at[k] = len(old)
			old = append(old, row)
		}
		order = append(order, at[k])
	}
	*target = old
	return order
}

func (n *remoteNode) rememberAudience(ch string, a *satori.Audience) {
	if a == nil {
		return
	}
	if n.Audiences == nil {
		n.Audiences = map[string]satori.Audience{}
	}
	n.Audiences[ch] = *a
}

func (s *Server) acceptChannels(app string, rows []satori.Channel, cache, refreshReturns bool) {
	s.remotes.update(s, app, func(n *remoteNode) { n.acceptChannels(rows, cache, refreshReturns) })
}

// Only a complete listing fetched by a login entitled to return visits
// can prove the absence of an agent. A narrower listing may omit it.
func (n *remoteNode) acceptChannels(rows []satori.Channel, cache, refreshReturns bool) []int {
	if refreshReturns {
		for ch, a := range n.Audiences {
			if a.Return {
				a.Return = false
				n.Audiences[ch] = a
			}
		}
	}
	for i := range rows {
		n.rememberAudience(rows[i].ID, rows[i].Audience)
		rows[i].Audience = nil
	}
	if cache {
		return mergeRemote(&n.Channels, rows, func(c satori.Channel) string { return c.ID })
	}
	return nil
}

func (s *Server) remoteVisible(c caller, app, ch string) bool {
	s.remotes.mu.Lock()
	a, known := s.remotes.node(s, app).Audiences[ch]
	s.remotes.mu.Unlock()
	if !known {
		_, modern := s.receivedAccess.Load(app)
		return !modern && s.nonGuest(c)
	}
	a.Guild = s.cachedGuild(app, a.Guild)
	return s.seesRemote(c, app, a)
}
