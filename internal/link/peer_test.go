package link

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

// Of two connections with an Iridium, the one dialed by the smaller node ID is kept, whichever
// came first; one dialed again by the same side takes the place of its last.
func TestPeerOneConnection(t *testing.T) {
	m, err := New("", fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	attach := func(dialer string) *yamux.Session {
		here, there := net.Pipe()
		other, err := yamux.Client(there, yamuxConfig(t.Logf))
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = m.AttachPeer("peer", dialer, here, false) }()
		return other
	}
	kept := func() string {
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			m.peers.mu.Lock()
			pc := m.peers.conns["peer"]
			m.peers.mu.Unlock()
			if pc != nil && !pc.s.IsClosed() {
				return pc.dialer
			}
			if time.Now().After(end) {
				t.Fatal("no connection")
			}
		}
	}
	gone := func(s *yamux.Session) {
		t.Helper()
		select {
		case <-s.CloseChan():
		case <-time.After(5 * time.Second):
			t.Fatal("not closed")
		}
	}
	b := attach("bbbb")
	if kept() != "bbbb" {
		t.Fatal("the first")
	}
	c := attach("cccc") // dialed by a larger ID: goes
	gone(c)
	if kept() != "bbbb" || !m.PeerUp("peer") {
		t.Fatal("bbbb not kept over cccc")
	}
	a := attach("aaaa") // a smaller one: takes its place
	gone(b)
	if kept() != "aaaa" {
		t.Fatal("aaaa not kept")
	}
	again := attach("aaaa") // the same side again: the new one
	gone(a)
	again.Close()
	for end := time.Now().Add(5 * time.Second); m.PeerUp("peer"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still up, its connection gone")
		}
	}
}

// Even when the public address answers HTTP, a paired request uses the peer or fails offline.
func TestPeerTransport(t *testing.T) {
	m, err := New("", fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	var direct atomic.Int32
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		direct.Add(1)
		_, _ = io.WriteString(w, "public")
	}))
	defer public.Close()
	l, err := Check(NewLink{URL: public.URL, Token: "ir_x"})
	if err != nil {
		t.Fatal(err)
	}
	l.App = "peer"
	v, err := m.Add(l)
	if err != nil {
		t.Fatal(err)
	}
	get := func() (string, error) {
		t.Helper()
		resp, err := m.Fetch(t.Context(), v.ID, "/v1/hello", nil, nil)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	offline := func() {
		t.Helper()
		if m.Online(v.ID) || m.List()[0].Connected {
			t.Fatal("online without a peer connection")
		}
		if got, err := get(); !errors.Is(err, ErrOffline) {
			t.Fatalf("without peer: got %q, error %v", got, err)
		}
		if hits := direct.Load(); hits != 0 {
			t.Fatalf("made %d direct requests", hits)
		}
	}
	offline()

	here, there := net.Pipe()
	other, err := yamux.Server(there, yamuxConfig(t.Logf))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	go func() {
		_ = http.Serve(other, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "on it "+r.URL.Path)
		}))
	}()
	next, done := m.peerNext(), make(chan error, 1)
	go func() { done <- m.AttachPeer("peer", "aaaa", here, true) }()
	select {
	case <-next:
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not connect")
	}
	if !m.Online(v.ID) || !m.List()[0].Connected {
		t.Fatal("offline with a peer connection")
	}
	if got, err := get(); err != nil || got != "on it /v1/hello" {
		t.Fatalf("on the connection: %q %v", got, err)
	}
	other.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not disconnect")
	}
	offline()
}

// An app rename must end even a connection the peer dialed: the other end cannot
// keep using a connection whose requests would arrive under the old identity.
func TestPeerRename(t *testing.T) {
	m, err := New("", fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	here, there := net.Pipe()
	defer there.Close()
	next, done := m.peerNext(), make(chan error, 1)
	go func() { done <- m.AttachPeer("old", "node", here, false) }()
	select {
	case <-next:
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not connect")
	}
	// This side has no outgoing link: there is no runner to cancel.
	if _, err := m.RenameApp("old", "new"); err != nil {
		t.Fatal(err)
	}
	if m.PeerUp("old") {
		t.Fatal("the renamed app's incoming connection is still up")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not disconnect")
	}
}
