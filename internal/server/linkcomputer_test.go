package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/term"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// farRig is a far agent (A's, nick in channel ch) at B, B with a computer "box" (command lines on,
// note.txt in the folder it serves, root; secret.txt outside it, in other) owned by kumo, beside
// another login not a guest (other) and a guest of the channel (guest).
type farRig struct {
	t                  *testing.T
	a, b               *live
	g                  *grantBox
	far, nick, ch      string
	kumo, other, guest string
	secret             string
}

func newFarRig(t *testing.T) *farRig { return newFarRigAt(t, start(t)) }

// atA is path p at A's host, written whole, as A's agent writes it.
func (r *farRig) atA(p string) string { return place.Join(place.At("", r.a.s.ownName()), p) }

// newFarRigAt is newFarRig with a as A.
func newFarRigAt(t *testing.T, a *live) *farRig {
	t.Helper()
	g := startBox(t)
	b := g.l
	// B's own name, not the one A gives it (Bee): in a turn B called, B's places are written by it.
	if err := b.s.st.Keep(serverNameKey, "Bravo"); err != nil {
		t.Fatal(err)
	}
	g.computer()
	on := true
	b.want(200, "socket", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Shell: &on}, nil)
	if err := os.WriteFile(filepath.Join(g.root, "note.txt"), []byte("hello from box"), 0o644); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(g.other, "secret.txt")
	if err := os.WriteFile(secret, []byte("no"), 0o644); err != nil {
		t.Fatal(err)
	}
	rm := pairLink(t, a, b)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: place.Join(place.At("", b.s.ownName()), b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Node: rm.App, Agent: "claude", Nick: "helper"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Node == rm.App })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	r := &farRig{t: t, a: a, b: b, g: g, far: ms.Members[i].Session, nick: ms.Members[i].Shown, ch: ch, secret: secret}
	r.kumo, r.other, r.guest = b.addPanel("kumo"), b.addPanel("other"), b.addGuest("visitor")
	b.nameLogin(ch, r.guest)
	if _, err := b.s.gate().SetOwner(g.id, r.kumo); err != nil {
		t.Fatal(err)
	}
	return r
}

// seen: B sees a turn of the agent going on (want), or none.
func (r *farRig) seen(want bool) bool {
	r.b.s.turns.mu.Lock()
	defer r.b.s.turns.mu.Unlock()
	return (r.b.s.turns.turn[r.far] != nil) == want
}

// call: login calls the agent (HOLD: its turn goes on till the next word joins it), seen at A
// (its ir sent here) and here (the turn begun).
func (r *farRig) call(login string) {
	r.t.Helper()
	if code := r.b.satAs(login, "message.create", map[string]any{"channel_id": r.ch, "content": "@" + r.nick + " HOLD"}, nil); code != 200 {
		r.t.Fatalf("%s calls it: %d", login, code)
	}
	r.waitTurn()
}

func (r *farRig) waitTurn() {
	r.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, ok := r.a.s.route.WorkChannel(r.far); ok && c.Ir != "" && r.seen(true) {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s's turn not seen", r.far)
		}
	}
}

// done: login's word joins it and its turn ends.
func (r *farRig) done(login string) {
	r.t.Helper()
	if code := r.b.satAs(login, "message.create", map[string]any{"channel_id": r.ch, "content": "@" + r.nick + " done"}, nil); code != 200 {
		r.t.Fatalf("%s ends it: %d", login, code)
	}
	for deadline := time.Now().Add(10 * time.Second); !r.seen(false); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			r.t.Fatalf("%s's turn never ended", login)
		}
	}
}

// ir is the agent's ir at A: its status and answer.
func (r *farRig) ir(method, path string, body any) (int, string) {
	var raw string
	code := r.a.do("agent-in:"+r.far, method, path, body, &raw)
	return code, raw
}

func (r *farRig) sh(line string) (int, string) {
	return r.ir("POST", "/v1/internal/terms/run", api.TermRun{Computer: "box@Bee", Line: line, Cwd: r.g.root})
}

func (r *farRig) link(p string) (int, string) {
	return r.ir("POST", "/v1/internal/links", api.AttachPath{Path: place.Join("box@Bee", p)})
}

// grants are B's computer_grant needs.
func (r *farRig) grants() []api.Need {
	return slices.DeleteFunc(r.b.s.asks.everything().Pending, func(n api.Need) bool { return n.Kind != api.NeedComputerGrant })
}

// A far agent (another Iridium's, A's, a member of a channel here at B) uses the computers here
// of the person here whose turn it runs, as an agent run here does (kumo, 2026-12-09: 谁叫的给谁,
// 远端和本地一样): its ir sh at a computer and a file there linked go to B (A sends them on) and
// act as that person. The owner's turn reaches the owner's computer, a path outside its folders a
// card for the owner alone; another's turn and a guest's are refused as theirs, no card; a turn
// of no one here's is the link's app's, as before.
func TestFarAgentCallersComputer(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	// A's TOKEN for B, as A sends an agent's ir on (link.Forward).
	tok := ""
	for _, x := range r.a.s.links.Tokens() {
		tok = x
	}
	hdr := http.Header{HeaderSession: {r.far}}

	// The owner's turn: ir sh at its computer runs there, a file there is linked here; one outside
	// its folders is refused with a card, the owner's alone to see.
	r.call(r.kumo)
	if code, raw := r.sh("cat note.txt"); code != 200 || !strings.Contains(raw, "hello from box") {
		t.Fatalf("the owner's turn, ir sh box: %d %s", code, raw)
	}
	// What it is told it may use there is written as B writes its places, by B's own name (the
	// one B's channel gives it: ir=, a folder's place; kumo, 2026-12-09: ir="Otae-1" and
	// host@otae in one prompt), and runs as written.
	call, _ := r.a.s.route.WorkChannel(r.far)
	who, _ := r.a.s.actsAs(r.far)
	_, told, _ := r.a.s.farComputersFor(r.far, call.Ir, who)
	if len(told) != 2 || told[0].Name != "host@Bravo" || told[1].Name != "box@Bravo" {
		t.Fatalf("told it may use: %+v", told)
	}
	for _, c := range told {
		if code, raw := r.ir("POST", "/v1/internal/terms/run", api.TermRun{Computer: c.Name, Line: "true"}); code != 200 {
			t.Fatalf("ir sh %s, as told: %d %s", c.Name, code, raw)
		}
	}
	// Here, as it comes from A: the owner's, as an agent run here in the owner's turn is.
	var raw string
	if code := r.b.doWith(tok, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "box", Line: "true"}, &raw, hdr); code != 200 {
		t.Fatalf("the owner's turn, sent on from A: %d %s", code, raw)
	}
	// One still running: read and typed into by its ID, there.
	var sc api.TermScreen
	if code := r.a.do("agent-in:"+r.far, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "box@Bee", Line: `printf 'go on? '; read x; echo "got $x"`, Cwd: r.g.root}, &sc); code != 200 || !sc.Running || sc.Term == "" {
		t.Fatalf("the owner's turn, a shell waiting: %d %+v", code, sc)
	}
	id := sc.Term
	sc = api.TermScreen{}
	if code := r.a.do("agent-in:"+r.far, "POST", "/v1/internal/terms/"+id+"/input", api.TermType{Text: "yes", Wait: 2}, &sc); code != 200 || !strings.Contains(sc.Text, "got yes") {
		t.Fatalf("typed into it there: %d %+v", code, sc)
	}
	var fl api.FileLink
	if code, raw := r.link(filepath.Join(r.g.root, "note.txt")); code != 200 || !strings.Contains(raw, "ir:") {
		t.Fatalf("the owner's turn, a file at box: %d %s", code, raw)
	} else if err := json.Unmarshal([]byte(raw), &fl); err != nil || fl.Link == "" {
		t.Fatalf("its link: %+v %v", fl, err)
	}
	if code, raw := r.link(r.secret); code != http.StatusForbidden || strings.Contains(raw, "only its owner") {
		t.Fatalf("the owner's turn, outside: %d %s", code, raw)
	}
	ns := r.grants()
	if len(ns) != 1 || ns[0].Session != r.far || ns[0].Computer != r.g.id || ns[0].Path != r.g.other {
		t.Fatalf("cards: %+v", ns)
	}
	var mine api.Needs
	if code := r.b.asLogin(r.b.s.webToken, r.kumo, "GET", "/v1/internal/needs", nil, &mine); code != 200 || !slices.ContainsFunc(mine.Pending, func(n api.Need) bool { return n.ID == ns[0].ID }) {
		t.Fatalf("the owner's needs: %d %+v", code, mine.Pending)
	}
	var theirs api.Needs
	if code := r.b.asLogin(r.b.s.webToken, r.other, "GET", "/v1/internal/needs", nil, &theirs); code != 200 || slices.ContainsFunc(theirs.Pending, func(n api.Need) bool { return n.ID == ns[0].ID }) {
		t.Fatalf("another's needs: %d %+v", code, theirs.Pending)
	}
	if code := r.b.asLogin(r.b.s.webToken, r.kumo, "POST", "/v1/internal/needs/"+ns[0].ID, api.NeedAnswer{}, nil); code != 200 {
		t.Fatalf("the owner lets it go: %d", code)
	}
	r.done(r.kumo)
	if len(r.grants()) != 0 {
		t.Fatalf("cards left: %+v", r.grants())
	}

	// Another's turn, and a guest's: refused as for an agent run here in theirs, no card.
	for _, who := range []string{r.other, r.guest} {
		r.call(who)
		code, raw := r.sh("cat note.txt")
		if code != http.StatusForbidden || !strings.Contains(raw, "used by its owner") {
			t.Fatalf("%s's turn, ir sh box: %d %s", who, code, raw)
		}
		code, raw = r.link(r.secret)
		if code != http.StatusForbidden || !strings.Contains(raw, "used by its owner") {
			t.Fatalf("%s's turn, outside: %d %s", who, code, raw)
		}
		if ns := r.grants(); len(ns) != 0 {
			t.Fatalf("%s's turn made cards: %+v", who, ns)
		}
		r.done(who)
	}

	// No turn of a person here's (out of a turn, or one A began itself): the link's app, as
	// before: no computer, no card.
	if code := r.b.doWith(tok, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "box", Line: "true"}, nil, hdr); code != http.StatusForbidden {
		t.Fatalf("no turn here, ir sh box: %d", code)
	}
	r.b.s.originNotice(session.Notice{Kind: session.NoticeTurnStart, Session: r.far})
	if code := r.b.doWith(tok, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "box", Line: "true"}, nil, hdr); code != http.StatusForbidden {
		t.Fatalf("a turn A began, ir sh box: %d", code)
	}
	r.b.s.originNotice(session.Notice{Kind: session.NoticeTurnEnd, Session: r.far})
	if ns := r.grants(); len(ns) != 0 {
		t.Fatalf("cards: %+v", ns)
	}
}

// The rest of a computer at B as the far agent's ir reaches it, as an agent run at B does (kumo,
// 2026-12-09: 远端和本地一样): the computers it may use (GET internal/apps: as B gives them to
// the person whose turn it is), the terminals (ir sh's list), a folder listed (GET
// internal/files), and ir cp between it and the agent's own computer (A's), either way, a file
// and a folder. The owner's turn: all of it, a path outside the folders a card for the owner;
// another's turn and a guest's: refused as theirs, no card.
func TestFarAgentCallersFiles(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	here := t.TempDir() // at the agent's own computer
	if err := os.WriteFile(filepath.Join(here, "up.txt"), []byte("from A"), 0o644); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(r.g.root, "dir", "sub")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "a.txt"), []byte("deep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// computers: the computers an answer of GET internal/apps lists.
	computers := func(raw string) []string {
		var apps api.Apps
		_ = json.Unmarshal([]byte(raw), &apps)
		var ids []string
		for _, x := range apps.Apps {
			if x.Computer != nil {
				ids = append(ids, x.ID)
			}
		}
		slices.Sort(ids)
		return ids
	}
	// asPerson: GET internal/apps as B gives it to login in person.
	asPerson := func(login string) (int, []string) {
		var apps api.Apps
		code := r.b.asLogin(r.b.s.webToken, login, "GET", "/v1/internal/apps", nil, &apps)
		b, _ := json.Marshal(apps)
		return code, computers(string(b))
	}
	listing := "/v1/internal/files?path=" + url.QueryEscape(place.Join("box@Bee", r.g.root))
	read := func(p string) string {
		b, _ := os.ReadFile(p)
		return string(b)
	}
	cp := func(from, to string) (int, string) {
		return r.ir("POST", "/v1/internal/files/copy", api.Copy{From: from, To: to})
	}

	// The owner's turn.
	r.call(r.kumo)
	code, raw := r.ir("GET", "/v1/internal/apps", nil)
	pc, pids := asPerson(r.kumo)
	if ids := computers(raw); code != 200 || !slices.Contains(ids, r.g.id) || pc != 200 || !slices.Equal(ids, pids) {
		t.Fatalf("the owner's turn, its computers: %d %v; the owner's own: %d %v", code, ids, pc, pids)
	}
	if code, raw := r.sh("true"); code != 200 {
		t.Fatalf("ir sh box: %d %s", code, raw)
	}
	var ts []api.Term
	if code, raw := r.ir("GET", "/v1/internal/terms?mine", nil); code != 200 || json.Unmarshal([]byte(raw), &ts) != nil || !slices.ContainsFunc(ts, func(x api.Term) bool { return x.Computer == r.g.id }) {
		t.Fatalf("the owner's turn, its terminals: %d %s", code, raw)
	}
	var l api.DirListing
	if code, raw := r.ir("GET", listing, nil); code != 200 || json.Unmarshal([]byte(raw), &l) != nil || !slices.ContainsFunc(l.Entries, func(e api.DirEntry) bool { return e.Name == "note.txt" }) {
		t.Fatalf("the owner's turn, box listed: %d %s", code, raw)
	}
	// Asked by the name A gives B, answered by B's own: the one name B has in the turn.
	if !strings.HasPrefix(l.Path, "/@ir/box@Bravo/") {
		t.Fatalf("the listing's path: %q", l.Path)
	}
	if code, raw := cp(place.Join("box@Bee", filepath.Join(r.g.root, "note.txt")), r.atA(here)); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(here, "note.txt")) != "hello from box" {
		t.Fatalf("the owner's turn, ir cp from box: %d %s", code, raw)
	}
	if code, raw := cp(r.atA(filepath.Join(here, "up.txt")), place.Join("box@Bee", r.g.root)); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(r.g.root, "up.txt")) != "from A" {
		t.Fatalf("the owner's turn, ir cp to box: %d %s", code, raw)
	}
	r.done(r.kumo)
	r.call(r.kumo)
	if code, raw := cp(place.Join("box@Bee", filepath.Join(r.g.root, "dir")), r.atA(here)); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(here, "dir", "sub", "a.txt")) != "deep" {
		t.Fatalf("the owner's turn, a folder from box: %d %s", code, raw)
	}
	if code, raw := cp(place.Join("box@Bee", r.secret), r.atA(here)); code != http.StatusForbidden || !strings.Contains(raw, "not under the folders") {
		t.Fatalf("the owner's turn, ir cp from outside: %d %s", code, raw)
	}
	ns := r.grants()
	if len(ns) != 1 || ns[0].Session != r.far || ns[0].Path != r.g.other {
		t.Fatalf("cards: %+v", ns)
	}
	if code := r.b.asLogin(r.b.s.webToken, r.kumo, "POST", "/v1/internal/needs/"+ns[0].ID, api.NeedAnswer{}, nil); code != 200 {
		t.Fatalf("the owner lets it go: %d", code)
	}
	r.done(r.kumo)

	// Another's turn, and a guest's.
	for _, who := range []string{r.other, r.guest} {
		r.call(who)
		code, raw := r.ir("GET", "/v1/internal/apps", nil)
		pc, pids := asPerson(who)
		// Personal computers are visible and usable strictly to their single owner.
		if ids := computers(raw); code != 200 || pc != 200 || slices.Contains(ids, r.g.id) || !slices.Contains(ids, api.HostID) || slices.Contains(pids, r.g.id) {
			t.Fatalf("%s's turn, its computers: %d %v; theirs: %d %v", who, code, ids, pc, pids)
		}
		ts = nil
		if code, raw := r.ir("GET", "/v1/internal/terms", nil); code != 200 || json.Unmarshal([]byte(raw), &ts) != nil || slices.ContainsFunc(ts, func(x api.Term) bool { return x.Computer == r.g.id }) {
			t.Fatalf("%s's turn, the terminals: %d %s", who, code, raw)
		}
		if code, raw := r.ir("GET", listing, nil); code != http.StatusForbidden {
			t.Fatalf("%s's turn, box listed: %d %s", who, code, raw)
		}
		if code, raw := cp(place.Join("box@Bee", filepath.Join(r.g.root, "note.txt")), r.atA(filepath.Join(here, "theirs.txt"))); code != http.StatusForbidden || !strings.Contains(raw, "used by its owner") {
			t.Fatalf("%s's turn, ir cp from box: %d %s", who, code, raw)
		}
		if code, raw := cp(r.atA(filepath.Join(here, "up.txt")), place.Join("box@Bee", filepath.Join(r.g.root, "theirs.txt"))); code != http.StatusForbidden || !strings.Contains(raw, "used by its owner") {
			t.Fatalf("%s's turn, ir cp to box: %d %s", who, code, raw)
		}
		if ns := r.grants(); len(ns) != 0 {
			t.Fatalf("%s's turn made cards: %+v", who, ns)
		}
		r.done(who)
	}
	if _, err := os.Stat(filepath.Join(here, "theirs.txt")); err == nil {
		t.Fatal("copied in another's turn")
	}
}

// In a turn B's person called, A's agent uses every host in the Link (A's, B's) and that
// person's computers at B, as B decides; A's computers stay their owners', refused naming what it
// may use (kumo, 2026-12-09, #4334).
func TestFarTurnBothSides(t *testing.T) {
	t.Parallel()
	ga := startBoxNamed(t, "pc")
	a := ga.l
	otherID, _ := ga.join("theirs")
	on := true
	for id, who := range map[string]string{ga.id: a.addPanel("xa"), otherID: a.addPanel("ya")} {
		a.mine(id)
		a.want(200, "socket", "POST", "/v1/internal/computers/"+id+"/grant", api.ComputerGrant{Shell: &on}, nil)
		if _, err := a.s.gate().SetOwner(id, who); err != nil {
			t.Fatal(err)
		}
	}
	r := newFarRigAt(t, a)
	run := func(computer, cwd, line string) (int, string) {
		return r.ir("POST", "/v1/internal/terms/run", api.TermRun{Computer: computer, Cwd: cwd, Line: line})
	}
	cp := func(from, to string) (int, string) {
		return r.ir("POST", "/v1/internal/files/copy", api.Copy{From: from, To: to})
	}
	read := func(p string) string {
		b, _ := os.ReadFile(p)
		return string(b)
	}
	// ranAt: a terminal of the agent's at l's computer id (one file system for all: by where).
	ranAt := func(l *live, id string) bool {
		return slices.ContainsFunc(l.s.terms.List(), func(t *term.Terminal) bool { return t.Session == r.far && t.Computer == id })
	}
	hereDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(hereDir, "up.txt"), []byte("from A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.b.work, "b.txt"), []byte("from B's host"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, who := range []string{r.kumo, r.other} {
		r.call(who)
		// A's host and B's, whoever's turn.
		if code, raw := run(place.At("", a.s.ownName()), hereDir, "cat up.txt"); code != 200 || !strings.Contains(raw, "from A") || !ranAt(a, "") {
			t.Fatalf("%s's turn, ir sh host (A's): %d %s", who, code, raw)
		}
		if code, raw := run("host@Bee", r.b.work, "cat b.txt"); code != 200 || !strings.Contains(raw, "from B's host") || !ranAt(r.b, "") {
			t.Fatalf("%s's turn, ir sh B's host: %d %s", who, code, raw)
		}
		_ = os.Remove(filepath.Join(hereDir, "b.txt"))
		if code, raw := cp(place.Join("host@Bee", filepath.Join(r.b.work, "b.txt")), r.atA(hereDir)); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(hereDir, "b.txt")) != "from B's host" {
			t.Fatalf("%s's turn, ir cp from B's host: %d %s", who, code, raw)
		}
		// A's computers: their owners', not this turn's.
		for _, name := range []string{"pc", "theirs"} {
			if code, raw := run(place.At(name, a.s.ownName()), "", "true"); code != http.StatusForbidden || !strings.Contains(raw, "Yours to use") {
				t.Fatalf("%s's turn, ir sh %s: %d %s", who, name, code, raw)
			}
			if code, raw := cp(place.Join(place.At(name, a.s.ownName()), "/tmp/x"), r.atA(hereDir)); code != http.StatusForbidden {
				t.Fatalf("%s's turn, ir cp from %s: %d %s", who, name, code, raw)
			}
		}
		r.done(who)
	}

	// The person's computer at B: kumo's box.
	r.call(r.kumo)
	if code, raw := r.sh("cat note.txt"); code != 200 || !strings.Contains(raw, "hello from box") || !ranAt(r.b, r.g.id) {
		t.Fatalf("ir sh box (B's): %d %s", code, raw)
	}
	if code, raw := cp(r.atA(filepath.Join(hereDir, "up.txt")), place.Join("box@Bee", r.g.root)); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(r.g.root, "up.txt")) != "from A" {
		t.Fatalf("ir cp to B's box: %d %s", code, raw)
	}
	code, raw := r.ir("GET", "/v1/internal/apps", nil)
	var apps api.Apps
	if code != 200 || json.Unmarshal([]byte(raw), &apps) != nil {
		t.Fatalf("its computers: %d %s", code, raw)
	}
	names := map[string]bool{}
	for _, x := range apps.Apps {
		names[x.Name] = true
	}
	if !names["box@Bravo"] || !names["host@Bravo"] || names["pc"] || names["theirs"] {
		t.Fatalf("its computers: %v", names)
	}
	if ns := slices.DeleteFunc(a.s.asks.everything().Pending, func(n api.Need) bool { return n.Kind != api.NeedComputerGrant }); len(ns) != 0 {
		t.Fatalf("cards at A: %+v", ns)
	}
	r.done(r.kumo)
}

// askedIr is irAt, each request it sends to the other Iridium counted.
type askedIr struct {
	irAt
	n *atomic.Int64
}

func (x askedIr) Serve(w http.ResponseWriter, r *http.Request, ir, session string) bool {
	x.n.Add(1)
	return x.irAt.Serve(w, r, ir, session)
}

// The newest speaker can pay for a greeting, but the invitation is
// what started its turn. Only the inviter's computers belong in the prompt.
func TestFarGreetingComputers(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	b := r.b
	token, _, err := b.s.web().LocalDevice(r.kumo, "inviter")
	if err != nil {
		t.Fatal(err)
	}
	hdr := http.Header{"Cookie": {(&http.Cookie{Name: webapp.LocalLoginCookie, Value: token}).String()}}
	for i, owner := range []string{r.kumo, b.s.meID()} {
		if _, err := b.s.gate().SetOwner(r.g.id, owner); err != nil {
			t.Fatal(err)
		}
		// Give each greeting its own history. HOLD is the last message the
		// fake agent reads, keeping the greeting active until done below.
		var room satori.Channel
		b.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": "greetings"}, "_data": map[string]string{"cwd": place.Join(place.At("", b.s.ownName()), b.work)}}, &room)
		if code, _ := b.send("web", room.ID, api.Send{Text: "HOLD"}); code != 200 {
			t.Fatalf("history: HTTP %d", code)
		}
		var ms api.ChannelMembers
		nick := fmt.Sprintf("greeter%d", i)
		req := api.NewMember{Agent: api.AgentClaude, Node: b.s.far.Far(r.far), Nick: nick, Greet: true}
		if code := b.doWith("bare-web", "POST", "/v1/internal/channels/"+room.ID+"/members", req, &ms, hdr); code != 200 {
			t.Fatalf("invite: HTTP %d", code)
		}
		at := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Shown == nick })
		if at < 0 {
			t.Fatal("invited agent missing")
		}
		id := ms.Members[at].Session
		greeter := *r
		greeter.far, greeter.nick, greeter.ch = id, nick, room.ID
		greeter.waitTurn()
		given := r.a.givenWith(id, "invited you")
		if got := r.a.s.st.LastLogin(id, b.s.self); got != b.s.meID() {
			t.Errorf("changed the payer of the greeting: %q", got)
		}
		head, _, ok := strings.Cut(given, "</iridium>")
		if !ok || strings.Count(head, "<iridium>") != 1 || !strings.Contains(head, "kumo invited you") ||
			!strings.Contains(head, "kumo's computers: host@Bravo") || strings.Contains(head, "box@Bravo") != (owner == r.kumo) {
			t.Errorf("inviter owns box=%t: %s", owner == r.kumo, head)
		}
		for _, computer := range []string{"host@Bravo", "box@Bravo"} {
			want := http.StatusOK
			if computer == "box@Bravo" && owner != r.kumo {
				want = http.StatusForbidden
			}
			if code, _ := greeter.ir("POST", "/v1/internal/terms/run", api.TermRun{Computer: computer, Line: "true"}); code != want {
				t.Errorf("greeting ir sh %s, inviter owns box=%t: HTTP %d, want %d", computer, owner == r.kumo, code, want)
			}
		}
		greeter.done(r.kumo)
	}
}

// What A needs of B to begin a turn B called and to read a place there came with B's hello (its
// own name) and with the call (its person's computers): A asks B nothing for either, and has
// B's own name again, as it is then, each time B's hello comes.
func TestFarTurnToldNotAsked(t *testing.T) {
	t.Parallel()
	var asked atomic.Int64
	a := startWith(t, func(s *Server, _ config.Config, _ string) { s.ir = askedIr{irAt: s.ir, n: &asked} })
	r := newFarRigAt(t, a)
	asked.Store(0)
	r.call(r.kumo)
	if given := a.givenWith(r.far, "HOLD"); !strings.Contains(given, "kumo's computers: host@Bravo") || !strings.Contains(given, "box@Bravo") {
		t.Fatalf("given: %s", given)
	}
	c := caller{agent: true, session: r.far}
	for _, ref := range []string{"box@Bravo", "box@Bee"} {
		if at, err := a.s.placeRef(c, ref); err != nil || at.Kind != placeCaller || at.ID != "box@Bravo" {
			t.Fatalf("%s: %+v %v", ref, at, err)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("A asked B %d times", n)
	}
	call, _ := a.s.route.WorkChannel(r.far)
	// The one list: what kumo's turn of an agent B runs is told at B, with B's host before it.
	who, _ := r.b.s.gate().Endpoint(r.kumo)
	own := r.b.agentOf(r.b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: place.Join(place.At("", r.b.s.ownName()), r.b.work)}))
	_, local, _ := relayFacts{r.b.s}.Computers(own, r.b.s.gate().IdentityOf(who))
	_, far, _ := a.s.farComputersFor(r.far, call.Ir, gate.Identity{})
	if len(local) == 0 || len(far) == 0 || far[0].Name != "host@Bravo" || !slices.Equal(far[1:], local) {
		t.Fatalf("told in the turn B called: %+v; in one of B's own: %+v", far, local)
	}
	// A call of no one's (a script's, a subscription's): B's host alone.
	if l := r.b.s.callComputers(r.far, ""); len(l) != 1 || l[0].Name != "" {
		t.Fatalf("told with a call of no one's: %+v", l)
	}
	// A hello that says no name: no place there is read in its turn, by the name it has here
	// neither (no such node, as of one not linked).
	hello := a.s.ir.(askedIr).irAt.(linkIr).hello
	told, _ := hello.Load(call.Ir)
	hello.Store(call.Ir, sessions.Hello{Takes: told.(sessions.Hello).Takes})
	if _, err := a.s.placeRef(c, "box@Bee"); !errors.Is(err, errNoNode) {
		t.Fatalf("box@Bee with no own name told: %v", err)
	}
	hello.Store(call.Ir, told)
	// B renamed, the link connected again: its hello says the name it has now.
	if err := r.b.s.st.Keep(serverNameKey, "Charlie"); err != nil {
		t.Fatal(err)
	}
	a.s.links.Restart()
	for deadline := time.Now().Add(10 * time.Second); a.s.ir.Name(call.Ir) != "Charlie"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("B's own name after it connected again: %q", a.s.ir.Name(call.Ir))
		}
	}
	if at, err := a.s.placeRef(c, "box@Charlie"); err != nil || at.Kind != placeCaller || at.ID != "box@Charlie" {
		t.Fatalf("box@Charlie: %+v %v", at, err)
	}
}

// In a turn B called, A's agent's GitHub is its person's at B, as B decides for one of its own
// agents in that person's turn: the token B gives. The secrets are A's own, as before: one it asks
// for stored at A, its outcome read there; one it uses confirmed at A.
func TestFarAgentCallerCredentials(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	kumo, other := r.b.s.personID(r.kumo), r.b.s.personID(r.other)
	if err := r.b.s.st.PutGitHub(store.GitHub{Member: kumo, Login: "caller-hub", ID: 7}, "bound-for-this-test"); err != nil {
		t.Fatal(err)
	}
	if err := r.b.s.st.PutGitHub(store.GitHub{Member: other, Login: "other-hub", ID: 8}, "another-test-binding"); err != nil {
		t.Fatal(err)
	}
	r.call(r.kumo)
	code, body := r.ir("GET", "/v1/internal/github", nil)
	var bindings api.GitHubList
	if code != 200 || json.Unmarshal([]byte(body), &bindings) != nil || bindings.Turn != kumo {
		t.Fatalf("caller's binding list: HTTP %d, turn %q", code, bindings.Turn)
	}
	var token api.GitHubToken
	code, body = r.ir("GET", "/v1/internal/github/token", nil)
	if code != 200 || json.Unmarshal([]byte(body), &token) != nil || token.Member != kumo || token.Token != "bound-for-this-test" {
		t.Fatalf("caller's GitHub helper: HTTP %d", code)
	}
	// Another's in a non-guest's turn, as a local agent's.
	code, body = r.ir("GET", "/v1/internal/github/token?user=other-hub", nil)
	if code != 200 || json.Unmarshal([]byte(body), &token) != nil || token.Member != other {
		t.Fatalf("another's GitHub in a non-guest's turn: HTTP %d", code)
	}
	var pending api.Pending
	code, body = r.ir("PUT", "/v1/internal/secrets/REQUESTED", api.SetSecret{})
	if code != 202 || json.Unmarshal([]byte(body), &pending) != nil {
		t.Fatalf("its request: HTTP %d", code)
	}
	poll := "/v1/internal/needs/" + pending.Need.ID
	r.a.want(200, "web", "POST", poll, api.NeedAnswer{Allow: true, Value: "typed-in-at-A"}, nil)
	if code, body = r.ir("GET", poll+"?wait=1", nil); code != 200 || !strings.Contains(body, `"allowed"`) {
		t.Fatalf("its outcome: HTTP %d %s", code, body)
	}
	if _, err := r.a.s.st.Secret("REQUESTED"); err != nil {
		t.Fatalf("stored at A: %v", err)
	}
	if _, err := r.b.s.st.Secret("REQUESTED"); !errors.Is(err, store.ErrNoSecret) {
		t.Fatal("stored at B")
	}
	if code, _ := r.ir("POST", "/v1/internal/secrets/use", api.UseSecrets{Names: []string{"REQUESTED"}, Command: "fixture"}); code != 202 {
		t.Fatalf("its use, confirmed at A: HTTP %d", code)
	}
	r.done(r.kumo)
	r.call(r.guest)
	if code, _ := r.ir("GET", "/v1/internal/github/token", nil); code != 204 {
		t.Fatalf("unbound guest's GitHub helper: HTTP %d", code)
	}
	if code, _ := r.ir("GET", "/v1/internal/github/token?user=caller-hub", nil); code != 403 {
		t.Fatalf("guest selecting another binding: HTTP %d", code)
	}
	r.done(r.guest)
}

// A channel's row in the list carries the lamp of its member another Iridium runs, lit while it
// works for that channel and out at its turn's end; the session is no row of its own, and another
// channel it is in is not lit by it. The side's Running the same.
func TestFarChannelMemberLamp(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	var other api.ChannelMembers
	ch := r.b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: place.Join(place.At("", r.b.s.ownName()), r.b.work), Text: "second"})
	r.b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: r.far}, &other)
	check := func(running bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var rows []api.Session
			_ = json.Unmarshal(r.b.s.hub.Get("list"), &rows)
			lamps := map[string]api.Status{}
			for _, row := range rows {
				if row.ID == r.far {
					t.Fatal("linked session became a list row")
				}
				for _, a := range row.Agents {
					if a.Session == r.far && a.Agent == api.AgentClaude {
						if a.Node != r.b.s.far.Far(r.far) {
							t.Fatalf("running node missing from channel %s: %q", row.ID, a.Node)
						}
						lamps[row.ID] = a.Status
					}
				}
			}
			if len(lamps) == 2 && (lamps[r.ch] == api.StatusRunning) == running && lamps[ch] == "" && (running || lamps[r.ch] == "") {
				var side api.Side
				if code := r.b.doWith(r.b.s.webToken, "GET", "/v1/internal/side", nil, &side, http.Header{"Satori-Platform": {r.b.s.self}, "Satori-User-ID": {r.kumo}}); code != 200 {
					t.Fatalf("GET internal/side: HTTP %d", code)
				}
				inRun := slices.ContainsFunc(side.Running, func(s api.SideRow) bool { return s.ID == r.ch })
				otherRun := slices.ContainsFunc(side.Running, func(s api.SideRow) bool { return s.ID == ch })
				if inRun == running && !otherRun {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("channel lamps %v, wanted running=%t for %s alone", lamps, running, r.ch)
			}
		}
	}
	r.call(r.kumo)
	check(true)
	r.done(r.kumo)
	check(false)
}

// A runs B's agent and links to C. B has no link to C, so the agent can
// move itself into and out of C's shared room but cannot read it for B.
func TestFarAgentThirdHop(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	c := start(t)
	pairBoth(t, c, r.a)
	g, err := c.s.st.CreateWorkspace("g", c.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	var made satori.Channel
	c.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(c.work)}}, &made)
	c.s.st.Assign(made.ID, g, true)
	c.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+c.s.links.List()[0].ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)
	room := "/v1/internal/channels/" + url.PathEscape(c.s.self+"/"+made.ID) + "/members"
	r.call(r.kumo)
	defer r.done(r.kumo)
	if code, raw := r.a.irSatori("agent-in:"+r.far, "", "channel.list", map[string]any{"guild_id": c.s.self + "/loose"}, nil); code != 403 || !strings.Contains(raw, errThirdHop.Reason) {
		t.Fatalf("no B to C link: %d %s", code, raw)
	}
	// Even a readable channel at B cannot mask an unlinked guild in the same request.
	mixed := map[string]any{"channel_id": r.ch, "guild_id": c.s.self + "/loose"}
	if code, raw := r.a.irSatori("agent-in:"+r.far, "", "message.list", mixed, nil); code != 403 || !strings.Contains(raw, errThirdHop.Reason) {
		t.Fatalf("unlinked guild with B's channel: %d %s", code, raw)
	}
	if code, raw := r.ir("GET", room, nil); code != 403 || !strings.Contains(raw, errThirdHop.Reason) {
		t.Fatalf("C's members read in B's turn: %d %s", code, raw)
	}
	if code, raw := r.ir("POST", room, api.NewMember{Session: r.far}); code != 200 || !c.s.ch.In(made.ID, r.far) {
		t.Fatalf("B's session into C's channel: %d %s", code, raw)
	}
	// Out again, as it went in (kumo #905).
	if code, raw := r.ir("DELETE", room+"/self", nil); code != 200 || c.s.ch.In(made.ID, r.far) {
		t.Fatalf("B's session out of C's channel: %d %s", code, raw)
	}
}

// A session of A's own that put itself in B's channel is A's, not B's to hold: in a turn B called,
// it goes into no channel of C, an Iridium A links (holdsItself: not driven for B).
func TestOwnSessionNotTakenOn(t *testing.T) {
	t.Parallel()
	a, b, c := start(t), start(t), start(t)
	pairBoth(t, a, b)
	// C and A both ways, by hand: pairBoth takes A's first Iridium for C's.
	c.s.linkOrigin = c.base
	pairLink(t, c, a)
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if id, ok := a.s.linkc.Of(c.s.self); ok && a.s.linkc.Online(id) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("A never linked back to C")
		}
	}
	share := func(l *live) string {
		g, err := l.s.st.CreateWorkspace("g", l.work+"/g")
		if err != nil {
			t.Fatal(err)
		}
		var made satori.Channel
		l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(l.work)}}, &made)
		l.s.st.Assign(made.ID, g, true)
		l.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+l.s.links.List()[0].ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)
		return made.ID
	}
	inB, inC := share(b), share(c)
	home := a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a.work), Text: "first"})
	a.waitReply("web", home, "ok: first")
	sid := a.agentOf(home)
	a.want(200, "agent-in:"+sid, "POST", "/v1/internal/channels/"+url.PathEscape(b.s.self+"/"+inB)+"/members", api.NewMember{Session: sid}, nil)
	b.wantSat(200, "web", "message.create", map[string]any{"channel_id": inB, "content": `<at id="` + ident.AgentOf(b.s.self, sid) + `"/> HOLD`}, nil)
	waitFarTurn(t, a, b, sid)
	var raw string
	if code := a.do("agent-in:"+sid, "POST", "/v1/internal/channels/"+url.PathEscape(c.s.self+"/"+inC)+"/members", api.NewMember{Session: sid}, &raw); code != 403 || c.s.ch.In(inC, sid) {
		t.Fatalf("A's own session into C's channel in B's turn: %d %s", code, raw)
	}
}

// Rule one (kumo #760, #823: what one sees one may use): A's person in a channel B shares with A
// adds to it as B's own people do: B's + lists the Iridiums B links (C, its shares), reads C's
// agents through B, and puts one of C's in B's channel, run by C for B. In a channel B does not
// share, none of it.
func TestFarChannelAddsLikeHere(t *testing.T) {
	t.Parallel()
	a, b, c := start(t), start(t), start(t)
	pairBoth(t, a, b)
	// C runs agents for B, paired as west (pairLink pairs as east, A's name at B).
	c.s.linkOrigin = c.base
	c.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{Name: "Bee", URL: b.base, As: "west",
		Offered: []serverlink.OfferState{{Login: "claude", Agent: api.AgentClaude}}}, nil)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var ns api.Needs
		b.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		if i := slices.IndexFunc(ns.Pending, func(n api.Need) bool { return n.Kind == api.NeedAppJoin && n.Name == "west" }); i >= 0 {
			b.want(200, "socket", "POST", "/v1/internal/needs/"+ns.Pending[i].ID, api.NeedAnswer{Allow: true}, nil)
			break
		}
		if time.Now().After(end) {
			t.Fatal("no pairing need at B")
		}
	}
	for end := time.Now().Add(15 * time.Second); !b.s.far.Remote(c.s.self).Online(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("C never served B")
		}
	}
	room := func(name string) string {
		var made satori.Channel
		b.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": name}, "_data": map[string]any{"cwd": atHost(b.work)}}, &made)
		return made.ID
	}
	g, err := b.s.st.CreateWorkspace("g", b.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	shared, apart := room("shared"), room("apart")
	b.s.st.Assign(shared, g, true)
	b.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+b.s.links.List()[0].ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)
	at := func(ch string) string { return url.QueryEscape(b.s.self + "/" + ch) }

	var apps api.Apps
	a.want(200, "web", "GET", "/v1/internal/apps?channel="+at(shared), nil, &apps)
	if i := slices.IndexFunc(apps.Apps, func(x api.App) bool { return x.ID == c.s.self }); i < 0 || len(apps.Apps[i].Shares) == 0 || !apps.Apps[i].Far {
		t.Fatalf("C in B's + of a shared channel: %+v", apps.Apps)
	}
	// C's own face, as B names it (nodes/<C>/avatar?src=…), read at A through B (nodeFacePath).
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	c.want(204, "socket", "PUT", "/v1/internal/face", map[string]string{"avatar": base64.StdEncoding.EncodeToString(pic.Bytes())}, nil)
	viaB := "/v1/internal/nodes/" + url.PathEscape(c.s.self) + "/avatar?src=" + url.QueryEscape("/v1/internal/face")
	a.want(200, "web", "GET", "/v1/internal/nodes/"+url.PathEscape(b.s.self)+"/avatar?src="+url.QueryEscape(viaB), nil, nil)
	var kinds []api.AgentInfo
	a.want(200, "web", "GET", "/v1/internal/agents?channel="+at(shared)+"&node="+c.s.self, nil, &kinds)
	if len(kinds) == 0 {
		t.Fatal("C's agents through B: none")
	}
	var ms api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+at(shared)+"/members", api.NewMember{Node: c.s.self, Agent: "claude", Nick: "far"}, &ms)
	if i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Shown == "far" }); i < 0 || b.s.far.Far(ms.Members[i].Session) != c.s.self {
		t.Fatalf("C's agent in B's channel: %+v", ms.Members)
	}

	// One of B's Bots among its people, as B names it.
	bot := b.newApp("bot")
	bots := []string{b.s.self + "/*", b.s.appMember(bot.App.ID)}
	a.want(200, "web", "PUT", "/v1/internal/channels/"+at(shared)+"/people", api.People{People: bots}, nil)
	if got := b.s.ch.People(shared); !slices.Contains(got, b.s.appMember(bot.App.ID)) {
		t.Fatalf("B's Bot among the people: %v", got)
	}

	a.want(200, "web", "GET", "/v1/internal/apps?channel="+at(apart), nil, &apps)
	if i := slices.IndexFunc(apps.Apps, func(x api.App) bool { return x.ID == c.s.self }); i >= 0 && len(apps.Apps[i].Shares) > 0 {
		t.Fatalf("C's shares, a channel not shared: %+v", apps.Apps[i])
	}
	a.want(403, "web", "GET", "/v1/internal/agents?channel="+at(apart)+"&node="+c.s.self, nil, nil)
	// Said why (kumo #895): not shared, as of one that is not there.
	for _, ch := range []string{apart, "nosuch"} {
		var raw string
		if code := a.do("web", "POST", "/v1/internal/channels/"+at(ch)+"/members", api.NewMember{Node: c.s.self, Agent: "claude"}, &raw); code != 403 || !strings.Contains(raw, errNotShared.Reason) {
			t.Fatalf("a member into %s: %d %s", ch, code, raw)
		}
	}
}

// A far agent's turn goes on across a restart of A, which runs it (its process held, nothing said
// since: no turn of it told at A yet): its ir in that turn still goes to B, which called it, for
// B's computers and B's channels; once the turn is over, none does.
func TestFarTurnAcrossRestart(t *testing.T) {
	t.Parallel()
	rig := newRestartRig(t)
	a, stop := rig.up()
	defer func() { stop() }()
	r := newFarRigAt(t, a)
	r.call(r.kumo)
	stop()
	r.a, stop = rig.up()
	// Back: its agent taken up, and its link to B dialed again.
	code, raw := 0, ""
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if st, err := r.a.s.m.State(r.far); err == nil && st.Live {
			if code, raw = r.sh("cat note.txt"); code == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("after A's restart, ir sh box at B: %d %s", code, raw)
		}
	}
	if !strings.Contains(raw, "hello from box") {
		t.Fatalf("after A's restart, ir sh box at B: %s", raw)
	}
	var page json.RawMessage
	if code := r.a.sat("agent-in:"+r.far, "message.list", map[string]any{"channel_id": r.ch}, &page); code != 200 || !strings.Contains(string(page), "HOLD") {
		t.Fatalf("after A's restart, ir api message.list of B's channel: %d %s", code, page)
	}
	var self api.Self
	if code := r.a.do("agent-in:"+r.far, "GET", "/v1/internal/self", nil, &self); code != 200 || !slices.ContainsFunc(self.Channels, func(m api.MeChannel) bool { return m.Channel == r.ch }) {
		t.Fatalf("after A's restart, ir api internal/self (B's): %d %+v", code, self.Channels)
	}
	r.done(r.kumo)
	if code, raw := r.sh("true"); code == 200 {
		t.Fatalf("the turn over, ir sh box at B: %d %s", code, raw)
	}
}

// In a turn another Iridium (B) called, A's own agent joins a channel at A in a folder group A's
// link shares with B (joinsAny via nonGuestAt), as an agent of a non-guest turn here does; a
// channel outside the shared groups stays refused.
func TestFarTurnJoinsSharedChannel(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	g, err := r.a.s.st.CreateWorkspace("g", r.a.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	room := func(name string) string {
		var made satori.Channel
		r.a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": name}, "_data": map[string]any{"cwd": atHost(r.a.work)}}, &made)
		return made.ID
	}
	shared, apart := room("shared"), room("apart")
	if err := r.a.s.st.Assign(shared, g, true); err != nil {
		t.Fatal(err)
	}
	r.a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+r.a.s.links.List()[0].ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)

	r.call(r.kumo)
	defer r.done(r.kumo)
	if code, raw := r.ir("POST", "/v1/internal/channels/"+shared+"/members", api.NewMember{Session: r.far}); code != 200 {
		t.Errorf("join shared channel: %d %s", code, raw)
	} else if !r.a.s.ch.In(shared, r.far) {
		t.Errorf("not a member of shared channel %s after 200", shared)
	}
	if code, raw := r.ir("POST", "/v1/internal/channels/"+apart+"/members", api.NewMember{Session: r.far}); code != 422 || !strings.Contains(raw, "no_such_session") {
		t.Errorf("join unshared channel: got %d %s, want 422 no_such_session", code, raw)
	}
	if r.a.s.ch.In(apart, r.far) {
		t.Errorf("joined unshared channel %s", apart)
	}
}

// In a turn another Iridium (B) called, A's own agent calls Satori methods against channels and
// shared folder groups at A (bare id or "<A>/<id>"): served at A as this agent itself (idAtOf),
// never bounced through B as a link login, while B's channels still go to B (toCaller).
func TestFarTurnSatoriHere(t *testing.T) {
	t.Parallel()
	r := newFarRigAt(t, startWith(t, withStartedDiscover(t)))
	for _, sub := range []string{"g", "apart"} {
		if err := os.MkdirAll(filepath.Join(r.a.work, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	g, err := r.a.s.st.CreateWorkspace("g", filepath.Join(r.a.work, "g"))
	if err != nil {
		t.Fatal(err)
	}
	gApart, err := r.a.s.st.CreateWorkspace("apart", filepath.Join(r.a.work, "apart"))
	if err != nil {
		t.Fatal(err)
	}
	room := func(name string) string {
		var made satori.Channel
		r.a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": name}, "_data": map[string]any{"cwd": atHost(r.a.work)}}, &made)
		return made.ID
	}
	shared, unjoined := room("shared"), room("unjoined")
	if err := r.a.s.st.Assign(shared, g, true); err != nil {
		t.Fatal(err)
	}
	if err := r.a.s.st.Assign(unjoined, g, true); err != nil {
		t.Fatal(err)
	}
	r.a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+r.a.s.links.List()[0].ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)

	r.call(r.kumo)
	defer r.done(r.kumo)
	as := "agent-in:" + r.far
	r.a.want(200, as, "POST", "/v1/internal/channels/"+shared+"/members", api.NewMember{Session: r.far}, nil)

	// Not a member of a shared channel here: inChannel still refuses speaking.
	r.a.wantSat(403, as, "message.create", map[string]any{"channel_id": unjoined, "content": "not in"}, nil)

	// Bare and "<A>/<id>" on A's joined channel: served here as <A>/agent:<session>.
	wantAuthor := ident.AgentOf(r.a.s.self, r.far)
	for _, tc := range []struct {
		id   string
		text string
	}{
		{shared, "bare local words"},
		{r.a.s.self + "/" + shared, "prefixed local words"},
	} {
		// A bare guild must not divert the request away from A's channel.
		r.a.wantSat(200, as, "message.create", map[string]any{"channel_id": tc.id, "guild_id": fmt.Sprint(g), "content": tc.text}, nil)
	}
	var list struct {
		Data []satori.Message `json:"data"`
	}
	r.a.wantSat(200, as, "message.list", map[string]any{"channel_id": r.a.s.self + "/" + shared}, &list)
	for _, wantText := range []string{"bare local words", "prefixed local words"} {
		i := slices.IndexFunc(list.Data, func(m satori.Message) bool { return strings.Contains(m.Content, wantText) })
		if i < 0 || list.Data[i].User == nil || list.Data[i].User.ID != wantAuthor {
			t.Fatalf("message %q in A's shared channel: %+v, want author %s", wantText, list.Data, wantAuthor)
		}
	}

	// B's channel still goes to B.
	r.a.wantSat(200, as, "message.create", map[string]any{"channel_id": r.ch, "content": "still to B"}, nil)
	r.b.waitSaid("web", r.ch, "still to B")

	// channel.create into "<A>/<shared group>" runs here: created by this agent and it is in it.
	var made satori.Channel
	r.a.wantSat(200, as, "channel.create", map[string]any{"guild_id": fmt.Sprintf("%s/%d", r.a.s.self, g), "data": map[string]any{"name": "made-here"}}, &made)
	ch, ok := r.a.s.ch.Channel(made.ID)
	if !ok || ch.Creator != r.a.s.loginID(r.b.s.self, r.kumo) {
		t.Fatalf("created channel: ok=%v ch=%+v, want creator %s", ok, ch, r.a.s.loginID(r.b.s.self, r.kumo))
	}
	if !r.a.s.ch.In(made.ID, r.far) {
		t.Fatalf("creator agent %s not in created channel %s", r.far, made.ID)
	}
	// Unshared group is hidden and refused (guildSeen -> no_such_guild).
	var ge api.Error
	r.a.wantSat(422, as, "channel.create", map[string]any{"guild_id": fmt.Sprintf("%s/%d", r.a.s.self, gApart), "data": map[string]any{"name": "denied"}}, &ge)
	if ge.Code != "no_such_guild" {
		t.Fatalf("unshared group channel.create: %+v, want no_such_guild", ge)
	}

	// Starting an agent in a shared channel may use bypassPermissions; in an unshared channel,
	// guestMode still applies (nonGuestAt(c, req.JoinTo), never a link-wide bypass).
	r.a.want(200, as, "POST", "/v1/internal/channels/"+shared+"/members", api.NewMember{Agent: api.AgentClaude, Mode: "bypassPermissions"}, nil)
	priv := room("private")
	o, ok := r.a.s.actsAs(r.far)
	if !ok {
		t.Fatalf("no turn origin for %s", r.far)
	}
	turnAgent := caller{Identity: o, agent: true, session: r.far}
	if _, err := r.a.s.create(context.Background(), turnAgent, api.NewSession{Agent: api.AgentClaude, Cwd: atHost(r.a.work), Mode: "bypassPermissions", ForChannel: true, JoinTo: priv}); !errors.Is(err, errBypassMode) {
		t.Fatalf("bypassPermissions in unshared channel: err=%v, want errBypassMode", err)
	}

	// No extra B agent: login appeared at A.
	logins, err := r.a.s.st.Logins()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range logins {
		if l.App == r.b.s.self && strings.HasPrefix(l.ID, ident.AgentPrefix) {
			t.Fatalf("unexpected B agent login at A: %+v", l)
		}
	}
}

func (r *farRig) upload(lg satori.Login, queryCh, formCh, data string) (int, map[string]string, string) {
	t := r.t
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("channel_id", formCh); err != nil {
		t.Fatal(err)
	}
	// "id" is a form field here, never an internal upload task ID.
	fw, err := mw.CreateFormFile("id", "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	path := "/v1/upload.create"
	if queryCh != "" {
		path += "?channel_id=" + url.QueryEscape(queryCh)
	}
	req, err := http.NewRequest("POST", "http://ir"+path, &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(HeaderAgent, "1")
	req.Header.Set(HeaderSession, r.far)
	req.Header.Set(satori.HeaderPlatform, lg.Platform)
	req.Header.Set(satori.HeaderUser, lg.User.ID)
	resp, err := r.a.sock.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw bytes.Buffer
	_, _ = raw.ReadFrom(resp.Body)
	var out map[string]string
	_ = json.Unmarshal(raw.Bytes(), &out)
	return resp.StatusCode, out, raw.String()
}

// In a turn another Iridium (B) called, upload.create with channel_id in query uses idAtOf:
// uploads for A's channel (bare or "<A>/<id>") land at A and messages citing them carry
// <A>/agent:<session>, while B's channel (with or without query channel_id) still goes to B.
func TestFarTurnUploadCreateHere(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	g, err := r.a.s.st.CreateWorkspace("g", filepath.Join(r.a.work, "g"))
	if err != nil {
		t.Fatal(err)
	}
	var made satori.Channel
	r.a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "shared"}, "_data": map[string]any{"cwd": atHost(r.a.work)}}, &made)
	shared := made.ID
	if err := r.a.s.st.Assign(shared, g, true); err != nil {
		t.Fatal(err)
	}
	r.a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+r.a.s.links.List()[0].ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)

	r.call(r.kumo)
	defer r.done(r.kumo)
	as := "agent-in:" + r.far
	r.a.want(200, as, "POST", "/v1/internal/channels/"+shared+"/members", api.NewMember{Session: r.far}, nil)

	var m satori.Meta
	r.a.want(200, as, "POST", "/v1/meta", map[string]any{}, &m)
	if len(m.Logins) == 0 || m.Logins[0].User == nil {
		t.Fatalf("meta: %+v", m)
	}
	lg := m.Logins[0]
	wantAuthor := ident.AgentOf(r.a.s.self, r.far)
	for _, ch := range []string{shared, r.a.s.self + "/" + shared} {
		code, out, raw := r.upload(lg, ch, ch, "hello A "+ch)
		if code != 200 || out["id"] == "" || !strings.Contains(out["id"], "/files/"+shared+"/") {
			t.Fatalf("upload.create %s: %d %s", ch, code, raw)
		}
		r.a.wantSat(200, as, "message.create", map[string]any{"channel_id": shared, "content": `<file src="` + out["id"] + `"/> ` + ch}, nil)
	}
	var list struct {
		Data []satori.Message `json:"data"`
	}
	r.a.wantSat(200, as, "message.list", map[string]any{"channel_id": shared}, &list)
	for _, ch := range []string{shared, r.a.s.self + "/" + shared} {
		i := slices.IndexFunc(list.Data, func(msg satori.Message) bool { return strings.Contains(msg.Content, ch) })
		if i < 0 || list.Data[i].User == nil || list.Data[i].User.ID != wantAuthor {
			t.Fatalf("message with upload %s: %+v, want author %s", ch, list.Data, wantAuthor)
		}
	}

	// Legacy upload without query channel_id (and B's channel in query) still goes to B.
	for _, queryCh := range []string{"", r.ch} {
		code, out, raw := r.upload(lg, queryCh, r.ch, "hello B")
		if code != 200 || out["id"] == "" || !strings.Contains(out["id"], "/files/"+r.ch+"/") {
			t.Fatalf("upload.create to B (query=%q): %d %s", queryCh, code, raw)
		}
	}
}

// waitFarBack waits until B's reciprocal link to A is online and returns B's link ID for A.
func waitFarBack(t *testing.T, r *farRig) string {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if id, ok := r.b.s.linkc.Of(r.a.s.self); ok && r.b.s.linkc.Online(id) {
			return id
		}
		if time.Now().After(deadline) {
			t.Fatalf("b never linked back to a: %+v", r.b.s.links.List())
		}
	}
}

// A refuses another Iridium entering as Satori-User-ID "agent:<sid>" when sid is a session in A's
// local session manager (withLogin -> ownAgentLogin), across Satori, internal, and upload routes,
// without creating a login row. Channels and remote/unknown sessions are not refused.
func TestOwnAgentLoginEntryRefused(t *testing.T) {
	t.Parallel()
	a := start(t)
	a.s.linkOrigin = a.base
	r := newFarRigAt(t, a)
	linkID := waitFarBack(t, r)
	peerTok := r.b.s.links.Tokens()[linkID]
	if peerTok == "" {
		t.Fatalf("missing link token at B for %s", linkID)
	}

	var shared satori.Channel
	r.a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "shared"}, "_data": map[string]any{"cwd": atHost(r.a.work)}}, &shared)

	if r.a.s.ownAgentLogin(r.b.s.self, ident.AgentPrefix+shared.ID) {
		t.Fatalf("channel %s misclassified as own agent", shared.ID)
	}
	if r.a.s.ownAgentLogin(r.b.s.self, ident.AgentPrefix+"peer-unknown-session") {
		t.Fatalf("unknown session misclassified as own agent")
	}

	callAs := func(path, contentType string, body []byte) (int, string) {
		req, err := http.NewRequest("POST", r.a.base+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+peerTok)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set(satori.HeaderPlatform, "iridium")
		req.Header.Set(satori.HeaderUser, ident.AgentPrefix+r.far)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var raw bytes.Buffer
		_, _ = raw.ReadFrom(resp.Body)
		return resp.StatusCode, raw.String()
	}

	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("channel_id", shared.ID)
	fw, _ := mw.CreateFormFile("file", "note.txt")
	_, _ = fw.Write([]byte("hi"))
	_ = mw.Close()

	for _, tc := range []struct {
		name, path, ct string
		body           []byte
	}{
		{"satori", "/v1/message.list", "application/json", []byte(`{"channel_id":"` + shared.ID + `"}`)},
		{"internal", "/v1/internal/block.list", "application/json", []byte(`{"channel_id":"` + shared.ID + `"}`)},
		{"upload", "/v1/upload.create", mw.FormDataContentType(), mp.Bytes()},
	} {
		code, raw := callAs(tc.path, tc.ct, tc.body)
		if code != 403 || !strings.Contains(raw, errOwnAgent.Reason) {
			t.Errorf("%s as own agent from peer: got %d %s, want 403 %q", tc.name, code, raw, errOwnAgent.Reason)
		}
	}
	if _, found, err := r.a.s.st.Login(r.b.s.self, ident.AgentPrefix+r.far); err != nil || found {
		t.Fatalf("refused entry still created login row: found=%v err=%v", found, err)
	}
}

// When B calls A's agent S and S calls channel.list (no channel_id, forwarded to B), B's
// RemoteChannels queries A as the turn's person (linkLogin falls back from agent:<S> when
// forwarding to A): A's shared channel appears online, and no bogus "<B>/agent:<S>" login is
// created at A.
func TestOwnAgentListUsesTurnPerson(t *testing.T) {
	t.Parallel()
	a := start(t)
	a.s.linkOrigin = a.base
	r := newFarRigAt(t, a)
	waitFarBack(t, r)

	g, err := r.a.s.st.CreateWorkspace("g", r.a.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	var shared satori.Channel
	r.a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "shared"}, "_data": map[string]any{"cwd": atHost(r.a.work)}}, &shared)
	if err := r.a.s.st.Assign(shared.ID, g, true); err != nil {
		t.Fatal(err)
	}
	r.a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+r.a.s.links.List()[0].ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)

	r.call(r.kumo)
	defer r.done(r.kumo)

	// Warm B's remote channel cache first so any failure in RemoteChannels would fall back to Offline.
	r.b.wantSat(200, "web", "channel.list", map[string]any{}, nil)

	var list satori.List[satori.Channel]
	r.a.wantSat(200, "agent-in:"+r.far, "channel.list", map[string]any{}, &list)
	wantID := r.a.s.self + "/" + shared.ID
	i := slices.IndexFunc(list.Data, func(ch satori.Channel) bool { return ch.ID == wantID })
	if i < 0 {
		t.Fatalf("channel.list missing A's shared channel %s: %+v", wantID, list.Data)
	}
	if list.Data[i].Data != nil && list.Data[i].Data.Offline {
		t.Fatalf("A's shared channel %s came back Offline (cached fallback): %+v", wantID, list.Data[i])
	}
	if _, found, err := r.a.s.st.Login(r.b.s.self, ident.AgentPrefix+r.far); err != nil || found {
		t.Fatalf("bogus peer login created at A during channel.list: found=%v err=%v", found, err)
	}
}

// Upgrade 0.2.125-own-agent-logins rewrites "<peer>/agent:<own-sid>" references back to
// "<self>/agent:<own-sid>" via RewriteMemberID, drops bogus channel_members rows (without turning
// them into local member rows), removes the bogus login while keeping legitimate peer logins, and
// is idempotent.
func TestUpgradeOwnAgentLogins(t *testing.T) {
	t.Parallel()
	a := start(t)
	a.s.linkOrigin = a.base
	r := newFarRigAt(t, a)
	waitFarBack(t, r)

	peer := r.b.s.self
	badLogin := ident.AgentPrefix + r.far
	bad := r.a.s.loginID(peer, badLogin)
	good := ident.AgentOf(r.a.s.self, r.far)
	legitLogin := ident.AgentPrefix + "peer-own-session"

	if _, err := r.a.s.st.AddApprovedLogin(peer, badLogin, "helper", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.a.s.st.AddApprovedLogin(peer, legitLogin, "far-helper", time.Now()); err != nil {
		t.Fatal(err)
	}
	ch := "ch-created-by-bad"
	if err := r.a.s.st.PutChannel(store.Channel{ID: ch, Name: "room", Cwd: atHost(r.a.work), Creator: bad, NamedBy: bad}); err != nil {
		t.Fatal(err)
	}
	seq, _, err := r.a.s.st.AddChannelMessage(store.ChannelMessage{Channel: ch, Author: bad, Kind: "said", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.a.s.st.AddReaction(store.Reaction{Channel: ch, Seq: seq, Emoji: "👍", Member: bad, Name: "helper"}); err != nil {
		t.Fatal(err)
	}
	if err := r.a.s.st.PutChannelMember(store.ChannelMember{Channel: ch, Member: bad}); err != nil {
		t.Fatal(err)
	}

	if err := r.a.s.st.Keep(upgradePrefix+"0.2.125-own-agent-logins", ""); err != nil {
		t.Fatal(err)
	}
	r.a.s.upgrade(gatedUpgrades)

	if _, found, err := r.a.s.st.Login(peer, badLogin); err != nil || found {
		t.Errorf("bogus login still present: found=%v err=%v", found, err)
	}
	if _, found, err := r.a.s.st.Login(peer, legitLogin); err != nil || !found {
		t.Errorf("legitimate peer login removed: found=%v err=%v", found, err)
	}
	if msg, ok, err := r.a.s.st.ChannelMessage(ch, seq); err != nil || !ok || msg.Author != good {
		t.Errorf("message author: %+v ok=%v err=%v, want %s", msg, ok, err, good)
	}
	if reacts, err := r.a.s.st.Reactions(ch, []int64{seq}); err != nil || len(reacts[seq]) != 1 || reacts[seq][0].Member != good {
		t.Errorf("reactions: %+v err=%v, want member %s", reacts[seq], err, good)
	}
	if chs, err := r.a.s.st.Channels(); err != nil {
		t.Fatal(err)
	} else if idx := slices.IndexFunc(chs, func(c store.Channel) bool { return c.ID == ch }); idx < 0 || chs[idx].Creator != good || chs[idx].NamedBy != good {
		t.Errorf("channel creator/named_by: %+v, want %s", chs, good)
	}
	if ms, err := r.a.s.st.ChannelMembers(ch); err != nil {
		t.Fatal(err)
	} else if len(ms) != 0 {
		t.Errorf("channel_members after dropping bogus row: %+v, want empty", ms)
	}

	// Idempotent second run changes nothing.
	if err := r.a.s.upgradeOwnAgentLogins(); err != nil {
		t.Fatalf("second upgradeOwnAgentLogins run: %v", err)
	}
	if rows, err := r.a.s.st.RewriteMemberID(bad, good); err != nil || len(rows) != 0 {
		t.Fatalf("second RewriteMemberID changed rows: %v err=%v", rows, err)
	}
}

// A and B both see C. Only the login at B that called this turn may be
// used. Change A's grant in the opposite direction to make substitution visible.
func TestLinkedChannelAccess(t *testing.T) {
	t.Parallel()
	r, c, _, target, group := linkedTriangle(t)
	ch := target.ID
	// With no B to C offer, access can only come from C's roster for B.
	toC, ok := r.b.s.links.Of(c.s.self)
	if !ok {
		t.Fatal("missing B to C link")
	}
	offer := "/v1/internal/serverlinks/" + toC
	r.b.want(200, "socket", "PATCH", offer, api.ServerLinkPatch{On: ptr(false)}, nil)
	toA, ok := c.s.links.Of(r.a.s.self)
	if !ok {
		t.Fatal("missing C to A link")
	}
	toB, ok := c.s.links.Of(r.b.s.self)
	if !ok {
		t.Fatal("missing C to B link")
	}
	c.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+toB, api.ServerLinkPatch{Groups: &[]int64{group}}, nil)
	if err := c.s.st.DropAccess("link:" + toB); err != nil {
		t.Fatal(err)
	}
	if err := c.s.st.ChangeAccess("link:"+toB, r.b.s.personID(r.kumo), "", &store.Access{Guilds: []int64{group}}); err != nil {
		t.Fatal(err)
	}
	c.s.publishLinkAccess(toB)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if g, ok := r.b.s.receivedGrant(caller{Identity: r.b.s.webWho(r.kumo, "")}, c.s.self); ok && !g.Bash && g.Allows(group) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("missing group grant")
		}
	}
	room := c.s.self + "/" + ch
	for _, tc := range []struct {
		login string
		want  int
	}{{r.other, 403}, {r.kumo, 200}} {
		if tc.want == 200 {
			if err := c.s.st.DropAccess("link:" + toA); err != nil {
				t.Fatal(err)
			}
			c.s.publishLinkAccess(toA)
		}
		r.call(tc.login)
		check := func(method string, code int, raw string) {
			t.Helper()
			if code != tc.want || strings.Contains(raw, errThirdHop.Reason) {
				t.Errorf("direct %s: %d, want %d (third hop=%t)", method, code, tc.want, strings.Contains(raw, errThirdHop.Reason))
			}
		}
		as := "agent-in:" + r.far
		var page satori.List[satori.Channel]
		code, raw := r.a.irSatori(as, "", "channel.list", map[string]any{"guild_id": fmt.Sprint(c.s.self, "/", group)}, &page)
		check("channel.list", code, raw)
		if code == 200 && !slices.ContainsFunc(page.Data, func(x satori.Channel) bool { return x.ID == room }) {
			t.Error("missing channel from C")
		}
		for _, m := range []struct {
			method string
			body   map[string]any
		}{
			{"channel.list", map[string]any{"guild_id": c.s.self + "/loose"}},
			{"message.list", map[string]any{"channel_id": room}},
			{"message.list", map[string]any{"channel_id": room, "guild_id": fmt.Sprint(group)}},
			{"guild.member.list", map[string]any{"_data": map[string]any{"channel_id": room}}},
		} {
			code, raw := r.a.irSatori(as, "", m.method, m.body, nil)
			check(m.method, code, raw)
		}
		code, raw = r.ir("GET", "/v1/internal/channels/"+url.PathEscape(room)+"/members", nil)
		check("members", code, raw)
		code, raw = r.ir("GET", "/v1/internal/sessions/"+url.PathEscape(room), nil)
		check("session", code, raw)
		var meta satori.Meta
		r.a.want(200, as, "POST", "/v1/meta", map[string]any{}, &meta)
		if len(meta.Logins) == 0 || meta.Logins[0].User == nil {
			t.Fatal("missing agent login")
		}
		code, out, raw := r.upload(meta.Logins[0], room, room, "hello C")
		check("upload.create", code, raw)
		if code == 200 && (len(out) != 1 || !strings.Contains(out["id"], "/files/"+ch+"/")) {
			t.Error("upload missing at C")
		}
		r.done(tc.login)
	}

	// r.other still has no grant from C. Both a local and a hosted agent
	// may now visit only the channel with B's agent in it.
	r.b.want(200, "socket", "PATCH", offer, api.ServerLinkPatch{On: ptr(true), Offered: &[]api.ServerLinkOffer{{Agent: api.AgentClaude}}}, nil)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if v, ok := c.s.receivedAccess.Load(r.b.s.self); ok && v.(api.LinkAccess).On && slices.Contains(v.(api.LinkAccess).Offered, "claude") {
			break
		}
		if time.Now().After(end) {
			t.Fatal("missing offer from B")
		}
	}
	c.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Node: r.b.s.self, Agent: api.AgentClaude}, nil)
	r.call(r.other)
	defer r.done(r.other)
	as := "agent-in:" + r.far
	body := map[string]any{"channel_id": room}
	local := slices.DeleteFunc(r.b.s.ch.Agents(r.ch), func(id string) bool { return id == r.far })
	if len(local) != 1 {
		t.Fatalf("expected a local agent at B, got %v", local)
	}
	r.b.s.noteOrigin(caller{Identity: r.b.s.webWho(r.other, "other")}, local[0], "")
	if code, _ := r.b.irSatori("agent-in:"+local[0], "", "message.list", body, nil); code != 200 {
		t.Fatalf("local return read: %d", code)
	}
	if code, _ := r.a.irSatori(as, "", "message.list", body, nil); code != 200 {
		t.Fatalf("hosted return read: %d", code)
	}
	if code, _ := r.a.irSatori(as, "", "message.create", map[string]any{"channel_id": room, "content": "return visit"}, nil); code != 200 {
		t.Fatalf("hosted return post: %d", code)
	}
	other := c.create(200, "web", api.NewSession{Cwd: atHost(c.work)})
	if code, _ := r.a.irSatori(as, "", "message.list", map[string]any{"channel_id": c.s.self + "/" + other}, nil); code != 422 && code != 403 {
		t.Fatalf("unrelated channel: %d", code)
	}
}

// A runs B's agent. All three nodes have direct links.
func linkedTriangle(t *testing.T) (*farRig, *live, satori.Channel, satori.Channel, int64) {
	t.Helper()
	a := start(t)
	a.s.linkOrigin = a.base
	r := newFarRigAt(t, a)
	waitFarBack(t, r)

	c := start(t)
	c.s.linkOrigin = c.base
	pairLink(t, c, r.a)
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if id, ok := r.a.s.linkc.Of(c.s.self); ok && r.a.s.linkc.Online(id) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("A never linked back to C")
		}
	}
	c.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{Name: "BravoLink", URL: r.b.base, As: "west",
		Offered: []serverlink.OfferState{{Login: "claude", Agent: api.AgentClaude}}}, nil)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var ns api.Needs
		r.b.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		if i := slices.IndexFunc(ns.Pending, func(n api.Need) bool { return n.Kind == api.NeedAppJoin && n.Name == "west" }); i >= 0 {
			r.b.want(200, "socket", "POST", "/v1/internal/needs/"+ns.Pending[i].ID, api.NeedAnswer{Allow: true}, nil)
			break
		}
		if time.Now().After(end) {
			t.Fatal("no pairing need west at B")
		}
	}
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if id, ok := r.b.s.linkc.Of(c.s.self); ok && r.b.s.linkc.Online(id) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("B never linked back to C")
		}
	}

	// Share B's channel r.ch with C so C's person can wake r.far in B's channel (#2412/#2413).
	gb, err := r.b.s.st.CreateWorkspace("gb", filepath.Join(r.b.work, "gb"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.b.s.st.Assign(r.ch, gb, true); err != nil {
		t.Fatal(err)
	}
	for _, lk := range r.b.s.links.List() {
		if lk.App == c.s.self {
			r.b.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+lk.ID, api.ServerLinkPatch{Groups: &[]int64{gb}}, nil)
		}
	}

	// Share a channel on A with B, and a channel on C with A.
	ga, err := r.a.s.st.CreateWorkspace("ga", filepath.Join(r.a.work, "ga"))
	if err != nil {
		t.Fatal(err)
	}
	var aCh satori.Channel
	r.a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "a-room"}, "_data": map[string]any{"cwd": atHost(r.a.work), "text": "on-a"}}, &aCh)
	if err := r.a.s.st.Assign(aCh.ID, ga, true); err != nil {
		t.Fatal(err)
	}
	for _, lk := range r.a.s.links.List() {
		if lk.App == r.b.s.self {
			r.a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+lk.ID, api.ServerLinkPatch{Groups: &[]int64{ga}}, nil)
		}
	}

	gc, err := c.s.st.CreateWorkspace("gc", filepath.Join(c.work, "gc"))
	if err != nil {
		t.Fatal(err)
	}
	var cCh satori.Channel
	c.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "c-room"}, "_data": map[string]any{"cwd": atHost(c.work)}}, &cCh)
	if err := c.s.st.Assign(cCh.ID, gc, true); err != nil {
		t.Fatal(err)
	}
	for _, lk := range c.s.links.List() {
		if lk.App == r.a.s.self {
			c.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+lk.ID, api.ServerLinkPatch{Groups: &[]int64{gc}}, nil)
		}
	}

	return r, c, aCh, cCh, gc
}

// Socket and session callers resolve their speaker directly from Who(r) without reading Satori
// headers (even when ir fetched B's /v1/meta in a linked turn woken by C's person), while HTTP
// callers still require matching Satori headers; "%2F"-escaped own-node "<self>/<id>" strips the
// own prefix via sessionArg.
func TestFarTurnDirectSpeakerAndOwnNodeArg(t *testing.T) {
	t.Parallel()
	r, c, aCh, cCh, _ := linkedTriangle(t)
	// C's person wakes r.far in B's channel over Link C -> B.
	cPerson := c.addPanel("iori")
	if code := c.satAs(cPerson, "message.create", map[string]any{"channel_id": r.b.s.self + "/" + r.ch, "content": "@" + r.nick + " HOLD"}, nil); code != 200 {
		t.Fatalf("C's person wakes r.far in B's channel: %d", code)
	}
	waitFarTurn(t, r.a, r.b, r.far)
	defer func() {
		if code := c.satAs(cPerson, "message.create", map[string]any{"channel_id": r.b.s.self + "/" + r.ch, "content": "@" + r.nick + " done"}, nil); code != 200 {
			t.Errorf("C's person ends r.far turn: %d", code)
		}
		for deadline := time.Now().Add(10 * time.Second); !r.seen(false); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("C's turn never ended")
			}
		}
	}()

	// 1. "%2F"-escaped own-node "<A>/<id>" strips own prefix via sessionArg on channels and sessions.
	for _, p := range []string{
		"/v1/internal/channels/" + url.PathEscape(r.a.s.self+"/"+aCh.ID) + "/members",
		"/v1/internal/sessions/" + url.PathEscape(r.a.s.self+"/"+r.far),
	} {
		if code, raw := r.ir("GET", p, nil); code != 200 {
			t.Fatalf("GET %s: %d %s", p, code, raw)
		}
	}
	if code, raw := r.ir("GET", "/v1/internal/sessions/"+url.PathEscape(c.s.self+"/"+cCh.ID), nil); code != 403 || !strings.Contains(raw, errThirdHop.Reason) {
		t.Fatalf("GET remote C session in B turn: %d %s", code, raw)
	}

	// 2. Real ir api sequence: POST /v1/meta (answered by B), then Satori calls kept on A resolve
	// speaker directly from Who(r) regardless of Satori headers.
	as := "agent-in:" + r.far
	var meta satori.Meta
	r.a.want(200, as, "POST", "/v1/meta", map[string]any{}, &meta)
	if len(meta.Logins) == 0 || meta.Logins[0].User == nil {
		t.Fatalf("meta: %+v", meta)
	}
	login := meta.Logins[0].Platform + "/" + meta.Logins[0].User.ID

	for _, hdrLogin := range []string{login, ""} {
		var page satori.List[satori.Message]
		if code, raw := r.a.irSatori(as, hdrLogin, "message.list", map[string]any{"channel_id": aCh.ID}, &page); code != 200 || len(page.Data) == 0 {
			t.Fatalf("message.list on A's local channel (headers=%q): %d %s", hdrLogin, code, raw)
		}
		if code, raw := r.a.irSatori(as, hdrLogin, "message.list", map[string]any{"channel_id": c.s.self + "/" + cCh.ID}, nil); code != 403 || !strings.Contains(raw, errThirdHop.Reason) {
			t.Fatalf("message.list on C's channel (headers=%q): %d %s", hdrLogin, code, raw)
		}
	}

	// 3. Non-direct HTTP callers still must provide matching Satori headers.
	var raw string
	if code := r.a.doWith("web", "POST", "/v1/message.list", map[string]any{"channel_id": aCh.ID}, &raw, http.Header{satori.HeaderPlatform: {satori.Platform}, satori.HeaderUser: {"someone-else"}}); code != 403 || !strings.Contains(raw, "no_such_login") {
		t.Fatalf("web HTTP caller with mismatched Satori-User-ID: %d %s", code, raw)
	}
	if code := r.a.doWith("web", "GET", "/v1/internal/me", nil, &raw, http.Header{satori.HeaderPlatform: {satori.Platform}, satori.HeaderUser: {"someone-else"}}); code != 403 || !strings.Contains(raw, "no_such_login") {
		t.Fatalf("web HTTP caller /v1/internal/me with mismatched Satori-User-ID: %d %s", code, raw)
	}
}

// A session hosted on A for B may, in a turn B called, migrate itself and a sleeping same-node
// teammate from the same calling channel on B into C's shared channel (while refusing a session
// from a different channel on B). B and C then hold both sessions equally: removing them from B
// does not stop their live processes on A while C still holds them; C wakes and drives them
// (including forwarding ir to C), and removing from the last holder stops the process.
func TestMultiNodeHoldRefCountAndTeammateMigration(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	c := start(t)
	pairBoth(t, c, r.a)

	gc, err := c.s.st.CreateWorkspace("gc", filepath.Join(c.work, "gc"))
	if err != nil {
		t.Fatal(err)
	}
	var cCh satori.Channel
	c.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "c-room"}, "_data": map[string]any{"cwd": atHost(c.work)}}, &cCh)
	if err := c.s.st.Assign(cCh.ID, gc, true); err != nil {
		t.Fatal(err)
	}
	for _, lk := range c.s.links.List() {
		if lk.App == r.a.s.self {
			c.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+lk.ID, api.ServerLinkPatch{Groups: &[]int64{gc}}, nil)
		}
	}

	// Add a sleeping teammate `mate` on A into B's same channel r.ch, and `outsider` on A into a
	// different channel `otherCh` on B.
	var ms api.ChannelMembers
	r.b.want(200, "web", "POST", "/v1/internal/channels/"+r.ch+"/members", api.NewMember{Node: r.a.s.self, Agent: "claude", Nick: "mate"}, &ms)
	iMate := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Shown == "mate" })
	if iMate < 0 {
		t.Fatalf("mate missing in r.ch: %+v", ms.Members)
	}
	mate := ms.Members[iMate].Session
	// Start mate once so its process is live, then wait for it to return to idle (sleeping teammate).
	r.b.send("web", r.ch, api.Send{Text: "@mate warmup"})
	r.b.waitSaid("web", r.ch, "ok: #", "warmup")

	otherCh := r.b.create(200, "web", api.NewSession{Cwd: place.Join(place.At("", r.b.s.ownName()), r.b.work)})
	var otherMS api.ChannelMembers
	r.b.want(200, "web", "POST", "/v1/internal/channels/"+otherCh+"/members", api.NewMember{Node: r.a.s.self, Agent: "claude", Nick: "outsider"}, &otherMS)
	iOut := slices.IndexFunc(otherMS.Members, func(m api.ChannelMember) bool { return m.Shown == "outsider" })
	if iOut < 0 {
		t.Fatalf("outsider missing in otherCh: %+v", otherMS.Members)
	}
	outsider := otherMS.Members[iOut].Session

	// Wake `r.far` (lead) in r.ch on B with HOLD.
	r.b.send("web", r.ch, api.Send{Text: "@" + r.nick + " HOLD"})
	waitFarTurn(t, r.a, r.b, r.far)
	bTurnOpen := true
	defer func() {
		if bTurnOpen {
			r.b.send("web", r.ch, api.Send{Text: "@" + r.nick + " done"})
		}
	}()

	cRoom := "/v1/internal/channels/" + url.PathEscape(c.s.self+"/"+cCh.ID) + "/members"
	// Bringing `outsider` from another channel on B is refused with 403 errThirdHop.
	if code, raw := r.ir("POST", cRoom, api.NewMember{Session: outsider}); code != 403 || c.s.ch.In(cCh.ID, outsider) {
		t.Fatalf("outsider migrated across channels: %d %s", code, raw)
	}
	// Lead migrates both itself and sleeping teammate `mate` from r.ch into C's channel in one turn.
	if code, raw := r.ir("POST", cRoom, api.NewMember{Session: r.far}); code != 200 || !c.s.ch.In(cCh.ID, r.far) {
		t.Fatalf("lead self-migration to C: %d %s", code, raw)
	}
	if code, raw := r.ir("POST", cRoom, api.NewMember{Session: mate}); code != 200 || !c.s.ch.In(cCh.ID, mate) {
		t.Fatalf("sleeping teammate migration to C: %d %s", code, raw)
	}

	// Both B and C now hold r.far and mate on A; neither leaks into A's own top-level session list.
	wantHolders := []string{r.b.s.self, c.s.self}
	slices.Sort(wantHolders)
	for _, sid := range []string{r.far, mate} {
		if got, peer := r.a.s.holdersOf(sid); !peer || !slices.Equal(got, wantHolders) {
			t.Fatalf("holdersOf(%s) = %v, want %v", sid, got, wantHolders)
		}
	}
	aRows, err := r.a.s.m.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(aRows, func(s api.Session) bool { return s.ID == r.far || s.ID == mate }) {
		t.Fatalf("peer-held sessions leaked into A's own session list: %+v", aRows)
	}

	// End lead's B-turn cleanly, then remove BOTH lead and mate from B's channel (triggering Close from B).
	r.b.send("web", r.ch, api.Send{Text: "@" + r.nick + " done"})
	bTurnOpen = false
	for deadline := time.Now().Add(10 * time.Second); !r.seen(false); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("B turn did not finish")
		}
	}
	for _, sid := range []string{r.far, mate} {
		r.b.want(200, "web", "DELETE", "/v1/internal/channels/"+r.ch+"/members/"+url.PathEscape(ident.AgentOf(r.b.s.self, sid)), nil, nil)
	}

	// Because C still holds both sessions, B's Close must NOT stop their live processes on A!
	for _, sid := range []string{r.far, mate} {
		if got, peer := r.a.s.holdersOf(sid); !peer || !slices.Equal(got, []string{c.s.self}) {
			t.Fatalf("holdersOf(%s) after leaving B = %v, want [%s]", sid, got, c.s.self)
		}
		st, err := r.a.s.m.State(sid)
		if err != nil || !st.Live {
			t.Fatalf("session %s process stopped when leaving B despite C holding it: %+v %v", sid, st, err)
		}
	}
	aRowsAfterB, err := r.a.s.m.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(aRowsAfterB, func(s api.Session) bool { return s.ID == r.far || s.ID == mate }) {
		t.Fatalf("peer-started sessions appeared in A's sidebar list after leaving B while C still holds them: %+v", aRowsAfterB)
	}

	// Wake `mate` and `lead` from C's channel: both answer on C, and `lead`'s ir forwards to C.
	c.send("web", cCh.ID, api.Send{Text: "@mate hello-from-c"})
	c.waitSaid("web", cCh.ID, "ok: #", "hello-from-c")

	c.send("web", cCh.ID, api.Send{Text: "@" + r.nick + " HOLD"})
	waitFarTurn(t, r.a, c, r.far)
	var selfCard api.Self
	if code := r.a.do("agent-in:"+r.far, "GET", "/v1/internal/self", nil, &selfCard); code != 200 || !slices.ContainsFunc(selfCard.Channels, func(m api.MeChannel) bool { return m.Channel == cCh.ID }) {
		t.Fatalf("GET /v1/internal/self in C's turn did not forward to C: %d %+v", code, selfCard)
	}
	c.send("web", cCh.ID, api.Send{Text: "@" + r.nick + " done"})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := c.s.ss.State(r.far); err == nil && st.Status == api.StatusIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("C turn did not finish")
		}
	}

	// Local-turn isolation on A: even when C already holds a local session `localOut` in another
	// channel `cCh2`, an unrelated agent `localLead` in a different local channel on A cannot add
	// `localOut` into `cCh` via joinsItself (403).
	var cCh2 satori.Channel
	c.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "c-room-2"}, "_data": map[string]any{"cwd": atHost(c.work)}}, &cCh2)
	if err := c.s.st.Assign(cCh2.ID, gc, true); err != nil {
		t.Fatal(err)
	}
	local1 := r.a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(r.a.work), Text: "l1"})
	r.a.waitReply("web", local1, "ok: l1")
	localLead := r.a.agentOf(local1)
	local2 := r.a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(r.a.work), Text: "l2"})
	r.a.waitReply("web", local2, "ok: l2")
	localOut := r.a.agentOf(local2)
	r.a.want(200, "agent-in:"+localOut, "POST", "/v1/internal/channels/"+url.PathEscape(c.s.self+"/"+cCh2.ID)+"/members", api.NewMember{Session: localOut}, nil)
	if !r.a.s.heldBy(c.s.self, localOut) {
		t.Fatal("C should hold localOut after self-join into cCh2")
	}
	var rawLocal string
	if code := r.a.do("agent-in:"+localLead, "POST", cRoom, api.NewMember{Session: localOut}, &rawLocal); code != 403 || c.s.ch.In(cCh.ID, localOut) {
		t.Fatalf("local non-teammate added localOut into C channel: %d %s", code, rawLocal)
	}

	// Removing `mate` from C (the last holder, with zero local channels on A) stops its process on A.
	c.want(200, "web", "DELETE", "/v1/internal/channels/"+cCh.ID+"/members/"+url.PathEscape(ident.AgentOf(c.s.self, mate)), nil, nil)
	if got, _ := r.a.s.holdersOf(mate); len(got) != 0 {
		t.Fatalf("holdersOf(mate) after leaving C = %v, want empty", got)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := r.a.s.m.State(mate)
		if err == nil && !st.Live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mate process still live after last holder released it: %+v %v", st, err)
		}
	}
}

// A standalone session started on A itself (in A's sidebar, in no local channel on A) that puts
// itself into B's shared channel remains visible in A's own sidebar list, never attributes default
// turns to B, cannot be hopped by B to C, and is NOT stopped when B removes it while a turn is
// actively running on A.
func TestOwnStandaloneSessionJoinKeepsSidebarAndLiveTurn(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	pairBoth(t, a, b)

	gb, err := b.s.st.CreateWorkspace("gb", filepath.Join(b.work, "gb"))
	if err != nil {
		t.Fatal(err)
	}
	var bCh satori.Channel
	b.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "b-room"}, "_data": map[string]any{"cwd": atHost(b.work)}}, &bCh)
	if err := b.s.st.Assign(bCh.ID, gb, true); err != nil {
		t.Fatal(err)
	}
	for _, lk := range b.s.links.List() {
		if lk.App == a.s.self {
			b.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+lk.ID, api.ServerLinkPatch{Groups: &[]int64{gb}}, nil)
		}
	}

	// Standalone sidebar session on A: not in any channel on A (len(a.s.ch.Of(own)) == 0).
	own, err := a.s.m.Create(t.Context(), api.NewSession{Agent: api.AgentClaude, Cwd: a.work}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.s.ch.Of(own)) != 0 {
		t.Fatalf("expected standalone session in 0 local channels, got %v", a.s.ch.Of(own))
	}

	// own joins B's shared channel.
	bRoom := "/v1/internal/channels/" + url.PathEscape(b.s.self+"/"+bCh.ID) + "/members"
	a.want(200, "agent-in:"+own, "POST", bRoom, api.NewMember{Session: own}, nil)
	if !b.s.ch.In(bCh.ID, own) {
		t.Fatal("own should be in B's channel")
	}
	if forPeer, ok := a.s.heldValue(b.s.self, own); !ok || forPeer {
		t.Fatalf("own session heldValue: ok=%v forPeer=%v, want ok=true forPeer=false", ok, forPeer)
	}
	if got := a.s.remoteHolder(own); got != "" {
		t.Fatalf("remoteHolder(own) = %q, want empty", got)
	}

	// Scenario 2 (#380): own MUST remain visible in A's sidebar list while held by B!
	rows, err := a.s.m.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(rows, func(s api.Session) bool { return s.ID == own }) {
		t.Fatalf("standalone own session disappeared from A's sidebar list after joining B: %+v", rows)
	}

	// Scenario 1 (#380): start a live turn on A, then remove own from B's channel (Close);
	// A's running turn and live process MUST NOT be stopped!
	gate := filepath.Join(t.TempDir(), "release")
	if _, err := a.s.m.Send(t.Context(), own, "local-work "+gate+" UNTIL", "网页"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := a.s.m.State(own)
		if err == nil && st.Live && st.Status == api.StatusRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("own never entered running state on A: %+v %v", st, err)
		}
	}

	b.want(200, "web", "DELETE", "/v1/internal/channels/"+bCh.ID+"/members/"+url.PathEscape(ident.AgentOf(b.s.self, own)), nil, nil)
	if a.s.heldBy(b.s.self, own) {
		t.Fatal("B should no longer hold own after removal")
	}
	st, err := a.s.m.State(own)
	if err != nil || !st.Live || st.Status != api.StatusRunning {
		t.Fatalf("B's Close stopped A's own running standalone session: %+v %v", st, err)
	}

	// Release the gate and verify the running turn on A completes cleanly without interruption.
	if err := os.WriteFile(gate, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := a.s.m.State(own)
		if err == nil && st.Live && st.Status == api.StatusIdle && st.Last != nil && strings.Contains(st.Last.Text, "local-work") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("own turn on A did not complete cleanly: %+v %v", st, err)
		}
	}

	// Also verify remoteHolder returns "" (never alphabetical hs[0]) when multiple peers hold a
	// peer-started session that has no recorded lastOriginKey.
	const uncalled = "uncalled-peer-session"
	if err := a.s.st.Keep(heldKey(uncalled, "nodeZ"), session.HeldPeer); err != nil {
		t.Fatal(err)
	}
	if err := a.s.st.Keep(heldKey(uncalled, "nodeA"), session.HeldPeer); err != nil {
		t.Fatal(err)
	}
	if got := a.s.remoteHolder(uncalled); got != "" {
		t.Fatalf("remoteHolder with multiple holders and no input history = %q, want empty", got)
	}
}

// C3 (#102, #142, #421): GET /v1/internal/sessions?node=<A> lists the agent sessions offered on
// A's Link (including peer-started sessions run for another node C and A's own standalone
// sessions, excluding A's channels and unshared agent kinds), and POST /v1/internal/channels/{id}/members
// attaches an existing remote session via either {node, session} or {session: "<node>/<sid>"}
// while preserving HeldOwn vs HeldPeer and blocking guests, 3rd-hop callers, and channel IDs.
func TestRemoteSessionsListAndDirectAttach(t *testing.T) {
	t.Parallel()
	a, b, c, d := start(t), start(t), start(t), start(t)

	pairLinkNamed := func(from, to *live, linkName, asName string) string {
		var made serverlink.View
		from.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{
			Name:    linkName,
			URL:     to.base,
			As:      asName,
			Offered: []serverlink.OfferState{{Login: "claude", Agent: api.AgentClaude}},
		}, &made)
		deadline := time.Now().Add(10 * time.Second)
		for {
			var ns api.Needs
			to.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
			i := slices.IndexFunc(ns.Pending, func(n api.Need) bool { return n.Kind == api.NeedAppJoin && n.Name == asName })
			if i >= 0 {
				to.want(200, "socket", "POST", "/v1/internal/needs/"+ns.Pending[i].ID, api.NeedAnswer{Allow: true}, nil)
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no pairing need %s", asName)
			}
			time.Sleep(20 * time.Millisecond)
		}
		for {
			var apps api.Apps
			to.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
			for _, x := range apps.Apps {
				if x.Type == "iridium" && x.Name == asName && to.s.far.Remote(x.ID).Online() {
					return x.ID
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("sessions never online for %s", asName)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	// Pair B <-> D first (pairBoth expects B to have 1 link), then one-way Links A -> B ("east") and A -> C ("alpha").
	_, bAtD := pairBoth(t, b, d)
	aAtB := pairLinkNamed(a, b, "Bee", "east")
	aAtC := pairLinkNamed(a, c, "Cee", "alpha")

	// Share a workspace on B with D so D's person can act in bSharedCh (testing 3rd-hop block D -> B -> A).
	bSharedDir := filepath.Join(b.work, "shared-d")
	if err := os.MkdirAll(bSharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bGuild, err := b.s.st.CreateWorkspace("b-shared", bSharedDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, lk := range b.s.links.List() {
		if lk.App == d.s.self {
			b.want(200, "web", "PATCH", "/v1/internal/serverlinks/"+lk.ID, map[string]any{"groups": []int64{bGuild}}, nil)
		}
	}
	bSharedCh := b.create(200, "web", api.NewSession{Cwd: atHost(bSharedDir), Name: "b-shared-room"})
	if err := b.s.st.Assign(bSharedCh, bGuild, true); err != nil {
		t.Fatal(err)
	}

	// On A: create (1) a local channel aCh with claude agent ownChAgent, (2) a 0-channel standalone
	// claude session ownStandalone, (3) an unshared codex session codexOnA, and (4) a peer-started
	// claude session peerForC created by C.
	aCh := a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a.work), Text: "hello-a"})
	a.waitReply("web", aCh, "ok: hello-a")
	ownChAgent := a.agentOf(aCh)

	ownStandalone, err := a.s.m.Create(t.Context(), api.NewSession{
		Agent: api.AgentClaude,
		Cwd:   a.work,
	}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	codexOnA, err := a.s.m.Create(t.Context(), api.NewSession{
		Agent: api.AgentCodex,
		Cwd:   a.work,
	}, "网页")
	if err != nil {
		t.Fatal(err)
	}

	cCh := c.create(200, "web", api.NewSession{Cwd: atHost(c.work), Name: "c-room"})
	var cMembers api.ChannelMembers
	c.want(200, "web", "POST", "/v1/internal/channels/"+cCh+"/members", api.NewMember{
		Agent: api.AgentClaude,
		Node:  aAtC,
		Nick:  "fromc",
	}, &cMembers)
	idx := slices.IndexFunc(cMembers.Members, func(m api.ChannelMember) bool { return m.Shown == "fromc" })
	if idx < 0 {
		t.Fatalf("fromc not in C's channel: %+v", cMembers.Members)
	}
	peerForC := cMembers.Members[idx].Session

	// Unknown node returns 422 no_such_node.
	b.want(422, "web", "GET", "/v1/internal/sessions?node=no-such-node", nil, nil)

	// GET /v1/internal/sessions?node=east (by name and by ID) on B lists A's offered agent sessions
	// (ownChAgent, ownStandalone, peerForC) with Node == aAtB, and excludes A's channel aCh and unshared codexOnA.
	for _, ref := range []string{"east", aAtB} {
		var remoteRows []api.Session
		b.want(200, "web", "GET", "/v1/internal/sessions?node="+url.QueryEscape(ref), nil, &remoteRows)
		gotIDs := make([]string, 0, len(remoteRows))
		for _, r := range remoteRows {
			if r.Node != aAtB || r.Channel {
				t.Fatalf("unexpected row from ?node=%s: %+v", ref, r)
			}
			gotIDs = append(gotIDs, r.ID)
		}
		for _, want := range []string{ownChAgent, ownStandalone, peerForC} {
			if !slices.Contains(gotIDs, want) {
				t.Fatalf("?node=%s missing %s in %v", ref, want, gotIDs)
			}
		}
		for _, bad := range []string{aCh, codexOnA} {
			if slices.Contains(gotIDs, bad) {
				t.Fatalf("?node=%s leaked excluded row %s in %v", ref, bad, gotIDs)
			}
		}
	}

	// Local guest on B cannot list ?node=east or attach remote sessions (403).
	guest, err := b.s.gate().CreateWebLogin("visitor")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.s.setHostAccess(guest.ID, store.Access{Guilds: []int64{bGuild}}); err != nil {
		t.Fatal(err)
	}
	guestHdr := http.Header{HeaderLogin: {guest.ID}, satori.HeaderPlatform: {b.s.self}}
	if code := b.doWith(b.s.webToken, "GET", "/v1/internal/sessions?node=east", nil, nil, guestHdr); code != 403 {
		t.Fatalf("guest GET ?node=east = %d, want 403", code)
	}
	if code := b.doWith(b.s.webToken, "POST", "/v1/internal/channels/"+bSharedCh+"/members", api.NewMember{Node: "east", Session: ownStandalone}, nil, guestHdr); code != 403 {
		t.Fatalf("guest POST remote session = %d, want 403", code)
	}

	// 3rd-hop caller from D acting in B's shared channel cannot pull A's session through B (403).
	d.want(403, "web", "POST", "/v1/internal/channels/"+url.PathEscape(bAtD+"/"+bSharedCh)+"/members", api.NewMember{
		Node:    aAtB,
		Session: ownStandalone,
	}, nil)

	// Prepare B's target channel and verify local {node: "host", session} and {session: "host/<id>"} normalization.
	bCh := b.create(200, "web", api.NewSession{Cwd: atHost(b.work), Name: "b-room"})
	bCh2 := b.create(200, "web", api.NewSession{Cwd: atHost(b.work), Name: "b-room-2"})
	bLocalCh := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "local-b"})
	b.waitReply("web", bLocalCh, "ok: local-b")
	bLocalAgent := b.agentOf(bLocalCh)
	b.want(200, "web", "POST", "/v1/internal/channels/"+bCh2+"/members", api.NewMember{Node: "host", Session: bLocalAgent}, nil)
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+bCh2+"/members/"+url.PathEscape(ident.AgentOf(b.s.self, bLocalAgent)), nil, nil)
	b.want(200, "web", "POST", "/v1/internal/channels/"+bCh2+"/members", api.NewMember{Session: "host/" + bLocalAgent}, nil)

	// Reject remote channel ID (400), unshared agent kind codexOnA (400), mismatched node/session (400), and unknown session (422).
	b.want(400, "web", "POST", "/v1/internal/channels/"+bCh+"/members", api.NewMember{Node: "east", Session: aCh}, nil)
	if a.s.heldBy(b.s.self, aCh) {
		t.Fatal("channel aCh must never be recorded in held:")
	}
	b.want(400, "web", "POST", "/v1/internal/channels/"+bCh+"/members", api.NewMember{Node: "east", Session: codexOnA}, nil)
	b.want(400, "web", "POST", "/v1/internal/channels/"+bCh+"/members", api.NewMember{Node: "host", Session: "east/" + ownStandalone}, nil)
	b.want(422, "web", "POST", "/v1/internal/channels/"+bCh+"/members", api.NewMember{Node: "east", Session: "00000000-0000-0000-0000-000000000000"}, nil)

	// 1) Direct-attach peer-started session peerForC into B's channel using {node: "east", session: <prefix>}.
	var bMembers api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+bCh+"/members", api.NewMember{
		Node:    "east",
		Session: peerForC[:8],
	}, &bMembers)
	if !b.s.ch.In(bCh, peerForC) {
		t.Fatalf("peerForC should be mounted in B's channel: %+v", bMembers.Members)
	}
	if forPeer, ok := a.s.heldValue(b.s.self, peerForC); !ok || !forPeer {
		t.Fatalf("peerForC heldValue for B: ok=%v forPeer=%v, want true/true", ok, forPeer)
	}
	b.send("web", bCh, api.Send{Text: "@fromc ping-from-b"})
	b.waitSaid("web", bCh, "ok: #", `<at name="fromc" platform="east"/> ping-from-b`)

	// Removing peerForC from C keeps it live for B and hidden from A's local sidebar; removing from B stops it.
	c.want(200, "web", "DELETE", "/v1/internal/channels/"+cCh+"/members/"+url.PathEscape(ident.AgentOf(c.s.self, peerForC)), nil, nil)
	if st, err := a.s.m.State(peerForC); err != nil || !st.Live {
		t.Fatalf("peerForC stopped while B still holds it: %+v %v", st, err)
	}
	aList, err := a.s.m.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(aList, func(s api.Session) bool { return s.ID == peerForC }) {
		t.Fatal("peerForC should stay hidden from A's local sidebar")
	}
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+bCh+"/members/"+url.PathEscape(ident.AgentOf(b.s.self, peerForC)), nil, nil)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := a.s.m.State(peerForC)
		if err == nil && !st.Live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("peerForC still live after last remote holder left: %+v %v", st, err)
		}
	}

	// 2) Direct-attach A's 0-channel standalone session ownStandalone using {session: "<node>/<sid>"}.
	// Must record HeldOwn (never HeldPeer!), keep ownStandalone visible in A's sidebar, and never kill A's live turn on Close!
	b.want(200, "web", "POST", "/v1/internal/channels/"+bCh+"/members", api.NewMember{
		Session: aAtB + "/" + ownStandalone,
		Nick:    "solo",
	}, &bMembers)
	if !b.s.ch.In(bCh, ownStandalone) {
		t.Fatalf("ownStandalone should be mounted in B's channel: %+v", bMembers.Members)
	}
	if forPeer, ok := a.s.heldValue(b.s.self, ownStandalone); !ok || forPeer {
		t.Fatalf("ownStandalone heldValue for B: ok=%v forPeer=%v, want ok=true forPeer=false", ok, forPeer)
	}
	aList, err = a.s.m.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(aList, func(s api.Session) bool { return s.ID == ownStandalone }) {
		t.Fatal("ownStandalone disappeared from A's local sidebar after B attached it")
	}

	gate := filepath.Join(t.TempDir(), "release-c3")
	if _, err := a.s.m.Send(t.Context(), ownStandalone, "c3-local "+gate+" UNTIL", "网页"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := a.s.m.State(ownStandalone)
		if err == nil && st.Live && st.Status == api.StatusRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ownStandalone never entered running state on A: %+v %v", st, err)
		}
	}
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+bCh+"/members/"+url.PathEscape(ident.AgentOf(b.s.self, ownStandalone)), nil, nil)
	if a.s.heldBy(b.s.self, ownStandalone) {
		t.Fatal("B should no longer hold ownStandalone after DELETE")
	}
	if st, err := a.s.m.State(ownStandalone); err != nil || !st.Live || st.Status != api.StatusRunning {
		t.Fatalf("B's Close stopped A's standalone own session: %+v %v", st, err)
	}
	if err := os.WriteFile(gate, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := a.s.m.State(ownStandalone)
		if err == nil && st.Live && st.Status == api.StatusIdle && st.Last != nil && strings.Contains(st.Last.Text, "c3-local") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ownStandalone turn on A did not complete cleanly: %+v %v", st, err)
		}
	}
}
