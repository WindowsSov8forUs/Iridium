package server

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// A node is a place (docs/node.md "目标"): B reads and writes what A shares of its files, the
// folders of the groups A's link shares, as "host@<A's name>:<path>", as files here are; nothing
// outside them, nothing at all while none is shared. A session B opens at A goes in a folder of them, never another.
func TestLinkFolders(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	g, h := filepath.Join(a.work, "g"), filepath.Join(a.work, "h")
	for name, body := range map[string]string{"g/a.txt": "hello", "g/.env": "SECRET=1", "g/sub/b.txt": "b", "h/secret.txt": "no"} {
		p := filepath.Join(a.work, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gid, err := a.s.st.CreateWorkspace("g", g)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.st.CreateWorkspace("h", h); err != nil {
		t.Fatal(err)
	}
	node, ok := b.s.gate().Endpoint(rm.App)
	if !ok || node.Name == "" {
		t.Fatalf("A at B: %+v", node)
	}
	atPlace := func(p string) string { return place.Join("host@"+node.Name, p) }
	at := func(p string) string { return url.QueryEscape(atPlace(p)) }

	// Nothing shared: nothing there.
	b.want(422, "socket", "GET", "/v1/internal/files?path="+at(g), nil, nil)
	if _, err := rm.Open(ctx, sessions.Open{Login: "claude", New: &api.NewSession{Cwd: g}}); !errors.Is(err, session.ErrBadRequest) {
		t.Fatalf("opened with nothing shared: %v", err)
	}

	links := a.s.links.List()
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+links[0].ID, api.ServerLinkPatch{Groups: &[]int64{gid}}, nil)

	// Listed, by its name, as a folder here is: names with a dot first too, written to, the path
	// said as it is asked again.
	var l api.DirListing
	b.want(200, "socket", "GET", "/v1/internal/files?path="+at(g), nil, &l)
	names := []string{}
	for _, e := range l.Entries {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{".env", "a.txt", "sub"}) || l.ReadOnly || l.Path != atPlace(filepath.ToSlash(g)) {
		t.Fatalf("listed: %+v", l)
	}
	// The file browser opens at its first shared folder, its dot names hidden as here; a file
	// read whole.
	b.want(200, "web", "GET", "/v1/internal/web/files?path="+at(""), nil, &l)
	if l.Path != atPlace(filepath.ToSlash(g)) || slices.ContainsFunc(l.Entries, func(e api.DirEntry) bool { return e.Name == ".env" }) || len(l.Entries) != 2 {
		t.Fatalf("opened at: %+v", l)
	}
	var body string
	if code := b.do("web", "GET", "/v1/internal/web/files/content?path="+at(filepath.Join(g, "a.txt")), nil, &body); code != 200 || body != "hello" {
		t.Fatalf("read: %q", body)
	}
	if code := b.do("web", "GET", "/v1/internal/web/files/content?path="+at(filepath.Join(g, ".env")), nil, &body); code != 200 || body != "SECRET=1" {
		t.Fatalf("a dot name asked for in the file browser: %d %q", code, body)
	}
	// Copied here (ir cp /@ir/host@otae/<path> <here>), a dot name too; and there, in pieces past one call's.
	var raw string
	b.do("socket", "POST", "/v1/internal/files/copy", api.Copy{From: atPlace(filepath.Join(g, "a.txt")), To: atHost(filepath.Join(b.work, "a.txt"))}, &raw)
	if got, err := os.ReadFile(filepath.Join(b.work, "a.txt")); err != nil || string(got) != "hello" {
		t.Fatalf("copied: %q %v %s", got, err, raw)
	}
	b.do("socket", "POST", "/v1/internal/files/copy", api.Copy{From: atPlace(filepath.Join(g, ".env")), To: atHost(filepath.Join(b.work, ".env"))}, &raw)
	if got, err := os.ReadFile(filepath.Join(b.work, ".env")); err != nil || string(got) != "SECRET=1" {
		t.Fatalf("a dot name copied: %q %v %s", got, err, raw)
	}
	big := bytes.Repeat([]byte("0123456789abcdef"), (sessions.MaxFolderRead*2+100)/16)
	if err := os.WriteFile(filepath.Join(b.work, "big.bin"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	b.do("socket", "POST", "/v1/internal/files/copy", api.Copy{From: atHost(filepath.Join(b.work, "big.bin")), To: atPlace(filepath.Join(g, "sub"))}, &raw)
	if got, err := os.ReadFile(filepath.Join(g, "sub", "big.bin")); err != nil || !bytes.Equal(got, big) {
		t.Fatalf("copied there: %d bytes %v %s", len(got), err, raw)
	}
	// Never over a file there.
	b.do("socket", "POST", "/v1/internal/files/copy", api.Copy{From: atHost(filepath.Join(b.work, "big.bin")), To: atPlace(filepath.Join(g, "a.txt"))}, &raw)
	if got, _ := os.ReadFile(filepath.Join(g, "a.txt")); string(got) != "hello" {
		t.Fatalf("written over: %s", raw)
	}
	// A folder made there.
	b.want(200, "socket", "POST", "/v1/internal/folders", api.NewFolder{Path: atPlace(g), Name: "x"}, nil)
	if st, err := os.Stat(filepath.Join(g, "x")); err != nil || !st.IsDir() {
		t.Fatalf("not made at A: %v", err)
	}
	b.want(409, "socket", "POST", "/v1/internal/folders", api.NewFolder{Path: atPlace(g), Name: "x"}, nil)
	// The picker's subfolders.
	var fs api.Folders
	b.want(200, "socket", "GET", "/v1/internal/folders?path="+at(g), nil, &fs)
	if !slices.Equal(fs.Folders, []string{"sub", "x"}) {
		t.Fatalf("folders: %+v", fs)
	}
	// Outside the shared folders: neither read nor written, nor beside them.
	b.want(403, "web", "GET", "/v1/internal/web/files/content?path="+at(filepath.Join(h, "secret.txt")), nil, nil)
	for _, to := range []string{filepath.Join(h, "c.txt"), filepath.Join(a.work, "c.txt"), filepath.Join(g, "..", "c.txt")} {
		b.do("socket", "POST", "/v1/internal/files/copy", api.Copy{From: atHost(filepath.Join(b.work, "a.txt")), To: atPlace(to)}, &raw)
		if _, err := os.Stat(filepath.Clean(to)); err == nil {
			t.Fatalf("copied outside, to %s: %s", to, raw)
		}
	}
	if code := b.do("socket", "POST", "/v1/internal/folders", api.NewFolder{Path: atPlace(a.work), Name: "y"}, nil); code == 200 {
		t.Fatal("a folder made beside the shared one")
	}
	// No terminal there.
	b.want(422, "socket", "POST", "/v1/internal/terms", api.NewTerm{Computer: node.Name}, nil)

	// A session opened in a shared folder runs there; in another, refused.
	if _, err := rm.Open(ctx, sessions.Open{Login: "claude", New: &api.NewSession{Cwd: h}}); !errors.Is(err, session.ErrBadRequest) {
		t.Fatalf("opened outside: %v", err)
	}
	// Added to a channel at B by a place at A: A's agent, in that folder.
	ch := b.create(200, "web", api.NewSession{Cwd: atHost(b.work)})
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Cwd: atPlace(filepath.Join(g, "sub"))}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Node == rm.App })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	st, err := a.s.ss.State(ms.Members[i].Session)
	if err != nil || st.Cwd != filepath.Join(g, "sub") {
		t.Fatalf("at A: %+v %v", st, err)
	}
	// A folder at another place is no folder of A's.
	b.want(400, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Node: rm.App, Agent: api.AgentClaude, Cwd: atHost(g)}, nil)
}

// A group whose folder is at a computer of A's is shared as one here is: B reaches it through that
// computer, as "<the computer's name>@<A's name>:<path>" (A writes it with its own name, B with
// its name for A), read and written as files here are, nothing outside it; no session of B's
// opens in it (an agent runs on A's own).
func TestLinkComputerFolders(t *testing.T) {
	t.Parallel()
	g, b := startBox(t), start(t)
	a := g.l
	g.computer()
	box := a.s.computerName(g.id)
	rm := pairLink(t, a, b)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	proj := filepath.Join(g.root, "proj")
	for name, body := range map[string]string{"proj/a.txt": "hello", "proj/.env": "SECRET=1", "c.txt": "no"} {
		p := filepath.Join(g.root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gid, err := a.s.st.CreateWorkspace("boxed", place.Key(place.Place{App: g.id, Path: filepath.ToSlash(proj)}))
	if err != nil {
		t.Fatal(err)
	}
	links := a.s.links.List()
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+links[0].ID, api.ServerLinkPatch{Groups: &[]int64{gid}}, nil)
	node, _ := b.s.gate().Endpoint(rm.App)
	there := place.Join(place.At(box, a.s.ownName()), filepath.ToSlash(proj))
	boxAt := place.At(box, node.Name)
	here := place.Join(boxAt, filepath.ToSlash(proj))
	at := func(p string) string { return url.QueryEscape(here + p) }

	if roots, err := rm.Folders(ctx); err != nil || !slices.Equal(roots, []string{there}) {
		t.Fatalf("folders: %v %v", roots, err)
	}
	var l api.DirListing
	b.want(200, "socket", "GET", "/v1/internal/files?path="+at(""), nil, &l)
	names := []string{}
	for _, e := range l.Entries {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{".env", "a.txt"}) || l.Path != here {
		t.Fatalf("listed: %+v", l)
	}
	var body string
	if code := b.do("web", "GET", "/v1/internal/web/files/content?path="+at("/a.txt"), nil, &body); code != 200 || body != "hello" {
		t.Fatalf("read: %d %q", code, body)
	}
	var raw string
	if err := os.WriteFile(filepath.Join(b.work, "b.txt"), []byte("from B"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.do("socket", "POST", "/v1/internal/files/copy", api.Copy{From: atHost(filepath.Join(b.work, "b.txt")), To: here + "/b.txt"}, &raw)
	if got, err := os.ReadFile(filepath.Join(proj, "b.txt")); err != nil || string(got) != "from B" {
		t.Fatalf("written there: %q %v %s", got, err, raw)
	}
	b.want(200, "socket", "POST", "/v1/internal/folders", api.NewFolder{Path: here, Name: "made"}, nil)
	if st, err := os.Stat(filepath.Join(proj, "made")); err != nil || !st.IsDir() {
		t.Fatalf("not made there: %v", err)
	}
	// Beside it at that computer: neither read nor written.
	if code := b.do("web", "GET", "/v1/internal/web/files/content?path="+url.QueryEscape(place.Join(boxAt, filepath.ToSlash(filepath.Join(g.root, "c.txt")))), nil, nil); code == 200 {
		t.Fatal("read beside it")
	}
	b.do("socket", "POST", "/v1/internal/files/copy", api.Copy{From: atHost(filepath.Join(b.work, "b.txt")), To: place.Join(boxAt, filepath.ToSlash(filepath.Join(g.root, "b.txt")))}, &raw)
	if _, err := os.Stat(filepath.Join(g.root, "b.txt")); err == nil {
		t.Fatalf("written beside it: %s", raw)
	}
	// No session there.
	if _, err := rm.Open(ctx, sessions.Open{Login: "claude", New: &api.NewSession{Cwd: there}}); !errors.Is(err, session.ErrBadRequest) {
		t.Fatalf("opened at the computer: %v", err)
	}
	// Nor a member added at B there: the place goes to A as written, and A's answer comes back.
	ch := b.create(200, "web", api.NewSession{Cwd: atHost(b.work)})
	if code := b.do("web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Cwd: here}, &raw); code != 400 || !strings.Contains(raw, "a folder at a computer here") {
		t.Fatalf("member at the computer: %d %s", code, raw)
	}
}
