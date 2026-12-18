// Package installer manages CLI packages only. Desktop applications, custom
// launchers, credentials and session directories are not package artifacts.
package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agent/codex"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

type Info struct {
	Agent                   api.Agent `json:"agent"`
	Source                  string    `json:"source"`
	Path                    string    `json:"path,omitempty"`
	Version                 string    `json:"version,omitempty"`
	Latest                  string    `json:"latest,omitempty"`
	Actions                 []string  `json:"actions"`
	Addons                  []Addon   `json:"addons,omitempty"`
	prefix, pkg, cask, real string
}

type Engine struct {
	Home     string
	Env      []string
	Run      func(context.Context, string, ...string) (string, error)
	Fetch    func(context.Context, string) (io.ReadCloser, error)
	Writable func(string) error
}

var packages = map[api.Agent]string{
	api.AgentClaude: "@anthropic-ai/claude-code", api.AgentCodex: "@openai/codex",
	api.AgentPi: "@earendil-works/pi-coding-agent", api.AgentDsh: "@deepseek-ai/dsh", api.AgentAgy: "",
}
var casks = map[api.Agent]string{api.AgentClaude: "claude-code", api.AgentCodex: "codex", api.AgentAgy: "antigravity-cli"}
var version = regexp.MustCompile(`[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?`)

func Valid(a api.Agent) bool { _, ok := packages[a]; return ok }

func New(home string, env []string) *Engine {
	e := &Engine{Home: home, Env: env}
	e.Writable = func(dir string) error {
		f, err := os.CreateTemp(dir, ".iridium-write-*")
		if err != nil {
			return fmt.Errorf("directory not writable: %s", dir)
		}
		f.Close()
		return os.Remove(f.Name())
	}
	e.Run = func(ctx context.Context, exe string, args ...string) (string, error) {
		path, err := agent.LookPath(exe, env)
		if err != nil || !filepath.IsAbs(path) {
			return "", fmt.Errorf("program not found: %s", exe)
		}
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Env = append(agent.ForeignEnv(env), "AGY_CLI_DISABLE_AUTO_UPDATE=1", "DISABLE_AUTOUPDATER=1", "HOMEBREW_NO_AUTO_UPDATE=1", "CI=1")
		cmd.Dir = home
		cmd.WaitDelay = 2 * time.Second
		var out bytes.Buffer
		cmd.Stdout = &limitedWriter{&out}
		// Package managers can print registry credentials. Never publish raw output.
		if err = cmd.Run(); err != nil {
			return "", fmt.Errorf("%s: %w", filepath.Base(exe), err)
		}
		return strings.TrimSpace(out.String()), nil
	}
	client := http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	e.Fetch = func(ctx context.Context, url string) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != 200 {
			res.Body.Close()
			return nil, fmt.Errorf("registry: HTTP %d", res.StatusCode)
		}
		return res.Body, nil
	}
	return e
}

type limitedWriter struct{ out *bytes.Buffer }

func (w *limitedWriter) Write(p []byte) (int, error) {
	if n := 4096 - w.out.Len(); n > 0 {
		w.out.Write(p[:min(n, len(p))])
	}
	return len(p), nil
}

func (e *Engine) Inspect(ctx context.Context, a api.Agent, program string) Info {
	i := Info{Agent: a, Source: "manual", pkg: packages[a], cask: casks[a], Actions: []string{}}
	if !Valid(a) {
		return i
	}
	p, _ := agent.LookPath(program, e.Env)
	if a == api.AgentCodex && program == "codex" {
		if path := codex.ManagedPath(transcript.CodexHome(e.Env)); isFile(path) {
			p = path
			i.Source = "app-server"
		}
	}
	if p == "" {
		if program == string(a) && runtime.GOOS != "windows" {
			i.Source = "npm"
			if a == api.AgentAgy {
				i.Source = "native"
			}
			i.Actions = []string{"install"}
		}
		return i
	}
	i.Path = p
	real, err := filepath.EvalSymlinks(p)
	if err != nil || !filepath.IsAbs(real) {
		return i
	}
	i.real = real
	i.Addons = e.addons(a)
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if out, err := e.Run(check, p, "--version"); err == nil {
		i.Version = version.FindString(out)
	}
	if runtime.GOOS == "windows" || i.Source == "app-server" || program != string(a) {
		return i
	}
	switch {
	case i.pkg != "" && strings.Contains(real, "/lib/node_modules/"+i.pkg+"/"):
		prefix, _, _ := strings.Cut(real, "/lib/node_modules/"+i.pkg+"/")
		root := filepath.Join(prefix, "lib", "node_modules", i.pkg)
		var pkg struct {
			Name, Version string
			Bin           json.RawMessage
		}
		data, err := os.ReadFile(filepath.Join(root, "package.json"))
		if err != nil || json.Unmarshal(data, &pkg) != nil || pkg.Name != i.pkg {
			return i
		}
		var cmd string
		if json.Unmarshal(pkg.Bin, &cmd) != nil {
			var bins map[string]string
			_ = json.Unmarshal(pkg.Bin, &bins)
			cmd = bins[string(a)]
		}
		if target, err := filepath.EvalSymlinks(filepath.Join(root, cmd)); err != nil || target != real {
			return i
		}
		i.Source = "npm"
		i.prefix = prefix
		if i.Version == "" {
			i.Version = version.FindString(pkg.Version)
		}
	case i.cask != "" && strings.Contains(real, "/Caskroom/"+i.cask+"/"):
		i.prefix, _, _ = strings.Cut(real, "/Caskroom/")
		i.Source = "brew"
	case a == api.AgentClaude && p == filepath.Join(e.Home, ".local/bin/claude") && filepath.Dir(real) == filepath.Join(e.Home, ".local/share/claude/versions") && version.FindString(filepath.Base(real)) == filepath.Base(real):
		i.Source = "native"
	case a == api.AgentAgy && real == filepath.Join(e.Home, ".local/bin/agy") && i.Version != "":
		i.Source = "native"
	default:
		return i
	}
	i.Actions = []string{"upgrade", "reinstall", "uninstall"}
	return i
}

func isFile(path string) bool { st, err := os.Stat(path); return err == nil && st.Mode().IsRegular() }

func (e *Engine) Latest(ctx context.Context, i Info) (string, error) {
	if i.Agent == api.AgentAgy && i.Source != "brew" {
		m, err := e.manifest(ctx)
		return m.Version, err
	}
	url := "https://registry.npmjs.org/" + strings.ReplaceAll(i.pkg, "/", "%2f") + "/latest"
	if i.Source == "brew" {
		url = "https://formulae.brew.sh/api/cask/" + i.cask + ".json"
	}
	if i.Agent == api.AgentClaude && i.Source == "native" {
		url = "https://downloads.claude.ai/claude-code-releases/latest"
	}
	body, err := e.Fetch(ctx, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return "", err
	}
	var result struct{ Version string }
	if i.Agent == api.AgentClaude && i.Source == "native" {
		result.Version = string(raw)
	} else if err = json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	v := version.FindString(result.Version)
	if v == "" {
		return "", errors.New("registry returned no version")
	}
	return v, nil
}
