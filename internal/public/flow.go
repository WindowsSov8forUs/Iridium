package public

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Flow turns the public address on in the daemon, step by step (docs/public.md "步骤"): the web
// page and ir public both drive it and show the same steps. It goes on when the page that began it
// is gone; it stops where a step fails or asks, and is taken up again from there (Start, Retry,
// Answer), the steps already done passing quickly (each finds its work there).
type Flow struct {
	O Options // cloudflared's work; its Ask, Daemon and Out are not used
	// SetOrigin sets public.origin, once the check passes.
	SetOrigin func(ctx context.Context, origin string) error
	// Tunnel makes the tunnel match public.json (Tunnel.Check).
	Tunnel func(ctx context.Context) error
	// Publish is given each new state (the hub's "public").
	Publish func(api.PublicFlow)
	Logf    func(string, ...any)

	mu     sync.Mutex
	st     api.PublicFlow
	saved  flowFile
	cancel context.CancelFunc
	cfPath string // executable already prepared by this flow
	answer chan string
	probes map[string]time.Time // tokens of the checks under way, till when
}

// flowFile is what Flow keeps in Dir/flow.json: what it was asked for, and whether it is done.
type flowFile struct {
	Method string `json:"method"`
	Host   string `json:"host,omitempty"`
	URL    string `json:"url,omitempty"`
	Done   bool   `json:"done,omitempty"`
}

var (
	cloudflareSteps = []string{"cloudflared", "login", "host", "tunnel", "check"}
	urlSteps        = []string{"check"}
	errAsked        = errors.New("asked")
)

func (f *Flow) file() string { return filepath.Join(f.O.Dir, "flow.json") }

// Load takes up what flow.json says, at the daemon's start: a flow cut short shows its steps
// waiting, to be taken up again. origin is public.origin now: one done whose address is no longer
// set (the config changed by hand) is forgotten.
func (f *Flow) Load(origin string) {
	f.O.defaults()
	f.mu.Lock()
	defer f.mu.Unlock()
	if readJSON(f.file(), &f.saved) != nil {
		return
	}
	if f.saved.Done && origin == "" {
		f.saved = flowFile{}
		os.Remove(f.file())
		return
	}
	f.st = api.PublicFlow{Method: f.saved.Method, Steps: stepsFor(f.saved.Method), Done: f.saved.Done, Local: f.local()}
	if f.saved.Done {
		for i := range f.st.Steps {
			f.st.Steps[i].State = "done"
		}
	}
}

func stepsFor(method string) []api.PublicStep {
	keys := urlSteps
	if method == "cloudflare" {
		keys = cloudflareSteps
	}
	out := make([]api.PublicStep, len(keys))
	for i, k := range keys {
		out[i] = api.PublicStep{Key: k, State: "wait"}
	}
	return out
}

func (f *Flow) local() string { return fmt.Sprintf("http://127.0.0.1:%d", f.O.Port) }

// State is where it is now.
func (f *Flow) State() api.PublicFlow {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.copyLocked()
}

// Method is how the public address on now is had; "" when none was made here.
func (f *Flow) Method() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saved.Done {
		return f.saved.Method
	}
	return ""
}

func (f *Flow) copyLocked() api.PublicFlow {
	st := f.st
	st.Local, st.URL = f.local(), f.saved.URL
	st.Steps = append([]api.PublicStep(nil), f.st.Steps...)
	if st.Steps == nil {
		st.Steps = []api.PublicStep{}
	}
	return st
}

// Probing says whether token is a check's under way (the web layer answers /_ir/health?probe=
// with it then, whatever the Host).
func (f *Flow) Probing(token string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.probes[token]
	return ok && time.Now().Before(t)
}

// Start begins turning it on by method, or goes on with what was begun; a run at work is left be.
func (f *Flow) Start(req api.StartPublic) error {
	f.O.defaults()
	switch req.Method {
	case "cloudflare":
	case "url":
		raw := strings.TrimSpace(req.URL)
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return errors.New("不是地址")
		}
		req.URL = "https://" + u.Host
		if u.Scheme != "https" && u.Scheme != "" {
			req.URL = u.Scheme + "://" + u.Host
		}
	default:
		return errors.New("方式只有 cloudflare 和 url")
	}
	f.mu.Lock()
	if f.st.Running {
		f.mu.Unlock()
		return nil
	}
	if f.saved.Method != req.Method || req.Host != "" || req.URL != "" || f.saved.Done {
		f.saved = flowFile{Method: req.Method, Host: strings.ToLower(strings.TrimSpace(req.Host)), URL: req.URL}
		f.st = api.PublicFlow{Method: req.Method, Steps: stepsFor(req.Method), Local: f.local()}
		_ = writeJSON(f.file(), f.saved)
	}
	f.mu.Unlock()
	f.run()
	return nil
}

// Retry goes on from where it stopped.
func (f *Flow) Retry() error {
	f.mu.Lock()
	m, running := f.saved.Method, f.st.Running
	f.mu.Unlock()
	if running {
		return nil
	}
	if m == "" {
		return errors.New("还没开始")
	}
	f.run()
	return nil
}

// Answer gives the subdomain asked for.
func (f *Flow) Answer(host string) error {
	f.mu.Lock()
	ch := f.answer
	f.mu.Unlock()
	if ch == nil {
		return errors.New("没有在问子域名")
	}
	select {
	case ch <- host:
		return nil
	default:
		return errors.New("没有在问子域名")
	}
}

// Stop ends a run at work (its step left as it was, to be taken up again).
func (f *Flow) Stop() {
	f.mu.Lock()
	if f.cancel != nil {
		f.cancel()
	}
	f.mu.Unlock()
}

// set changes the state and publishes it.
func (f *Flow) set(change func(st *api.PublicFlow)) {
	f.mu.Lock()
	change(&f.st)
	st := f.copyLocked()
	f.mu.Unlock()
	if f.Publish != nil {
		f.Publish(st)
	}
}

func (f *Flow) step(key, state, note string) {
	f.set(func(st *api.PublicFlow) {
		for i := range st.Steps {
			if st.Steps[i].Key == key {
				st.Steps[i].State, st.Steps[i].Note = state, note
			}
		}
	})
}

func (f *Flow) logf(format string, a ...any) {
	if f.Logf != nil {
		f.Logf(format, a...)
	}
}

// run resumes from the completed steps. A working tunnel only needs the external check.
func (f *Flow) run() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	f.mu.Lock()
	if f.st.Running {
		f.mu.Unlock()
		cancel()
		return
	}
	f.cancel = cancel
	saved := f.saved
	checkOnly := false
	for _, step := range f.st.Steps {
		if step.Key == "tunnel" && step.State == "done" && saved.Host != "" {
			checkOnly = true
		}
	}
	st := &f.st
	st.Running, st.Done, st.Link, st.Ask = true, false, "", ""
	for i := range st.Steps {
		if st.Steps[i].State != "done" {
			st.Steps[i].State, st.Steps[i].Note = "wait", ""
		}
	}
	started := f.copyLocked()
	f.mu.Unlock()
	if f.Publish != nil {
		f.Publish(started)
	}
	go func() {
		defer cancel()
		var err error
		if checkOnly {
			err = f.check(ctx, "https://"+saved.Host)
		} else if saved.Method == "cloudflare" {
			err = f.cloudflare(ctx, saved)
		} else {
			err = f.check(ctx, saved.URL)
		}
		if err != nil {
			f.logf("public: %v", err)
		}
		f.mu.Lock()
		f.cancel = nil
		f.mu.Unlock()
		f.set(func(st *api.PublicFlow) { st.Running, st.Link, st.Ask = false, "", "" })
	}()
}

// fail ends the run at key's step with note.
func (f *Flow) fail(key, note string, err error) error {
	f.step(key, "fail", note)
	if err == nil {
		err = errors.New(note)
	}
	return fmt.Errorf("%s: %w", key, err)
}

// cloudflare: cloudflared, the login, the host name, the tunnel, the check.
func (f *Flow) cloudflare(ctx context.Context, saved flowFile) error {
	o := &f.O
	o.Out = io.Discard
	o.Ask = func(_, def string) (string, error) { return def, nil }
	// Reuse completed prerequisites when retrying a later step.
	state := f.State()
	done := func(key string) bool {
		for _, step := range state.Steps {
			if step.Key == key {
				return step.State == "done"
			}
		}
		return false
	}
	cf := f.cfPath
	var err error
	if _, statErr := os.Stat(cf); !done("cloudflared") || statErr != nil {
		f.step("cloudflared", "run", "")
		cf, err = o.cloudflared(ctx)
		if err != nil {
			return f.fail("cloudflared", "download_failed", err)
		}
		v, _ := cloudflaredVersion(ctx, cf)
		f.cfPath = cf
		f.step("cloudflared", "done", versionWord(v))
	}
	if !done("login") {
		f.step("login", "run", "")
	}
	if _, err := os.Stat(o.cert()); err != nil {
		o.OnLink = func(link string) { f.set(func(st *api.PublicFlow) { st.Link = link }) }
		if err := os.MkdirAll(filepath.Join(o.Dir, ".cloudflared"), 0o700); err != nil {
			return f.fail("login", "error", err)
		}
		err := o.login(ctx, cf)
		f.set(func(st *api.PublicFlow) { st.Link = "" })
		if err != nil {
			return f.fail("login", "unauthorized", err)
		}
	}
	z, err := readCert(o.cert())
	if err != nil {
		return f.fail("login", "unauthorized", err)
	}
	domain := state.Domain
	if !done("login") || domain == "" {
		domain = o.zoneName(ctx, z)
		if domain == "" {
			return f.fail("login", "no_domain", nil)
		}
		f.step("login", "done", domain)
		f.set(func(st *api.PublicFlow) { st.Domain = domain })
	}
	// 3, 4. The host name, then the tunnel and its DNS record; a record that is someone else's
	// asks for another name.
	host := ""
	if h := saved.Host; h != "" && strings.HasSuffix(h, "."+domain) && validSub(strings.TrimSuffix(h, "."+domain)) {
		host = h
	}
	note := ""
	for {
		if host == "" {
			if host, err = f.ask(ctx, domain, note); err != nil {
				return err
			}
		}
		if !done("host") || host != saved.Host {
			f.mu.Lock()
			f.saved.Host = host
			_ = writeJSON(f.file(), f.saved)
			f.mu.Unlock()
			f.step("host", "done", host)
		}
		f.step("tunnel", "run", "")
		taken, err := f.tunnelTo(ctx, cf, z, host)
		if err != nil {
			return f.fail("tunnel", "error", err)
		}
		if !taken {
			break
		}
		f.step("tunnel", "wait", "")
		note, host = "dns_taken", ""
	}
	f.step("tunnel", "done", "running")
	// 5. From outside.
	return f.check(ctx, "https://"+host)
}

// ask waits for the subdomain (Answer); note says why it is asked again.
func (f *Flow) ask(ctx context.Context, domain, note string) (string, error) {
	ch := make(chan string, 1)
	f.mu.Lock()
	f.answer = ch
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.answer = nil
		f.mu.Unlock()
	}()
	state := "ask"
	if note != "" {
		state = "fail"
	}
	f.step("host", state, note)
	f.set(func(st *api.PublicFlow) { st.Ask = "ir" })
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case a := <-ch:
			a = strings.Trim(strings.ToLower(strings.TrimSpace(a)), ".")
			a = strings.TrimSuffix(strings.TrimSuffix(a, domain), ".")
			if a == "" {
				a = "ir"
			}
			if !validSub(a) {
				f.step("host", "fail", "bad_name")
				continue
			}
			f.set(func(st *api.PublicFlow) { st.Ask = "" })
			return a + "." + domain, nil
		}
	}
}

func validSub(s string) bool {
	ok := s != ""
	for _, l := range strings.Split(s, ".") {
		ok = ok && label.MatchString(l)
	}
	return ok
}

// tunnelTo makes the tunnel, points host at it, writes its config and public.json, and has the
// daemon run it. taken: host has a record that is not this tunnel's (left as it is).
func (f *Flow) tunnelTo(ctx context.Context, cf string, z zone, host string) (taken bool, err error) {
	o := &f.O
	name := TunnelName(o.Machine)
	id, err := o.tunnel(ctx, cf, name)
	if err != nil {
		return false, err
	}
	if rec, err := o.dnsRecord(ctx, z, host); err == nil && rec.ID != "" {
		if !strings.EqualFold(rec.Content, id+".cfargotunnel.com") {
			return true, nil
		}
	} else {
		out, err := o.quiet(ctx, cf, "tunnel", "--origincert", o.cert(), "route", "dns", id, host)
		if err != nil {
			low := strings.ToLower(out)
			if strings.Contains(low, "already exists") || strings.Contains(low, "code: 1003") {
				return true, nil
			}
			return false, fmt.Errorf("cloudflared tunnel route dns: %v: %s", err, clean(out))
		}
	}
	if err := o.writeConfig(ctx, cf, id, host); err != nil {
		return false, err
	}
	var was State
	_ = readJSON(o.stateFile(), &was)
	if err := writeJSON(o.stateFile(), State{Host: host, Tunnel: id, Name: name, Unit: was.Unit, Cloudflared: cf}); err != nil {
		return false, err
	}
	return false, f.Tunnel(ctx)
}

// health is what /_ir/health answers a check.
type health struct {
	OK      bool   `json:"ok"`
	Probe   string `json:"probe"`
	Outside bool   `json:"outside"`
}

// check asks origin's /_ir/health from outside till it answers as this Iridium, seeing the request
// as from outside; then sets public.origin. Nothing is changed before (docs/public.md "外网检查").
func (f *Flow) check(ctx context.Context, origin string) error {
	f.step("check", "run", "")
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return f.fail("check", "not_address", err)
	}
	if u.Scheme != "https" {
		return f.fail("check", "not_https", nil)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)
	f.mu.Lock()
	if f.probes == nil {
		f.probes = map[string]time.Time{}
	}
	f.probes[token] = time.Now().Add(f.O.HealthWait + time.Minute)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.probes, token)
		f.mu.Unlock()
	}()
	start := time.Now()
	deadline := start.Add(f.O.HealthWait)
	last := "timeout"
	for {
		f.step("check", "run", fmt.Sprintf("checking %d", int(time.Since(start).Seconds())))
		got, why := f.probe(ctx, origin, token)
		switch {
		case got.Probe == token && !got.Outside:
			return f.fail("check", "not_outside", nil)
		case got.Probe == token:
			// The same through it with the Host this machine's own window has, and no header of
			// a proxy's (otae-c, 2026-12-01): a forwarder that keeps what the sender writes and
			// adds nothing would make anyone outside look like this machine (its rate limits, its
			// logs, the window's address). One that refuses such a Host, or marks where the
			// request came from, passes.
			if f.forwardsUnmarked(ctx, origin, token) {
				return f.fail("check", "forwarded_unmarked", nil)
			}
			if err := f.SetOrigin(ctx, "https://"+u.Host); err != nil {
				return f.fail("check", "error", err)
			}
			f.step("check", "done", "")
			f.mu.Lock()
			f.saved.Done = true
			_ = writeJSON(f.file(), f.saved)
			f.mu.Unlock()
			f.set(func(st *api.PublicFlow) { st.Done = true })
			return nil
		}
		last = why
		if time.Now().After(deadline) {
			return f.fail("check", last, nil)
		}
		select {
		case <-ctx.Done():
			return f.fail("check", last, ctx.Err())
		case <-time.After(f.O.HealthEvery):
		}
	}
}

// forwardsUnmarked: through origin, a check written with this machine's own Host (loopback, the
// address it listens on) comes to Iridium looking like this machine's own window.
func (f *Flow) forwardsUnmarked(ctx context.Context, origin, token string) bool {
	hosts := []string{fmt.Sprintf("127.0.0.1:%d", f.O.Port)}
	if f.O.Listen != "" {
		hosts = append(hosts, f.O.Listen)
	}
	for _, h := range hosts {
		if got, _ := f.probeAs(ctx, origin, token, h); got.Probe == token && !got.Outside {
			return true
		}
	}
	return false
}

// probe asks once: what came back, or why nothing did.
func (f *Flow) probe(ctx context.Context, origin, token string) (health, string) {
	return f.probeAs(ctx, origin, token, "")
}

// probeAs is probe with host as the request's Host ("": origin's).
func (f *Flow) probeAs(ctx context.Context, origin, token, host string) (health, string) {
	var h health
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/_ir/health?probe="+token, nil)
	req.Host = host
	resp, err := f.O.HTTP.Do(req)
	if err != nil {
		return h, "timeout"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return h, fmt.Sprintf("unreachable %d", resp.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&h) != nil || h.Probe != token {
		return health{}, "not_this"
	}
	return h, ""
}

// Off takes the public address down: public.origin cleared; the Cloudflare tunnel stopped, deleted
// with its DNS record.
func (f *Flow) Off(ctx context.Context) error {
	f.Stop()
	o := &f.O
	o.defaults()
	o.Out = io.Discard
	var st State
	cf := readJSON(o.stateFile(), &st) == nil && st.Tunnel != ""
	if err := f.SetOrigin(ctx, ""); err != nil {
		return err
	}
	if cf {
		if err := os.Remove(o.stateFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := f.Tunnel(ctx); err != nil {
			return err
		}
		if st.Unit != "" {
			_ = o.RemoveService(ctx, st.Unit)
		}
		if z, err := readCert(o.cert()); err == nil {
			if rec, err := o.dnsRecord(ctx, z, st.Host); err == nil && rec.ID != "" && strings.EqualFold(rec.Content, st.Tunnel+".cfargotunnel.com") {
				if err := o.deleteDNS(ctx, z, rec.ID); err != nil {
					f.logf("public: delete the DNS record of %s: %v", st.Host, err)
				}
			}
		}
		if out, err := o.quiet(ctx, st.Cloudflared, "tunnel", "--origincert", o.cert(), "delete", "-f", st.Tunnel); err != nil {
			f.logf("public: delete the tunnel %s: %v: %s", st.Name, err, clean(out))
		}
		for _, p := range []string{o.creds(), o.config()} {
			os.Remove(p)
		}
	}
	os.Remove(f.file())
	f.mu.Lock()
	f.saved = flowFile{}
	f.st = api.PublicFlow{}
	f.mu.Unlock()
	f.set(func(*api.PublicFlow) {})
	return nil
}

// versionWord is cloudflared's version out of what --version says.
func versionWord(v string) string {
	for _, w := range strings.Fields(v) {
		if len(w) > 0 && w[0] >= '0' && w[0] <= '9' {
			return w
		}
	}
	return ""
}

// dnsRec is a DNS record as Cloudflare's API gives it.
type dnsRec struct {
	ID      string `json:"id"`
	Content string `json:"content"`
}

// dnsRecord is host's record in the login's zone; none: ID "".
func (o *Options) dnsRecord(ctx context.Context, z zone, host string) (dnsRec, error) {
	var body struct {
		Success bool     `json:"success"`
		Result  []dnsRec `json:"result"`
	}
	if err := o.cfAPI(ctx, z, http.MethodGet, "/zones/"+z.ZoneID+"/dns_records?name="+url.QueryEscape(host), &body); err != nil {
		return dnsRec{}, err
	}
	if !body.Success {
		return dnsRec{}, errors.New("cloudflare: no success")
	}
	if len(body.Result) == 0 {
		return dnsRec{}, nil
	}
	return body.Result[0], nil
}

func (o *Options) deleteDNS(ctx context.Context, z zone, id string) error {
	var body struct {
		Success bool `json:"success"`
	}
	if err := o.cfAPI(ctx, z, http.MethodDelete, "/zones/"+z.ZoneID+"/dns_records/"+id, &body); err != nil {
		return err
	}
	if !body.Success {
		return errors.New("cloudflare: no success")
	}
	return nil
}

// cfAPI calls Cloudflare's API with the login's token.
func (o *Options) cfAPI(ctx context.Context, z zone, method, path string, v any) error {
	if z.APIToken == "" {
		return errors.New("the login has no API token")
	}
	req, err := http.NewRequestWithContext(ctx, method, o.CFAPI+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+z.APIToken)
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("cloudflare: %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}
