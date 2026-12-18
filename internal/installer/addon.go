package installer

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"go.yaml.in/yaml/v3"
)

// Addon is a CLI extension managed by the harness itself. Registration can
// outlive node_modules, so the installed version is not always available.
type Addon struct {
	ID        string `json:"id"`
	Package   string `json:"package"`
	Installed bool   `json:"installed,omitempty"`
	Version   string `json:"version,omitempty"`
	Other     string `json:"other,omitempty"` // an external source, left to its owner
}

var usagePackages = map[api.Agent]string{
	api.AgentPi:  "pi-usage-for-iridium",
	api.AgentDsh: "dsh-usage-for-iridium",
}

// SupportsAddon limits management to the packages shipped for these two CLIs.
func SupportsAddon(a api.Agent, id string) bool {
	return id == "usage" && usagePackages[a] != ""
}

// Addon finds the requested extension in a fresh inspection.
func (i Info) Addon(id string) *Addon {
	for j := range i.Addons {
		if i.Addons[j].ID == id {
			return &i.Addons[j]
		}
	}
	return nil
}

// addons reads the CLI's own user configuration. A missing configuration is
// empty, but an unreadable one does not establish that installation is safe.
func (e *Engine) addons(a api.Agent) []Addon {
	addon := Addon{ID: "usage", Package: usagePackages[a]}
	var err error
	switch a {
	case api.AgentPi:
		dir := cmp.Or(agent.GetEnv(e.Env, "PI_CODING_AGENT_DIR"), filepath.Join(e.Home, ".pi", "agent"))
		err = addon.inspectPi(dir, e.Home)
	case api.AgentDsh:
		dir := cmp.Or(agent.GetEnv(e.Env, "DSH_HOME"), filepath.Join(e.Home, ".dsh"))
		err = addon.inspectDsh(dir, e.Home)
	default:
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if filepath.IsAbs(addon.Other) {
		if rel, err := filepath.Rel(e.Home, addon.Other); err == nil && filepath.IsLocal(rel) {
			addon.Other = "~/" + filepath.ToSlash(rel)
		}
	}
	return []Addon{addon}
}

// packageVersion checks the package name, not the name of a git repository
// or local directory, which can refer to a different extension.
func packageVersion(dir, name string) (string, bool) {
	var pkg struct{ Name, Version string }
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil || json.Unmarshal(b, &pkg) != nil || pkg.Name != name {
		return "", false
	}
	return pkg.Version, true
}

// inspectPi accepts both package strings and pi's filtered {source, ...} entries.
func (a *Addon) inspectPi(dir, home string) error {
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return err
	}
	var settings struct{ Packages []json.RawMessage }
	if err := json.Unmarshal(b, &settings); err != nil {
		return err
	}
	for _, raw := range settings.Packages {
		var src string
		if json.Unmarshal(raw, &src) != nil {
			var entry struct{ Source string }
			if json.Unmarshal(raw, &entry) != nil {
				continue
			}
			src = entry.Source
		}
		src = strings.TrimSpace(src)
		if spec, npm := strings.CutPrefix(src, "npm:"); npm {
			name, _, _ := strings.Cut(spec, "@")
			if name == a.Package {
				a.Installed = true
				a.Other = ""
				a.Version, _ = packageVersion(filepath.Join(dir, "npm", "node_modules", name), name)
				return nil
			}
			continue
		}
		if src == "" {
			continue
		}
		root, source := piPackageDir(src, dir, home)
		if root != "" {
			if v, ok := packageVersion(root, a.Package); ok {
				a.Version, a.Other = v, source
			}
		}
	}
	return nil
}

// piPackageDir resolves a user package as pi does. Git checkouts live below
// git/<host>/<repo> without the ref. Never return URL credentials to the page.
func piPackageDir(src, dir, home string) (root, source string) {
	if strings.HasPrefix(src, "git:") || strings.Contains(src, "://") {
		repo := strings.TrimPrefix(src, "git:")
		if strings.HasPrefix(repo, "git@") {
			repo = strings.Replace(strings.TrimPrefix(repo, "git@"), ":", "/", 1)
		}
		if !strings.Contains(repo, "://") {
			repo = "https://" + repo
		}
		u, err := url.Parse(repo)
		if err != nil || u.Hostname() == "" {
			return "", ""
		}
		path, _, _ := strings.Cut(strings.Trim(u.Path, "/"), "@")
		path = strings.TrimSuffix(path, ".git")
		if !filepath.IsLocal(path) || !filepath.IsLocal(u.Hostname()) {
			return "", ""
		}
		return filepath.Join(dir, "git", u.Hostname(), path), "git:" + u.Hostname() + "/" + path
	}
	return localPackageDir(src, dir, home), src
}

// localPackageDir resolves a package or its entry file relative to the configuration.
func localPackageDir(src, dir, home string) string {
	root := filepath.FromSlash(src)
	if strings.HasPrefix(src, "~/") {
		root = filepath.Join(home, src[2:])
	} else if !filepath.IsAbs(root) {
		root = filepath.Join(dir, root)
	}
	if isFile(root) {
		root = filepath.Dir(root)
	}
	return root
}

// inspectDsh uses the SDK profile, not the independent DSH Desktop profile.
func (a *Addon) inspectDsh(dir, home string) error {
	profile := filepath.Join(dir, "profiles", "sdk")
	b, err := os.ReadFile(filepath.Join(profile, "package.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		var pkg struct{ Dependencies map[string]string }
		if err := json.Unmarshal(b, &pkg); err != nil {
			return err
		}
		if _, ok := pkg.Dependencies[a.Package]; ok {
			a.Installed = true
			a.Version, _ = packageVersion(filepath.Join(profile, "node_modules", a.Package), a.Package)
			return nil
		}
	}
	for _, root := range []string{dir, profile} {
		patch := filepath.Join(root, "cordis.patch.yml")
		b, err := os.ReadFile(patch)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var entries []struct{ Insert []struct{ ID, Name string } }
		if err := yaml.Unmarshal(b, &entries); err != nil {
			return err
		}
		for _, entry := range entries {
			for _, plugin := range entry.Insert {
				name := plugin.Name
				var version string
				var matched bool
				if filepath.IsAbs(name) || strings.HasPrefix(name, "~/") || strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../") {
					version, matched = packageVersion(localPackageDir(name, root, home), a.Package)
				}
				if matched || plugin.ID == a.Package || name == a.Package {
					a.Other, a.Version = patch, version
					return nil
				}
			}
		}
	}
	return nil
}
