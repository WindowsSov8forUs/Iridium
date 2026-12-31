package server

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/packs"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Appearance packs (docs/packs.md). Their files are this Iridium's (internal/packs), the ones a
// person or an agent has on are kept by its ID, and every page is carried both (the state
// "packs"): it draws the frame, bubble and banner of everyone it shows, and its own reader's
// background, sidebar and the rest.

const packsKey = "packs"

// packZipMax is more than a pack of every image at its largest takes.
const packZipMax = 13 << 20

func (s *Server) packRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/packs", s.packsGet)
	mux.HandleFunc("POST /v1/internal/packs/folder", s.packsFolder)
	mux.HandleFunc("GET /v1/internal/packs/{id}/{file}", s.packFile)
	mux.HandleFunc("GET /v1/internal/packs/{node}/{id}/{file}", s.farPackFile)
	mux.HandleFunc("PUT /v1/internal/packs/{id}", s.packPut)
	mux.HandleFunc("DELETE /v1/internal/packs/{id}", s.packDelete)
}

// OpenPacks reads the packs of folder dir, and carries them to the pages.
func (s *Server) OpenPacks(dir string) {
	s.packs = packs.Open(dir)
	s.packsChanged()
}

// packList is every pack, each with who imported it.
func (s *Server) packList() []api.Pack {
	l := s.packs.List()
	bys, err := s.st.PackBys()
	if err != nil {
		s.logf("packs: %v", err)
	}
	for i := range l {
		l[i].By = bys[l[i].ID]
	}
	return l
}

// packsChanged carries the packs and who has which on, as they are now.
func (s *Server) packsChanged() {
	s.packsMu.Lock()
	defer s.packsMu.Unlock()
	worn, err := s.st.PacksWorn()
	if err != nil {
		s.logf("packs: %v", err)
		return
	}
	list := s.packList()
	have := make(map[string]bool, len(list))
	for _, x := range list {
		have[x.ID] = true
	}
	clean := make(map[string][]string, len(worn))
	for who, ids := range worn {
		var kept []string
		for _, id := range ids {
			if have[id] {
				kept = append(kept, id)
			}
		}
		if len(kept) > 0 {
			clean[who] = kept
		}
	}
	out := api.Packs{Packs: list, Worn: clean}
	s.linkFeed.Set(packsKey, s.ownPacks(out))
	s.addFarPacks(&out)
	s.hub.Set(packsKey, out)
}

// farPacks is what is kept of the packs a linked Iridium's own have on, by its node: as it last
// said, shown while it is not connected too.
const farPacks = "farpacks:"

// ownPacks is what linked Iridiums are told of p (linkPeer.WatchAccess): what this one's own
// people and agents have on. No one else's: each Iridium says its own.
func (s *Server) ownPacks(p api.Packs) api.Packs {
	out := api.Packs{Packs: []api.Pack{}, Worn: map[string][]string{}}
	on := map[string]bool{}
	for who, ids := range p.Worn {
		if ident.Node(who) == s.self {
			out.Worn[who] = ids
			for _, id := range ids {
				on[id] = true
			}
		}
	}
	for _, x := range p.Packs {
		if x.By = ""; on[x.ID] {
			out.Packs = append(out.Packs, x)
		}
	}
	return out
}

// receivePacks keeps what linked Iridium app says its own have on.
func (s *Server) receivePacks(app string, p api.Packs) {
	p.Packs = slices.DeleteFunc(p.Packs, func(x api.Pack) bool { return !packs.Sound(x) })
	maps.DeleteFunc(p.Worn, func(who string, _ []string) bool { return ident.Node(who) != app })
	b, _ := json.Marshal(p)
	if s.st.Kept(farPacks+app) == string(b) {
		return
	}
	if err := s.st.Keep(farPacks+app, string(b)); err != nil {
		s.logf("packs of %s: %v", app, err)
		return
	}
	s.packsChanged()
}

// addFarPacks adds to p what the linked Iridiums' own have on, each pack namespaced as "<node>/<id>".
func (s *Server) addFarPacks(p *api.Packs) {
	kept, err := s.st.KeptUnder(farPacks)
	if err != nil {
		s.logf("packs of linked Iridiums: %v", err)
	}
	for _, key := range slices.Sorted(maps.Keys(kept)) {
		var far api.Packs
		if json.Unmarshal([]byte(kept[key]), &far) != nil {
			continue
		}
		prefix := strings.TrimPrefix(key, farPacks) + "/"
		as := map[string]string{}
		for _, x := range far.Packs {
			at := prefix + x.ID
			as[x.ID] = at
			x.ID = at
			if x.Files == nil {
				x.Files = map[string]string{}
			}
			p.Far = append(p.Far, x)
		}
		for who, ids := range far.Worn {
			var on []string
			for _, id := range ids {
				if at := as[id]; at != "" {
					on = append(on, at)
				}
			}
			if len(on) > 0 {
				p.Worn[who] = on
			}
		}
	}
}

// packsFor is the state "packs" as c sees it: of those it may know of alone (userFilter; of a
// linked Iridium's, whoever reads what that one shares, as their faces).
func (s *Server) packsFor(c caller, v []byte) []byte {
	if s.hasAll(c) {
		return v
	}
	var p api.Packs
	if json.Unmarshal(v, &p) != nil {
		return v
	}
	if p.Packs == nil {
		p.Packs = []api.Pack{}
	}
	if p.Worn == nil {
		p.Worn = map[string][]string{}
	}
	sees := s.userFilter(c)
	reads := map[string]bool{}
	on := map[string]bool{}
	maps.DeleteFunc(p.Worn, func(who string, ids []string) bool {
		if node := ident.Node(who); !sees(who) {
			if _, asked := reads[node]; !asked {
				reads[node] = node != s.self && s.readsCachedShared(c, node)
			}
			if !reads[node] {
				return true
			}
		}
		for _, id := range ids {
			on[id] = true
		}
		return false
	})
	p.Far = slices.DeleteFunc(p.Far, func(x api.Pack) bool { return !on[x.ID] })
	for i := range p.Packs {
		if by := p.Packs[i].By; by != "" && !sees(by) {
			p.Packs[i].By = ""
		}
	}
	b, _ := json.Marshal(p)
	return b
}

func (s *Server) packsGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	// The folder is looked at as it is asked for: a pack put there by hand is carried from then.
	s.packsChanged()
	var p api.Packs
	_ = json.Unmarshal(s.packsFor(c, s.hub.Get(packsKey)), &p)
	out := api.PackList{Packs: p.Packs}
	if s.manager(c) {
		out.Dir, out.Here = s.packs.Dir(), c.Host() && s.packs.Shows()
	}
	reply(w, http.StatusOK, out)
}

// packsFolder shows the folder on this machine's screen: asked for by one at it.
func (s *Server) packsFolder(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.manager(c) || !c.Host() {
		s.forbid(w, r, &access.Denied{What: "showing the packs' folder", Need: access.NeedHost})
		return
	}
	if !s.packs.Shows() {
		refuse(w, fault.NotFound, "no desktop here to show a folder on")
		return
	}
	if err := s.packs.Show(); err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) packFile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.packs.Image(r.PathValue("id"), r.PathValue("file"))
	if !ok {
		refuse(w, fault.NotFound, "no such image of a pack")
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.Type)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", `"`+f.Version+`"`)
	h.Set("Cache-Control", cacheFor(r, f.Version))
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.Data))
}

// farPackFile is an image of a pack one of linked Iridium {node}'s own has on, read there and kept
// here as a face is (nodeAvatar).
func (s *Server) farPackFile(w http.ResponseWriter, r *http.Request) {
	node, id, file := r.PathValue("node"), r.PathValue("id"), r.PathValue("file")
	var p api.Packs
	_ = json.Unmarshal(s.hub.Get(packsKey), &p)
	i := slices.IndexFunc(p.Far, func(x api.Pack) bool { return x.ID == node+"/"+id })
	if i >= 0 {
		for _, f := range p.Far[i].Files {
			if name, _, _ := strings.Cut(f, "?"); name == file {
				s.nodeAvatar(w, r, node, "/v1/internal/packs/"+id+"/"+f)
				return
			}
		}
	}
	refuse(w, fault.NotFound, "no such image of a pack")
}

// packOwner is who a pack c imports is of: its person, an agent's turn's person.
func (s *Server) packOwner(c caller) string {
	if c.session != "" {
		if o, ok := s.originOf(c.session); ok && o.Login != "" {
			return s.loginID(o.App, o.Login)
		}
		return s.agentID(c.session)
	}
	return s.memberOf(c)
}

// changesPack is an error unless c may replace or delete pack id: who imported it, or a manager.
func (s *Server) changesPack(c caller, id string) error {
	if s.panel(c) {
		return nil
	}
	bys, err := s.st.PackBys()
	if err != nil {
		return err
	}
	if bys[id] != s.packOwner(c) {
		return fault.New(fault.PackTaken, id+" is another member's pack; import yours by another id")
	}
	return nil
}

// packPut imports a pack: any person of this Iridium, or an agent in their turn. ?check=1 only
// says what an import would take.
func (s *Server) packPut(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.actsInPerson(c) {
		s.forbid(w, r, &access.Denied{What: "importing an appearance pack", Need: access.NeedPerson})
		return
	}
	id := r.PathValue("id")
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, packZipMax))
	if err != nil {
		refuse(w, fault.TooLarge, fmt.Sprintf("a pack is at most %d MB", packZipMax>>20))
		return
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		refuse(w, fault.BadPack, "not a zip: "+err.Error())
		return
	}
	p, err := packs.From(id, z)
	if err != nil {
		s.error(w, r, err)
		return
	}
	out := api.PackImport{Pack: p.Pack, Ignored: p.Ignored}
	if r.URL.Query().Get("check") != "" {
		reply(w, http.StatusOK, out)
		return
	}
	s.packPuts.Lock()
	defer s.packPuts.Unlock()
	if s.packs.Has(id) {
		if err := s.changesPack(c, id); err != nil {
			s.error(w, r, err)
			return
		}
	}
	if err := s.packs.Keep(p); err != nil {
		s.error(w, r, err)
		return
	}
	out.By = s.packOwner(c)
	if err := s.st.SetPackBy(id, out.By); err != nil {
		s.error(w, r, err)
		return
	}
	s.packsChanged()
	reply(w, http.StatusOK, out)
}

func (s *Server) packDelete(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.actsInPerson(c) {
		s.forbid(w, r, &access.Denied{What: "deleting an appearance pack", Need: access.NeedPerson})
		return
	}
	id := r.PathValue("id")
	s.packPuts.Lock()
	defer s.packPuts.Unlock()
	if !s.packs.Has(id) {
		refuse(w, fault.NoSuchPack, "no such pack: "+id)
		return
	}
	if err := s.changesPack(c, id); err != nil {
		s.error(w, r, err)
		return
	}
	_, err := s.packs.Drop(id)
	if err = cmp.Or(err, s.st.SetPackBy(id, ""), s.st.DropWornPack(id)); err != nil {
		s.error(w, r, err)
		return
	}
	s.packsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// wearPacks makes ids the packs who (a person's or an agent's ID) has on, the topmost first.
func (s *Server) wearPacks(who string, ids []string) error {
	var on []string
	for _, id := range ids {
		if !s.packs.Has(id) {
			return fault.New(fault.NoSuchPack, fmt.Sprintf("no such pack: %s (ir api internal/packs lists them)", id))
		}
		if slices.Contains(on, id) {
			return fmt.Errorf("%w: packs: %s twice", session.ErrBadRequest, id)
		}
		on = append(on, id)
	}
	if err := s.st.WearPacks(who, on); err != nil {
		return err
	}
	s.packsChanged()
	return nil
}
