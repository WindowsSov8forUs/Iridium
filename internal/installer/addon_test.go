package installer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

func addonFile(t *testing.T, name, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

// A CLI can be externally managed while its npm addon is managed through the CLI.
func TestUsageAddons(t *testing.T) {
	for _, tc := range []struct {
		agent                               api.Agent
		env, config, contents, modules, pkg string
		install, remove                     []string
	}{
		{api.AgentPi, "PI_CODING_AGENT_DIR", "settings.json",
			`{"packages":[{"source":"npm:pi-usage-for-iridium@0.1.0"}]}`, "npm/node_modules", "pi-usage-for-iridium",
			[]string{"install", "npm:pi-usage-for-iridium"}, []string{"remove", "npm:pi-usage-for-iridium"}},
		{api.AgentDsh, "DSH_HOME", "profiles/sdk/package.json",
			`{"dependencies":{"dsh-usage-for-iridium":"^0.1.0"}}`, "profiles/sdk/node_modules", "dsh-usage-for-iridium",
			[]string{"plugin", "--profile", "sdk", "add", "dsh-usage-for-iridium"},
			[]string{"plugin", "--profile", "sdk", "remove", "dsh-usage-for-iridium"}},
	} {
		t.Run(string(tc.agent), func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "custom-cli")
			addonFile(t, exe, "")
			e := New(t.TempDir(), []string{tc.env + "=" + dir})
			var calls [][]string
			e.Run = func(_ context.Context, program string, args ...string) (string, error) {
				if program != exe {
					t.Fatalf("unexpected program %q", program)
				}
				calls = append(calls, args)
				return "1.2.3", nil
			}
			ctx := t.Context()
			change := func(action string, expected []string) {
				t.Helper()
				calls = nil
				info := e.Inspect(ctx, tc.agent, exe)
				a := info.Addon("usage")
				if a == nil || a.Package != tc.pkg || a.Installed != (action == "addon-remove") || a.Installed && a.Version != "0.1.0" {
					t.Fatalf("before %s: %+v", action, a)
				}
				run, err := e.Plan(ctx, info, action, "usage")
				if err != nil {
					t.Fatal(err)
				}
				if err := run(); err != nil {
					t.Fatal(err)
				}
				if len(calls) != 2 || !slices.Equal(calls[0], []string{"--version"}) || !slices.Equal(calls[1], expected) {
					t.Fatalf("CLI calls: %v", calls)
				}
			}
			change("addon-install", tc.install)
			addonFile(t, filepath.Join(dir, tc.config), tc.contents)
			addonFile(t, filepath.Join(dir, tc.modules, tc.pkg, "package.json"), `{"name":"`+tc.pkg+`","version":"0.1.0"}`)
			change("addon-remove", tc.remove)
		})
	}
}

// Another package in a similarly named repository is not a duplicate. Local and git
// installations of the actual extension must not be changed by npm actions.
func TestExternalUsageAddons(t *testing.T) {
	home := t.TempDir()
	e := New(home, nil)
	pi := filepath.Join(home, ".pi", "agent")
	settings := filepath.Join(pi, "settings.json")
	source := `git:github.com/WindowsSov8forUs/pi-usage@v0.2.1`
	manifest := filepath.Join(pi, "git/github.com/WindowsSov8forUs/pi-usage/package.json")
	addonFile(t, settings, `{"packages":["`+source+`"]}`)
	addonFile(t, manifest, `{"name":"pi-usage","version":"0.2.1"}`)
	if a := e.addons(api.AgentPi); len(a) != 1 || a[0].Other != "" || a[0].Installed {
		t.Fatalf("unrelated pi-usage: %+v", a)
	}
	check := func(kind api.Agent) {
		t.Helper()
		i := Info{Agent: kind, Path: "cli", Addons: e.addons(kind)}
		if len(i.Addons) != 1 || i.Addons[0].Other == "" {
			t.Fatalf("external source missing: %+v", i.Addons)
		}
		for _, action := range []string{"addon-install", "addon-remove"} {
			if _, err := e.Plan(t.Context(), i, action, "usage"); err == nil {
				t.Fatalf("allowed %s on %s", action, kind)
			}
		}
	}
	addonFile(t, manifest, `{"name":"pi-usage-for-iridium","version":"0.2.1"}`)
	check(api.AgentPi)
	addonFile(t, settings, `{"packages":[{"source":"./local"}]}`)
	addonFile(t, filepath.Join(pi, "local/package.json"), `{"name":"pi-usage-for-iridium"}`)
	check(api.AgentPi)
	addonFile(t, filepath.Join(home, ".dsh/cordis.patch.yml"), `- insert:
    - id: dsh-usage-for-iridium
      name: /path/to/usage-for-iridium/packages/dsh/index.js
`)
	check(api.AgentDsh)

	// A local entry point may be mounted under an alias or without an id.
	dir := filepath.Join(home, "local", "quota")
	addonFile(t, filepath.Join(dir, "package.json"), `{"name":"dsh-usage-for-iridium","version":"0.1.0"}`)
	entry := filepath.Join(dir, "index.js")
	addonFile(t, entry, "")
	for _, source := range []string{
		`{id: custom, name: "~/local/quota/index.js"}`,
		`{name: '` + filepath.ToSlash(entry) + `'}`,
	} {
		addonFile(t, filepath.Join(home, ".dsh/cordis.patch.yml"), "- insert: ["+source+"]")
		got := e.addons(api.AgentDsh)
		if len(got) != 1 || got[0].Other != "~/.dsh/cordis.patch.yml" || got[0].Version != "0.1.0" {
			t.Fatalf("mount %s: %+v", source, got)
		}
	}
}
