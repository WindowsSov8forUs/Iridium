package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

func TestUtilsNamesCLI(t *testing.T) {
	t.Parallel()
	var lastAdd api.NamePoolAdd
	var lastRemove api.NamePoolRemove
	var lastNode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastNode = r.URL.Query().Get("node")
		node := lastNode
		if node == "" {
			node = "Kumo-2"
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/internal/utils/names":
			_ = json.NewEncoder(w).Encode(api.NamePool{
				Node: node, Total: 2, Active: 1, Free: 1,
				Entries: []api.NamePoolEntry{
					{Name: "Lumina", Scopes: []string{"agy/gemini-*"}, Active: true, Agent: api.AgentAgy, Model: "gemini-4-neon"},
					{Name: "Sora", Scopes: nil, UsedEver: false},
				},
			})
		case r.Method == "POST" && r.URL.Path == "/v1/internal/utils/names":
			_ = json.NewDecoder(r.Body).Decode(&lastAdd)
			_ = json.NewEncoder(w).Encode(api.NamePoolAddResult{Node: node, Added: 2, Total: 4, Free: 3})
		case r.Method == "DELETE" && r.URL.Path == "/v1/internal/utils/names":
			_ = json.NewDecoder(r.Body).Decode(&lastRemove)
			_ = json.NewEncoder(w).Encode(api.NamePoolRemoveResult{Node: node, Removed: 1, Total: 3, Free: 2})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	hc := srv.Client()
	// Route requests with dummy host "http://ir" to httptest server.
	orig := hc.Transport
	hc.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		clone := req.Clone(req.Context())
		clone.URL.Scheme = "http"
		clone.URL.Host = strings.TrimPrefix(srv.URL, "http://")
		return orig.RoundTrip(clone)
	})
	runCLI := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := RunAt(args, &out, &errBuf, hc, At{Machine: "m1", Session: "s1", Cwd: "/"})
		return code, out.String(), errBuf.String()
	}

	// Help
	if code, out, _ := runCLI("utils", "--help"); code != 0 || !strings.Contains(out, "--node") {
		t.Fatalf("help: code=%d out=%q", code, out)
	}
	// List with --free filter
	if code, out, errOut := runCLI("utils", "names", "list", "--free"); code != 0 || !strings.Contains(out, "pool (Kumo-2):") || !strings.Contains(out, "Sora") || strings.Contains(out, "Lumina") {
		t.Fatalf("list --free: code=%d out=%q err=%q", code, out, errOut)
	}
	// List with --node before action
	if code, out, errOut := runCLI("utils", "names", "--node", "StarFX-GServ", "list"); code != 0 || lastNode != "StarFX-GServ" || !strings.Contains(out, "pool (StarFX-GServ):") {
		t.Fatalf("list --node before action: code=%d node=%q out=%q err=%q", code, lastNode, out, errOut)
	}
	// Add with --node and --for scope
	if code, out, errOut := runCLI("utils", "names", "add", "--node", "StarFX-GServ", "--for", "agy/gemini-*", "Astra", "Vega"); code != 0 || lastNode != "StarFX-GServ" || !strings.Contains(out, "node StarFX-GServ: added 2") {
		t.Fatalf("add: code=%d node=%q out=%q err=%q", code, lastNode, out, errOut)
	}
	if len(lastAdd.Names) != 2 || lastAdd.Names[0] != "Astra" || len(lastAdd.Scopes) != 1 || lastAdd.Scopes[0] != "agy/gemini-*" {
		t.Fatalf("add payload: %+v", lastAdd)
	}
	// Add with --groups JSON
	lastAdd = api.NamePoolAdd{}
	if code, _, errOut := runCLI("utils", "names", "add", "--groups", `{"*":["Mio"],"claude":["Ren"]}`); code != 0 || lastNode != "" {
		t.Fatalf("add --groups: code=%d node=%q err=%q", code, lastNode, errOut)
	}
	if len(lastAdd.Groups["claude"]) != 1 || lastAdd.Groups["claude"][0] != "Ren" {
		t.Fatalf("groups payload: %+v", lastAdd)
	}
	// Remove with --node
	if code, out, errOut := runCLI("utils", "names", "remove", "--node", "StarFX-GServ", "Sora"); code != 0 || lastNode != "StarFX-GServ" || !strings.Contains(out, "node StarFX-GServ: removed 1") {
		t.Fatalf("remove: code=%d node=%q out=%q err=%q", code, lastNode, out, errOut)
	}
	if len(lastRemove.Names) != 1 || lastRemove.Names[0] != "Sora" {
		t.Fatalf("remove payload: %+v", lastRemove)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
