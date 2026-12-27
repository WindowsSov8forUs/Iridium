package server

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/place"
)

// Nodes and computers by name (docs/node.md "名字"): what is kept is an ID, a name is what a
// person or an agent writes. A node is an Iridium: this one ("" here; its reserved names,
// place.HostNames, and its own name), or another linked to it (an app here of type iridium). A
// computer is a person's machine joined to this one (an app of type computer), or this node's own.
// Names are unique among the nodes and the computers (both are apps; gate.Config.NodeName), and an
// old name still finds its app (gate.Endpoint.Aliases), the answers saying the name it has now.
// The Ir a call reaches resolves the names in it.

var (
	errNoNode = fault.New(fault.NoSuchNode, "no such node")
	// errNoComputer: no computer by that name or ID.
	errNoComputer = fault.New(fault.NoSuchComputer, "no such computer")
	// errOffline: a computer is not connected now, and what every cause of a node not reached is
	// too (nodeDown says which).
	errOffline = fault.New(fault.Offline, "not connected")
	// errNodeOffline, errSessionsDown, errPeerOld, errHereOld: why a linked Iridium does not do it now.
	errNodeOffline  = fault.Under(errOffline, fault.NodeOffline, "not connected")
	errSessionsDown = fault.Under(errOffline, fault.NodeSessionsDown, "linked, its sessions connection down")
	errPeerOld      = fault.Under(errOffline, fault.PeerOld, "its Iridium is too old for this")
	errHereOld      = fault.Under(errOffline, fault.HereOld, "this Iridium is too old for it")
	errUpdating     = fault.New(fault.NodeUpdating, "updating")
)

// Node kinds (api.Node.Kind).
const (
	nodeSelf = "self"
	nodeLink = "link"
)

// isSelf: ref names this node: "", its ID, one of its reserved names, or its own name.
func (s *Server) isSelf(ref string) bool {
	ref = strings.TrimSpace(ref)
	return ref == "" || ref == s.self || place.IsHost(ref) || gate.NameKey(ref) == gate.NameKey(s.ownName())
}

// isNode: app info is another Iridium linked to this one.
func isNode(info gate.EndpointInfo) bool {
	return info.Kind == gate.KindChannel && info.Type == linkAppType
}

// isNodeApp: id is another Iridium linked here: its app here, or the node a link of this one's
// pairs with (B before it is an app here: its node ID, pairAfter).
func (s *Server) isNodeApp(id string) bool {
	g := s.gate()
	if g == nil {
		return false
	}
	if info, ok := g.Endpoint(id); ok {
		return isNode(info)
	}
	if s.links == nil {
		return false
	}
	_, ok := s.links.Of(id)
	return ok
}

// nodeRef is the node ref names: "" this one, else the app ID of another Iridium linked here;
// errNoNode for none.
func (s *Server) nodeRef(ref string) (string, error) {
	if s.isSelf(ref) {
		return "", nil
	}
	if info, ok := s.gate().FindAppWhere(strings.TrimSpace(ref), isNode); ok {
		return info.ID, nil
	}
	return "", fmt.Errorf("%w: %s (GET internal/nodes lists them)", errNoNode, ref)
}

// computerRef is the computer ref names: "" this node's own, else a computer's app ID;
// errNoComputer for none (another node is no computer: its folders are not reached from here).
func (s *Server) computerRef(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if id, ok := s.findComputer(ref); ok {
		return id, nil
	}
	if s.isSelf(ref) {
		return "", nil
	}
	info, ok := s.gate().FindApp(ref)
	switch {
	case ok && isNode(info):
		return "", fmt.Errorf("%w: %s is a node, another Iridium: write %s", errNoComputer, info.Name, place.At("", info.Name))
	case ok:
		return "", fmt.Errorf("%w: %s is an app, no computer", errNoComputer, info.Name)
	}
	return "", fmt.Errorf("%w: %s", errNoComputer, ref)
}

// computerInfo is the computer ref names among this node's computers alone: its ID, its name
// (or an old one), or its place's whole prefix <computer>@<this node> (a node or an app may have
// its name: kumo #4310).
func (s *Server) computerInfo(ref string) (gate.EndpointInfo, bool) {
	ref = strings.TrimSpace(ref)
	if comp, node, at := place.Ref(ref); at {
		if !s.ownNamed(node) && node != s.self {
			return gate.EndpointInfo{}, false
		}
		ref = comp
	}
	info, ok := s.gate().FindAppWhere(ref, s.isComputer)
	if ok && info.ID != ref && gate.NameKey(info.Name) != gate.NameKey(ref) && s.st != nil && s.st.PhoneNameTaken(ref, "") {
		return gate.EndpointInfo{}, false
	}
	return info, ok
}

// findComputer is computerInfo's computer's ID, or an executor connected by an ID the gate has no
// computer of (tests, the dsh plugin's).
func (s *Server) findComputer(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false
	}
	if info, ok := s.computerInfo(ref); ok {
		return info.ID, true
	}
	if s.Remote != nil {
		if mc := s.Remote.Find(ref); mc != nil {
			return mc.ID(), true
		}
	}
	return "", false
}

// appRef is the app or login of this node ref names where any may be meant: its ID; a computer or a
// node by its place's whole prefix (<computer>@<this node>, host@<node>; host@<this node> the
// host); any other app or a login by its name. A computer's or a node's bare name is none.
func (s *Server) appRef(ref string) (gate.EndpointInfo, bool) {
	ref = strings.TrimSpace(ref)
	if info, ok := s.gate().Endpoint(ref); ok {
		return info, true
	}
	if comp, node, at := place.Ref(ref); at {
		switch {
		case !strings.EqualFold(comp, place.Host):
			return s.computerInfo(ref)
		case gate.NameKey(node) == gate.NameKey(s.ownName()):
			return s.gate().Endpoint(gate.HostID)
		}
		return s.gate().FindAppWhere(node, isNode)
	}
	isPlace := func(info gate.EndpointInfo) bool { return s.isComputer(info) || isNode(info) }
	if info, ok := s.gate().Find(ref); ok && !isPlace(info) {
		return info, true
	}
	return s.gate().FindAppWhere(ref, func(info gate.EndpointInfo) bool { return !isPlace(info) })
}

// appMiss is the error for ref, no app or login of appRef's: the bare name of a computer or of
// another Iridium says how it is written.
func (s *Server) appMiss(ref string) error {
	var whole []string
	if info, ok := s.computerInfo(ref); ok {
		whole = append(whole, place.At(info.Name, s.ownName()))
	}
	if info, ok := s.gate().FindAppWhere(ref, isNode); ok {
		whole = append(whole, place.At("", info.Name))
	}
	if len(whole) == 0 {
		return fmt.Errorf("%w: %s", gate.ErrNotFound, ref)
	}
	return fmt.Errorf("%w: %s; write %s", gate.ErrNotFound, ref, strings.Join(whole, " or "))
}

// Place kinds (placeRef).
type placeKind int

const (
	placeHere     placeKind = iota // this node ("")
	placeComputer                  // a computer's app here
	placeNode                      // another Iridium linked here: what it shares (Server.nodeFolder)
	placeCaller                    // a computer of the Iridium that called the caller's turn (callerFiles)
	placePhone                     // an Android phone attached here or to a computer here
)

// placeAt is a place's prefix resolved (placeRef). ID: "" this node's host, a computer's app ID
// here, another Iridium's linked here (placeNode), or, at the Iridium that called the caller's
// turn, <computer>@<node> as written there (placeCaller, callerPlace). Computer: at another Iridium linked
// here, its computer the folder is at, by its name there ("" its host).
type placeAt struct {
	ID       string
	Kind     placeKind
	Computer string
}

// placeRef is the place ref (a place's prefix, <computer>@<node>) names for c (docs/node.md "名字";
// kumo, 2026-12-09, #4457), the one resolver of them (placeAt): this node's host, a computer here,
// another Iridium linked here (its host or a computer there: what it shares), or, in a turn
// another Iridium called (calledAt), a place there, for that one to decide. The node is looked up
// among the nodes alone (this one by its own name, or an app ID), the computer among that node's
// computers ("host" its host). One not whole, or a name on the wrong side, says what to write.
func (s *Server) placeRef(c caller, ref string) (placeAt, error) {
	ref = strings.TrimSpace(ref)
	comp, node, at := place.Ref(ref)
	if !at || comp == "" || node == "" {
		return placeAt{Kind: placeComputer}, s.notWhole(ref, comp, node, at)
	}
	// The node: this one, one linked here (the one that called c's turn: there, for it to say), or
	// the one that called c's turn by its own name. There, as that one writes it (callerPlace): by
	// its own name, where its hello said one.
	id, ir, own := "", s.calledAt(c), ""
	if ir != "" {
		own = s.ir.Name(ir)
	}
	if !s.ownNamed(node) && node != s.self {
		info, ok := s.gate().FindAppWhere(node, isNode)
		switch {
		case ok && own != "" && s.callerApp(ir) == info.ID:
			return callerPlace(comp, own), nil
		case ok && ir != "" && s.callerApp(ir) == info.ID:
			// It said no name of its own: a place there has none to be written with in its turn.
			return placeAt{Kind: placeNode}, fmt.Errorf("%w: %s (GET internal/nodes lists them)", errNoNode, node)
		case ok && own != "" && s.routeDirectPeer(c, info.ID):
			id = info.ID
		case ok && own != "":
			// Route third-node places through the calling hub using the target's canonical node ID
			// so the hub resolves the user's identity and bindings even when display names differ (#129, #135).
			return callerPlace(comp, info.ID), nil
		case ok:
			id = info.ID
		case own != "" && s.isCallerNode(ir, node, own):
			return callerPlace(comp, own), nil
		default:
			if cid, found := s.findComputer(node); found {
				return placeAt{Kind: placeComputer}, place.Whole(ref, place.At(s.placeName(cid), s.ownName()))
			}
			if ph, found := s.findPhoneByName(node); found {
				return placeAt{Kind: placePhone}, place.Whole(ref, place.At(ph.Name, s.ownName()))
			}
			if own != "" {
				// Node unknown directly here: forward to the calling hub B for 3-node routing (A -> B -> C).
				return callerPlace(comp, node), nil
			}
			if s.viaLink(c) && ident.ValidNode(node) {
				// A peer sent a canonical node ID that this calling node has no direct Link to (#257;
				// matches turnTarget in agentir.go): refuse as a disallowed third hop rather than 422.
				return placeAt{Kind: placeNode}, s.thirdHopErr(node, s.effectiveHops(c))
			}
			return placeAt{Kind: placeNode}, fmt.Errorf("%w: %s (GET internal/nodes lists them)", errNoNode, node)
		}
	}
	host := strings.EqualFold(comp, place.Host)
	switch {
	case !host && place.IsHost(comp):
		return placeAt{Kind: placeComputer}, place.Whole(ref, place.At("", node))
	case id == "" && host:
		return placeAt{Kind: placeHere}, nil
	case id == "":
		cid, found := s.findComputer(comp)
		if !found {
			if ph, ok := s.findPhoneByName(comp); ok {
				return placeAt{ID: ph.ID, Kind: placePhone}, nil
			}
			if info, ok := s.gate().FindAppWhere(comp, isNode); ok {
				return placeAt{Kind: placeComputer}, place.Whole(ref, place.At("", info.Name))
			}
			return placeAt{Kind: placeComputer}, fmt.Errorf("%w: %s", errNoComputer, ref)
		}
		return placeAt{ID: cid, Kind: placeComputer}, nil
	case host:
		return placeAt{ID: id, Kind: placeNode}, nil
	}
	// A computer at another Iridium: what it shares there.
	return placeAt{ID: id, Kind: placeNode, Computer: comp}, nil
}

// callerPlace is computer comp ("host" its host) at the Iridium that called the turn, as that one
// writes it: by its own name (own: its hello's), the one name it has in the turn (its channel's
// ir=, its folders, the computers listed, what the files and terminals there answer).
func callerPlace(comp, own string) placeAt {
	return placeAt{ID: place.At(comp, own), Kind: placeCaller}
}

// localAt is the place of this Iridium's own at app ID id ("" its host).
func localAt(id string) placeAt {
	if id == "" {
		return placeAt{Kind: placeHere}
	}
	return placeAt{ID: id, Kind: placeComputer}
}

// placeID is app resolved as placeRef answers it: an ID ("" this node's host, a computer's or a
// node's app ID, <computer>@<node> at the Iridium that called c's turn), or a place's whole
// prefix (placeRef).
func (s *Server) placeID(c caller, app string) (placeAt, error) {
	if app == "" || app == gate.HostID {
		return placeAt{Kind: placeHere}, nil
	}
	if info, ok := s.gate().Endpoint(app); ok && info.Kind == gate.KindChannel {
		if isNode(info) {
			if ir := s.calledAt(c); ir != "" && app != s.callerApp(ir) && s.ir.Name(ir) != "" && !s.routeDirectPeer(c, app) {
				return callerPlace("", app), nil
			}
			return placeAt{ID: app, Kind: placeNode}, nil
		}
		return placeAt{ID: app, Kind: placeComputer}, nil
	}
	if s.Remote != nil && s.Remote.Find(app) != nil {
		return placeAt{ID: app, Kind: placeComputer}, nil
	}
	return s.placeRef(c, app)
}

// notWhole is the error for ref (comp, node, at as place.Ref cut it), a place's prefix not whole:
// the whole one it would be.
func (s *Server) notWhole(ref, comp, node string, at bool) error {
	own := s.ownName()
	switch {
	case !at && comp == "":
		return place.Whole(ref, place.At("", own))
	case !at:
		if info, ok := s.gate().FindAppWhere(comp, isNode); ok {
			return place.Whole(ref, place.At("", info.Name))
		}
		if gate.NameKey(comp) == gate.NameKey(own) || place.IsHost(comp) {
			return place.Whole(ref, place.At("", own))
		}
		return place.Whole(ref, place.At(comp, own))
	case comp == "":
		return place.Whole(ref, place.At("", cmp.Or(node, own)))
	}
	return place.Whole(ref, place.At(comp, own))
}

// bareWhole is the error for path p written with no place: the whole one it would be at c's own
// computer (ownPlace), else at this node's host.
func (s *Server) bareWhole(c caller, p string) error {
	name := ""
	if info, ok := s.gate().Endpoint(s.ownPlace(c)); ok && s.isComputer(info) {
		name = info.Name
	}
	return place.Whole(p, place.At(name, s.ownName()))
}

// placeName is computer id's name ("" this node's host: host).
func (s *Server) placeName(id string) string {
	if id == "" {
		return place.Host
	}
	if info, ok := s.gate().Endpoint(id); ok && info.Name != "" {
		return info.Name
	}
	return id
}

// ownPlace is the computer c is at: where its ir came from (caller.via: its computer's executor,
// or another Iridium that runs it, none here), its session's (an old session run at a computer's
// executor), the computer's own (ir there with its TOKEN), else this node's ("").
func (s *Server) ownPlace(c caller) string {
	if c.via != "" {
		return c.via
	}
	if m, _, ok := s.base(c); ok {
		return m
	}
	if info, ok := s.gate().Endpoint(c.App); ok && c.App != "" && !c.Host() && s.isComputer(info) {
		return info.ID
	}
	return ""
}

// placeOf is p as written (<computer>@<node>:<path>; either side a name or an app ID) split into
// its place (placeRef) and the path there.
func (s *Server) placeOf(c caller, p string) (placeAt, string, error) {
	name, path, ok := place.Split(p)
	if !ok {
		return placeAt{}, "", s.bareWhole(c, p)
	}
	at, err := s.placeRef(c, name)
	if err == nil && at.Kind == placePhone {
		return placeAt{}, "", s.phoneNoTermErr(name, at.ID)
	}
	return at, path, err
}

// nodeName is node id ("" this one) as answers name it: its name now.
func (s *Server) nodeName(id string) string {
	if id == "" {
		return s.ownName()
	}
	if info, ok := s.gate().Endpoint(id); ok && info.Name != "" {
		return info.Name
	}
	return id
}

// placeError answers a name that resolved to nothing, or a place not reached now, or an ID not
// written whole (bad_id, docs/node.md "身份"); false for any other error, left to the caller.
func placeError(w http.ResponseWriter, err error) bool {
	k := fault.Of(err)
	if k == nil || !slices.ContainsFunc(placeFaults, k.Is) {
		return false
	}
	refuse(w, k, err.Error())
	return true
}

// placeFaults are the causes of a place not reached, or not written right.
var placeFaults = []*fault.Kind{
	fault.NoSuchNode, fault.NoSuchComputer, fault.BadPlace, fault.BadID, fault.Offline,
	fault.NodeUpdating, fault.NodeOffline, fault.NodeSessionsDown, fault.PeerOld, fault.HereOld,
}

// nodes is GET /v1/internal/nodes: this node first, then each Iridium linked here (docs/node.md
// "接口").
func (s *Server) nodes(w http.ResponseWriter, r *http.Request) {
	out := []api.Node{{ID: s.self, Name: s.ownName(), Kind: nodeSelf, Online: true, Aliases: slices.Clone(place.HostNames)}}
	var links []api.Node
	c := callerOf(r)
	for _, e := range s.gate().Access().Endpoints {
		if !isNode(e) {
			continue
		}
		if c.Web() && !s.nonGuest(c) {
			grant, _ := s.receivedGrant(c, e.ID)
			if !grant.All && len(grant.Guilds) == 0 && !s.receivedHasShares(grant, e.ID) {
				continue
			}
		}
		links = append(links, api.Node{ID: e.ID, Name: e.Name, Kind: nodeLink, Online: s.nodeOnline(e.ID), Aliases: e.Aliases})
	}
	slices.SortFunc(links, func(a, b api.Node) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	reply(w, http.StatusOK, append(out, links...))
}
