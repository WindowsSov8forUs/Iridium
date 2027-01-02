package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	irjoin "github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/config"
)

// ir login at this computer's own Iridium (docs/web.md "命令行", docs/node.md "本机"; kumo,
// 2026-12-07: no owner). ir on the socket is the machine's own account: it runs the machine
// (start, stop, settings, reading) and speaks as no one. ir login, with no address or this
// Iridium's own, makes it a person here: a device's login of theirs (本机登录). When the daemon is
// gated and already has logins, a signed-in device approves it by number matching (/_ir/app), as
// ir login <address> does; in local-only mode or before any login exists, the socket logs in at
// once. Its token is kept in a file only this user reads, by the socket it is for, and sent with
// what ir asks on that socket (X-Iridium-Login); the person's devices list it and remove it.

// headerLocalLogin is ir's local login on the socket (server.HeaderLocalLogin).
const headerLocalLogin = "X-Iridium-Login"

// localLogin is a local login as kept.
type localLogin struct {
	Socket string `json:"socket"`
	Login  string `json:"login"`
	Name   string `json:"name"`
	Device string `json:"device"`
	Token  string `json:"token"`
}

// localLoginPath is where the local login for the socket at sock is kept.
func localLoginPath(sock string) (string, error) {
	base, err := irjoin.BaseDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(sock))
	return filepath.Join(base, "local", hex.EncodeToString(sum[:6])+".json"), nil
}

// keptLocal is the local login kept for the socket at sock, if any.
func keptLocal(sock string) (localLogin, bool) {
	p, err := localLoginPath(sock)
	if err != nil {
		return localLogin{}, false
	}
	var l localLogin
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &l) != nil || l.Token == "" || l.Socket != sock {
		return localLogin{}, false
	}
	return l, true
}

func (l localLogin) save() error {
	p, err := localLoginPath(l.Socket)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(l)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func dropLocal(sock string) {
	if p, err := localLoginPath(sock); err == nil {
		_ = os.Remove(p)
	}
}

// ownAddress: arg is this computer's own Iridium ("", local, its public address, or a loopback
// address at the port it listens on).
func ownAddress(arg string) bool {
	if arg == "" || strings.EqualFold(arg, localServer) {
		return true
	}
	path := os.Getenv("IRIDIUM_CONFIG")
	if path == "" {
		path = config.DefaultPath()
	}
	cfg, err := config.Load(path)
	if err != nil {
		cfg = config.Default()
	}
	u, err := irjoin.Address(arg)
	if err != nil {
		u = arg
	}
	if cfg.Public.Origin != "" && strings.EqualFold(strings.TrimRight(u, "/"), strings.TrimRight(cfg.Public.Origin, "/")) {
		return true
	}
	p, err := url.Parse(u)
	if err != nil || p.Hostname() == "" {
		return false
	}
	_, port, _ := net.SplitHostPort(cfg.Listen)
	ip := net.ParseIP(p.Hostname())
	loop := strings.EqualFold(p.Hostname(), "localhost") || ip != nil && ip.IsLoopback()
	return loop && port != "" && p.Port() == port
}

// localLoginCmd is ir login at this computer's own Iridium: approved on a signed-in device when
// gated with existing logins, else the sole non-guest login (or a new first login).
func localLoginCmd(stdout, stderr io.Writer) int {
	e := newEnv(stdout, stderr)
	e.person = true
	old, had := keptLocal(e.sock)

	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	sec := base64.RawURLEncoding.EncodeToString(secret)
	sum := sha256.Sum256([]byte(sec))
	verifier := base64.RawURLEncoding.EncodeToString(sum[:])

	var got api.LocalLoginReply
	if err := e.do("POST", "/v1/internal/local/login", api.LocalLogin{Verifier: verifier}, &got); err != nil {
		return failed(stderr, "login", err)
	}
	if got.Pending {
		fmt.Fprintf(stdout, "在已登录的设备上打开 %s\n输入代码 %s\n", got.URL, got.Code)
		ctx, cancel := context.WithTimeout(context.Background(), 11*time.Minute)
		defer cancel()
		id := got.ID
		for got.Pending {
			select {
			case <-ctx.Done():
				return failed(stderr, "login", errors.New("已过期"))
			case <-time.After(loginPoll):
			}
			got = api.LocalLoginReply{}
			if err := e.do("POST", "/v1/internal/local/login", api.LocalLogin{ID: id, Secret: sec}, &got); err != nil {
				var ae *apiError
				if errors.As(err, &ae) {
					switch ae.status {
					case http.StatusNotFound:
						return failed(stderr, "login", errors.New("已过期"))
					case http.StatusForbidden:
						return failed(stderr, "login", errors.New("已拒绝"))
					}
				}
				got.Pending = true
			}
		}
	}
	if had && old.Device != got.Device { // the login kept before goes, as its token is sent still
		_ = e.do("DELETE", "/v1/internal/local/login", nil, nil)
	}
	l := localLogin{Socket: e.sock, Login: got.Login, Name: got.Name, Device: got.Device, Token: got.Token}
	if err := l.save(); err != nil {
		return failed(stderr, "login", err)
	}
	fmt.Fprintf(stdout, "已登录 本机：%s\n", l.Name)
	return 0
}

// localLogoutCmd is ir logout at this computer's own Iridium: its device's login there removed,
// its file gone.
func localLogoutCmd(stdout, stderr io.Writer) int {
	e := newEnv(stdout, stderr)
	e.person = true
	l, ok := keptLocal(e.sock)
	if !ok {
		fmt.Fprint(stderr, "ir logout: 本机未登录\n")
		return 1
	}
	if err := e.do("DELETE", "/v1/internal/local/login", nil, nil); err != nil {
		fmt.Fprintf(stderr, "ir logout: %v\n", err)
	}
	dropLocal(e.sock)
	fmt.Fprintf(stdout, "已退出 本机：%s\n", l.Name)
	return 0
}
