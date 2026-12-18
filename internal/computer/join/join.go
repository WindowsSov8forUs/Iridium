// Package join is this machine as a computer of another Iridium (docs/exec.md): it comes in by
// a join code (the line a person's own page gives, or the desktop app logged in there), or, when
// an agent here asked for it, by a pairing a person there allows; then it keeps the TOKEN and
// runs the executor (internal/remote/executor), connecting again whenever the connection ends.
// The runtime runs it (internal/desktop); ir pair pairs an app that is no computer.
package join

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kumoSleeping/iridium/internal/gate"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/version"
)

// Options are one join.
type Options struct {
	URL   string // the Iridium: https://host[:port]
	Name  string
	Roots []string
	// Shell: command lines run here, a person's on that Iridium's page and agents' (ir sh); else
	// none (docs/exec.md). The command line's default (kumo,
	// 2026-11-18): off with --no-shell.
	Shell bool
	// Code: a join code of that Iridium (its page's line, or the desktop app's login there): it
	// pairs with it and is the code's maker's computer, nobody asked. Used once: CodeDone is told
	// when the Iridium answered it, taken or not. Card: with no code it pairs by a card a person
	// there allows (an agent here asked for the join). Neither, and no TOKEN: ErrNoCode.
	// CardDone is told when the card was allowed (Card is off from then).
	Code     string
	CodeDone func()
	Card     bool
	CardDone func()
	// Base is where joins keep their state (BaseDir): tokens/<key>, the TOKENs; <key>/, the
	// executor's own directory.
	Base string
	HTTP *http.Client // nil: a client with timeouts
	Out  io.Writer    // what a person reads
	Logf func(string, ...any)
	// Bot: pair as an app that is not a computer (ir pair): its name, Type and Program only.
	Bot     bool
	Type    string
	Program string
	Login   string // the login it speaks as, approved with it (ir pair); "": none
	Where   string // the Iridium as a person reads it; "": URL
	// Prog is the program that runs it: the zero value is ir computer join.
	Prog Program
	// Ask asks the person here about a grant from the Iridium's page; nil: its terminal (ask).
	Ask func(context.Context, string) bool
	// AskEach, Widened: the executor's (executor.Options): a request asked item by item, and
	// what it allows after one widened it.
	AskEach func(ctx context.Context, by string, items []executor.Item) []bool
	Widened func(shell bool, roots []string)
	// Named is told the name the Iridium has this computer by, each time it connects (renamed
	// there, it is that one).
	Named func(string)
	// Live is told each executor as it is made (one each time it pairs again): the desktop app
	// sets what its owner allows on it, at once (executor.Set).
	Live func(*executor.Executor)
	// Proxy: it follows its Iridium's release through that Iridium (<origin>/install/…), not from
	// GitHub: a computer that cannot reach GitHub (ir computer join --proxy).
	Proxy bool
}

// Program is a program that joins: iridium (its executor, its desktop app, ir computer join), or
// ir-computer (cmd/ir-computer, kept for the lines given out before).
type Program struct {
	Name string // what it says of itself in an error: ir
	Self string // what it says it is in its pairing and hello, before the version: iridium
	// Update: connected to an Iridium of another release, it fetches that one's of itself and asks
	// to restart (update.go): an executor alone; not where an Iridium runs in the same program,
	// which updates with its own release.
	Update bool
}

// IRJoin is the runtime's own join (no window).
var IRJoin = Program{Name: "ir", Self: "iridium"}

func (o *Options) prog() Program {
	if o.Prog.Name == "" {
		return IRJoin
	}
	return o.Prog
}

// Address is the Iridium's base URL from what a person typed: a URL, or a host (https, http for
// a loopback one).
func Address(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		host := s
		if h, _, err := net.SplitHostPort(s); err == nil {
			host = h
		}
		if i := strings.IndexByte(host, '/'); i >= 0 {
			host = host[:i]
		}
		scheme := "https://"
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			scheme = "http://"
		}
		s = scheme + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return "", fmt.Errorf("not an address: %q", s)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// BaseDir is where joins keep their state on this system.
func BaseDir() (string, error) {
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "iridium", "join"), nil
		}
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "iridium-join"), nil
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "iridium-join"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "iridium-join"), nil
}

var unsafeKey = regexp.MustCompile(`[^a-z0-9.-]+`)

// key names the Iridium in file and unit names: its host and port.
func (o *Options) key() string { return Key(o.URL) }

// Key names the Iridium at address in file and unit names: its host and port. Its state is
// BaseDir/Key.
func Key(address string) string {
	u, _ := url.Parse(address)
	return strings.Trim(unsafeKey.ReplaceAllString(strings.ToLower(u.Host), "-"), "-.")
}

func (o *Options) tokenDir() string  { return filepath.Join(o.Base, "tokens") }
func (o *Options) tokenFile() string { return filepath.Join(o.tokenDir(), o.key()) }
func (o *Options) stateDir() string  { return filepath.Join(o.Base, o.key()) }

func (o *Options) say(format string, a ...any) {
	if o.Out != nil {
		fmt.Fprintf(o.Out, format+"\n", a...)
	}
}

func (o *Options) logf(format string, a ...any) {
	if o.Logf != nil {
		o.Logf(format, a...)
	}
}

func (o *Options) where() string { return cmp.Or(o.Where, o.URL) }

func (o *Options) client() *http.Client {
	if o.HTTP != nil {
		return o.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// MachineName is this machine's default name, a computer's and a node's alike (docs/node.md
// "名字"): its host name as a name may be (gate.MaxNameLen at most); machine where that is no
// name (none left, a reserved one, one letter).
func MachineName() string {
	h, _ := os.Hostname()
	h = strings.TrimSuffix(strings.TrimSuffix(h, ".local"), ".LOCAL")
	h = regexp.MustCompile(`[^\p{L}\p{N}_-]+`).ReplaceAllString(h, "-")
	if r := []rune(h); len(r) > gate.MaxNameLen {
		h = string(r[:gate.MaxNameLen])
	}
	n, err := gate.NormalizeName(h)
	if err != nil {
		return "machine"
	}
	return n
}

func (o *Options) program() string { return o.prog().Self + " " + version.Version }

// Run pairs if there is no TOKEN, then runs the executor till ctx ends. A TOKEN the Iridium turns
// down is forgotten and it pairs again.
func (o *Options) Run(ctx context.Context) error {
	if err := os.MkdirAll(o.stateDir(), 0o700); err != nil {
		return err
	}
	o.keepURL()
	// One left from when it ran at login may take a moment to end (removeOld).
	var unlock func()
	var err error
	for i := 0; ; i++ {
		if unlock, err = lock(filepath.Join(o.stateDir(), "lock")); err == nil || i == 20 {
			break
		}
		if !sleep(ctx, 500*time.Millisecond) {
			return ctx.Err()
		}
	}
	if err != nil {
		return fmt.Errorf("another %s is joined to %s here: %v", o.prog().Name, o.URL, err)
	}
	defer unlock()
	told, up := false, false
	for {
		tok, err := o.token(ctx)
		if err != nil {
			return err
		}
		rctx, rcancel := context.WithCancel(ctx)
		var restarting atomic.Bool
		var ex *executor.Executor
		ex, err = executor.New(executor.Options{
			URL: wsURL(o.URL), Token: tok, State: o.stateDir(), Roots: o.Roots, Deny: []string{o.tokenDir()},
			Shell: o.Shell, Program: o.program(), HTTPClient: o.HTTP, Logf: o.logf, IR: selfExe(),
			Connected: func(name string) {
				up = true
				if o.Named != nil {
					o.Named(name)
				}
				o.say("已连接 %s（%s）：关闭此窗口即断开", o.URL, name)
				if !told {
					told = true
					o.say("%s", o.grants(ex))
				}
			},
			// Said once as it drops (it dials again by itself, and says 已连接 when it is back):
			// nothing was said, and the app's menu went on saying 已连接 of one long gone (kumo,
			// 2026-12-04: connected here, offline at the server).
			Disconnected: func(err error) {
				if up {
					up = false
					o.say("已断开 %s：%v", o.URL, err)
				}
			},
			Denied: o.denied, Ask: o.ask(), AskEach: o.AskEach, Widened: o.Widened,
			Replied: func(r wire.HelloReply) {
				o.newer(rctx, ex, r, func() { restarting.Store(true); rcancel() })
			},
		})
		if err != nil {
			return err
		}
		if o.Live != nil {
			o.Live(ex)
		}
		err = ex.Run(rctx)
		ex.Close()
		rcancel()
		if restarting.Load() && ctx.Err() == nil {
			return ErrRestart
		}
		if !errors.Is(err, executor.ErrRefused) {
			return err
		}
		if err := os.Remove(o.tokenFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if o.Code == "" && !o.Card {
			// Taken away there: it is not this computer's to come back by itself.
			o.say("已移除：%s 不再接受这台电脑", o.URL)
			return ErrRemoved
		}
		o.say("%s 不再接受这台电脑，重新配对", o.URL)
	}
}

// ErrRemoved: the Iridium no longer takes this computer's TOKEN (removed on its page) and there
// is nothing to come back by. ErrNoCode: no TOKEN, and neither a join code nor a card to pair
// by. ErrBadCode: the join code was used, expired or never one.
// ErrNameTaken: the Iridium has an app by this name (409 name_taken): it asks again only by
// another. ErrBadName: not a name there (422 bad_name). ErrDenied: a person there declined.
var (
	ErrRemoved   = errors.New("已移除")
	ErrNoCode    = errors.New("未接入")
	ErrBadCode   = errors.New("接入码已失效")
	ErrNameTaken = errors.New("名字已被占用")
	ErrBadName   = errors.New("名字不能用")
	ErrDenied    = errors.New("配对被拒绝")
)

// HasToken reports whether a TOKEN for the Iridium at address is kept under base (BaseDir).
func HasToken(base, address string) bool {
	o := Options{URL: address, Base: base}
	b, err := os.ReadFile(o.tokenFile())
	return err == nil && len(bytes.TrimSpace(b)) > 0
}

func wsURL(base string) string {
	if rest, ok := strings.CutPrefix(base, "http"); ok {
		return "ws" + rest + "/v1/internal/exec"
	}
	return base + "/v1/internal/exec"
}

// token is the kept TOKEN, or a new one paired for and kept.
func (o *Options) token(ctx context.Context) (string, error) {
	if b, err := os.ReadFile(o.tokenFile()); err == nil && len(bytes.TrimSpace(b)) > 0 {
		return string(bytes.TrimSpace(b)), nil
	}
	tok, err := o.pair(ctx)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(o.tokenDir(), 0o700); err != nil {
		return "", err
	}
	tmp := o.tokenFile() + ".tmp"
	if err := os.WriteFile(tmp, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, o.tokenFile()); err != nil {
		return "", err
	}
	o.say("已配对 %s", o.URL)
	if o.Card {
		// Allowed by the card, once: its TOKEN refused later is this computer taken away there
		// (ErrRemoved), not something to ask for again.
		o.Card = false
		if o.CardDone != nil {
			o.CardDone()
		}
	}
	return tok, nil
}

// pairWait is how long it waits between asks after the Iridium could not be reached, and between
// looks at a pending request; pairFullWait, between asks while that Iridium has too many waiting.
var pairWait, pairPoll, pairFullWait = 30 * time.Second, 2 * time.Second, 5 * time.Second

// pair asks the Iridium to pair until a person allows it (the TOKEN) or declines it. While it
// takes no more requests (too many waiting) it asks again.
func (o *Options) pair(ctx context.Context) (string, error) {
	name := o.Name
	if name == "" {
		name = MachineName()
	}
	if !o.Bot && o.Code == "" && !o.Card {
		return "", ErrNoCode
	}
	who := api.PairRequest{Name: name, Type: api.TypeComputer, OS: runtime.GOOS, Arch: runtime.GOARCH, Program: o.program(), Shell: &o.Shell}
	const path = "/v1/internal/pair"
	if o.Bot {
		who = api.PairRequest{Name: name, Type: o.Type, Program: o.Program}
		if o.Login != "" {
			// What it asks is the login's name; its ID is Iridium's, given back as it is allowed
			// (an older Iridium takes this as the ID).
			who.Login = &api.PairLogin{ID: o.Login, Name: o.Login}
		}
	} else {
		// Its home, as its hello will say it.
		who.Home, _ = os.UserHomeDir()
	}
	full := false
	for {
		var p api.Pairing
		byCode := !o.Bot && o.Code != ""
		who.JoinCode = ""
		if byCode {
			who.JoinCode = o.Code
		}
		code, refusal, err := o.call(ctx, http.MethodPost, path, who, &p)
		if byCode && err == nil && (code == http.StatusOK || refusal.Code == "bad_code") {
			// Answered: the code is spent, or never was one.
			o.Code = ""
			if o.CodeDone != nil {
				o.CodeDone()
			}
			if code != http.StatusOK {
				return "", ErrBadCode
			}
		}
		if err == nil && code == http.StatusForbidden && refusal.Code == "too_many_pending" {
			if !full {
				o.say("%s 待批的配对太多：等待中", o.where())
				full = true
			}
			if !sleep(ctx, pairFullWait) {
				return "", ctx.Err()
			}
			continue
		}
		full = false
		// The name is this side's to change (kumo, 2026-12-06): not asked again by it.
		if err == nil && code == http.StatusConflict && refusal.Code == "name_taken" {
			return "", ErrNameTaken
		}
		if err == nil && code == http.StatusUnprocessableEntity && refusal.Code == "bad_name" {
			return "", fmt.Errorf("%w（%s）", ErrBadName, refusal.NameError)
		}
		if err == nil && code != http.StatusOK {
			err = fmt.Errorf("HTTP %d %s", code, refusal.Message)
		} else if err == nil && (p.Request == "" || p.Code == "" && !byCode) {
			err = errors.New("no code in the answer")
		}
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			o.say("无法配对 %s：%v，%d 秒后重试", o.where(), err, int(pairWait/time.Second))
			if !sleep(ctx, pairWait) {
				return "", ctx.Err()
			}
			continue
		}
		if !byCode {
			o.say("配对码 %s：在 %s 的网页上核对后允许", p.Code, o.where())
		}
	poll:
		for first := true; ; first = false {
			// By a code it is allowed already: asked after at once.
			if !(byCode && first) && !sleep(ctx, pairPoll) {
				return "", ctx.Err()
			}
			var st api.PairState
			code, _, err := o.call(ctx, http.MethodGet, path+"/"+url.PathEscape(p.Request), nil, &st)
			switch {
			case err != nil || (code != http.StatusOK && code != http.StatusUnprocessableEntity):
				continue // as pending
			case code == http.StatusUnprocessableEntity || st.Status == "expired":
				o.say("配对码已过期，重新申请")
				break poll
			case st.Status == "allowed" && st.Token != "":
				if st.Login != "" {
					o.Login = st.Login
				}
				return st.Token, nil
			case st.Status == "denied":
				return "", ErrDenied
			}
		}
	}
}

// call sends a JSON request to the Iridium: the status, the refusal if not 200, and the body read
// into out.
func (o *Options) call(ctx context.Context, method, path string, body, out any) (int, api.Error, error) {
	var refusal api.Error
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, refusal, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.URL+path, r)
	if err != nil {
		return 0, refusal, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := o.client().Do(req)
	if err != nil {
		return 0, refusal, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusOK && out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, refusal, err
		}
	}
	if resp.StatusCode != http.StatusOK {
		_ = json.Unmarshal(raw, &refusal)
	}
	return resp.StatusCode, refusal, nil
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// selfExe is this program, which is ir by that name: the ir its agents get (executor.Options.IR).
func selfExe() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

// homePath is p with a leading ~ as the home directory: a quoted "~/work" reaches ir join as it
// is, the shell expanding nothing inside quotes.
func homePath(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, p[1:])
}

// Rename renames this computer at the Iridium at address (PUT /v1/internal/exec/name, by its
// TOKEN kept under base): the name it has there now. Taken: ErrNameTaken; not a name: ErrBadName.
func Rename(ctx context.Context, base, address, name string) (string, error) {
	o := Options{URL: address, Base: base}
	b, err := os.ReadFile(o.tokenFile())
	tok := string(bytes.TrimSpace(b))
	if err != nil || tok == "" {
		return "", errors.New("not paired with " + address)
	}
	body, _ := json.Marshal(map[string]string{"name": name})
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, address+"/v1/internal/exec/name", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := o.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var out struct {
		Name string `json:"name"`
		api.Error
	}
	_ = json.Unmarshal(raw, &out)
	switch {
	case resp.StatusCode == http.StatusOK && out.Name != "":
		return out.Name, nil
	case resp.StatusCode == http.StatusConflict && out.Code == "name_taken":
		return "", ErrNameTaken
	case resp.StatusCode == http.StatusUnprocessableEntity && out.Code == "bad_name":
		return "", fmt.Errorf("%w（%s）", ErrBadName, out.NameError)
	case resp.StatusCode == http.StatusNotFound:
		return "", errors.New(address + " cannot rename a computer (an older Iridium): rename it on its page")
	}
	return "", fmt.Errorf("HTTP %d %s", resp.StatusCode, out.Message)
}
