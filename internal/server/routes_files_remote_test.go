package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// acrossRig is a server with one executor joined as "pc" (old: one from before fs.write.part),
// and copyLast, a copy's status and its last line.
func acrossRig(t *testing.T, old bool, ready func(*Server)) (l *live, there string, copyLast func(api.Copy) (int, api.CopyProgress), copyCtx func(context.Context, api.Copy) (int, api.CopyProgress)) {
	t.Helper()
	hub := &remote.Hub{}
	l = startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = hub
		s.WatchMachines()
		if ready != nil {
			ready(s)
		}
	})
	tok := l.newApp("pc")
	l.mine(tok.App.ID)
	there = t.TempDir()
	exe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: tok.Token, State: filepath.Join(there, "state"), Home: filepath.Join(there, "home"), Logf: t.Logf, NoWritePart: old})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; exe.Close() })
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, ok := hub.Machine(tok.App.ID).Hello(); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no executor")
		}
	}
	copyCtx = func(ctx context.Context, req api.Copy) (int, api.CopyProgress) {
		t.Helper()
		b, _ := json.Marshal(req)
		r, _ := http.NewRequestWithContext(ctx, "POST", "http://ir/v1/internal/files/copy", bytes.NewReader(b))
		resp, err := l.sock.Do(r)
		if err != nil {
			return 0, api.CopyProgress{Error: err.Error()}
		}
		defer resp.Body.Close()
		var last api.CopyProgress
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			json.Unmarshal(sc.Bytes(), &last)
		}
		return resp.StatusCode, last
	}
	copyLast = func(req api.Copy) (int, api.CopyProgress) { return copyCtx(context.Background(), req) }
	return
}

// To a machine that writes in pieces (wire.CapWritePart): a file of 20 MB arrives whole, its
// sha256 the same; not over a file there, nor one made there meanwhile; a copy whose asker goes
// away goes on, whole at the place, no part beside it.
func TestCopyAcrossInPieces(t *testing.T) {
	t.Parallel()
	var hook atomic.Pointer[func(int64)]
	l, there, copyLast, copyCtx := acrossRig(t, false, func(s *Server) {
		s.copies.Piece = func(done int64) {
			if f := hook.Load(); f != nil {
				(*f)(done)
			}
		}
	})
	box := filepath.Join(there, "box")
	os.MkdirAll(box, 0o700)
	big := filepath.Join(l.work, "big.bin")
	data := make([]byte, 20<<20+12345)
	for i := range data {
		data[i] = byte(i*7 + i>>13)
	}
	os.WriteFile(big, data, 0o600)
	sum := sha256.Sum256(data)
	parts := func() []string {
		m, _ := filepath.Glob(filepath.Join(box, ".*.part"))
		return m
	}

	code, res := copyLast(api.Copy{From: atHost(big), To: atComputer("pc", box)})
	if code != 200 || res.Error != "" || res.Path != filepath.Join(box, "big.bin") || res.Size != int64(len(data)) || res.Sha256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("20 MB to pc: %d %+v", code, res)
	}
	if got, _ := os.ReadFile(filepath.Join(box, "big.bin")); sha256.Sum256(got) != sum {
		t.Fatalf("there: %d bytes, not the same", len(got))
	}
	if p := parts(); len(p) != 0 {
		t.Errorf("parts left: %v", p)
	}
	// Not over a file there.
	if code, _ := copyLast(api.Copy{From: atHost(big), To: atComputer("pc", box)}); code != http.StatusConflict {
		t.Errorf("over a file there: %d", code)
	}
	// One made there while it is copied: kept as it is, the copy fails, its part gone.
	other := filepath.Join(box, "other.bin")
	f := func(done int64) {
		if done <= wire.MaxRead {
			os.WriteFile(other, []byte("mine"), 0o600)
		}
	}
	hook.Store(&f)
	if code, res := copyLast(api.Copy{From: atHost(big), To: atComputer("pc", other)}); code != 200 || res.Error == "" {
		t.Errorf("over one made meanwhile: %d %+v", code, res)
	}
	if b, _ := os.ReadFile(other); string(b) != "mine" {
		t.Errorf("the one made meanwhile: %d bytes", len(b))
	}
	// Its asker gone after its first piece: the copy goes on, the file arrives whole; no part
	// left.
	ctx, cancel := context.WithCancel(context.Background())
	cut := filepath.Join(box, "cut.bin")
	g := func(done int64) {
		if done <= wire.MaxRead {
			cancel()
			time.Sleep(100 * time.Millisecond)
		}
	}
	hook.Store(&g)
	copyCtx(ctx, api.Copy{From: atHost(big), To: atComputer("pc", cut)})
	hook.Store(nil)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if got, _ := os.ReadFile(cut); sha256.Sum256(got) == sum && len(parts()) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the copy whose asker went: parts %v", parts())
		}
	}
}

// ir cp of folders and of several (kumo, 2026-12-07): a folder here to a computer and back,
// made again file by file; several into a folder made for them; nothing written over; a link
// left out. Places as name:path.
func TestCopyFolders(t *testing.T) {
	t.Parallel()
	l, there, copyLast, _ := acrossRig(t, false, nil)
	tree := filepath.Join(l.work, "tree")
	os.MkdirAll(filepath.Join(tree, "sub", "deeper"), 0o700)
	os.MkdirAll(filepath.Join(tree, "empty"), 0o700)
	files := map[string]string{"a.txt": "alpha", "sub/b.txt": "bravo!", "sub/deeper/c.bin": strings.Repeat("c", 3*wire.MaxRead+7)}
	var total int64
	for p, body := range files {
		os.WriteFile(filepath.Join(tree, p), []byte(body), 0o600)
		total += int64(len(body))
	}
	os.Symlink(filepath.Join(tree, "a.txt"), filepath.Join(tree, "link"))
	same := func(dir string) {
		t.Helper()
		for p, body := range files {
			if b, err := os.ReadFile(filepath.Join(dir, p)); err != nil || string(b) != body {
				t.Fatalf("%s/%s: %v (%d bytes)", dir, p, err, len(b))
			}
		}
		if st, err := os.Stat(filepath.Join(dir, "empty")); err != nil || !st.IsDir() {
			t.Fatalf("%s/empty: %v", dir, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "link")); err == nil {
			t.Fatalf("%s/link: a link copied", dir)
		}
	}

	// Here to a folder there: it goes in under its own name.
	box := filepath.Join(there, "box")
	os.MkdirAll(box, 0o700)
	code, res := copyLast(api.Copy{From: atHost(tree), To: atComputer("pc", box)})
	if code != 200 || res.Error != "" || res.Path != filepath.Join(box, "tree") || res.Size != total || res.Files != 3 || res.Skipped != 1 {
		t.Fatalf("a folder to pc: %d %+v", code, res)
	}
	same(filepath.Join(box, "tree"))
	// Again: there already, nothing written.
	if code, _ := copyLast(api.Copy{From: atHost(tree), To: atComputer("pc", box)}); code != http.StatusConflict {
		t.Fatalf("again: %d", code)
	}
	// Back here, to a new name.
	back := filepath.Join(l.work, "back")
	if code, res := copyLast(api.Copy{From: atComputer("pc", filepath.Join(box, "tree")), To: atHost(back)}); code != 200 || res.Error != "" || res.Path != back || res.Files != 3 {
		t.Fatalf("a folder from pc: %d %+v", code, res)
	}
	same(back)
	// Here to here.
	local := filepath.Join(l.work, "local")
	if code, res := copyLast(api.Copy{From: atHost(tree), To: atHost(local)}); code != 200 || res.Error != "" || res.Path != local {
		t.Fatalf("a folder here: %d %+v", code, res)
	}
	same(local)
	// Several, from both places, into a folder made for them there.
	into := filepath.Join(there, "into")
	code, res = copyLast(api.Copy{Sources: []string{atHost(filepath.Join(tree, "a.txt")), atHost(filepath.Join(tree, "sub")), atComputer("pc", filepath.Join(box, "tree", "sub", "b.txt"))}, To: atComputer("pc", into)})
	if code != 200 || res.Error != "" || res.Path != into || res.Files != 4 {
		t.Fatalf("several: %d %+v", code, res)
	}
	for p, body := range map[string]string{"a.txt": "alpha", "b.txt": "bravo!", "sub/b.txt": "bravo!"} {
		if b, err := os.ReadFile(filepath.Join(into, p)); err != nil || string(b) != body {
			t.Fatalf("into/%s: %v %q", p, err, b)
		}
	}
	// Two of one name, or one there already: nothing written.
	if code, _ := copyLast(api.Copy{Sources: []string{atHost(filepath.Join(tree, "a.txt")), atHost(filepath.Join(local, "a.txt"))}, To: atHost(filepath.Join(l.work, "two"))}); code != http.StatusConflict {
		t.Fatalf("two of one name: %d", code)
	}
	if _, err := os.Stat(filepath.Join(l.work, "two")); err == nil {
		t.Fatal("two: made")
	}
	if code, _ := copyLast(api.Copy{Sources: []string{atHost(filepath.Join(tree, "a.txt"))}, To: atComputer("pc", into)}); code != http.StatusConflict {
		t.Fatalf("one there already: %d", code)
	}
}
