package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/passthrough"
)

// The writer on the sharing node must enforce the current share and compare
// the revision there, even if the calling session previously read the file.
func TestFileToolLink(t *testing.T) {
	a, b := start(t), start(t)
	rm := pairLink(t, a, b)
	root := filepath.Join(a.work, "shared")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	gid, err := a.s.st.CreateWorkspace("shared", root)
	if err != nil {
		t.Fatal(err)
	}
	app, _ := b.s.gate().Endpoint(rm.App)
	path := filepath.Join(root, "sample.txt")
	virtual := "/@ir/host@" + app.Name + filepath.ToSlash(path)
	req := passthrough.FileRequest{Path: virtual, Base: passthrough.NewFile, Data: []byte("first")}
	const endpoint = "/v1/internal/files/tool"
	if code := b.do("agent-in:one", "POST", endpoint, req, nil); code == 200 {
		t.Fatal("wrote outside all shares")
	}
	links := a.s.links.List()
	grant := func(groups []int64) {
		a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+links[0].ID, api.ServerLinkPatch{Groups: &groups}, nil)
	}
	grant([]int64{gid})
	b.want(200, "agent-in:one", "POST", endpoint, req, nil)
	var got passthrough.FileReply
	b.want(200, "agent-in:one", "POST", endpoint, passthrough.FileRequest{Path: virtual}, &got)
	if string(got.Data) != "first" {
		t.Fatalf("read %q", got.Data)
	}
	req.Base = passthrough.Hash(got.Data)
	req.Data = []byte("second")
	b.want(200, "agent-in:one", "POST", endpoint, req, nil)
	b.want(409, "agent-in:one", "POST", endpoint, req, nil)
	grant([]int64{})
	req.Base = passthrough.Hash(req.Data)
	req.Data = []byte("revoked")
	if code := b.do("agent-in:one", "POST", endpoint, req, nil); code == 200 {
		t.Fatal("wrote after revocation")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "second" {
		t.Fatalf("after revocation: %q %v", data, err)
	}
}

// A command from a linked turn keeps the actual caller's computer rights.
func TestFileToolCaller(t *testing.T) {
	r := newFarRig(t)
	const endpoint = "/v1/internal/files/tool"
	path := filepath.Join(r.g.root, "note.txt")
	req := passthrough.FileRequest{Path: "/@ir/box@Bee" + filepath.ToSlash(path)}
	r.call(r.kumo)
	code, raw := r.ir("POST", endpoint, req)
	var got passthrough.FileReply
	if code != 200 || json.Unmarshal([]byte(raw), &got) != nil || string(got.Data) != "hello from box" {
		t.Fatalf("read: %d %s", code, raw)
	}
	req.Base = passthrough.Hash(got.Data)
	req.Data = []byte("edited")
	if code, raw := r.ir("POST", endpoint, req); code != 200 {
		t.Fatalf("edit: %d %s", code, raw)
	}
	if code, raw := r.ir("POST", endpoint, req); code != 409 {
		t.Fatalf("stale edit: %d %s", code, raw)
	}
	r.done(r.kumo)
	req.Base = passthrough.Hash(req.Data)
	req.Data = []byte("denied")
	for _, who := range []string{r.other, r.guest} {
		r.call(who)
		if code, raw := r.ir("POST", endpoint, req); code != 403 {
			t.Fatalf("outside the owner's turn: %d %s", code, raw)
		}
		r.done(who)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "edited" {
		t.Fatalf("after refusal: %q %v", data, err)
	}
}
