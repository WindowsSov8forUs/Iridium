// Package public is `ir public`: put Iridium on the internet through a Cloudflare Tunnel of its
// own (plan "Cloudflare 一键上公网"), and `ir public off` to take it down again.
//
// Everything of Iridium's lives in its state directory (Dir): the login (cert.pem, under
// Dir/.cloudflared, since cloudflared writes it to $HOME/.cloudflared), the tunnel's credentials,
// its config and what was set up (public.json). The tunnel runs as a user systemd unit of its own
// (a LaunchAgent on macOS).
// The machine's own cloudflared service, /etc/cloudflared and ~/.cloudflared are never touched.
package public

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/launchd"
)

type Options struct {
	Dir     string // Iridium's own cloudflared files; created 0700
	BinDir  string // where cloudflared goes if there is none: ~/.local/bin
	Path    string // where else to look for cloudflared; "" is $PATH
	UnitDir string // user systemd units: ~/.config/systemd/user
	Unit    string // the tunnel's unit; "" is iridium-cloudflared
	Port    int    // the daemon's port on 127.0.0.1
	// Listen is the address the daemon listens on when it is one of this machine's own, not
	// loopback ("192.168.1.5:7810"); "" for loopback or every address.
	Listen  string
	Machine string // names the tunnel iridium-<machine>; "" is the host name
	Home    string // the user's home, where a cloudflared too old for $HOME might write cert.pem

	HTTP   *http.Client // downloads, the Cloudflare API, the health check
	GitHub string       // "" is https://api.github.com
	CFAPI  string       // "" is https://api.cloudflare.com/client/v4

	// Systemctl runs systemctl --user with args.
	Systemctl func(ctx context.Context, args ...string) error
	// Launchd runs the tunnel as a LaunchAgent (macOS) instead: its plist in UnitDir
	// (~/Library/LaunchAgents), loaded into Domain with Launchctl, its output in Log.
	Launchd   bool
	Launchctl launchd.Launchctl
	Domain    string
	Log       string
	// Ask asks a question; def is the answer to an empty line. nil: every question takes its
	// default (the daemon's Flow: no question is a person's there).
	Ask func(question, def string) (string, error)
	// OnLink is given the Cloudflare login link as cloudflared says it (cloudflared tries to open a
	// browser itself; the page shows the link in case it could not).
	OnLink func(url string)
	Out    io.Writer

	HealthWait  time.Duration // "" is 3 minutes
	HealthEvery time.Duration // "" is 3 seconds
}

func (o *Options) defaults() {
	if o.Unit == "" {
		o.Unit = "iridium-cloudflared"
	}
	if o.Machine == "" {
		o.Machine, _ = os.Hostname()
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 5 * time.Minute}
	}
	if o.GitHub == "" {
		o.GitHub = "https://api.github.com"
	}
	if o.CFAPI == "" {
		o.CFAPI = "https://api.cloudflare.com/client/v4"
	}
	if o.HealthWait == 0 {
		o.HealthWait = 3 * time.Minute
	}
	if o.HealthEvery == 0 {
		o.HealthEvery = 3 * time.Second
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Ask == nil {
		o.Ask = func(_, def string) (string, error) { return def, nil }
	}
}

// State is what On set up, in Dir/public.json, for Off.
type State struct {
	Host        string `json:"host"`
	Tunnel      string `json:"tunnel"` // its UUID
	Name        string `json:"name"`
	Unit        string `json:"unit"`
	Cloudflared string `json:"cloudflared"`
}

func (o *Options) cert() string      { return filepath.Join(o.Dir, ".cloudflared", "cert.pem") }
func (o *Options) creds() string     { return filepath.Join(o.Dir, "tunnel.json") }
func (o *Options) config() string    { return filepath.Join(o.Dir, "config.yml") }
func (o *Options) stateFile() string { return filepath.Join(o.Dir, "public.json") }
func (o *Options) unitFile() string {
	if o.Launchd {
		return launchd.File(o.UnitDir, o.Unit)
	}
	return filepath.Join(o.UnitDir, o.Unit+".service")
}

func (o *Options) say(format string, a ...any) { fmt.Fprintf(o.Out, format+"\n", a...) }

func (o *Options) yes(question string, def bool) (bool, error) {
	d := "n"
	hint := "[y/N]"
	if def {
		d, hint = "y", "[Y/n]"
	}
	a, err := o.Ask(question+" "+hint, d)
	if err != nil {
		return false, err
	}
	a = strings.ToLower(strings.TrimSpace(a))
	if a == "" {
		a = d
	}
	return a == "y" || a == "yes" || a == "是", nil
}

// run runs cloudflared, its output both shown and given back.
func (o *Options) run(ctx context.Context, env []string, cf string, args ...string) (string, error) {
	return o.runWatch(ctx, env, io.Discard, cf, args...)
}

// runWatch is run with its output also going to watch.
func (o *Options) runWatch(ctx context.Context, env []string, watch io.Writer, cf string, args ...string) (string, error) {
	var out strings.Builder
	cmd := exec.CommandContext(ctx, cf, args...)
	cmd.Stdout = io.MultiWriter(o.Out, &out, watch)
	cmd.Stderr = io.MultiWriter(o.Out, &out, watch)
	cmd.Env = append(os.Environ(), env...)
	err := cmd.Run()
	return out.String(), err
}

var linkRE = regexp.MustCompile(`https://[^\s"'<>]+`)

// linkWatcher calls f with each Cloudflare link written to it (the login link), once each;
// f nil: a writer that drops everything.
func linkWatcher(f func(string)) io.Writer {
	if f == nil {
		return io.Discard
	}
	seen := map[string]bool{}
	var line []byte
	return writerFunc(func(p []byte) (int, error) {
		line = append(line, p...)
		for {
			i := bytes.IndexByte(line, '\n')
			if i < 0 {
				break
			}
			for _, u := range linkRE.FindAllString(string(line[:i]), -1) {
				if !strings.Contains(u, "cloudflare") {
					continue
				}
				if !seen[u] {
					seen[u] = true
					f(u)
				}
			}
			line = line[i+1:]
		}
		return len(p), nil
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// quiet runs cloudflared and gives its output without showing it.
func (o *Options) quiet(ctx context.Context, cf string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, cf, args...).CombinedOutput()
	return string(out), err
}

var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// TunnelName is iridium-<machine>, in the letters a tunnel name takes.
func TunnelName(machine string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(machine) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	m := strings.Trim(b.String(), "-")
	if m == "" {
		m = "host"
	}
	return "iridium-" + m
}

func (o *Options) login(ctx context.Context, cf string) error {
	if _, err := os.Stat(o.cert()); err == nil {
		again, err := o.yes("已经登录过 Cloudflare。重新登录（换域名）？", false)
		if err != nil {
			return err
		}
		if !again {
			return nil
		}
		if err := os.Rename(o.cert(), o.cert()+".old"); err != nil {
			return err
		}
	}
	// A cloudflared that ignored $HOME would write the user's ~/.cloudflared/cert.pem: take it
	// from there only if this login made it.
	var homeCert string
	if o.Home != "" {
		homeCert = filepath.Join(o.Home, ".cloudflared", "cert.pem")
		if _, err := os.Stat(homeCert); err == nil {
			homeCert = ""
		}
	}
	o.say("cloudflared 会给出一个登录链接：在浏览器里打开，登录 Cloudflare，选一个域名（站点）。")
	_, err := o.runWatch(ctx, []string{"HOME=" + o.Dir}, linkWatcher(o.OnLink), cf, "tunnel", "login")
	if _, serr := os.Stat(o.cert()); serr != nil && homeCert != "" {
		if _, herr := os.Stat(homeCert); herr == nil {
			if rerr := os.Rename(homeCert, o.cert()); rerr == nil {
				serr = nil
			}
		}
	}
	if _, serr := os.Stat(o.cert()); serr != nil {
		if err == nil {
			err = errors.New("cloudflared 没有写出 cert.pem")
		}
		return fmt.Errorf("登录没成功：%w。要一个托管在 Cloudflare 上的域名；没有就先在 Cloudflare 添加站点，再跑 ir public", err)
	}
	return nil
}

// zone is what cert.pem says.
type zone struct {
	ZoneID    string `json:"zoneID"`
	AccountID string `json:"accountID"`
	APIToken  string `json:"apiToken"`
}

// readCert reads the token cloudflared's login wrote (the PEM block ARGO TUNNEL TOKEN).
func readCert(path string) (zone, error) {
	var z zone
	data, err := os.ReadFile(path)
	if err != nil {
		return z, err
	}
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			break
		}
		if strings.Contains(b.Type, "TOKEN") {
			if err := json.Unmarshal(b.Bytes, &z); err != nil {
				return z, fmt.Errorf("%s: %w", path, err)
			}
			if z.ZoneID == "" {
				return z, fmt.Errorf("%s: no zone", path)
			}
			return z, nil
		}
	}
	return z, fmt.Errorf("%s: not a cloudflared login", path)
}

// zoneName asks Cloudflare the name of the login's zone; "" when it will not say.
func (o *Options) zoneName(ctx context.Context, z zone) string {
	if z.APIToken == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.CFAPI+"/zones/"+z.ZoneID, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+z.APIToken)
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var body struct {
		Success bool `json:"success"`
		Result  struct {
			Name string `json:"name"`
		} `json:"result"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) != nil || !body.Success {
		return ""
	}
	return strings.ToLower(body.Result.Name)
}

// tunnel is the tunnel's UUID: the one made before (its credentials here), else a new one, else
// the account's of that name with its credentials fetched again.
func (o *Options) tunnel(ctx context.Context, cf, name string) (string, error) {
	var st State
	if readJSON(o.stateFile(), &st) == nil && st.Tunnel != "" && st.Name == name {
		if _, err := os.Stat(o.creds()); err == nil {
			o.say("隧道 %s 已经有了（%s）。", name, st.Tunnel)
			return st.Tunnel, nil
		}
	}
	base := []string{"tunnel", "--origincert", o.cert()}
	out, err := o.quiet(ctx, cf, append(base, "create", "--credentials-file", o.creds(), "-o", "json", name)...)
	if err == nil {
		var t struct {
			ID string `json:"id"`
		}
		if decodeFirst(out, &t) == nil && t.ID != "" {
			o.say("建好隧道 %s（%s）。", name, t.ID)
			return t.ID, nil
		}
		return "", fmt.Errorf("cloudflared tunnel create: no tunnel id in its output: %s", clean(out))
	}
	if !strings.Contains(strings.ToLower(out), "already exists") {
		return "", fmt.Errorf("cloudflared tunnel create %s: %v: %s", name, err, clean(out))
	}
	out, err = o.quiet(ctx, cf, append(base, "list", "-o", "json", "--name", name)...)
	var list []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err != nil || decodeFirst(out, &list) != nil || len(list) == 0 {
		return "", fmt.Errorf("隧道 %s 已经有了，但列不出来：%v %s", name, err, clean(out))
	}
	id := list[0].ID
	if out, err := o.quiet(ctx, cf, append(base, "token", "--cred-file", o.creds(), id)...); err != nil {
		return "", fmt.Errorf("取隧道 %s 的凭证：%v: %s", name, err, clean(out))
	}
	o.say("隧道 %s 已经有了（%s），重新取了凭证。", name, id)
	return id, nil
}

// decodeFirst decodes the first JSON value in out: cloudflared may log lines before and after it
// (e.g. its "version is outdated" warning).
func decodeFirst(out string, v any) error {
	return json.NewDecoder(strings.NewReader(jsonPart(out))).Decode(v)
}

var (
	tokenField = regexp.MustCompile(`(?i)("(?:token|secret|tunnel_secret|tunnelsecret)"\s*:\s*)"[^"]*"`)
	longSecret = regexp.MustCompile(`[A-Za-z0-9+/_\-]{40,}={0,2}`)
)

// clean is cloudflared's output fit to show: trimmed, with tunnel tokens and other long secret-looking
// strings hidden. It never goes into an error or a message unredacted.
func clean(out string) string {
	out = tokenField.ReplaceAllString(strings.TrimSpace(out), `$1"[hidden]"`)
	return longSecret.ReplaceAllString(out, "[hidden]")
}

// jsonPart is out from its first [ or {: cloudflared may log a line before.
func jsonPart(out string) string {
	if i := strings.IndexAny(out, "[{"); i >= 0 {
		return out[i:]
	}
	return out
}

// Config is the tunnel's config file: host to the daemon, the rest 404. The Host it sends is the
// public host, said outright: never a loopback name, which the desktop app's window may use as the
// host's own (public.localWindow).
func Config(id, creds, host string, port int) string {
	return fmt.Sprintf(`# Written by ir public. The Cloudflare Tunnel of Iridium: %[3]s to the daemon, the rest 404.
tunnel: %[1]s
credentials-file: %[2]s
ingress:
  - hostname: %[3]s
    service: http://127.0.0.1:%[4]d
    originRequest:
      httpHostHeader: %[3]s
  - service: http_status:404
`, id, creds, host, port)
}

func (o *Options) writeConfig(ctx context.Context, cf, id, host string) error {
	if err := writeFile(o.config(), []byte(Config(id, o.creds(), host, o.Port)), 0o600); err != nil {
		return err
	}
	if out, err := o.quiet(ctx, cf, "tunnel", "--config", o.config(), "ingress", "validate"); err != nil {
		return fmt.Errorf("隧道配置不对：%v: %s", err, clean(out))
	}
	return nil
}

// RemoveService takes down unit, the tunnel's system service of an ir public before 2026-11-30:
// stopped, its file removed.
func (o *Options) RemoveService(ctx context.Context, unit string) error {
	o.defaults()
	o.Unit = unit
	if o.Launchd {
		launchd.Unload(ctx, o.Launchctl, o.Domain, unit)
		if err := os.Remove(o.unitFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if o.Systemctl == nil {
		return nil
	}
	_ = o.Systemctl(ctx, "disable", "--now", unit+".service")
	_ = o.Systemctl(ctx, "stop", unit+".service") // disabled already, it was not stopped
	if err := os.Remove(o.unitFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = o.Systemctl(ctx, "daemon-reload")
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(b, '\n'), 0o600)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// writeFile writes path whole or not at all.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
