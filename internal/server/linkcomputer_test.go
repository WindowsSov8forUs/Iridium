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
func (r *farRig) atA(p string) string { return place.At("", r.a.s.ownName()) + ":" + p }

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
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: place.At("", b.s.ownName()) + ":" + b.work, Text: "first"})
	b.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Node: rm.App, Agent: "claude", Nick: "helper"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Node == rm.App })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	r := &farRig{t: t, a: a, b: b, g: g, far: ms.Members[i].Session, nick: ms.Members[i].Shown, ch: ch, secret: secret}
	r.kumo, r.other, r.guest = b.addPanel("kumo"), b.addPanel("other"), b.addGuest("visitor")
	if err := b.s.st.SetLoginChannels(r.guest, []string{ch}); err != nil {
		t.Fatal(err)
	}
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
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, ok := r.a.s.route.WorkChannel(r.far); ok && c.Ir != "" && r.seen(true) {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s's turn not seen", login)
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
	return r.ir("POST", "/v1/internal/links", api.AttachPath{Path: "box@Bee:" + p})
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
	listing := "/v1/internal/files?path=" + url.QueryEscape("box@Bee:"+r.g.root)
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
	if !strings.HasPrefix(l.Path, "box@Bravo:") {
		t.Fatalf("the listing's path: %q", l.Path)
	}
	if code, raw := cp("box@Bee:"+filepath.Join(r.g.root, "note.txt"), r.atA(here)); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(here, "note.txt")) != "hello from box" {
		t.Fatalf("the owner's turn, ir cp from box: %d %s", code, raw)
	}
	if code, raw := cp(r.atA(filepath.Join(here, "up.txt")), "box@Bee:"+r.g.root); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(r.g.root, "up.txt")) != "from A" {
		t.Fatalf("the owner's turn, ir cp to box: %d %s", code, raw)
	}
	r.done(r.kumo)
	r.call(r.kumo)
	if code, raw := cp("box@Bee:"+filepath.Join(r.g.root, "dir"), r.atA(here)); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(here, "dir", "sub", "a.txt")) != "deep" {
		t.Fatalf("the owner's turn, a folder from box: %d %s", code, raw)
	}
	if code, raw := cp("box@Bee:"+r.secret, r.atA(here)); code != http.StatusForbidden || !strings.Contains(raw, "not under the folders") {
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
		if ids := computers(raw); code != pc || !slices.Equal(ids, pids) {
			t.Fatalf("%s's turn, its computers: %d %v; theirs: %d %v", who, code, ids, pc, pids)
		}
		ts = nil
		if code, raw := r.ir("GET", "/v1/internal/terms", nil); code != 200 || json.Unmarshal([]byte(raw), &ts) != nil || slices.ContainsFunc(ts, func(x api.Term) bool { return x.Computer == r.g.id }) {
			t.Fatalf("%s's turn, the terminals: %d %s", who, code, raw)
		}
		if code, raw := r.ir("GET", listing, nil); code != http.StatusForbidden {
			t.Fatalf("%s's turn, box listed: %d %s", who, code, raw)
		}
		if code, raw := cp("box@Bee:"+filepath.Join(r.g.root, "note.txt"), r.atA(filepath.Join(here, "theirs.txt"))); code != http.StatusForbidden || !strings.Contains(raw, "used by its owner") {
			t.Fatalf("%s's turn, ir cp from box: %d %s", who, code, raw)
		}
		if code, raw := cp(r.atA(filepath.Join(here, "up.txt")), "box@Bee:"+filepath.Join(r.g.root, "theirs.txt")); code != http.StatusForbidden || !strings.Contains(raw, "used by its owner") {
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
		if code, raw := cp("host@Bee:"+filepath.Join(r.b.work, "b.txt"), r.atA(hereDir)); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(hereDir, "b.txt")) != "from B's host" {
			t.Fatalf("%s's turn, ir cp from B's host: %d %s", who, code, raw)
		}
		// A's computers: their owners', not this turn's.
		for _, name := range []string{"pc", "theirs"} {
			if code, raw := run(place.At(name, a.s.ownName()), "", "true"); code != http.StatusForbidden || !strings.Contains(raw, "Yours to use") {
				t.Fatalf("%s's turn, ir sh %s: %d %s", who, name, code, raw)
			}
			if code, raw := cp(place.At(name, a.s.ownName())+":/tmp/x", r.atA(hereDir)); code != http.StatusForbidden {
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
	if code, raw := cp(r.atA(filepath.Join(hereDir, "up.txt")), "box@Bee:"+r.g.root); code != 200 || strings.Contains(raw, `"error"`) || read(filepath.Join(r.g.root, "up.txt")) != "from A" {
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
	own := r.b.agentOf(r.b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: place.At("", r.b.s.ownName()) + ":" + r.b.work}))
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
	ch := r.b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: place.At("", r.b.s.ownName()) + ":" + r.b.work, Text: "second"})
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

// In a turn B called, A's agent names a channel of C, an Iridium A links (not B): "<C>/<channel>"
// stays at A (pathIDAt), never sent on to B as one of B's. B holds the session (A runs it for B):
// it may put it in C's channel, C letting it in as it shares that channel with A (holdsItself,
// joinsItself there), and take it out again; nothing else of B's call goes on to C (errThirdHop).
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
		r.a.wantSat(200, as, "message.create", map[string]any{"channel_id": tc.id, "content": tc.text}, nil)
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
	upload := func(queryCh, formCh, data string) (int, map[string]string, string) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		if err := mw.WriteField("channel_id", formCh); err != nil {
			t.Fatal(err)
		}
		fw, err := mw.CreateFormFile("note", "note.txt")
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

	wantAuthor := ident.AgentOf(r.a.s.self, r.far)
	for _, ch := range []string{shared, r.a.s.self + "/" + shared} {
		code, out, raw := upload(ch, ch, "hello A "+ch)
		if code != 200 || out["note"] == "" || !strings.Contains(out["note"], "/files/"+shared+"/") {
			t.Fatalf("upload.create %s: %d %s", ch, code, raw)
		}
		r.a.wantSat(200, as, "message.create", map[string]any{"channel_id": shared, "content": `<file src="` + out["note"] + `"/> ` + ch}, nil)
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
		code, out, raw := upload(queryCh, r.ch, "hello B")
		if code != 200 || out["note"] == "" || !strings.Contains(out["note"], "/files/"+r.ch+"/") {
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

// Socket and session callers resolve their speaker directly from Who(r) without reading Satori
// headers (even when ir fetched B's /v1/meta in a linked turn woken by C's person), while HTTP
// callers still require matching Satori headers; "%2F"-escaped own-node "<self>/<id>" strips the
// own prefix via sessionArg.
func TestFarTurnDirectSpeakerAndOwnNodeArg(t *testing.T) {
	t.Parallel()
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
