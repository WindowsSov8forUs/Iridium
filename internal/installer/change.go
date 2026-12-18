package installer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Plan builds a command from a fresh inspection, never from client paths.
// Validate ownership and write access before asking any idle process to exit.
func (e *Engine) Plan(ctx context.Context, i Info, action, addonID string) (func() error, error) {
	command := func(exe string, args ...string) (func() error, error) {
		return func() error { _, err := e.Run(ctx, exe, args...); return err }, nil
	}
	if addonID != "" {
		addon := i.Addon(addonID)
		if !SupportsAddon(i.Agent, addonID) || i.Path == "" || addon == nil || addon.Other != "" {
			return nil, errors.New("unavailable or externally managed addon")
		}
		var verb string
		switch {
		case action == "addon-install" && !addon.Installed:
			verb = "install"
		case action == "addon-remove" && addon.Installed:
			verb = "remove"
		default:
			return nil, errors.New("unsupported addon action or installation state")
		}
		pkg := usagePackages[i.Agent]
		if i.Agent == api.AgentPi {
			return command(i.Path, verb, "npm:"+pkg)
		}
		if verb == "install" {
			verb = "add"
		}
		return command(i.Path, "plugin", "--profile", "sdk", verb, pkg)
	}
	if !Valid(i.Agent) || !slices.Contains(i.Actions, action) {
		return nil, errors.New("unsupported installation or action")
	}
	switch i.Source {
	case "npm":
		prefix := i.prefix
		if action == "install" {
			var err error
			prefix, err = e.Run(ctx, "npm", "prefix", "-g")
			if err != nil {
				return nil, err
			}
		} else if _, err := e.Run(ctx, "npm", "--version"); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(prefix) || prefix == "/" {
			return nil, errors.New("invalid npm prefix")
		}
		dirs := []string{filepath.Join(prefix, "bin"), filepath.Dir(filepath.Join(prefix, "lib/node_modules", i.pkg))}
		for _, dir := range dirs {
			if err := e.checkDir(dir); err != nil {
				return nil, err
			}
		}
		if action != "install" {
			entry, err := filepath.EvalSymlinks(filepath.Join(prefix, "bin", string(i.Agent)))
			if err != nil || entry != i.real {
				return nil, errors.New("npm launcher mismatch")
			}
			if err = e.checkDir(filepath.Join(prefix, "lib/node_modules", i.pkg)); err != nil {
				return nil, err
			}
		}
		args := []string{"install", "--global", "--prefix", prefix, "--no-audit", "--no-fund"}
		if action == "uninstall" {
			args[0] = "uninstall"
			args = append(args, i.pkg)
		} else {
			if action == "reinstall" {
				args = append(args, "--force")
			}
			if i.Agent == api.AgentPi {
				args = append(args, "--ignore-scripts")
			}
			args = append(args, i.pkg+"@latest")
		}
		return command("npm", args...)
	case "brew":
		p, err := e.Run(ctx, "brew", "--prefix")
		if err != nil || p != i.prefix {
			return nil, errors.New("Homebrew prefix mismatch")
		}
		if err = e.checkDir(filepath.Join(p, "Caskroom", i.cask)); err != nil {
			return nil, err
		}
		return command("brew", action, "--cask", i.cask)
	case "native":
		bin := filepath.Join(e.Home, ".local", "bin")
		if err := e.checkDir(bin); err != nil {
			return nil, err
		}
		if action == "uninstall" {
			return func() error {
				real, err := filepath.EvalSymlinks(i.Path)
				if err != nil || real != i.real {
					return errors.New("launcher changed")
				}
				// Keep native rollback versions; remove only the known launcher.
				return os.Remove(i.Path)
			}, nil
		}
		if i.Agent == api.AgentAgy {
			return func() error { return e.installAgy(ctx, bin, action == "install") }, nil
		}
		if err := e.checkDir(filepath.Dir(i.real)); err != nil {
			return nil, err
		}
		if action == "reinstall" {
			return command(i.Path, "install", "latest", "--force")
		}
		return command(i.Path, "update")
	}
	return nil, errors.New("unmanaged executable")
}

func (e *Engine) checkDir(dir string) error {
	for {
		st, err := os.Stat(dir)
		if err == nil && st.IsDir() {
			return e.Writable(dir)
		}
		if !os.IsNotExist(err) || filepath.Dir(dir) == dir {
			return fmt.Errorf("invalid directory: %s", dir)
		}
		dir = filepath.Dir(dir)
	}
}

type release struct{ Version, URL, SHA512 string }

func (e *Engine) manifest(ctx context.Context) (release, error) {
	var m release
	url := "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/" + runtime.GOOS + "_" + runtime.GOARCH + ".json"
	body, err := e.Fetch(ctx, url)
	if err != nil {
		return m, err
	}
	defer body.Close()
	if err = json.NewDecoder(io.LimitReader(body, 8192)).Decode(&m); err != nil {
		return release{}, err
	}
	if !strings.HasPrefix(m.URL, "https://storage.googleapis.com/antigravity-public/antigravity-cli/") || len(m.SHA512) != 128 || m.Version == "" || version.FindString(m.Version) != m.Version {
		return release{}, errors.New("invalid agy release manifest")
	}
	return m, nil
}

// Never run a downloaded installer script. Only extract the expected regular
// binary after verifying the archive against Google's platform manifest.
func (e *Engine) installAgy(ctx context.Context, bin string, fresh bool) error {
	m, err := e.manifest(ctx)
	if err != nil {
		return err
	}
	body, err := e.Fetch(ctx, m.URL)
	if err != nil {
		return err
	}
	defer body.Close()
	f, err := os.CreateTemp("", "iridium-agy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha512.New()
	if _, err = io.Copy(io.MultiWriter(f, sum), io.LimitReader(body, 512<<20)); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != m.SHA512 {
		return errors.New("agy checksum mismatch")
	}
	if _, err = f.Seek(0, 0); err != nil {
		return err
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(io.LimitReader(gz, 1<<30))
	for {
		h, err := tr.Next()
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg || filepath.Base(h.Name) != "antigravity" || h.Size <= 0 {
			continue
		}
		if err = os.MkdirAll(bin, 0755); err != nil {
			return err
		}
		target := filepath.Join(bin, "agy")
		out, err := os.CreateTemp(bin, ".agy-*")
		if err != nil {
			return err
		}
		defer os.Remove(out.Name())
		_, err = io.Copy(out, tr)
		if err == nil {
			err = out.Chmod(0755)
		}
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if fresh {
			return os.Link(out.Name(), target)
		}
		return os.Rename(out.Name(), target)
	}
}
