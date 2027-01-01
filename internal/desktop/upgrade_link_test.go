package desktop

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/kumoSleeping/iridium/internal/remote/executor"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/cuhost"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/procmon"
)

func TestDesktopAgentLinkUpgrade(t *testing.T) {
	// Keep the Unix socket path short even under a long system temp directory.
	dir, err := os.MkdirTemp("", "ir-link-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for _, env := range []string{"HOME", "XDG_STATE_HOME", "LOCALAPPDATA", "USERPROFILE"} {
		t.Setenv(env, dir)
	}
	const node = "aaaaaaaaaaaaaaaa"
	const owner = "bbbbbbbbbbbbbbbb/owner"
	var upgrades, creates, patches, updates atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" || r.URL.Path != "/v1/internal/exec/upgrade" || r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Node    string
			Offered []string
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Node != node || len(req.Offered) != len(api.Agents) {
			t.Error("wrong upgrade request")
			return
		}
		upgrades.Add(1)
		json.NewEncoder(w).Encode(map[string]string{"owner": owner, "token": "fixture", "node": "bbbbbbbbbbbbbbbb", "app": node})
	}))
	defer peer.Close()
	base, err := join.BaseDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "tokens", join.Key(peer.URL))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(dir, "socket")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/internal/me", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(api.Me{Node: node}) })
	created := api.ServerLink{ID: "auto", URL: peer.URL, On: true}
	mux.HandleFunc("GET /v1/internal/serverlinks", func(w http.ResponseWriter, r *http.Request) {
		links := []api.ServerLink{{ID: "manual", URL: "https://manual.example", On: true}}
		if creates.Load() > 0 {
			links = append(links, created)
		}
		json.NewEncoder(w).Encode(links)
	})
	mux.HandleFunc("POST /v1/internal/serverlinks", func(w http.ResponseWriter, r *http.Request) {
		var link api.NewServerLink
		if json.NewDecoder(r.Body).Decode(&link) != nil || len(link.Users) != 1 || link.Users[0].Who != owner {
			t.Error("wrong link recipient")
			return
		}
		u := link.Users[0]
		if !u.Admin || !u.Bash || !u.All || u.ShareLink || !slices.Equal(u.Harness, []string{api.AllHarness}) {
			t.Error("expected the pairing login as a Member")
		}
		creates.Add(1)
		json.NewEncoder(w).Encode(created)
	})
	mux.HandleFunc("PATCH /v1/internal/serverlinks/auto", func(w http.ResponseWriter, r *http.Request) {
		var patch api.ServerLinkPatch
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			t.Error(err)
			return
		}
		switch patches.Add(1) {
		case 1:
			if patch.On == nil || *patch.On {
				t.Error("expected revocation")
			}
		case 2:
			if patch.On == nil || !*patch.On {
				t.Error("expected it on again")
			}
		default:
			t.Error("repeated update")
		}
	})
	mux.HandleFunc("GET /v1/internal/machines/link:auto/access", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.MachineAccess{Users: []api.MachineMember{{Who: owner, Harness: []string{"codex"}}}})
	})
	mux.HandleFunc("PUT /v1/internal/machines/link:auto/access/{who}", func(w http.ResponseWriter, r *http.Request) {
		var grant api.MachineGrant
		if json.NewDecoder(r.Body).Decode(&grant) != nil || r.PathValue("who") != owner || !slices.Equal(grant.Harness, []string{api.AllHarness}) || !grant.Admin || !grant.Bash || !grant.All {
			t.Error("bad grant update")
		}
		updates.Add(1)
	})
	local := &http.Server{Handler: mux}
	go local.Serve(ln)
	defer local.Close()
	cfg := filepath.Join(dir, "config.json")
	raw, _ := json.Marshal(map[string]string{"socket": sock, "stateDir": dir})
	if err := os.WriteFile(cfg, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s := Server{URL: peer.URL, Link: true, Off: true, Computer: "fixture"}
	c := Config{AgentOn: true, Servers: []Server{s, {URL: "https://manual.example", Link: true}, {URL: "http://localhost", Local: true}}}
	if !c.wantsCode(s) {
		t.Fatal("Agent-only join did not request a code")
	}
	if out := effectiveJoinServer(dir, c, s); !out.NoShell || out.CU || !executor.IsNoFSRoots(out.Roots) {
		t.Fatal("Agent-only pairing enabled another capability")
	}
	if err := syncPeerLinks(t.Context(), cfg, c, t.Logf); err == nil || upgrades.Load() != 0 {
		t.Fatal("should wait for pairing")
	}
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	syncLinks := func() {
		t.Helper()
		if err := syncPeerLinks(t.Context(), cfg, c, t.Logf); err != nil {
			t.Fatal(err)
		}
	}
	syncLinks()
	syncLinks()
	c.setModule(modLink, false)
	if len(c.Servers) != 3 || c.Servers[0].Link || c.offersAgents(c.Servers[0]) {
		t.Fatal("Link off should stop the Agent-only join")
	}
	c.ServerMode = "link" // the node still runs to take the Link back
	syncLinks()
	// One made by a version whose Link gave its owner the picked kinds alone: on again, a Member's.
	record := filepath.Join(dir, "desktop-links.json")
	old, _ := json.Marshal(map[string]desktopLink{peer.URL: {ID: "auto", Owner: owner, Kinds: []string{"codex"}}})
	if err := os.WriteFile(record, old, 0600); err != nil {
		t.Fatal(err)
	}
	c.Servers[0].Link = true
	c.setModule(modLink, true)
	syncLinks()
	syncLinks()
	if upgrades.Load() != 1 || creates.Load() != 1 || patches.Load() != 2 || updates.Load() != 1 {
		t.Fatalf("upgrade=%d create=%d patches=%d grants=%d", upgrades.Load(), creates.Load(), patches.Load(), updates.Load())
	}
}

func TestConsoleTelemetryTargets(t *testing.T) {
	dir := t.TempDir()
	for _, env := range []string{"HOME", "XDG_STATE_HOME", "LOCALAPPDATA", "USERPROFILE"} {
		t.Setenv(env, dir)
	}
	cfgPath := filepath.Join(dir, "config.json")
	t.Setenv("IRIDIUM_CONFIG", cfgPath)
	rawCfg, _ := json.Marshal(map[string]string{"stateDir": dir})
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatal(err)
	}

	// Enable Web Server mode ("full") and simulate an active local hosted agent holder lock.
	_, _ = updateConfig(func(c *Config) {
		c.ServerMode = "full"
	})
	agentHoldDir := filepath.Join(dir, "hold", "sess-test-1")
	if err := os.MkdirAll(agentHoldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentHoldDir, hold.FilePID), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentHoldDir, hold.FileHolderPID), []byte("99999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unlock, err := platform.TryLock(filepath.Join(agentHoldDir, hold.FileLock))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	// Ensure sh-* dirs are ignored by localAgentPIDs.
	shDir := filepath.Join(dir, "hold", "sh-ignore")
	_ = os.MkdirAll(shDir, 0o700)
	_ = os.WriteFile(filepath.Join(shDir, hold.FilePID), []byte("88888\n"), 0o600)

	pids := localAgentPIDs()
	if !slices.Equal(pids, []int{os.Getpid(), 99999}) {
		t.Fatalf("localAgentPIDs() = %v, want [%d 99999]", pids, os.Getpid())
	}

	u := &ui{
		joins: &Joins{CUHost: cuhost.NewWith(nil, nil)},
	}
	reg := procmon.NewRegistry(procmon.Options{})
	u.syncProcTargets(reg)
	snap := reg.Snapshot()
	var sawRuntime, sawICU, sawAgents bool
	for _, ts := range snap.Targets {
		switch ts.ID {
		case "ir:runtime":
			sawRuntime = true
		case "ir:icu":
			sawICU = true
		case "ir:agents":
			sawAgents = true
			if ts.State != "running" {
				t.Fatalf("ir:agents state = %q, want running when live local agent exists", ts.State)
			}
		}
	}
	if !sawRuntime || !sawICU || !sawAgents {
		t.Fatalf("missing expected console targets: %+v", snap.Targets)
	}
}
