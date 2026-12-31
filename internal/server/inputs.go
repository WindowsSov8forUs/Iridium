package server

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/prochost"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/store"
)

// What an agent is given is made of (docs/inputs.md): the facts of this Iridium the relay asks
// for (relay.Facts), and what a session's system prompt says of it (selfText).

// relayFacts are this Iridium's facts as the relay asks them.
type relayFacts struct{ s *Server }

var (
	_ relay.Facts     = relayFacts{}
	_ relay.ProcFacts = relayFacts{}
)

// ProcRef returns a live, secret-free snapshot of managed process id when the turn's initiator
// has host bash permission (same gate as /v1/internal/procs).
func (f relayFacts) ProcRef(sessionID, id string, person *gate.Identity) (assemble.ProcRef, bool) {
	s := f.s
	if s.Procs == nil || person == nil || id == "" {
		return assemble.ProcRef{}, false
	}
	o := *person
	o.Session = sessionID
	c := caller{Identity: o, agent: true, session: sessionID}
	if r, far := s.farOf(sessionID); far {
		c.via = r.App
	} else if st, err := s.m.State(sessionID); err == nil && st.Computer != "" {
		c.via = st.Computer
	}
	if err := s.may(c, store.Host, access.NeedBash); err != nil {
		return assemble.ProcRef{}, false
	}
	s.SyncProcs()
	e, err := s.Procs.Get(context.Background(), id, false)
	if err != nil {
		return assemble.ProcRef{}, false
	}
	if e.Kind == prochost.KindService && !s.canManageProc(c, e) {
		return assemble.ProcRef{}, false
	}
	ref := assemble.ProcRef{
		ID:          e.ID,
		Name:        e.Name,
		Kind:        string(e.Kind),
		Mode:        e.Mode,
		State:       e.State,
		HealthState: e.HealthState,
		PID:         e.PID,
		Port:        e.Port,
		Cwd:         e.Cwd,
		Argv:        e.Argv,
		Restart:     string(e.Restart),
		StopCmd:     e.StopCmd,
		ExitCode:    e.ExitCode,
		Session:     e.Session,
		Agent:       e.Agent,
		Version:     e.Version,
	}
	if e.State == "failed" || e.HealthState == "unhealthy" {
		if _, errLog, _, err := s.Procs.Logs(id, 8, "err"); err == nil && strings.TrimSpace(errLog) != "" {
			ref.RecentErr = errLog
		}
	}
	return ref, true
}

// Members are channel ch's members table: its agents by the names they go by here; each person or
// app's login of a row of its own, and each approved login of an app's row (<app>/*), by the name
// it goes by. Not everyone's row (*).
func (f relayFacts) Members(ch string) []assemble.Member {
	s := f.s
	ms, _ := s.ch.Named(ch)
	var out []assemble.Member
	people := s.persons()
	for _, m := range ms {
		switch {
		case m.Agent():
			out = append(out, assemble.Member{Name: m.Shown(), ID: m.Member})
		case m.Member == channel.Everyone:
		default:
			// Use the same approved people and names that receive mentions.
			for _, p := range people {
				if ident.Matches(m.Member, p.member) {
					out = append(out, assemble.Member{Name: cmp.Or(p.name, p.login), ID: p.member})
				}
			}
		}
	}
	return out
}

// ChannelName is ch's name or title as agents are given it ("" none yet), and who last named it
// (kumo, 2026-12-06: an agent renames any channel; none: not known).
func (f relayFacts) ChannelName(ch string) (string, assemble.Member) {
	n := f.s.channelName(ch)
	if n == ch {
		return "", assemble.Member{}
	}
	c, _ := f.s.ch.Channel(ch)
	if c.NamedBy == "" {
		return n, assemble.Member{}
	}
	return n, assemble.Member{Name: f.s.nameOfMember(c.NamedBy), ID: c.NamedBy}
}

// Guild is the folder group ch is listed in (its id and name) and the folder ch itself is listed
// in, its own directory: the group's folder or one under it, and the group's folder for it told
// an agent nothing of where the channel's work is (StarFreedomX, 2026-12-10: a channel of
// StarFX/ir was told StarFX, as one of StarFX is). A channel with no directory: its group's
// folder. In no group, the folder alone. The folder written as a place is for an agent
// ("@<this Iridium>:~/x", "<computer>:/x"). false: neither (a channel with no directory).
func (f relayFacts) Guild(ch string) (assemble.Guild, bool) {
	s := f.s
	if s.st == nil {
		return assemble.Guild{}, false
	}
	name := s.placePrefix
	row, ok := s.channelRow(ch)
	own := ""
	if ok && row.Cwd != "" {
		own = place.Format(place.Place{App: row.Computer, Path: row.Cwd}, name)
	}
	id := s.st.Overlay(ch).Workspace
	if id == 0 && own != "" {
		// Put in none by hand: the group the list has it under, by its folder.
		id = s.m.HolderOf(place.Key(place.Place{App: row.Computer, Path: row.Cwd}))
	}
	if id != 0 {
		if w, err := s.st.Workspace(id); err == nil {
			bound := place.FromKey(w.Path)
			folder := cmp.Or(own, place.Format(bound, name))
			if bound.App != "" && s.isNodeApp(bound.App) && bound.Path != "" {
				folder = place.Format(bound, name)
			}
			return assemble.Guild{ID: strconv.FormatInt(w.ID, 10), Name: w.Name, Folder: folder}, true
		}
	}
	if own == "" {
		return assemble.Guild{}, false
	}
	return assemble.Guild{Folder: own}, true
}

// nameOfAuthor is the name the author of m goes by ("" none: an event by no one): an agent's or
// a login's now (nameOfMember), else the one it was written with.
func (s *Server) nameOfAuthor(m channel.Message) string {
	if m.Author == "" {
		return ""
	}
	if n := s.nameOfMember(m.Author); n != m.Author {
		return n
	}
	return cmp.Or(m.Name, m.Author)
}

// nameOfMember is the name member goes by: an agent's own (channel.Service.Shown); Iridium's
// own words, Iridium; the host, this machine's tag; a login, its own.
func (s *Server) nameOfMember(member string) string {
	if id, ok := s.sessionOf(member); ok {
		return cmp.Or(s.ch.Shown(id), member)
	}
	if member == api.SystemID {
		return gate.HostName
	}
	if member == gate.HostID {
		return s.Tag(gate.HostID)
	}
	if e, ok := s.gate().Endpoint(member); ok && e.Kind != gate.KindChannel && e.Name != "" {
		return e.Name
	}
	if app, login, ok := strings.Cut(member, "/"); ok {
		if l, ok, _ := s.st.Login(app, login); ok && l.Name != "" {
			return l.Name
		}
	}
	return member
}

// Session is what session id's agent, one this Iridium runs, knows of itself: its system
// prompt's facts, its role, model and mode (asked by the relay of its own alone: relay.ownHome).
func (f relayFacts) Session(id string) (relay.SessionFacts, bool) {
	s := f.s
	st, err := s.m.State(id)
	if err != nil {
		return relay.SessionFacts{}, false
	}
	return relay.SessionFacts{Self: s.selfText(id), Model: st.Model, Mode: st.Mode}, true
}

// Computers are the computers the turns of person o may use, as session id's agent is told them
// (docs/inputs.md "电脑"): those its ir may run command lines at then (usesComputer, termsAt), by
// the names ir sh takes, as termPlaces lists them on a wrong name. This Iridium's own (host) only
// to one whose driver runs at another computer: one here has its system in <self os>. Only a
// login of this node's is a person here: no one (the host as no one, a script, a subscription), an
// app's login and another Iridium's person have none to tell; but in a turn another Iridium
// called, every host in the Link and that person's computers there, each by its place
// (farComputersFor; kumo, 2026-12-09).
func (f relayFacts) Computers(id string, o gate.Identity) (string, []assemble.Computer, bool) {
	s := f.s
	// A turn another Iridium called: the hosts and its person's computers there (farcomputers.go).
	if s.peerDrives(o.App, id) {
		if l, ok := s.linkOfWhose(o.App); ok {
			return s.farComputersFor(id, l.ID, o)
		}
	}
	if !o.Web() && !(o.Node && ident.IsPerson(o.ID())) {
		return "", nil, false
	}
	o.Session = id
	c := caller{Identity: o, agent: true, session: id}
	remote := false
	if r, far := s.farOf(id); far {
		// Another Iridium runs it, its ir sent on from there (linkAgent): as its local agent's.
		c.via = r.App
	} else if st, err := s.m.State(id); err == nil && st.Computer != "" {
		c.via, remote = st.Computer, true
	}
	var out []assemble.Computer
	var links []assemble.Computer
	for _, e := range s.gate().Access().Endpoints {
		if !isNode(e) || e.ID == c.via || s.checkHop(c, e.ID) != nil {
			continue
		}
		if err := s.receivedNodeAdmin(c, e.ID); err != nil {
			continue
		}
		links = append(links, assemble.Computer{
			Name:    place.At(place.Host, e.Name),
			OS:      s.receivedLinkOS(e.ID),
			Link:    true,
			Offline: !s.nodeOnline(e.ID),
		})
	}
	slices.SortFunc(links, func(a, b assemble.Computer) int { return cmp.Compare(a.Name, b.Name) })
	out = append(out, links...)
	for _, x := range s.usable(c) {
		out = append(out, assemble.Computer{Name: place.At(x.Name, s.ownName()), OS: x.OS, Offline: x.Offline})
	}
	if remote && s.usesWhole(c, store.Host) {
		out = append([]assemble.Computer{{Name: place.At("", s.ownName()), OS: hostOS, Link: true}}, out...)
	}
	out = append(out, s.linkedComputers(c)...)
	who := o.Name
	if info, ok := s.gate().Endpoint(o.Login); o.Web() && ok && info.Name != "" {
		who = info.Name
	}
	return cmp.Or(who, o.Login), out, true
}

// hostName is this computer's name, as an agent here is told where it runs.
var hostName = func() string {
	n, _ := os.Hostname()
	return n
}()

// selfText is what session id's agent is told of itself in its system prompt (docs/inputs.md
// "三种话"): the name it goes by here and its nick, this Iridium's name, where it runs, and its
// role's words. The session adds its folder, language and mode.
func (s *Server) selfText(id string) assemble.Self {
	p := s.st.Profile(store.ChannelProfileKey(id))
	out := assemble.Self{Session: id, ID: s.agentID(id), Name: s.ch.Name(id), Ir: s.ownName(),
		Machine: hostName, Color: string(s.agentColors.Get(id)), Role: p.Role, Persona: p.Persona, IR: s.m.HasIR(id)}
	if st, err := s.m.State(id); err == nil {
		out.Dir, out.Agent = st.Cwd, string(st.Agent)
		if st.Computer == "" {
			return out
		}
		out.Remote = true
		out.Machine = cmp.Or(relayHost{s}.EndpointName(st.Computer), st.Computer)
		out.OS = ""
	}
	return out
}
