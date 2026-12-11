package server

import (
	"context"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Who a usage row is counted to, as the usage page names it (api.UsageWho): the one place that
// says a usage ID's name and face. The IDs are session.payer's: an app or a login of this node (the
// gate's endpoints), "<app>/<login>" a login of another app (usageLogin) or one who called at
// another Iridium linked (linkPeer.From: "<B>/<who there>"), "link:<ID>" such an Iridium that is
// no app here.

// usageWho is usage ID id's name and face; false: none known (one removed, or "").
func (s *Server) usageWho(id string) (api.UsageWho, bool) {
	if id == "" {
		return api.UsageWho{}, false
	}
	// What Iridium itself wrote (session.payer): Iridium's own.
	if id == api.SystemID {
		return api.UsageWho{Name: gate.HostName, App: api.SystemID}, true
	}
	if id == gate.HostID { // this machine's own way in as no one: Iridium's own
		return api.UsageWho{Name: gate.HostName, App: api.SystemID}, true
	}
	if info, ok := s.gate().Endpoint(id); ok && !info.Host() {
		return api.UsageWho{Name: info.Name, App: s.gate().IdentityOf(info).App, Avatar: info.Avatar, Type: info.Type}, true
	}
	// A login of an app other than this node's (usageLogin): its name as that app has it; one at
	// another Iridium linked (linkPeer.From), as that Iridium named it. The face of either is
	// the login's (keepCallerFace takes the caller's there).
	if app, login, ok := s.appLoginOf(id); ok {
		if l, found, _ := s.st.Login(app, login); found {
			// Another Iridium's agent or person (docs/link.md "重新设计"): its name alone; the page
			// marks its node by a badge on its face.
			name := cmpOr(l.Name, login)
			return api.UsageWho{Name: name, App: app, Avatar: s.loginAvatarURL(app, login)}, true
		}
		if n := s.st.Kept(usageNameKey(id)); n != "" {
			return api.UsageWho{Name: n, App: app, Avatar: s.loginAvatarURL(app, login)}, true
		}
		return api.UsageWho{}, false
	}
	// Another Iridium linked that is no app here (linkPeer.whose: its node ID, or the link's
	// where it said none): the link's name.
	if s.links != nil {
		if l, ok := s.links.ByApp(id); ok {
			return api.UsageWho{Name: l.Name, App: id, Type: linkAppType}, true
		}
	}
	if lid, ok := strings.CutPrefix(id, "link:"); ok && s.links != nil {
		for _, l := range s.links.List() {
			if l.ID == lid {
				return api.UsageWho{Name: l.Name, App: id, Type: linkAppType}, true
			}
		}
	}
	return api.UsageWho{}, false
}

// farCaller is call c of session id, which another Iridium runs (sessions.Remote.Caller), with
// whose it is: who as this one counts the turn (Owner) where c says none (a call no one's input
// began: a script's, a subscription's, Iridium's own word to an agent), and that one's name and
// face, for that Iridium to count its use to them and show them (docs/link.md "用量"); and what
// that one may use here (callComputers), for its agent to be told.
func (s *Server) farCaller(id string, c session.Call) session.Call {
	if c.Who == "" {
		who, _ := s.Owner(id)
		if who == "" {
			c.Computers = s.callComputers(id, "")
			return c
		}
		c.Who, c.Name = who, who
		if w, ok := s.usageWho(who); ok {
			c.Name = cmpOr(w.Name, who)
		}
	}
	if c.Face == "" {
		if w, ok := s.usageWho(c.Who); ok {
			c.Face = w.Avatar
		}
	}
	c.Computers = s.callComputers(id, c.Who)
	return c
}

// farUsage makes u, the usage Iridium app answered of the sessions it runs for this one
// (sessions.Remote.Usage), this one's to show. Its IDs are this one's already (docs/node.md
// "身份"); its names and faces are that one's, the faces at addresses of its own (2026-12-10: the
// page here drew letters for them). A row of this node's own (one of its people, a bot's login)
// is named, faced and counted by (Via) as this node's usage has it; the rest keep that one's
// names, their faces read through it (nodeFaceURL), as its channels' are.
func (s *Server) farUsage(app string, u *api.Usage) {
	far := u.Terminals
	u.Terminals = make(map[string]api.UsageWho, len(far))
	name := func(id string, here bool) {
		if _, done := u.Terminals[id]; done || id == "" {
			return
		}
		if here {
			if w, ok := s.usageWho(id); ok {
				u.Terminals[id] = w
				return
			}
		}
		if w, ok := far[id]; ok {
			w.Avatar = nodeFaceURL(app, w.Avatar)
			u.Terminals[id] = w
		}
	}
	for i, r := range u.Rows {
		own := ident.Node(r.Terminal) == s.self
		if own {
			via := ""
			if a, _, ok := s.appLoginOf(r.Terminal); ok {
				via = s.usageVia(a)
			}
			u.Rows[i].Via = via
		}
		name(r.Terminal, own)
		name(u.Rows[i].Via, own)
		name(r.Node, false)
	}
}

// usageNameKey keeps the name of a caller at another Iridium linked (id: "<whose>/<who>",
// linkPeer.From), as that Iridium gave it, for the usage page.
func usageNameKey(id string) string { return "usagename:" + id }

// keepUsageName keeps name as the name of who, one who called at another Iridium linked (whose:
// that one here, linkPeer.whose), if it is new (usageNameKey); and as the name of its login here,
// where whose is an app with one (usageWho names the row by it first): an Iridium before 0.2.121
// named a person of its pages there by its app's, then ir_web (linkLogin), a name only its next
// login.get put right; the call names them as they are.
func (s *Server) keepUsageName(whose, who, name string) {
	if name == "" || s.st == nil {
		return
	}
	id := api.Sender(whose, who)
	if s.st.Kept(usageNameKey(id)) != name {
		if err := s.st.Keep(usageNameKey(id), name); err != nil {
			s.logf("server: usage: the name of %s: %v", id, err)
		}
	}
	if l, found, _ := s.st.Login(whose, who); found && l.Name != name {
		if _, err := s.st.RenameLogin(whose, who, name); err != nil {
			s.logf("server: usage: naming the login %s: %v", id, err)
		} else {
			s.terminalsChanged()
		}
	}
}

// usageFaceKey keeps where at another Iridium the face of caller id ("<whose>/<who>") was last
// taken from: its address there with its version.
func usageFaceKey(id string) string { return "usageface:" + id }

// keepCallerFace takes the face of who, one who called at the Iridium of link (whose: that one
// here, linkPeer.whose), from ref there (session.Call's Face; "" none), as the face of the login
// "<whose>/<who>" here (loginAvatarKey): once for each version, in the background.
func (s *Server) keepCallerFace(link, whose, who, ref string) {
	if s.st == nil {
		return
	}
	id := api.Sender(whose, who)
	if s.st.Kept(usageFaceKey(id)) == ref {
		return
	}
	if _, busy := s.faceTakes.LoadOrStore(id, true); busy {
		return
	}
	go func() {
		defer s.faceTakes.Delete(id)
		var img []byte
		if ref != "" {
			if s.links == nil {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			var err error
			if img, err = s.links.Image(ctx, link, ref); err != nil {
				s.logf("server: usage: the face of %s at link %s: %v", id, link, err)
				return // asked again with the next call
			}
		}
		key := s.loginAvatarKey(whose, who)
		var err error
		if len(img) == 0 {
			err = s.st.DeleteAvatar(key)
		} else {
			face, v, merr := gate.MakeAvatar(img)
			if merr != nil {
				s.logf("server: usage: the face of %s at link %s: %v", id, link, merr)
			} else {
				err = s.st.PutAvatar(key, face, v)
			}
		}
		if err == nil {
			err = s.st.Keep(usageFaceKey(id), ref)
		}
		if err != nil {
			s.logf("server: usage: keeping the face of %s: %v", id, err)
		}
	}()
}
