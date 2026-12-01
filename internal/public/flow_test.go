package public

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// flowRig: a Flow on the fake cloudflared, with Cloudflare's API (DNS records in records) and the
// public hosts served by one fake; a host answers its check as this Iridium would, Outside saying
// how it sees it.
type flowRig struct {
	*rig
	f       *Flow
	mu      sync.Mutex
	records map[string]string // host → content
	deleted []string
	outside bool
	// fwd is what is before Iridium for a check whose Host is not the public one: "" a proxy that
	// marks it (X-Forwarded-For: seen from outside), "cloudflare" (refused: no such site), "pass"
	// (a pass-through forwarder: it looks like this machine's own).
	fwd     string
	hosts   []string // the Hosts the checks came with
	origins []string
	tunnels int
}

func newFlowRig(t *testing.T) *flowRig {
	r := &flowRig{rig: newRig(t), records: map[string]string{}, outside: true}
	f := &Flow{O: r.o}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		host := req.Header.Get("X-Test-Host")
		r.mu.Lock()
		defer r.mu.Unlock()
		switch {
		case host == "api.cloudflare.com" && req.URL.Path == "/client/v4/zones/z1":
			fmt.Fprint(w, `{"success":true,"result":{"id":"z1","name":"example.com"}}`)
		case host == "api.cloudflare.com" && req.URL.Path == "/client/v4/zones/z1/dns_records" && req.Method == "GET":
			name := req.URL.Query().Get("name")
			res := []map[string]string{}
			if c, ok := r.records[name]; ok {
				res = append(res, map[string]string{"id": "rec-" + name, "content": c})
			}
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": res})
		case host == "api.cloudflare.com" && strings.HasPrefix(req.URL.Path, "/client/v4/zones/z1/dns_records/rec-") && req.Method == "DELETE":
			name := strings.TrimPrefix(req.URL.Path, "/client/v4/zones/z1/dns_records/rec-")
			delete(r.records, name)
			r.deleted = append(r.deleted, name)
			fmt.Fprint(w, `{"success":true}`)
		case req.URL.Path == "/_ir/health":
			p := req.URL.Query().Get("probe")
			if !f.Probing(p) || !strings.HasSuffix(host, ".example.com") {
				fmt.Fprint(w, `{"ok":true}`)
				return
			}
			r.hosts = append(r.hosts, req.Host)
			outside := r.outside
			if !strings.HasSuffix(req.Host, ".example.com") {
				switch r.fwd {
				case "cloudflare":
					http.Error(w, "error code: 1003", http.StatusForbidden)
					return
				case "pass":
					outside = false
				}
			}
			json.NewEncoder(w).Encode(health{OK: true, Probe: p, Outside: outside})
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	f.O.HTTP = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		req.Header.Set("X-Test-Host", req.URL.Hostname())
		if req.Host == "" {
			req.Host = req.URL.Host
		}
		req.URL.Scheme, req.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(req)
	})}
	f.O.CFAPI = "https://api.cloudflare.com/client/v4"
	f.SetOrigin = func(_ context.Context, o string) error {
		r.mu.Lock()
		r.origins = append(r.origins, o)
		r.mu.Unlock()
		return nil
	}
	f.Tunnel = func(context.Context) error {
		r.mu.Lock()
		r.tunnels++
		r.mu.Unlock()
		return nil
	}
	r.f = f
	f.Load("")
	return r
}

// until waits for the flow to come to a state cond likes.
func (r *flowRig) until(what string, cond func(api.PublicFlow) bool) api.PublicFlow {
	r.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if st := r.f.State(); cond(st) {
			return st
		}
	}
	r.t.Fatalf("never %s: %+v", what, r.f.State())
	return api.PublicFlow{}
}

func stepOf(st api.PublicFlow, key string) api.PublicStep {
	for _, s := range st.Steps {
		if s.Key == key {
			return s
		}
	}
	return api.PublicStep{}
}

func idle(st api.PublicFlow) bool { return !st.Running }

func TestFlowCloudflare(t *testing.T) {
	r := newFlowRig(t)
	// ir.example.com is someone else's.
	r.records["ir.example.com"] = "203.0.113.9"
	if err := r.f.Start(api.StartPublic{Method: "cloudflare"}); err != nil {
		t.Fatal(err)
	}
	st := r.until("asks the subdomain", func(st api.PublicFlow) bool { return st.Ask != "" })
	if st.Ask != "ir" || st.Domain != "example.com" || stepOf(st, "cloudflared").Note != "2026.10.0" || stepOf(st, "login").Note != "example.com" {
		t.Fatalf("asked: %+v", st)
	}
	r.f.Answer("ir")
	st = r.until("asks again", func(st api.PublicFlow) bool { return stepOf(st, "host").Note == "dns_taken" && st.Ask != "" })
	if len(r.origins) != 0 {
		t.Fatalf("origin set before the check: %v", r.origins)
	}
	r.f.Answer("ir2")
	st = r.until("done", func(st api.PublicFlow) bool { return st.Done && !st.Running })
	for _, s := range st.Steps {
		if s.State != "done" {
			t.Errorf("step %+v", s)
		}
	}
	if stepOf(st, "host").Note != "ir2.example.com" || fmt.Sprint(r.origins) != "[https://ir2.example.com]" || r.tunnels != 1 {
		t.Fatalf("after: %+v origins %v tunnels %d", st, r.origins, r.tunnels)
	}
	if r.records["ir.example.com"] != "203.0.113.9" {
		t.Fatal("someone else's record was touched")
	}
	if r.f.Method() != "cloudflare" {
		t.Fatalf("method %q", r.f.Method())
	}
	// A new daemon finds it done.
	again := &Flow{O: r.o}
	again.Load("https://ir2.example.com")
	if again.Method() != "cloudflare" || !again.State().Done {
		t.Fatalf("loaded: %+v", again.State())
	}
	// The address taken out of the config by hand: forgotten.
	gone := &Flow{O: r.o}
	gone.Load("")
	if gone.Method() != "" || gone.State().Done {
		t.Fatalf("loaded with no origin: %+v", gone.State())
	}
	writeJSON(r.f.file(), flowFile{Method: "cloudflare", Host: "ir2.example.com", Done: true})

	// Off: the origin, the tunnel, its DNS record.
	r.records["ir2.example.com"] = "00000001-0000-4000-8000-000000000000.cfargotunnel.com"
	if err := r.f.Off(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.origins[len(r.origins)-1] != "" || fmt.Sprint(r.deleted) != "[ir2.example.com]" || !strings.Contains(r.calls(), "delete -f 00000001-") {
		t.Fatalf("off: origins %v deleted %v\n%s", r.origins, r.deleted, r.calls())
	}
	for _, f := range []string{"public.json", "flow.json", "config.yml", "tunnel.json"} {
		if _, err := os.Stat(filepath.Join(r.o.Dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s stayed", f)
		}
	}
	if r.f.Method() != "" || len(r.f.State().Steps) != 0 {
		t.Fatalf("after off: %+v", r.f.State())
	}
}

func TestFlowURL(t *testing.T) {
	r := newFlowRig(t)
	if err := r.f.Start(api.StartPublic{Method: "url", URL: "http://ir.example.com"}); err != nil {
		t.Fatal(err)
	}
	st := r.until("stops", idle)
	if stepOf(st, "check").Note != "not_https" || st.Local != "http://127.0.0.1:7810" {
		t.Fatalf("http: %+v", st)
	}
	// A tunnel that makes requests look as this machine's own: refused, nothing set.
	r.outside = false
	r.f.Start(api.StartPublic{Method: "url", URL: "ir.example.com"})
	st = r.until("stops", idle)
	if stepOf(st, "check").State != "fail" || stepOf(st, "check").Note != "not_outside" || len(r.origins) != 0 {
		t.Fatalf("not outside: %+v %v", st, r.origins)
	}
	// Seen as from outside: set.
	r.outside = true
	r.f.Retry()
	st = r.until("done", func(st api.PublicFlow) bool { return st.Done && !st.Running })
	if fmt.Sprint(r.origins) != "[https://ir.example.com]" || r.f.Method() != "url" || r.tunnels != 0 {
		t.Fatalf("url: %+v %v", st, r.origins)
	}
}

// A pass-through forwarder (otae-c, 2026-12-01): the honest check passes, the same with this
// machine's own Host (loopback, its listen address) comes as this machine's window: refused,
// nothing set. Cloudflare (no such site for that Host) and a proxy that marks where the request
// came from pass.
func TestFlowForwarder(t *testing.T) {
	for _, c := range []struct {
		fwd  string
		note string
	}{{"pass", "forwarded_unmarked"}, {"cloudflare", ""}, {"", ""}} {
		r := newFlowRig(t)
		r.fwd = c.fwd
		r.f.O.Listen = "192.168.1.5:7810"
		r.f.Start(api.StartPublic{Method: "url", URL: "https://ir.example.com"})
		st := r.until("stops", idle)
		r.mu.Lock()
		hosts, origins := fmt.Sprint(r.hosts), fmt.Sprint(r.origins)
		r.mu.Unlock()
		if c.note != "" {
			if stepOf(st, "check").State != "fail" || stepOf(st, "check").Note != c.note || origins != "[]" {
				t.Errorf("%q: %+v %v", c.fwd, st, origins)
			}
			continue
		}
		if !st.Done || origins != "[https://ir.example.com]" || hosts != "[ir.example.com 127.0.0.1:7810 192.168.1.5:7810]" {
			t.Errorf("%q: %+v origins %v hosts %v", c.fwd, st, origins, hosts)
		}
	}
}

func TestFlowNotThisIridium(t *testing.T) {
	r := newFlowRig(t)
	r.f.O.HealthWait = 100 * time.Millisecond
	// Something else answers there: its health has no probe.
	r.f.Start(api.StartPublic{Method: "url", URL: "https://other.example.org"})
	st := r.until("stops", idle)
	if stepOf(st, "check").Note != "not_this" || len(r.origins) != 0 {
		t.Fatalf("%+v", st)
	}
}

// A tunnel of the name made elsewhere is taken up with fresh credentials; a record Cloudflare's API
// did not show but cloudflared finds asks for another name.
func TestFlowExistingTunnelAndRecord(t *testing.T) {
	r := newFlowRig(t)
	os.WriteFile(filepath.Join(r.state, "tunnels.json"), []byte(`{"iridium-kumo2-local":"aaaaaaaa-0000-4000-8000-000000000000"}`), 0o600)
	t.Setenv("FAKE_CF_DNS_EXISTS", "1")
	r.f.Start(api.StartPublic{Method: "cloudflare", Host: "ir.example.com"})
	st := r.until("asks again", func(st api.PublicFlow) bool { return st.Ask != "" })
	if stepOf(st, "host").Note != "dns_taken" || len(r.origins) != 0 {
		t.Fatalf("taken: %+v", st)
	}
	if !strings.Contains(r.calls(), "token --cred-file") || !strings.Contains(r.calls(), "list -o json --name iridium-kumo2-local") {
		t.Errorf("the tunnel there was not taken up:\n%s", r.calls())
	}
	if strings.Contains(r.calls(), "--overwrite-dns") {
		t.Error("a record was overwritten")
	}
	r.f.Stop()
	r.until("stops", idle)
}

// Without a domain on Cloudflare the login gives no cert: it stops there.
func TestFlowNoZone(t *testing.T) {
	r := newFlowRig(t)
	failing := filepath.Join(t.TempDir(), "bin")
	os.MkdirAll(failing, 0o755)
	os.WriteFile(filepath.Join(failing, "cloudflared"), []byte("#!/bin/sh\ncase \"$*\" in *--version*) echo cloudflared version 1;; *) echo 'no zones' >&2; exit 1;; esac\n"), 0o755)
	r.f.O.BinDir = failing
	r.f.Start(api.StartPublic{Method: "cloudflare"})
	st := r.until("stops", idle)
	if s := stepOf(st, "login"); s.State != "fail" || s.Note != "unauthorized" || len(r.origins) != 0 {
		t.Fatalf("no zone: %+v", st)
	}
}
