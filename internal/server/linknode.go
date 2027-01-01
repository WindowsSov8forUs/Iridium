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
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// What of another Iridium's channels is read here through its link (docs/link.md "重新设计"):
// the faces of its users and channels, the files its messages name. Each is asked of it with this
// one's TOKEN there (link.Client), by one here who reads what it shares (manager).

// ---- faces ----

// nodeFacePath is a face another Iridium names by a path of its own: a person's (gate.AvatarPrefix),
// a channel's or an agent's, an app's login's, a library card's, its own; nothing else of it is asked.
// An image of a pack one of its own has on (packs.go) is read as one.
// One of an Iridium linked there, as it names it (nodes/{node}/avatar?src=: nodeAsk read through
// it, A to B to C) too.
var nodeFacePath = regexp.MustCompile(`^(?:/_ir/avatar/[^/]+|/v1/internal/channels/[^/]+/avatar|/v1/internal/agents/[^/]+/avatar|/v1/internal/guilds/[0-9]+/avatar|/v1/internal/apps/[^/]+/logins/[^/]+/avatar|/v1/internal/(?:appearances|templates)/[^/]+/avatar|/v1/internal/packs/[^/]+/[^/]+|/v1/internal/face|/v1/internal/nodes/[^/]+/avatar)$`)

// nodeFaceURL is face src, a path at Iridium app, as an address here (GET internal/nodes/{app}/
// avatar?src=…, nodeAvatarGet), src's version (v) its own; any other face (none, a data: URL, a
// glyph) as it is.
func nodeFaceURL(app, src string) string {
	if !strings.HasPrefix(src, "/") || strings.HasPrefix(src, "//") {
		return src
	}
	u, err := url.Parse(src)
	if err != nil {
		return src
	}
	q := url.Values{"src": {src}}
	if v := u.Query().Get("v"); v != "" {
		q.Set("v", v)
	}
	return "/v1/internal/nodes/" + url.PathEscape(app) + "/avatar?" + q.Encode()
}

// faces makes each face in v (an "avatar" field) of Iridium app one here (nodeFaceURL).
func (n nodeIDs) faces(v any) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			n.faces(e)
		}
	case map[string]any:
		for k, e := range x {
			if t, ok := e.(string); ok && k == "avatar" {
				x[k] = nodeFaceURL(n.app, t)
				continue
			}
			n.faces(e)
		}
	}
}

// nodeAvatarGet is GET internal/nodes/{node}/avatar?src=: face src (a path of its, nodeFacePath)
// of Iridium node (its name, an old name or its app ID), read there and kept here (nodeFace).
// Another Iridium's person reads it too (a face of a node this one links, which the + of a
// channel here lists for it: nodeAsk); faces alone (nodeFacePath).
func (s *Server) nodeAvatarGet(w http.ResponseWriter, r *http.Request) {
	app, err := s.nodeRef(r.PathValue("node"))
	c := callerOf(r)
	if err := s.readsShared(c, app); err != nil && !s.isLinkCaller(c) && !s.manager(c) {
		s.forbid(w, r, err)
		return
	}
	if err == nil && app == "" {
		err = errNoNode
	}
	if placeError(w, err) {
		return
	}
	src := r.URL.Query().Get("src")
	if u, err := url.Parse(src); err == nil {
		if strings.HasPrefix(u.Path, "/v1/internal/guilds/") {
			gid, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/v1/internal/guilds/"), "/avatar"), 10, 64)
			if err != nil || !s.seesRemote(c, app, satori.Audience{Guild: s.cachedGuild(app, gid)}) {
				refuse(w, fault.NotFound, "no avatar")
				return
			}
		}
		if r.URL.Query().Get("size") == "large" {
			q := u.Query()
			q.Set("size", "large")
			u.RawQuery = q.Encode()
			src = u.String()
		}
	}
	s.nodeAvatar(w, r, app, src)
}

// nodeDecline is POST internal/nodes/{node}/guilds/{guild}/decline: group guild (its ID there)
// that Iridium shares with this one, shared no more: that Iridium takes it out of its Link's
// share (sessions.Peer Decline; kumo #440, 2026-12-16). One who reads that group here asks it.
func (s *Server) nodeDecline(w http.ResponseWriter, r *http.Request) {
	// Its share to this whole Iridium: one of this one's not a guest (hasAll), never another's
	// passing by (a settingsMember is one of this one's to it).
	c := callerOf(r)
	if !s.hasAll(c) || !c.member && (s.isLinkCaller(c) || s.viaLink(c) || s.calledAt(c) != "") {
		if !c.Web() && !c.Host() && !c.member {
			s.forbid(w, r, &access.Denied{What: "declining a shared group", Need: access.NeedRule, Rule: "a login of this Iridium, or an Admin in Settings › 成员"})
			return
		}
		s.forbid(w, r, errSharedGuest)
		return
	}
	app, err := s.nodeRef(r.PathValue("node"))
	if err == nil && app == "" {
		err = errNoNode
	}
	if placeError(w, err) {
		return
	}
	gid, err := strconv.ParseInt(r.PathValue("guild"), 10, 64)
	if err != nil || gid <= 0 {
		refuse(w, fault.BadRequest, "guild: not a group's ID")
		return
	}
	if !s.seesRemote(c, app, satori.Audience{Guild: s.cachedGuild(app, gid)}) {
		refuse(w, fault.NotFound, "no such group shared here")
		return
	}
	rm := s.far.Remote(app)
	if !rm.Online() {
		placeError(w, s.nodeDown(app))
		return
	}
	if err := rm.Decline(r.Context(), gid); err != nil {
		if errors.Is(err, sessions.ErrOlder) {
			refuse(w, fault.PeerOld, s.nodeName(app)+" is of an older version, which takes no decline")
			return
		}
		s.error(w, r, err)
		return
	}
	s.logf("server: %s declined group %d of %s", c.Name, gid, s.nodeName(app))
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// nodeFaceFresh bounds how long an unversioned (?v= omitted) cached remote face is served before
// revalidating upstream with If-None-Match.
var nodeFaceFresh = 30 * time.Second

const maxNodeFaceBytes = 4 << 20

type nodeFaceResult struct {
	img []byte
	v   string
	ok  bool
}

type singleflightCall[V any] struct {
	done chan struct{}
	val  V
	err  error
}

type singleflightGroup[V any] struct {
	mu    sync.Mutex
	calls map[string]*singleflightCall[V]
}

func (g *singleflightGroup[V]) Do(key string, fn func() (V, error)) (V, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*singleflightCall[V])
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		<-c.done
		return c.val, c.err
	}
	c := &singleflightCall[V]{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()
	c.val, c.err = fn()
	return c.val, c.err
}

func (s *Server) forgetNodeFaces(apps ...string) {
	if s == nil {
		return
	}
	for _, app := range apps {
		if app == "" {
			continue
		}
		prefix := "nodeface:" + app + ":"
		s.nodeFaceChecked.Range(func(k, _ any) bool {
			if ks, ok := k.(string); ok && strings.HasPrefix(ks, prefix) {
				s.nodeFaceChecked.Delete(k)
			}
			return true
		})
		if s.st != nil {
			_ = s.st.DeleteAvatarsPrefix(prefix)
			_ = s.st.ForgetKept(farPacks + app)
		}
	}
	s.packsChanged()
}

func faceETagMatches(inm, v string) bool {
	if inm == "" || v == "" {
		return false
	}
	want := `"` + v + `"`
	for part := range strings.SplitSeq(inm, ",") {
		p := strings.TrimPrefix(strings.TrimSpace(part), "W/")
		if p == "*" || p == want {
			return true
		}
	}
	return false
}

// nodeAvatar serves face src of Iridium app, the caller let already.
func (s *Server) nodeAvatar(w http.ResponseWriter, r *http.Request, app, src string) {
	img, v, ok := s.nodeFaceFor(r.Context(), app, src, r.Header.Get("If-None-Match"))
	if !ok {
		refuse(w, fault.NotFound, "no avatar")
		return
	}
	serveFace(w, r, img, v)
}

// nodeFace is face src of Iridium app (a path of its, nodeFacePath): kept here by its path, read
// there again when its version (src's v) is another, or none is given; not connected, the one
// kept. ok false: none (there, or here as it is not connected).
func (s *Server) nodeFace(ctx context.Context, app, src string) (img []byte, v string, ok bool) {
	return s.nodeFaceFor(ctx, app, src, "")
}

// nodeFaceKey is where the face at path of Iridium app is kept here (store.Avatar), by what else
// its address says.
func nodeFaceKey(app, path, of, src, model string, large bool) string {
	key := "nodeface:" + app + ":" + path + "?of=" + of + "&src=" + src
	if model != "" {
		key += "&model=" + model
	}
	if large {
		key += "&size=large"
	}
	return key
}

func (s *Server) nodeFaceFor(ctx context.Context, app, src, clientINM string) (img []byte, v string, ok bool) {
	u, err := url.Parse(src)
	if err != nil || !nodeFacePath.MatchString(u.EscapedPath()) || slices.ContainsFunc(strings.Split(u.Path, "/"), func(p string) bool { return p == "." || p == ".." }) {
		return nil, "", false
	}
	q := u.Query()
	want, of, far, size, model := q.Get("v"), q.Get("of"), q.Get("src"), q.Get("size"), q.Get("model")
	ask := url.Values{}
	if of != "" {
		ask.Set("of", of)
	}
	if far != "" {
		ask.Set("src", far)
	}
	if want != "" {
		ask.Set("v", want)
	}
	if size != "" {
		ask.Set("size", size)
	}
	if model != "" {
		ask.Set("model", model)
	}
	there := u.EscapedPath()
	if e := ask.Encode(); e != "" {
		there += "?" + e
	}
	key := nodeFaceKey(app, u.EscapedPath(), of, far, model, size == "large")
	had, hv, found, _ := s.st.Avatar(key)
	if found && want != "" && hv == want {
		return had, hv, true
	}
	if found && want == "" {
		if at, fresh := s.nodeFaceChecked.Load(key); fresh && time.Since(at.(time.Time)) < nodeFaceFresh {
			return had, hv, true
		}
		if faceETagMatches(clientINM, hv) && (s.linkc == nil || func() bool {
			id, linked := s.linkc.Of(app)
			return !linked || !s.linkc.Online(id)
		}()) {
			return had, hv, true
		}
	}
	if s.linkc == nil {
		return had, hv, found
	}
	if id, linked := s.linkc.Of(app); linked && s.linkc.Online(id) {
		res, _ := s.nodeFaceFlight.Do(key+"\x00"+want, func() (nodeFaceResult, error) {
			cur, cv, cfound, _ := s.st.Avatar(key)
			if cfound && want != "" && cv == want {
				return nodeFaceResult{cur, cv, true}, nil
			}
			if cfound && want == "" {
				if at, fresh := s.nodeFaceChecked.Load(key); fresh && time.Since(at.(time.Time)) < nodeFaceFresh {
					return nodeFaceResult{cur, cv, true}, nil
				}
			}
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer cancel()
			var hdr http.Header
			if cfound && cv != "" && want == "" {
				hdr = http.Header{"If-None-Match": {`"` + cv + `"`}}
			}
			resp, err := s.linkc.Fetch(cctx, id, there, hdr, nil)
			if err != nil {
				return nodeFaceResult{cur, cv, cfound}, nil
			}
			defer resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusNotModified:
				if cfound {
					s.nodeFaceChecked.Store(key, time.Now())
					return nodeFaceResult{cur, cv, true}, nil
				}
			case http.StatusNotFound:
				if cfound {
					_ = s.st.DeleteAvatar(key)
				}
				s.nodeFaceChecked.Delete(key)
				return nodeFaceResult{}, nil
			case http.StatusOK:
				got, err := io.ReadAll(io.LimitReader(resp.Body, maxNodeFaceBytes+1))
				if err == nil && len(got) <= maxNodeFaceBytes && isFace(got) {
					sum := sha256.Sum256(got)
					ver := cmp.Or(want, hex.EncodeToString(sum[:6]))
					if !cfound || cv != ver || !bytes.Equal(cur, got) {
						if err := s.st.PutAvatar(key, got, ver); err != nil {
							s.logf("server: a face of %s: %v", app, err)
						}
					}
					s.nodeFaceChecked.Store(key, time.Now())
					return nodeFaceResult{got, ver, true}, nil
				}
			}
			return nodeFaceResult{cur, cv, cfound}, nil
		})
		return res.img, res.v, res.ok
	}
	return had, hv, found
}

// isFace: img is a picture (an SVG one too).
func isFace(img []byte) bool {
	return strings.HasPrefix(http.DetectContentType(img), "image/") || isSVG(img)
}

// isSVG: img is an SVG one, whatever is before its <svg (an XML line, a comment).
func isSVG(img []byte) bool {
	t := bytes.TrimSpace(img)
	return bytes.HasPrefix(t, []byte("<svg")) || (bytes.HasPrefix(t, []byte("<?xml")) || bytes.HasPrefix(t, []byte("<!--"))) && bytes.Contains(t[:min(len(t), 2048)], []byte("<svg"))
}

// ---- files ----

// nodeRefOK is a file's ref another Iridium may name (a link's id, a file's ref there): nothing of
// a path in it.
var nodeRefOK = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// nodeFile serves file {ref} ("<node>/<ref>": a file link a message of another Iridium's channel
// names, ir:<node>/<link>, or a file a message of it carries, uploaded there) of channel {id}
// ("<node>/<channel>") as that Iridium gives it
// (sub: "", the file; "thumb"; "info"): read there by this one's link, to one who reads what it
// shares. A tool image is the same file transfer, identified by the result's
// position and image index instead of a file ref.
func (s *Server) nodeFile(w http.ResponseWriter, r *http.Request, sub string) bool {
	app, ch, ok := s.remoteID(r.PathValue("id"))
	if !ok {
		return false
	}
	if err := s.readsShared(callerOf(r), app); err != nil {
		s.forbid(w, r, err)
		return true
	}
	path := "/v1/internal/sessions/" + url.PathEscape(ch)
	ref := r.PathValue("ref")
	at, link, cut := strings.Cut(ref, "/")
	if sub != "image" {
		if !cut || at != app || !nodeRefOK.MatchString(link) {
			s.fileError(w, r, files.ErrNoRef)
			return true
		}
		path += "/files/" + link
	}
	if sub != "" {
		path += "/" + sub
	}
	id, linked := s.linkc.Of(app)
	if !linked {
		placeError(w, errNoNode)
		return true
	}
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	as := s.linkLogin(callerOf(r), app)
	resp, err := s.linkc.Fetch(r.Context(), id, path, r.Header, &as)
	if errors.Is(err, serverlink.ErrOffline) {
		placeError(w, s.nodeDown(app))
		return true
	}
	if err != nil {
		s.error(w, r, err)
		return true
	}
	defer resp.Body.Close()
	if sub == "image" && resp.StatusCode == http.StatusUnauthorized {
		resp.StatusCode = http.StatusForbidden
	}
	if sub == "info" && resp.StatusCode == http.StatusOK {
		var f api.FileRef
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&f); err != nil {
			s.error(w, r, err)
			return true
		}
		// As named here.
		f = nodeFileHere(app, f)
		f.Ref = ref
		if files.IsLink(link) {
			f.Path = "ir:" + ref
		}
		reply(w, http.StatusOK, f)
		return true
	}
	files.ProxyFileHeaders(w.Header(), r, sub, resp.StatusCode, resp.Header)
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead { // asked there as a GET (Fetch): its bytes are not read
		_, _ = io.Copy(w, resp.Body)
	}
	return true
}

// ---- an agent's state ----

// nodeSession serves GET internal/sessions/{id} (sub "") or …/{id}/quota (sub "quota") of {id},
// "<node>/<session>": an agent of a channel another Iridium shares with this one, as that one gives
// it to another Iridium (nonGuestAt: its state as one not a guest sees it, the quota of
// the account it runs under), read there by this one's link, to one who reads what it shares;
// a state's id and node as named here. False: {id} is of no node.
func (s *Server) nodeSession(w http.ResponseWriter, r *http.Request, sub string) bool {
	app, sid, ok := s.remoteID(r.PathValue("id"))
	if !ok {
		return false
	}
	if s.far != nil && s.far.Far(sid) == app {
		r.SetPathValue("id", sid)
		return false
	}
	if err := s.readsShared(callerOf(r), app); err != nil {
		s.forbid(w, r, err)
		return true
	}
	id, linked := s.linkc.Of(app)
	if !linked {
		placeError(w, errNoNode)
		return true
	}
	path := "/v1/internal/sessions/" + url.PathEscape(sid)
	if sub != "" {
		path += "/" + sub
	}
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	as := s.linkLogin(callerOf(r), app)
	resp, err := s.linkc.Fetch(r.Context(), id, path, nil, &as)
	if errors.Is(err, serverlink.ErrOffline) {
		placeError(w, s.nodeDown(app))
		return true
	}
	if err != nil {
		s.error(w, r, err)
		return true
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		s.error(w, r, err)
		return true
	}
	if sub == "" && resp.StatusCode == http.StatusOK {
		var st api.SessionState
		if err := json.Unmarshal(body, &st); err != nil {
			s.error(w, r, err)
			return true
		}
		// As named here: its id, the node it runs on (else the node it came from); nothing of a place there.
		st.ID, st.Node, st.Computer, st.Cwd, st.WorkChannel = r.PathValue("id"), cmp.Or(st.Node, app), "", "", ""
		for i := range st.TurnHolders {
			if st.TurnHolders[i].Avatar != "" {
				st.TurnHolders[i].Avatar = nodeFaceURL(app, st.TurnHolders[i].Avatar)
			}
		}
		if len(st.Waits) > 0 {
			st.Waits = slices.Clone(st.Waits)
			for i := range st.Waits {
				if st.Waits[i].Channel != "" && !strings.Contains(st.Waits[i].Channel, "/") {
					st.Waits[i].Channel = app + "/" + st.Waits[i].Channel
				}
			}
		}
		reply(w, http.StatusOK, st)
		return true
	}
	w.Header().Set("Content-Type", cmp.Or(resp.Header.Get("Content-Type"), "application/json"))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
	return true
}

// ---- what a person here does in another Iridium's channel ----

// What one here does in a channel another Iridium shares, to it and its agents (docs/link.md
// "谁"; kumo, 2026-12-08: 远端和本地一样): what a member of a channel does to its agents here
// (stop, its model, its wake-up, out…), asked of that Iridium by this one's link as the login
// there of the one who does it (linkLogin), that Iridium's to allow (it takes such a login for a
// guest of the channels the link shares) and to refuse, its refusal the answer.

// peerRouteMissing reports whether a peer HTTP response indicates an unregistered route on an
// older Iridium (plain-text 404 without a known Iridium fault code, or 405/501). When appCodes is
// non-empty, only JSON faults carrying one of those codes count as real application 404s; when
// empty, any JSON fault with a non-empty Code counts as an application error.
func peerRouteMissing(status int, body []byte, appCodes ...string) bool {
	if status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented {
		return true
	}
	if status != http.StatusNotFound {
		return false
	}
	var e api.Error
	if json.Unmarshal(body, &e) == nil && e.Code != "" {
		if len(appCodes) == 0 || slices.Contains(appCodes, e.Code) {
			return false
		}
	}
	return true
}

// nodeSend forwards r to path of Iridium app as the login there of r's caller, one here who reads
// what it shares (manager): app's answer, its status and its body, a 2xx JSON body made as named
// here by fix (nil: as it is). Not linked, not connected: as placeError has them.
func (s *Server) nodeSend(w http.ResponseWriter, r *http.Request, app, path string, fix func(n nodeIDs, raw []byte) []byte) {
	s.nodeSendWith(w, r, app, path, fix, "")
}

func (s *Server) nodeSendWith(w http.ResponseWriter, r *http.Request, app, path string, fix func(n nodeIDs, raw []byte) []byte, oldFeature string) {
	if err := s.readsShared(callerOf(r), app); err != nil {
		s.forbid(w, r, err)
		return
	}
	s.nodeSentWith(w, r, app, path, fix, oldFeature)
}

// asksNode is whether requests go from here to Iridium app: a link of this side's to it, connected or
// not. One linked from its side alone has none.
func (s *Server) asksNode(app string) bool {
	if s.linkc == nil {
		return false
	}
	_, ok := s.linkc.Of(app)
	return ok
}

// nodeResponse forwards an authorized request as the caller. A non-nil
// response belongs to the caller, which may stream a large body directly.
func (s *Server) nodeResponse(w http.ResponseWriter, r *http.Request, app, path string) *http.Response {
	c := callerOf(r)
	if s.linkc == nil {
		placeError(w, errNoNode)
		return nil
	}
	id, linked := s.linkc.Of(app)
	if !linked {
		placeError(w, errNoNode)
		return nil
	}
	as := s.linkLogin(c, app)
	if q := r.URL.Query(); len(q) > 0 {
		for k, vs := range q {
			for i, v := range vs {
				if rest, ok := strings.CutPrefix(v, app+"/"); ok {
					vs[i] = rest
				}
			}
			q[k] = vs
		}
		path += "?" + q.Encode()
	}
	var in []byte
	write := r.Method != http.MethodGet && r.Method != http.MethodHead
	if r.Body != nil && write {
		var err error
		// As large as a face's (avatarBody, in base64).
		if in, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 6<<20)); err != nil {
			refuse(w, fault.BadRequest, "the body: "+err.Error())
			return nil
		}
	}
	var rd io.Reader = http.NoBody
	if in != nil {
		rd = bytes.NewReader(in)
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, path, rd)
	if err != nil {
		s.error(w, r, err)
		return nil
	}
	if in != nil {
		req.Header.Set("Content-Type", cmp.Or(r.Header.Get("Content-Type"), "application/json"))
	}
	if cb := r.Header.Get(serverlink.CallbackHeader); cb != "" {
		req.Header.Set(serverlink.CallbackHeader, cb)
	}
	if by := r.Header.Get(headerSettings); by != "" {
		req.Header.Set(headerSettings, by)
	}
	if write {
		s.notePeerAct(app, c, as)
	}
	resp, err := s.linkc.Send(r.Context(), id, &as, req)
	if errors.Is(err, serverlink.ErrOffline) {
		placeError(w, s.nodeDown(app))
		return nil
	}
	if err != nil {
		s.error(w, r, err)
		return nil
	}
	// A rejected Link token does not expire the user's local login.
	if resp.StatusCode == http.StatusUnauthorized {
		resp.StatusCode = http.StatusForbidden
	}
	return resp
}

// nodeSent is nodeSend, r's caller let already.
func (s *Server) nodeSent(w http.ResponseWriter, r *http.Request, app, path string, fix func(n nodeIDs, raw []byte) []byte) {
	s.nodeSentWith(w, r, app, path, fix, "")
}

func (s *Server) nodeSentWith(w http.ResponseWriter, r *http.Request, app, path string, fix func(n nodeIDs, raw []byte) []byte, oldFeature string) {
	resp := s.nodeResponse(w, r, app, path)
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		placeError(w, s.nodeDown(app))
		return
	}
	if oldFeature != "" && peerRouteMissing(resp.StatusCode, raw) {
		refuse(w, fault.PeerOld, s.nodeName(app)+" does not support "+oldFeature+" yet")
		return
	}
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	if ok && r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.invalidateRemoteViews(app, nil)
		s.publishNodeRows()
		s.warmRemoteWatchers(app)
	}
	if ok && fix != nil && json.Valid(raw) {
		raw = fix(s.nodeIDs(app), raw)
	}
	w.Header().Set("Content-Type", cmp.Or(resp.Header.Get("Content-Type"), "application/json"))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}

// nodeChannel serves internal/channels/{id}/<sub> of {id}, another Iridium's channel
// ("<node>/<channel>"), there (nodeSend), as a guest of it does it there: its profile (GET
// …/profile, PATCH ""), its face (PUT, DELETE …/avatar), its commands read (GET …/scripts,
// …/scripts/{name}/runs); the answer's faces and channels as here (nodeJSON). False: {id} is none.
func (s *Server) nodeChannel(w http.ResponseWriter, r *http.Request, sub string) bool {
	app, ch, ok := s.remoteID(r.PathValue("id"))
	if !ok {
		return false
	}
	path := "/v1/internal/channels/" + url.PathEscape(ch)
	if sub != "" {
		path += "/" + sub
	}
	oldFeature := ""
	if sub == "timeline" {
		oldFeature = "timeline"
	}
	s.nodeSendWith(w, r, app, path, func(n nodeIDs, raw []byte) []byte {
		if sub == "people" || strings.HasPrefix(sub, "people/") {
			var ms api.ChannelMembers
			if json.Unmarshal(raw, &ms) == nil && ms.Channel != "" {
				out, _ := json.Marshal(s.ownBots(n.members(ms)))
				return out
			}
		}
		if sub == "work" {
			return rewriteWorkSessions(raw, n.app, s.self)
		}
		raw = nodeJSON(n, raw)
		// Its profile: its id as here; no session of that one's named as if here.
		var p map[string]any
		if sub == "profile" || sub == "" {
			if json.Unmarshal(raw, &p) == nil && p["kind"] == "channel" && p["id"] == ch {
				if r.Method == http.MethodPatch && sub == "" {
					need, _ := p["need"].(string)
					var needFor, needNames []string
					if arr, ok := p["needFor"].([]any); ok {
						for _, v := range arr {
							if str, ok := v.(string); ok {
								needFor = append(needFor, str)
							}
						}
					}
					if arr, ok := p["needNames"].([]any); ok {
						for _, v := range arr {
							if str, ok := v.(string); ok {
								needNames = append(needNames, str)
							}
						}
					}
					fullID := n.app + "/" + ch
					updated := false
					s.remotes.update(s, app, func(rn *remoteNode) {
						for i := range rn.Channels {
							if rn.Channels[i].ID == fullID && rn.Channels[i].Data != nil {
								d := *rn.Channels[i].Data
								d.Needs = need
								d.NeedsFor = needFor
								d.NeedsNames = needNames
								rn.Channels[i].Data = &d
								updated = true
								return
							}
						}
					})
					if updated {
						s.publishNodeRows()
					}
				}
				p["id"] = n.app + "/" + ch
				delete(p, "session")
				raw, _ = json.Marshal(p)
			}
		}
		return raw
	}, oldFeature)
	return true
}

// forwardToNode forwards a request targeting ?node=<name|id> to the linked Iridium via nodeSend,
// stripping the node query parameter. Shared by cross-node config endpoints (templates, appearances, name pool).
func (s *Server) forwardToNode(w http.ResponseWriter, r *http.Request, path string, fix func(n nodeIDs, raw []byte) []byte) bool {
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	if node == "" {
		return false
	}
	app, err := s.nodeRef(node)
	if placeError(w, err) {
		return true
	}
	if app == "" {
		return false
	}
	q := r.URL.Query()
	q.Del("node")
	r.URL.RawQuery = q.Encode()
	s.nodeSend(w, r, app, path, fix)
	return true
}

// nodeGuard resolves ?node= first: remote targets forward via forwardToNode (the peer enforces its
// own rights); local targets (including ?node=<this node>) require allow(c).
func (s *Server) nodeGuard(path func(*http.Request) string, fix func(nodeIDs, []byte) []byte, allow func(caller) bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if (c.Web() || c.Host() || c.byAgent()) && s.forwardToNode(w, r, path(r), fix) {
			return
		}
		if !allow(c) {
			if r.Method == http.MethodGet {
				s.forbid(w, r, &access.Denied{Need: access.NeedUser})
				return
			}
			s.forbid(w, r, access.ErrManage)
			return
		}
		h(w, r)
	}
}

// nodeAsk serves r, a read of what is picked from to add an agent (GET internal/agents, templates, appearances,
// personas, apps) of another Iridium, there (nodeSend): for a channel of its (?channel=), or for
// one here (?node=, the Iridium by its name or ID, as memberNode has it): what it has to add, its
// faces as here. Another Iridium's person asking for one of a channel here its link shares
// (?channel= with ?node=) reads it as this one's own would: what it sees there it may add
// (memberAdd, nonGuestAt). False: neither names another Iridium.
func (s *Server) nodeAsk(w http.ResponseWriter, r *http.Request, path string) bool {
	return s.nodeAskFix(w, r, path, nodeJSON)
}

func (s *Server) nodeAskFix(w http.ResponseWriter, r *http.Request, path string, fix func(n nodeIDs, raw []byte) []byte) bool {
	q := r.URL.Query()
	app, _, ok := s.remoteID(q.Get("channel"))
	send := s.nodeSend
	if !ok && q.Get("node") != "" {
		node, err := s.nodeRef(q.Get("node"))
		if err != nil {
			placeError(w, err)
			return true
		}
		if node == "" {
			return false
		}
		// Read as this Iridium's own (its host): what that one offers this one, no one's own,
		// and another Iridium's person has no login there.
		if ch := q.Get("channel"); ch != "" && !s.nonGuest(callerOf(r)) {
			c := callerOf(r)
			if !s.nonGuestAt(c, ch) {
				s.forbid(w, r, errSharedGuest)
				return true
			}
			if err := s.checkHop(c, node); err != nil {
				s.forbid(w, r, err)
				return true
			}
			send = s.nodeSent
			host := caller{Identity: gate.HostIdentity, hops: joinHops(s.effectiveHops(c))}
			r = r.WithContext(context.WithValue(gate.NewContext(r.Context(), host.Identity), callerKey{}, host))
		}
		q.Del("node")
		q.Del("channel") // this one's, none of that one's
		r.URL.RawQuery = q.Encode()
		app, ok = node, true
	}
	if !ok {
		return false
	}
	send(w, r, app, path, fix)
	return true
}

// nodeJSON is raw, an answer of Iridium n.app's, as here: each face (avatar) one here (faces),
// each "channel" its id here.
func nodeJSON(n nodeIDs, raw []byte) []byte {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	n.faces(v)
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for k, e := range x {
				if t, ok := e.(string); ok && k == "channel" && t != "" {
					x[k] = n.app + "/" + t
					continue
				}
				walk(e)
			}
		}
	}
	walk(v)
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

// nodeSessionAct: method sub (internal/sessions/{id}/<sub>) of an agent of another Iridium's
// channel is done there (nodeSend), whatever it is, that Iridium's to allow: but its state and
// quota (nodeSession), its files and images (nodeFile) and uploads (linkuploads.go), read there their own
// way.
func nodeSessionAct(method, sub string) bool {
	first, _, _ := strings.Cut(sub, "/")
	read := method == http.MethodGet || method == http.MethodHead
	return !(read && (sub == "" || sub == "quota" || sub == "image")) && first != "files" && sub != "uploads"
}

// nodeSessionSend is internal/sessions/{id}/<sub> (escaped: rest) of {id}, "<node>/<session>",
// done there (nodeSessionAct): what was given it there (injections) by its channels as here.
func (s *Server) nodeSessionSend(w http.ResponseWriter, r *http.Request, app, sid, rest string) {
	path := "/v1/internal/sessions/" + url.PathEscape(sid)
	if rest != "" {
		path += "/" + rest
	}
	s.nodeSend(w, r, app, path, func(n nodeIDs, raw []byte) []byte {
		// A command line started there: its run as here (nodeForward).
		if rest == "shell" {
			var st api.ShellStarted
			if json.Unmarshal(raw, &st) != nil || st.Run == "" {
				return raw
			}
			st.Run = n.app + "/" + st.Run
			out, _ := json.Marshal(st)
			return out
		}
		var l []map[string]any
		if json.Unmarshal(raw, &l) != nil {
			return raw
		}
		for _, x := range l {
			if ch, ok := x["channel"].(string); ok && ch != "" {
				x["channel"] = n.app + "/" + ch
			}
		}
		out, _ := json.Marshal(l)
		return out
	})
}

// nodeMember serves GET and PATCH internal/members/{who} of {who}, "<node>/agent:<session>", an
// agent of a channel another Iridium shares: its card read and edited there by the same ID
// (nodeSend), that Iridium's to allow; its faces as here. False: {who} is none.
func (s *Server) nodeMember(w http.ResponseWriter, r *http.Request) bool {
	who := r.PathValue("who")
	app, rest, ok := s.remoteID(who)
	if !ok || !strings.HasPrefix(rest, ident.AgentPrefix) {
		return false
	}
	if _, mounted := s.sessionOf(who); mounted {
		return false
	}
	if r.Method == http.MethodPatch {
		var p api.ProfilePatch
		if !readJSON(w, r, &p) {
			return true
		}
		if p.Name != nil {
			s.error(w, r, errFixedAgentName)
			return true
		}
		setJSON(r, p)
	}
	s.nodeSend(w, r, app, "/v1/internal/members/"+url.PathEscape(who), nodeJSON)
	return true
}

// nodeForward forwards r to another Iridium, before any route, where what it names is that one's: a
// command line's run "<node>/<run>" (GET, DELETE internal/shell/{run}; nodeSessionSend names it
// so) read or stopped there. False: r is none of those.
func (s *Server) nodeForward(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodDelete {
		return false
	}
	p := r.URL.EscapedPath()
	if esc, ok := strings.CutPrefix(p, "/v1/internal/shell/"); ok && esc != "" && !strings.Contains(esc, "/") {
		run, _ := url.PathUnescape(esc)
		app, there, remote := s.remoteID(run)
		if remote {
			s.nodeSend(w, r, app, "/v1/internal/shell/"+url.PathEscape(there), nil)
		}
		return remote
	}
	return false
}

// nodeMembers serves internal/channels/{id}/members (GET), …/members/{member} (PATCH, DELETE) of
// {id}, another Iridium's channel ("<node>/<channel>"), done there (nodeSend), its members and
// the senders a wake-up names written whole on both sides; the answer, the channel's members, as
// here (nodeIDs.members). False: {id} is none.
func (s *Server) nodeMembers(w http.ResponseWriter, r *http.Request) bool {
	return s.nodeMembersAt(w, r, "members")
}

// nodeMembersAt is nodeMembers at internal/channels/{id}/<sub>: "members" (GET; POST, an agent
// added there, made there; …/{member} PATCH, DELETE) or "archived" (POST …/{member}, one taken
// out and archived brought back).
func (s *Server) nodeMembersAt(w http.ResponseWriter, r *http.Request, sub string) bool {
	app, ch, ok := s.remoteID(r.PathValue("id"))
	if !ok {
		return false
	}
	path := "/v1/internal/channels/" + url.PathEscape(ch) + "/" + sub
	if m := r.PathValue("member"); m != "" {
		path += "/" + url.PathEscape(s.memberPathID(app, m, callerOf(r)))
	}
	// An agent here putting itself or a same-node teammate of its active channel into app's channel
	// (docs/link.md "加入"): app may drive it before it is asked (it reads its state as it lets it
	// in); rolled back if app refuses and did not hold it already.
	c := callerOf(r)
	sid, allowHop, err := s.joinsThere(r, c, sub)
	if err != nil {
		s.error(w, r, err)
		return true
	}
	leaveSID := ""
	if sid == "" {
		leaveSID, allowHop = s.leavesThere(r, c, app, sub)
	}
	if !allowHop {
		if ir := s.calledAt(c); ir != "" && app != s.callerApp(ir) {
			return s.serveTarget(w, r, idViaCaller)
		}
	}
	var used api.NewSession
	if r.Method == http.MethodPost && sub == "members" && r.PathValue("member") == "" && sid == "" {
		var fields map[string]json.RawMessage
		if !readJSON(w, r, &fields) {
			return true
		}
		if fields["template"] != nil || fields["appearance"] != nil {
			if err := s.readsShared(c, app); err != nil {
				s.forbid(w, r, err)
				return true
			}
			used, err = s.forwardCard(r.Context(), c, app, ch, fields)
			if err != nil {
				s.error(w, r, err)
				return true
			}
		}
		setJSON(r, fields)
	}
	had := sid == "" || s.heldBy(app, sid)
	if !had {
		hv := s.joinHeldValue(sid)
		if err := s.st.Keep(heldKey(sid, app), hv); err != nil {
			s.error(w, r, err)
			return true
		}
		s.markPeerJoining(sid, app, false)
		if s.own != nil {
			if err := s.own.RecordPeerHold(sid, app, hv == session.HeldPeer); err != nil {
				s.logf("ownership: record peer hold %s for %s: %v", sid, app, err)
			}
		}
	}
	in := false
	if allowHop || leaveSID != "" {
		c.selfJoin = true
		r = r.WithContext(context.WithValue(r.Context(), callerKey{}, c))
	}
	send := s.nodeSend
	if allowHop {
		send = s.nodeSent
	}
	send(w, r, app, path, func(n nodeIDs, raw []byte) []byte {
		in = true
		if used.Template != "" || used.Appearance != "" {
			if who, ok := s.userOf(c, ""); ok {
				s.noteCards(who, used)
			}
		}
		var ms api.ChannelMembers
		if json.Unmarshal(raw, &ms) != nil {
			return raw
		}
		out, _ := json.Marshal(s.ownBots(n.members(ms)))
		return out
	})
	if !had {
		if !in {
			emptyBefore := s.clearPeerJoining(sid, app)
			if err := s.st.ForgetKept(heldKey(sid, app)); err != nil {
				s.logf("server: %s, not let in at %s: %v", sid, app, err)
			} else if s.own != nil {
				var err error
				if emptyBefore {
					err = s.own.CancelPeerHold(sid, app)
				} else {
					err = s.own.DropPeerHold(sid, app)
				}
				if err != nil {
					s.logf("ownership: drop peer hold %s for %s: %v", sid, app, err)
				}
			}
		} else {
			s.m.Refresh([]string{sid})
		}
	}
	return true
}

// canBringThere reports whether c, an agent hosted here, may put target (itself or a same-node
// teammate in c's active channel) into or take it out of another linked Iridium's channel, and
// whether the call is an allowed 3rd-hop self/teammate migration in a linked turn. Sessions in
// this Iridium's own local channels are never forwarded on a linked turn (TestOwnSessionNotTakenOn).
func (s *Server) canBringThere(ctx context.Context, c caller, target string) (ok, allowHop bool) {
	if c.session == "" || target == "" || s.m == nil {
		return false, false
	}
	if st, err := s.m.State(target); err != nil || st.Channel {
		return false, false
	}
	ir := s.calledAt(c)
	if ir == "" {
		return target == c.session || s.peers(c.session, target), false
	}
	if s.links == nil || s.ch != nil && (len(s.ch.Of(c.session)) > 0 || len(s.ch.Of(target)) > 0) {
		return false, false
	}
	l, found := s.links.Get(ir)
	if !found {
		return false, false
	}
	whose := linkWhose(l)
	callerPeer, ok1 := s.peerHoldValue(whose, c.session)
	targetPeer, ok2 := s.peerHoldValue(whose, target)
	if !ok1 || !ok2 || !callerPeer || !targetPeer {
		return false, false
	}
	if target != c.session && !s.callerChannelHas(ctx, c.session, ir, target) {
		return false, false
	}
	return true, true
}

func (s *Server) callerChannelHas(ctx context.Context, callerSession, ir, target string) bool {
	call, ok := s.route.WorkChannel(callerSession)
	if !ok || call.Channel == "" {
		return false
	}
	raw, err := s.callerDo(ctx, callerSession, ir, http.MethodGet, "/v1/internal/channels/"+url.PathEscape(call.Channel)+"/members", nil)
	if err != nil {
		return false
	}
	var ms api.ChannelMembers
	if json.Unmarshal(raw, &ms) != nil {
		return false
	}
	return slices.ContainsFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session == target })
}

// memberPathID translates a member path segment for peer node app: "self" becomes
// <running-node>/agent:<session> for peers announcing "agent-id", or legacy
// <app>/agent:<session> for older peers; explicit local agent IDs also translate
// back to <app>/agent:<session> for older peers.
func (s *Server) memberPathID(app, m string, c caller) string {
	if m == "self" && c.session != "" {
		if s.peerAgentID(app) {
			return s.agentID(c.session)
		}
		return ident.AgentOf(app, c.session)
	}
	if !s.peerAgentID(app) {
		if node, sid, ok := ident.Session(m); ok && node == s.self {
			return ident.AgentOf(app, sid)
		}
	}
	return m
}

// leavesThere is the session hosted here that r's agent caller takes out of app's channel.
func (s *Server) leavesThere(r *http.Request, c caller, app, sub string) (string, bool) {
	if r.Method != http.MethodDelete || sub != "members" || c.session == "" {
		return "", false
	}
	target := ""
	switch m := r.PathValue("member"); {
	case m == "self":
		target = c.session
	case strings.HasPrefix(m, app+"/"+ident.AgentPrefix):
		target = strings.TrimPrefix(m, app+"/"+ident.AgentPrefix)
	case strings.HasPrefix(m, s.self+"/"+ident.AgentPrefix):
		target = strings.TrimPrefix(m, s.self+"/"+ident.AgentPrefix)
	case strings.HasPrefix(m, ident.AgentPrefix):
		target = strings.TrimPrefix(m, ident.AgentPrefix)
	default:
		return "", false
	}
	ok, hop := s.canBringThere(r.Context(), c, target)
	if !ok {
		return "", false
	}
	return target, hop
}

// joinsThere is the session hosted here that r's agent caller puts into another Iridium's channel.
// When c names a local agent session here that is neither itself nor a teammate in c's active
// channel, refuse here instead of forwarding to the peer (where joinsItself would otherwise let in
// a session that peer already holds in another channel).
func (s *Server) joinsThere(r *http.Request, c caller, sub string) (string, bool, error) {
	var req api.NewMember
	if r.Method != http.MethodPost || sub != "members" || r.PathValue("member") != "" || c.session == "" || !peekJSON(r, &req) || req.Session == "" || req.Node != "" {
		return "", false, nil
	}
	ok, hop := s.canBringThere(r.Context(), c, req.Session)
	if !ok {
		if s.m != nil {
			if st, err := s.m.State(req.Session); err == nil && !st.Channel {
				if s.calledAt(c) != "" {
					return "", false, s.thirdHopErr(s.callerApp(s.calledAt(c)), s.effectiveHops(c))
				}
				return "", false, errNotMember
			}
		}
		return "", false, nil
	}
	return req.Session, hop, nil
}

// members is ms, a channel's members as Iridium app gives them, as here: its id "<app>/<id>",
// each member, app and login by its ID as it is (one not this one's own, its node said); nothing
// of a place there.
func (n nodeIDs) members(ms api.ChannelMembers) api.ChannelMembers {
	ms.Channel = n.app + "/" + ms.Channel
	for _, l := range [][]api.ChannelMember{ms.Members, ms.Archived} {
		for i := range l {
			m := &l[i]
			m.Cwd, m.Computer = "", ""
			if m.Node == "" && !n.own(m.Member) {
				m.Node = n.nodeOf(m.Member)
			}
			if m.Avatar != "" {
				m.Avatar = nodeFaceURL(n.app, m.Avatar)
			}
		}
	}
	for i := range ms.Apps {
		ms.Apps[i].Avatar = nodeFaceURL(n.app, ms.Apps[i].Avatar)
	}
	for i := range ms.Logins {
		l := &ms.Logins[i]
		l.Avatar = nodeFaceURL(n.app, l.Avatar)
		if !n.own(l.Member) {
			l.Node = n.nodeOf(l.Member)
		}
	}
	for i := range ms.Bots {
		b := &ms.Bots[i]
		b.Avatar = nodeFaceURL(n.app, b.Avatar)
		if b.Node == "" && !n.own(b.Member) {
			b.Node = n.nodeOf(b.Member)
		}
	}
	return ms
}

// ownBots puts this node's own Bots among a remote channel's as they are here now: listed as a
// local channel's, by their name, face and whether they are online.
func (s *Server) ownBots(ms api.ChannelMembers) api.ChannelMembers {
	for i := range ms.Bots {
		b := &ms.Bots[i]
		node, bot, ok := ident.BotLogin(b.Member)
		if !ok || node != s.self {
			continue
		}
		b.App, b.ID, b.Node = bot, bot, ""
		for _, info := range s.gate().Access().Endpoints {
			if info.ID == bot {
				b.Name, b.Avatar, b.Online, b.CreatedAt = info.Name, info.Avatar, info.Online > 0, msMillis(info.CreatedAt)
			}
		}
	}
	return ms
}

func msMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// nodeAnswer is what another Iridium answered a call made there for one here (nodeGet) that it
// did not do: its status and body, the answer here as they are.
type nodeAnswer struct {
	status int
	body   []byte
}

func (e *nodeAnswer) Error() string { return fmt.Sprintf("%d %s", e.status, bytes.TrimSpace(e.body)) }

// nodeGet reads path of Iridium app as the login there of c, one here who reads what it shares,
// into out: a refusal there a *nodeAnswer.
func (s *Server) nodeGet(ctx context.Context, c caller, app, path string, out any) error {
	if err := s.readsShared(c, app); err != nil {
		return err
	}
	return s.nodeGetSent(ctx, c, app, path, out)
}

// nodeGetSent is nodeGet of what that one gives c whether or not its Link gives them a role
// (a computer's roster names people the Link's does not).
func (s *Server) nodeGetSent(ctx context.Context, c caller, app, path string, out any) error {
	if s.linkc == nil {
		return errNoNode
	}
	id, linked := s.linkc.Of(app)
	if !linked {
		return errNoNode
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	as := s.linkLogin(c, app)
	resp, err := s.linkc.Send(ctx, id, &as, req)
	if errors.Is(err, serverlink.ErrOffline) {
		return s.nodeDown(app)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return s.nodeDown(app)
	}
	if resp.StatusCode != http.StatusOK {
		return &nodeAnswer{status: resp.StatusCode, body: raw}
	}
	return json.Unmarshal(raw, out)
}

// answerNode answers with err where another Iridium refused (nodeAnswer); false: it did not.
func answerNode(w http.ResponseWriter, err error) bool {
	var e *nodeAnswer
	if !errors.As(err, &e) {
		return false
	}
	status := e.status
	if status == http.StatusUnauthorized {
		status = http.StatusForbidden
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(e.body)
	return true
}

// nodeCard holds the prompt and face to save from a session.
type nodeCard struct {
	name, label, persona string
	portrait             *sessions.Avatar
}

// cardFromNode reads the shared session as the caller's login on the peer.
func (s *Server) cardFromNode(ctx context.Context, c caller, app, sid string, target api.FaceFrom) (nodeCard, error) {
	var st api.SessionState
	if err := s.nodeGet(ctx, c, app, "/v1/internal/sessions/"+url.PathEscape(sid), &st); err != nil {
		return nodeCard{}, err
	}
	if st.Channel || st.Agent == "" {
		return nodeCard{}, fmt.Errorf("%w: a channel has no agent profile", session.ErrBadRequest)
	}
	var card api.MemberCard
	if err := s.nodeGet(ctx, c, app, "/v1/internal/members/"+url.PathEscape(ident.AgentOf(app, sid)), &card); err != nil {
		return nodeCard{}, err
	}
	out := nodeCard{label: card.Role, name: cmp.Or(card.Name, st.AgentName), persona: card.Persona}
	if card.Avatar == "" || !copyPortrait(target, card.Face) {
		return out, nil
	}
	switch {
	case strings.HasPrefix(card.Avatar, "/"):
		// Its face, a path there: read by the link (nodeFace), both 128px and 512px when available.
		if img, v, ok := s.nodeFace(ctx, app, card.Avatar); ok {
			out.portrait = &sessions.Avatar{Image: img, Version: v}
			if u, err := url.Parse(card.Avatar); err == nil {
				q := u.Query()
				q.Set("size", "large")
				u.RawQuery = q.Encode()
				if lg, _, ok := s.nodeFace(ctx, app, u.String()); ok {
					out.portrait.Large = lg
				}
			}
		}
	default:
		out.portrait = &sessions.Avatar{Glyph: card.Avatar}
	}
	return out, nil
}

// ServeNodeFile is a file of another Iridium's channel read by an internal: URL (satori
// NodeFiler): as GET internal/sessions/{id}/files/{ref} reads it (nodeFile), as the caller.
func (b satoriBackend) ServeNodeFile(w http.ResponseWriter, r *http.Request, _ satori.Caller, id, ref string) bool {
	r.SetPathValue("id", id)
	r.SetPathValue("ref", ref)
	return b.s.nodeFile(w, r, "")
}

// rewriteWorkSessions rewrites firstWork session IDs from peer app's perspective into viewer self's
// perspective (bare -> peer/sess, self/sess -> bare, third/sess -> unchanged).
func rewriteWorkSessions(raw []byte, peer, self string) []byte {
	var out struct {
		Work []firstWork `json:"work"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return raw
	}
	selfPrefix := self + "/"
	for i := range out.Work {
		sess := out.Work[i].Session
		if sess == "" {
			continue
		}
		if strings.HasPrefix(sess, selfPrefix) {
			out.Work[i].Session = strings.TrimPrefix(sess, selfPrefix)
		} else if !strings.Contains(sess, "/") {
			out.Work[i].Session = peer + "/" + sess
		}
	}
	if out.Work == nil {
		out.Work = []firstWork{}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return raw
	}
	return b
}
