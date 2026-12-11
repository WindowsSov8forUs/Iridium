package link

import (
	"io"
	"net"
	"net/http"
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

// What this Iridium asks of a linked one goes on their connection where it is up, its address
// unreached all the same; gone, it is dialed directly (and here, not reached). Online is the
// connection's.
func TestPeerTransport(t *testing.T) {
	m, err := New("", fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Check(NewLink{URL: "http://127.0.0.1:1", Token: "ir_x", Offered: []OfferState{{Login: "claude", Agent: "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	l.App = "peer"
	v, err := m.Add(l)
	if err != nil {
		t.Fatal(err)
	}
	get := func() (string, error) {
		resp, err := m.hc.Get("http://127.0.0.1:1/v1/hello")
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b), nil
	}
	here, there := net.Pipe()
	other, err := yamux.Server(there, yamuxConfig(t.Logf))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = http.Serve(other, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("on it " + r.URL.Path)) }))
	}()
	go func() { _ = m.AttachPeer("peer", "aaaa", here, true) }()
	for end := time.Now().Add(5 * time.Second); !m.Online(v.ID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not online, its connection up")
		}
	}
	if got, err := get(); err != nil || got != "on it /v1/hello" {
		t.Fatalf("on the connection: %q %v", got, err)
	}
	other.Close()
	for end := time.Now().Add(5 * time.Second); m.Online(v.ID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("online, its connection gone")
		}
	}
	if _, err := get(); err == nil {
		t.Fatal("reached with no connection, its address not answering")
	}
}
