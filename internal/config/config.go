// Package config is Iridium's one config file, JSON, which the settings page edits (plan "数据").
// A missing file, or a field left out, means the default.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/reserve"
)

type Config struct {
	// Listen is the HTTP address; loopback only unless the Passkey gate is on.
	Listen string `json:"listen"`
	// Socket is the unix socket (0600) the local ir talks to; "" is $XDG_RUNTIME_DIR/iridium/ir.sock.
	Socket string `json:"socket,omitempty"`
	// StateDir holds the database and the holders' directories; "" is $XDG_STATE_HOME/iridium
	// (on Windows %LOCALAPPDATA%\Iridium\state).
	StateDir string `json:"stateDir,omitempty"`
	// Hosts are the Host names served besides localhost and the loopback addresses.
	Hosts []string `json:"hosts,omitempty"`
	// IdleReap stops a hosted agent idle this long (its session stays); 0 never does.
	IdleReap Duration `json:"idleReap"`
	// Reserve is what of the machine all agents and services together leave free.
	Reserve reserve.Config `json:"reserve,omitzero"`
	// StopGrace is how long a stop waits after closing the agent's stdin, before signals.
	StopGrace Duration `json:"stopGrace"`
	// Modes are the approval mode a new session of each agent starts in; none: the agent's own.
	Modes map[string]string `json:"modes,omitempty"`
	// Lang is the user's language, as the web settings last set it: "zh", "en"; "" not yet known.
	// Hosted agents are told it (assemble.System).
	Lang string `json:"lang,omitempty"`
	// Path is the PATH agents run with; "" is the daemon's own.
	Path string `json:"path,omitempty"`
	// Programs are the agents' programs, absolute or looked up on Path.
	Programs map[string]string `json:"programs"`
	// ClaudeHome is Claude's own directory; "" is $CLAUDE_CONFIG_DIR, else ~/.claude.
	ClaudeHome string `json:"claudeHome,omitempty"`
	// UnitPrefix names the holders' systemd units; "" is iridium-hold-. Tests use iridium-test-.
	UnitPrefix string `json:"unitPrefix,omitempty"`
	// FolderRoots are where the folder picker may go; none is the user's home.
	FolderRoots []string `json:"folderRoots,omitempty"`
	// Uploads: how long uploaded files are kept ("0": always) and the largest one, in bytes.
	Uploads Uploads `json:"uploads"`
	// Public is the way in from outside (docs/gate.md): set, every web request needs a passkey.
	Public Public `json:"public,omitzero"`
	// Update is where new versions are looked for.
	Update Update `json:"update,omitzero"`
	// GitHub is the OAuth App people bind their GitHub accounts through.
	GitHub GitHub `json:"github,omitzero"`
	// LinkOrder is the preferred display order of linked Iridiums (peer app IDs, or link IDs before pairing).
	LinkOrder []string `json:"linkOrder,omitempty"`
	// LinkDirect configures optional LAN/loopback direct connections between linked Iridiums.
	LinkDirect LinkDirect `json:"linkDirect,omitzero"`
}

// LinkDirect configures optional LAN/loopback direct connections between linked Iridiums.
type LinkDirect struct {
	On     bool            `json:"on,omitempty"`
	Port   int             `json:"port,omitempty"`
	Nets   []LinkDirectNet `json:"nets,omitempty"`
	AnyNet bool            `json:"anynet,omitempty"`
}

// LinkDirectNet identifies a trusted network by its default gateway MAC (or "if:<iface>").
type LinkDirectNet struct {
	GW   string `json:"gw"`
	Name string `json:"name,omitempty"`
}

type GitHub struct {
	// ClientID is the OAuth App's (its device flow on, no secret); "" is Iridium's own.
	ClientID string `json:"clientId,omitempty"`
}

type Uploads struct {
	Keep    Duration `json:"keep"`
	MaxFile int64    `json:"maxFile"`
}

type Public struct {
	// Origin is optional public.origin, e.g. https://ir.example.com or http://47.109.22.66:60810.
	// Used to format issued links and, when https:// with a domain name, to enable WebAuthn Passkeys.
	Origin string `json:"origin,omitempty"`
	// LocalWindow is read no more (otae-c, 2026-11-30): the rule it turned on always holds
	// (docs/public.md "本机窗口"). Was: with an origin, a request to a loopback name from this machine (not through the
	// tunnel) is still this machine's own, the host, as with none: the desktop app's window stays
	// in (docs/app.md "公网"). Set by the desktop app only.
	LocalWindow bool `json:"localWindow,omitempty"`
	// Apply: 允许申请. Off, one with no login here still applies, told to no one, and cannot be
	// allowed (docs/web.md "申请账号").
	Apply bool `json:"apply,omitempty"`
}

// BasePort is where a new config's port is looked for from (kumo #599): the first free one up.
const BasePort = 7650

// FreeListen is 127.0.0.1 at the first port from BasePort nothing listens on (within 100); none
// free, BasePort.
func FreeListen() string {
	for p := BasePort; p < BasePort+100; p++ {
		addr := "127.0.0.1:" + strconv.Itoa(p)
		if l, err := net.Listen("tcp", addr); err == nil {
			l.Close()
			return addr
		}
	}
	return "127.0.0.1:" + strconv.Itoa(BasePort)
}

// Gated: anyone but this machine's own window logs in (issued links): an address is set (a tunnel
// or a proxy here brings others in), or the daemon listens past loopback (kumo #599, #603: no
// switch of its own). Neither: this machine alone.
func (c Config) Gated() bool { return c.Public.Origin != "" || !LoopbackListen(c.Listen) }

// LoopbackListen: listen is on a loopback address alone (127.0.0.1, ::1, localhost).
func LoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type Update struct {
	// URL is where new versions are looked for: a GitHub repository ("github:owner/repo") or a
	// manifest's URL (package update); "" is Iridium's own releases, "off" looks nowhere.
	URL string `json:"url,omitempty"`
	// Beta: betas (b.1a2b3c4, GitHub prereleases) are offered too, everywhere the update is
	// looked for (settings › Iridium, Beta 更新; kumo, 2026-12-09). Off: stable releases only.
	Beta bool `json:"beta,omitempty"`
	// Sync: 同步更新 (kumo, 2026-12-11), the linked Iridiums (their apps here, node IDs) this one
	// updates with, both ways: each installs by itself the newer release the other runs (package
	// update, Options.Follow; docs/link.md "同步更新"). Set on both sides at once.
	Sync []string `json:"sync,omitempty"`
}

// legacy are fields an older file may still have that are no longer read, as dotted paths:
// update.manual and update.every (kumo, 2026-11-26: updates only when asked, nothing on a timer);
// push (kumo, 2026-11-26: Web Push is gone);
// pairClosed (0.2: pairing opens for a while, docs/api.md "配对") and chatDir (0.2: the
// plugins' chat layer is gone); enterInTurn (2026-11-19: words sent while a turn runs always
// join it); crashResume and quotaResume (2026-11-24: nothing is continued by itself); pairing
// (kumo, 2026-12-02: pairing is always open, no switch); update.follow (2026-12-11: one way, set
// on one side; 同步更新, update.sync, is both ways, so none is taken over); public.enabled
// (kumo #603, 2026-12-16: whether others log in follows from listen and public.origin).
// quotaHidden (2026-12-17: no page reads or writes it since dce48054). One is
// dropped before decoding only once Config has no field by its name, so it is listed ahead of its
// removal; any other unknown field is still an error.
var legacy = []string{"pairClosed", "chatDir", "update.manual", "update.every", "push", "enterInTurn", "crashResume", "quotaResume", "pairing", "update.follow", "public.enabled", "quotaHidden", "cuProxy"}

// Source is where to look for new versions, "" for nowhere.
func (u Update) Source(fallback string) string {
	switch u.URL {
	case "":
		return fallback
	case "off", "none":
		return ""
	}
	return u.URL
}

func Default() Config {
	return Config{
		Listen:    "127.0.0.1:" + strconv.Itoa(BasePort),
		IdleReap:  Duration(30 * time.Minute),
		StopGrace: Duration(5 * time.Second),
		Programs:  map[string]string{"claude": "claude", "codex": "codex", "pi": "pi", "dsh": "dsh", "agy": "agy", "opencode": "opencode"},
		// Every agent approves by itself unless a session picks a mode that asks (2026-11-05).
		Modes:   map[string]string{"claude": "auto", "codex": "auto", "pi": "auto"},
		Uploads: Uploads{Keep: Duration(30 * 24 * time.Hour), MaxFile: 2 << 30},
	}
}

// DefaultPath is $XDG_CONFIG_HOME/iridium/config.json (on Windows %APPDATA%\Iridium\config.json).
func DefaultPath() string {
	return filepath.Join(configHome(), "config.json")
}

// Load reads path over the defaults; none there is the defaults. Unknown fields are an error, so
// a misspelt one is not silently ignored; the legacy ones are not.
func Load(path string) (Config, error) {
	c := Default()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	b = dropLegacy(b, reflect.TypeFor[Config](), legacy)
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("config %s: %w", path, err)
	}
	for k, v := range Default().Programs {
		if c.Programs[k] == "" {
			c.Programs[k] = v
		}
	}
	return c, nil
}

// dropLegacy takes out of the JSON object b each of paths that t has no field for. b as it was
// when there is nothing to take, or it is no object (the decoder then says what is wrong).
func dropLegacy(b []byte, t reflect.Type, paths []string) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(b, &obj) != nil || obj == nil {
		return b
	}
	dropped := false
	for _, p := range paths {
		if drop(obj, t, strings.Split(p, ".")) {
			dropped = true
		}
	}
	if !dropped {
		return b
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return b
	}
	return out
}

// drop takes path out of obj, an object decoded into t, unless t has a field for it.
func drop(obj map[string]json.RawMessage, t reflect.Type, path []string) bool {
	raw, ok := obj[path[0]]
	if !ok {
		return false
	}
	f, has := field(t, path[0])
	if len(path) == 1 {
		if has {
			return false
		}
		delete(obj, path[0])
		return true
	}
	if !has {
		return false // the whole parent is unknown: an error of its own
	}
	ft := f.Type
	for ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	var sub map[string]json.RawMessage
	if ft.Kind() != reflect.Struct || json.Unmarshal(raw, &sub) != nil || sub == nil || !drop(sub, ft, path[1:]) {
		return false
	}
	b, err := json.Marshal(sub)
	if err != nil {
		return false
	}
	obj[path[0]] = b
	return true
}

// field is t's field that JSON name decodes into, matched as encoding/json does (exactly, else
// without case).
func field(t reflect.Type, name string) (reflect.StructField, bool) {
	var fold reflect.StructField
	found := false
	for f := range t.Fields() {
		if !f.IsExported() {
			continue
		}
		n, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if n == "-" {
			continue
		}
		if n == "" {
			n = f.Name
		}
		if n == name {
			return f, true
		}
		if !found && strings.EqualFold(n, name) {
			fold, found = f, true
		}
	}
	return fold, found
}

// Save writes c to path whole, or not at all.
func (c Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (c Config) StatePath() string {
	if c.StateDir != "" {
		return c.StateDir
	}
	return stateHome()
}

func (c Config) SocketPath() string {
	if c.Socket != "" {
		return c.Socket
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "iridium", "ir.sock")
	}
	return filepath.Join(c.StatePath(), "ir.sock")
}

func (c Config) ClaudeDir() string {
	if c.ClaudeHome != "" {
		return c.ClaudeHome
	}
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

func xdg(env, fallback string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}

// Duration is a time.Duration written as "1h30m"; "0" or "" is 0.
type Duration time.Duration

func (d Duration) MarshalJSON() ([]byte, error) {
	if d == 0 {
		return []byte(`"0"`), nil
	}
	return json.Marshal(time.Duration(d).String())
}

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("a duration is a string such as \"1h\": %s", b)
	}
	if s == "" || s == "0" {
		*d = 0
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func (d Duration) D() time.Duration { return time.Duration(d) }
