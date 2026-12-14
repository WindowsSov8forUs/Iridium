package agy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/agent"
)

func TestOpenMountsMCPOnlyAndKeepsFSDisabled(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	prog := filepath.Join(t.TempDir(), "agy")
	_ = os.WriteFile(prog, nil, 0o700)
	if _, err := r.d.Spawn(agent.SpawnOptions{
		Session: "s1",
		Cwd:     "/w",
		Program: prog,
		Env:     []string{"IRIDIUM_SOCKET=/tmp/ir.sock", "IRIDIUM_URL=http://127.0.0.1:7810", "IRIDIUM_TOKEN=tok"},
	}); err != nil {
		t.Fatal(err)
	}
	r.d.Attach(r.write, 1)
	init := r.next("initialize")
	caps := init["params"].(map[string]any)["clientCapabilities"].(map[string]any)
	fsCaps := caps["fs"].(map[string]any)
	if fsCaps["readTextFile"] != false || fsCaps["writeTextFile"] != false {
		t.Fatalf("expected fs capabilities false, got %+v", fsCaps)
	}
	r.answer(init, `{"protocolVersion":1,"agentInfo":{"version":"1.5.17"}}`)
	nw := r.next("session/new")
	servers := nw["params"].(map[string]any)["mcpServers"].([]any)
	if len(servers) != 1 {
		t.Fatalf("expected 1 mcpServer, got %+v", servers)
	}
	srv := servers[0].(map[string]any)
	if srv["name"] != "ir" || srv["command"] != "ir" {
		t.Fatalf("unexpected mcpServer: %+v", srv)
	}
	args := srv["args"].([]any)
	if len(args) != 2 || args[0] != "_file" || args[1] != "mcp" {
		t.Fatalf("unexpected mcpServer args: %+v", args)
	}
	envMap := map[string]string{}
	for _, item := range srv["env"].([]any) {
		m := item.(map[string]any)
		envMap[m["name"].(string)] = m["value"].(string)
	}
	if envMap["IRIDIUM_SESSION"] != "s1" || envMap["IRIDIUM_SOCKET"] != "/tmp/ir.sock" || envMap["IRIDIUM_URL"] != "http://127.0.0.1:7810" || envMap["IRIDIUM_TOKEN"] != "tok" {
		t.Fatalf("unexpected mcpServer env: %+v", envMap)
	}
	r.answer(nw, `{"sessionId":"a1"}`)

	// Any incoming fs/* request must be refused with -32601 (never touching daemon host disk).
	r.feed(`{"jsonrpc":"2.0","id":"fs-1","method":"fs/read_text_file","params":{"path":"/etc/passwd"}}`)
	var refused map[string]any
	for {
		refused = <-r.out
		if refused["id"] == "fs-1" {
			break
		}
	}
	errObj, _ := refused["error"].(map[string]any)
	if errObj == nil || errObj["code"] != float64(-32601) {
		t.Fatalf("expected -32601 refusal for fs/read_text_file, got %+v", refused)
	}
}

func TestProbeSkipsMCPServers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	prog := filepath.Join(t.TempDir(), "agy")
	_ = os.WriteFile(prog, nil, 0o700)
	if _, err := r.d.Spawn(agent.SpawnOptions{
		Probe:   true,
		Session: "probe-1",
		Cwd:     "/w",
		Program: prog,
	}); err != nil {
		t.Fatal(err)
	}
	r.d.Attach(r.write, 1)
	r.answer(r.next("initialize"), `{"protocolVersion":1,"agentInfo":{"version":"1.5.17"}}`)
	nw := r.next("session/new")
	servers := nw["params"].(map[string]any)["mcpServers"].([]any)
	if len(servers) != 0 {
		t.Fatalf("probe should not mount mcpServers, got %+v", servers)
	}
	r.answer(nw, `{"sessionId":"p1"}`)
}
