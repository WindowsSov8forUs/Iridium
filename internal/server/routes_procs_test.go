package server

import (
	"bufio"
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/prochost"
	"github.com/kumoSleeping/iridium/internal/store"
)

func TestProcsRoutesLifecycle(t *testing.T) {
	t.Parallel()
	l := start(t)

	// Initial list succeeds and returns empty procs slice.
	var snap api.ProcsSnapshot
	l.want(200, "socket", "GET", "/v1/internal/procs?history=1", nil, &snap)

	// Create a managed service that prints a line and stays alive until stdin closes.
	var created api.ManagedProc
	l.want(200, "socket", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:      "svc-echo",
		Name:    "Echo Service",
		Argv:    []string{"/bin/sh", "-c", "echo proc-started; echo proc-err >&2; cat"},
		Cwd:     t.TempDir(),
		Restart: "no",
	}, &created)
	if created.ID != "svc-echo" || created.Kind != "service" || created.State != "running" {
		t.Fatalf("unexpected created proc: %+v", created)
	}
	t.Cleanup(func() {
		l.do("socket", "DELETE", "/v1/internal/procs/svc-echo", nil, nil)
	})

	// Wait for stdout/stderr logs to appear.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var logs api.ProcLogs
		l.want(200, "socket", "GET", "/v1/internal/procs/svc-echo/logs?tail=50", nil, &logs)
		if strings.Contains(logs.Out, "proc-started") && strings.Contains(logs.Err, "proc-err") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("logs did not contain expected output: %+v", logs)
		}
		time.Sleep(40 * time.Millisecond)
	}

	// Patch name and restart policy.
	newName := "Echo Renamed"
	pol := "on-failure"
	var patched api.ManagedProc
	l.want(200, "socket", "PATCH", "/v1/internal/procs/svc-echo", api.ProcPatch{
		Name:    &newName,
		Restart: &pol,
	}, &patched)
	if patched.Name != "Echo Renamed" || patched.Restart != "on-failure" {
		t.Fatalf("unexpected patched proc: %+v", patched)
	}

	// Stop, then start, then restart.
	var stopped api.ManagedProc
	l.want(200, "socket", "POST", "/v1/internal/procs/svc-echo/stop", nil, &stopped)
	if stopped.State != "stopped" {
		t.Fatalf("expected stopped, got %+v", stopped)
	}
	var started api.ManagedProc
	l.want(200, "socket", "POST", "/v1/internal/procs/svc-echo/start", nil, &started)
	if started.State != "running" || started.PID <= 0 {
		t.Fatalf("expected running with PID, got %+v", started)
	}

	// List includes the service.
	snap = api.ProcsSnapshot{}
	l.want(200, "socket", "GET", "/v1/internal/procs", nil, &snap)
	found := false
	for _, p := range snap.Procs {
		if p.ID == "svc-echo" && p.Name == "Echo Renamed" && p.State == "running" {
			found = true
		}
	}
	if !found {
		t.Fatalf("svc-echo not found in snapshot: %+v", snap.Procs)
	}

	// Clear-agents endpoint works even when zero agents are live.
	var cleared api.ClearAgentsReply
	l.want(200, "socket", "POST", "/v1/internal/procs/clear-agents", api.ClearAgentsRequest{}, &cleared)
	if !cleared.OK || cleared.Stopped != 0 {
		t.Fatalf("unexpected clear-agents reply: %+v", cleared)
	}

	// Delete removes service cleanly.
	var del map[string]bool
	l.want(200, "socket", "DELETE", "/v1/internal/procs/svc-echo", nil, &del)
	if !del["ok"] {
		t.Fatalf("expected ok on delete: %+v", del)
	}
	l.want(404, "socket", "GET", "/v1/internal/procs/svc-echo/logs", nil, nil)

	// Self ("iridium") logs route serves buffered daemon logs.
	_, _ = prochost.SelfLog.Write([]byte("self-daemon-boot-ok\n"))
	var selfLogs api.ProcLogs
	l.want(200, "socket", "GET", "/v1/internal/procs/iridium/logs?tail=20", nil, &selfLogs)
	if !strings.Contains(selfLogs.Out, "self-daemon-boot-ok") {
		t.Fatalf("expected self daemon log in /procs/iridium/logs, got %+v", selfLogs)
	}
}

func TestProcsDetectStdinAndLogStream(t *testing.T) {
	t.Parallel()
	l := start(t)

	// 1. Detect project manifests in a directory.
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var det api.ProcDetectReply
	l.want(200, "socket", "POST", "/v1/internal/procs/detect", api.ProcDetectReq{Cwd: projDir}, &det)
	if len(det.Items) == 0 || det.Items[0].Port != 5173 {
		t.Fatalf("unexpected detect reply: %+v", det)
	}

	// 2. Start a console-mode service and verify stdin + SSE log stream.
	var created api.ManagedProc
	l.want(200, "socket", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:      "svc-console",
		Name:    "Console Echo",
		Mode:    "console",
		Argv:    []string{"/bin/sh", "-c", "echo boot-ok; while IFS= read -r line; do echo \"got:$line\"; [ \"$line\" = \"stop\" ] && exit 0; done"},
		Cwd:     projDir,
		StopCmd: "stop",
		Restart: "no",
	}, &created)
	if created.Mode != "console" || created.State != "running" {
		t.Fatalf("unexpected console proc: %+v", created)
	}
	t.Cleanup(func() {
		l.do("socket", "DELETE", "/v1/internal/procs/svc-console", nil, nil)
	})

	// Open SSE stream on Unix socket and assert we see the echoed stdin line.
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://unix/v1/internal/procs/svc-console/logs/stream?tail=50", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := l.sock.Do(req)
	if err != nil {
		t.Fatalf("SSE request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("SSE status=%d", resp.StatusCode)
	}

	// Send a line to stdin and confirm SSE delivers it.
	var stdinRes map[string]bool
	l.want(200, "socket", "POST", "/v1/internal/procs/svc-console/stdin", api.ProcStdin{Text: "hello-sse"}, &stdinRes)
	if !stdinRes["ok"] {
		t.Fatalf("unexpected stdin reply: %+v", stdinRes)
	}

	sc := bufio.NewScanner(resp.Body)
	seen := false
	for sc.Scan() {
		if strings.Contains(sc.Text(), "got:hello-sse") {
			seen = true
			break
		}
	}
	if !seen {
		t.Fatalf("SSE log stream did not deliver got:hello-sse (err=%v)", sc.Err())
	}
	cancel()

	// Graceful stop via StopCmd.
	var stopped api.ManagedProc
	l.want(200, "socket", "POST", "/v1/internal/procs/svc-console/stop", nil, &stopped)
	if stopped.State != "stopped" {
		t.Fatalf("expected stopped, got %+v", stopped)
	}

	// 3. relayFacts.ProcRef enforces host bash permission: authorized host gets live ProcRef, guest gets false.
	owner := l.s.webWho(l.s.meID(), "owner")
	ref, ok := (relayFacts{l.s}).ProcRef("sess-1", "svc-console", &owner)
	if !ok || ref.ID != "svc-console" || ref.Mode != "console" || ref.StopCmd != "stop" {
		t.Fatalf("expected ProcRef for host owner, got ok=%v ref=%+v", ok, ref)
	}
	guest := gate.Identity{Self: l.s.self, Login: "guest-login"}
	if _, ok := (relayFacts{l.s}).ProcRef("sess-1", "svc-console", &guest); ok {
		t.Fatalf("expected ProcRef denied for unprivileged guest")
	}
}

func TestProcsSecretPolicyAndMountValidation(t *testing.T) {
	t.Parallel()
	l := start(t)

	// 1. Mount validation errors propagate instead of silently succeeding.
	l.want(400, "socket", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:    "svc-bad-mount",
		Name:  "Bad Mount",
		Argv:  []string{"/bin/sh", "-c", "sleep 60"},
		Port:  18999,
		Mount: &api.ProcMount{Channel: "ch-1", Access: "bogus"},
	}, nil)
	l.want(400, "socket", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:    "svc-noport-mount",
		Name:  "No Port Mount",
		Argv:  []string{"/bin/sh", "-c", "sleep 60"},
		Mount: &api.ProcMount{Channel: "ch-1"},
	}, nil)
	l.want(400, "socket", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:    "svc-bad-guild",
		Name:  "Bad Guild Mount",
		Argv:  []string{"/bin/sh", "-c", "sleep 60"},
		Port:  18998,
		Mount: &api.ProcMount{Guild: "not-a-number"},
	}, nil)
	// Confirm rejected mount left no orphan service behind.
	l.want(404, "socket", "GET", "/v1/internal/procs/svc-bad-guild/logs", nil, nil)

	// 2. Mount does not clobber an unrelated webpage that happens to have id "wp-<procID>".
	var existing api.WebPage
	l.want(200, "socket", "POST", "/v1/internal/webpages", api.WebPageUpsert{
		ID:      "wp-svc-mount",
		Channel: "ch-other",
		Title:   "Existing Page",
		Kind:    "service",
		Port:    18111,
	}, &existing)
	var mounted api.ManagedProc
	l.want(200, "socket", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:    "svc-mount",
		Name:  "Mount Service",
		Argv:  []string{"/bin/sh", "-c", "sleep 60"},
		Port:  18222,
		Mount: &api.ProcMount{Channel: "ch-new", Title: "Mounted Page"},
	}, &mounted)
	t.Cleanup(func() {
		l.do("socket", "DELETE", "/v1/internal/procs/svc-mount", nil, nil)
	})
	var otherList api.WebPageList
	l.want(200, "socket", "GET", "/v1/internal/webpages?channel=ch-other", nil, &otherList)
	if len(otherList.Pages) != 1 || otherList.Pages[0].ID != "wp-svc-mount" || otherList.Pages[0].Title != "Existing Page" {
		t.Fatalf("unrelated webpage was clobbered: %+v", otherList.Pages)
	}
	var newList api.WebPageList
	l.want(200, "socket", "GET", "/v1/internal/webpages?channel=ch-new", nil, &newList)
	if len(newList.Pages) != 1 || newList.Pages[0].ProcID != "svc-mount" || newList.Pages[0].ID == "wp-svc-mount" {
		t.Fatalf("expected dedicated webpage mounted for svc-mount, got: %+v", newList.Pages)
	}
	serveURL := newList.Pages[0].ServeURL
	// Deleting the managed service must cascade-delete its mounted webpage and revoke its proxy token.
	l.want(200, "socket", "DELETE", "/v1/internal/procs/svc-mount", nil, nil)
	var afterDel api.WebPageList
	l.want(200, "socket", "GET", "/v1/internal/webpages?channel=ch-new", nil, &afterDel)
	if len(afterDel.Pages) != 0 {
		t.Fatalf("expected mounted webpage removed when service deleted, got: %+v", afterDel.Pages)
	}
	if serveURL != "" {
		req, _ := http.NewRequest("GET", l.base+serveURL, nil)
		resp, err := l.web.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected revoked webpage token to return 403, got %d", resp.StatusCode)
		}
	}

	// 3. Unknown secret is rejected with 422 at create time (no bypass).
	l.want(422, "socket", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:      "svc-missing-sec",
		Name:    "Missing Sec",
		Argv:    []string{"/bin/sh", "-c", "env"},
		Secrets: []string{"NO_SUCH_SECRET"},
	}, nil)

	// 4. Secret with Always=true triggers 202 approval card for an agent caller instead of bypassing.
	alwaysTrue := true
	l.want(200, "web", "PUT", "/v1/internal/secrets/TOP_SECRET_KEY", api.SetSecret{
		Value:  "super-confidential-value",
		Always: &alwaysTrue,
	}, nil)
	var pend api.Pending
	l.want(202, "agent-in:agent-sess-1", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:      "svc-sec-bypass",
		Name:    "Bypass",
		Argv:    []string{"/bin/sh", "-c", "sleep 60"},
		Secrets: []string{"TOP_SECRET_KEY"},
	}, &pend)
	if pend.Need.ID == "" || pend.Need.Kind != api.NeedSecretUse {
		t.Fatalf("expected NeedSecretUse pending card, got %+v", pend)
	}
	// Approve once and retry with Confirm -> succeeds.
	l.want(200, "socket", "POST", "/v1/internal/needs/"+pend.Need.ID, api.NeedAnswer{Allow: true}, nil)
	var approved api.ManagedProc
	l.want(200, "agent-in:agent-sess-1", "POST", "/v1/internal/procs", api.ProcSpec{
		ID:      "svc-sec-bypass",
		Name:    "Bypass",
		Argv:    []string{"/bin/sh", "-c", "sleep 60"},
		Secrets: []string{"TOP_SECRET_KEY"},
		Confirm: pend.Need.ID,
	}, &approved)
	t.Cleanup(func() {
		l.do("socket", "DELETE", "/v1/internal/procs/svc-sec-bypass", nil, nil)
	})
	if approved.ID != "svc-sec-bypass" {
		t.Fatalf("expected svc-sec-bypass after approval, got %+v", approved)
	}
	// Swapping argv, cwd, or env on a service that already holds an Always=true secret must re-trigger 202 approval.
	swapArgv := []string{"/bin/sh", "-c", "env"}
	l.want(202, "agent-in:agent-sess-1", "PATCH", "/v1/internal/procs/svc-sec-bypass", api.ProcPatch{
		Argv: &swapArgv,
	}, &pend)
	swapCwd := t.TempDir()
	l.want(202, "agent-in:agent-sess-1", "PATCH", "/v1/internal/procs/svc-sec-bypass", api.ProcPatch{
		Cwd: &swapCwd,
	}, &pend)
	swapEnv := map[string]string{"PATH": "/tmp"}
	l.want(202, "agent-in:agent-sess-1", "PATCH", "/v1/internal/procs/svc-sec-bypass", api.ProcPatch{
		Env: swapEnv,
	}, &pend)
}

func TestProcsCrossNodeRoutingAndSSEKeepalive(t *testing.T) {
	b, a := start(t), start(t)
	_ = a.s.st.Keep(serverNameKey, "NodeA")
	_, nodeA := pairBoth(t, a, b)

	qA := "?node=" + url.QueryEscape(b.s.nodeName(nodeA))

	// Create a service on NodeA by calling NodeB with ?node=NodeA.
	var created api.ManagedProc
	b.want(200, "web", "POST", "/v1/internal/procs"+qA, api.ProcSpec{
		ID:      "remote-svc",
		Name:    "Remote Echo",
		Argv:    []string{"/bin/sh", "-c", "echo remote-hello; sleep 60"},
		Cwd:     t.TempDir(),
		Restart: "no",
	}, &created)
	t.Cleanup(func() {
		a.do("socket", "DELETE", "/v1/internal/procs/remote-svc", nil, nil)
	})
	if created.ID != "remote-svc" || created.State != "running" {
		t.Fatalf("unexpected remote created proc: %+v", created)
	}

	// Verify it lives on NodeA and NOT on NodeB.
	var snapA, snapB api.ProcsSnapshot
	b.want(200, "web", "GET", "/v1/internal/procs"+qA, nil, &snapA)
	b.want(200, "web", "GET", "/v1/internal/procs", nil, &snapB)
	if !slices.ContainsFunc(snapA.Procs, func(p api.ManagedProc) bool { return p.ID == "remote-svc" }) {
		t.Fatalf("remote-svc missing on NodeA via ?node=: %+v", snapA.Procs)
	}
	if slices.ContainsFunc(snapB.Procs, func(p api.ManagedProc) bool { return p.ID == "remote-svc" }) {
		t.Fatalf("remote-svc unexpectedly created on NodeB: %+v", snapB.Procs)
	}

	// Verify SSE log stream emits keepalive comments and forwards via ?node=.
	oldKeepalive := procsSSEKeepalive
	procsSSEKeepalive = 60 * time.Millisecond
	defer func() { procsSSEKeepalive = oldKeepalive }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", b.base+"/v1/internal/procs/remote-svc/logs/stream?tail=20&node="+url.QueryEscape(b.s.nodeName(nodeA)), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := b.web.Do(req)
	if err != nil {
		t.Fatalf("cross-node SSE stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("cross-node SSE status = %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	gotKeepalive := false
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), ": keepalive") {
			gotKeepalive = true
			break
		}
	}
	if !gotKeepalive {
		t.Fatalf("expected : keepalive comment on SSE log stream (err=%v)", sc.Err())
	}
	cancel()

	// Delete remote service via ?node=NodeA.
	b.want(200, "web", "DELETE", "/v1/internal/procs/remote-svc"+qA, nil, nil)
}

func TestProcsOwnershipProtection(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)

	master := l.addGuest("kumo-master")
	memberB := l.addGuest("member-b")
	memberC := l.addGuest("member-c")
	restricted := l.addGuest("restricted-u")
	l.want(200, "socket", "PUT", "/v1/internal/machines/host/master", api.SetMaster{Who: l.s.personID(master)}, nil)
	if err := l.s.setHostAccess(memberB, store.Access{Admin: true, Bash: true, All: true, Harness: []string{api.AllHarness}}); err != nil {
		t.Fatal(err)
	}
	if err := l.s.setHostAccess(memberC, store.Access{Admin: true, Bash: true, All: true, Harness: []string{api.AllHarness}}); err != nil {
		t.Fatal(err)
	}
	if err := l.s.setHostAccess(restricted, store.Access{All: true}); err != nil {
		t.Fatal(err)
	}

	// Restricted user cannot even list procs.
	if code := l.asLogin(l.s.webToken, restricted, "GET", "/v1/internal/procs", nil, nil); code != 403 {
		t.Fatalf("restricted GET /procs = %d, want 403", code)
	}

	// 1. Master creates a personal VNC service with private env & port.
	var created api.ManagedProc
	if code := l.asLogin(l.s.webToken, master, "POST", "/v1/internal/procs", api.ProcSpec{
		ID:      "kumo-vnc",
		Name:    "Kumo VNC",
		Argv:    []string{"/bin/sh", "-c", "echo vnc-ready; cat"},
		Cwd:     t.TempDir(),
		Env:     map[string]string{"VNC_TOKEN": "private-val"},
		StopCmd: "quit",
		Port:    19608,
		Restart: "no",
	}, &created); code != 200 {
		t.Fatalf("master create proc = %d", code)
	}
	t.Cleanup(func() {
		l.do("socket", "DELETE", "/v1/internal/procs/kumo-vnc", nil, nil)
	})
	if created.Owner != master || !created.CanManage || created.Env["VNC_TOKEN"] != "private-val" {
		t.Fatalf("unexpected master proc: %+v", created)
	}

	// memberB can see kumo-vnc's telemetry/status in list, but CanManage=false and sensitive fields are redacted.
	var snapB api.ProcsSnapshot
	if code := l.asLogin(l.s.webToken, memberB, "GET", "/v1/internal/procs", nil, &snapB); code != 200 {
		t.Fatalf("memberB GET /procs = %d", code)
	}
	var seenB *api.ManagedProc
	for i := range snapB.Procs {
		if snapB.Procs[i].ID == "kumo-vnc" {
			seenB = &snapB.Procs[i]
			break
		}
	}
	if seenB == nil {
		t.Fatalf("memberB should see kumo-vnc in procs list: %+v", snapB.Procs)
	}
	if seenB.CanManage || seenB.Owner != master || seenB.OwnerName == "" {
		t.Fatalf("unexpected memberB ownership fields: %+v", *seenB)
	}
	if len(seenB.Env) != 0 || len(seenB.Argv) != 0 || seenB.Cwd != "" || seenB.Dir != "" || seenB.StopCmd != "" {
		t.Fatalf("sensitive proc fields leaked to non-owner memberB: %+v", *seenB)
	}

	// memberB is refused on every mutation, log read, overwrite, and webpage mount referencing kumo-vnc.
	newName := "hijack"
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{"POST", "/v1/internal/procs/kumo-vnc/stop", nil},
		{"POST", "/v1/internal/procs/kumo-vnc/start", nil},
		{"POST", "/v1/internal/procs/kumo-vnc/restart", nil},
		{"PATCH", "/v1/internal/procs/kumo-vnc", api.ProcPatch{Name: &newName}},
		{"POST", "/v1/internal/procs/kumo-vnc/stdin", api.ProcStdin{Text: "quit"}},
		{"GET", "/v1/internal/procs/kumo-vnc/logs", nil},
		{"GET", "/v1/internal/procs/kumo-vnc/logs/stream", nil},
		{"DELETE", "/v1/internal/procs/kumo-vnc", nil},
		{"POST", "/v1/internal/procs", api.ProcSpec{ID: "kumo-vnc", Name: "Overwrite", Argv: []string{"/bin/sh", "-c", "sleep 10"}}},
		{"POST", "/v1/internal/webpages", api.WebPageUpsert{Channel: "ch-x", Title: "Steal VNC", Kind: "service", ProcID: "kumo-vnc", Access: "all"}},
	} {
		if code := l.asLogin(l.s.webToken, memberB, tc.method, tc.path, tc.body, nil); code != 403 {
			t.Fatalf("memberB %s %s = %d, want 403", tc.method, tc.path, code)
		}
	}

	// relayFacts.ProcRef blocks handover injection for non-owner memberB, allows master.
	idB := l.s.webWho(memberB, "member-b")
	if _, ok := (relayFacts{l.s}).ProcRef("sess-b", "kumo-vnc", &idB); ok {
		t.Fatalf("ProcRef should deny non-owner memberB")
	}
	idM := l.s.webWho(master, "kumo-master")
	if ref, ok := (relayFacts{l.s}).ProcRef("sess-m", "kumo-vnc", &idM); !ok || ref.ID != "kumo-vnc" {
		t.Fatalf("ProcRef should allow master, got ok=%v ref=%+v", ok, ref)
	}

	// 2. memberB creates its own service: memberB and Master can manage, memberC cannot.
	var procB api.ManagedProc
	if code := l.asLogin(l.s.webToken, memberB, "POST", "/v1/internal/procs", api.ProcSpec{
		ID:      "member-b-svc",
		Name:    "Member B Service",
		Argv:    []string{"/bin/sh", "-c", "echo b-ok; cat"},
		Cwd:     t.TempDir(),
		Restart: "no",
	}, &procB); code != 200 {
		t.Fatalf("memberB create own proc = %d", code)
	}
	t.Cleanup(func() {
		l.do("socket", "DELETE", "/v1/internal/procs/member-b-svc", nil, nil)
	})
	if procB.Owner != memberB || !procB.CanManage {
		t.Fatalf("unexpected memberB proc: %+v", procB)
	}

	if code := l.asLogin(l.s.webToken, memberC, "POST", "/v1/internal/procs/member-b-svc/stop", nil, nil); code != 403 {
		t.Fatalf("memberC stop memberB proc = %d, want 403", code)
	}
	if code := l.asLogin(l.s.webToken, memberC, "GET", "/v1/internal/procs/member-b-svc/logs", nil, nil); code != 403 {
		t.Fatalf("memberC logs memberB proc = %d, want 403", code)
	}
	if code := l.asLogin(l.s.webToken, memberB, "GET", "/v1/internal/procs/member-b-svc/logs", nil, nil); code != 200 {
		t.Fatalf("memberB own logs = %d, want 200", code)
	}
	if code := l.asLogin(l.s.webToken, master, "DELETE", "/v1/internal/procs/member-b-svc", nil, nil); code != 200 {
		t.Fatalf("master delete memberB proc = %d, want 200", code)
	}
}

func TestProcsPersistentAndClearServices(t *testing.T) {
	t.Parallel()
	l := start(t)

	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	master := l.addGuest("clear-master")
	member := l.addGuest("clear-member")
	l.want(200, "socket", "PUT", "/v1/internal/machines/host/master", api.SetMaster{Who: l.s.personID(master)}, nil)
	if err := l.s.setHostAccess(member, store.Access{Admin: true, Bash: true, All: true, Harness: []string{api.AllHarness}}); err != nil {
		t.Fatal(err)
	}

	falseVal, trueVal := false, true
	mk := func(who, id string, startNow, persistent bool) api.ManagedProc {
		var out api.ManagedProc
		spec := api.ProcSpec{
			ID:      id,
			Name:    id,
			Argv:    []string{"/bin/sh", "-c", "sleep 30"},
			Cwd:     t.TempDir(),
			Restart: "no",
			Start:   &startNow,
		}
		if persistent {
			spec.Persistent = &trueVal
		}
		if code := l.asLogin(l.s.webToken, who, "POST", "/v1/internal/procs", spec, &out); code != 200 {
			t.Fatalf("create %s = %d", id, code)
		}
		t.Cleanup(func() {
			l.do("socket", "DELETE", "/v1/internal/procs/"+id, nil, nil)
		})
		return out
	}

	// Default service is temporary (persistent=false).
	mTempStopped := mk(master, "m-temp-stopped", false, false)
	if mTempStopped.Persistent || mTempStopped.State != "stopped" {
		t.Fatalf("unexpected m-temp-stopped: %+v", mTempStopped)
	}
	mTempRunning := mk(master, "m-temp-running", true, false)
	if mTempRunning.Persistent || mTempRunning.State != "running" {
		t.Fatalf("unexpected m-temp-running: %+v", mTempRunning)
	}
	mKeepStopped := mk(master, "m-keep-stopped", false, true)
	if !mKeepStopped.Persistent || mKeepStopped.State != "stopped" {
		t.Fatalf("unexpected m-keep-stopped: %+v", mKeepStopped)
	}
	memTempStopped := mk(member, "mem-temp-stopped", false, false)
	if memTempStopped.Owner != member || memTempStopped.Persistent {
		t.Fatalf("unexpected mem-temp-stopped: %+v", memTempStopped)
	}

	// Toggle persistent via PATCH and verify persistence.
	var patched api.ManagedProc
	if code := l.asLogin(l.s.webToken, master, "PATCH", "/v1/internal/procs/m-keep-stopped", api.ProcPatch{Persistent: &falseVal}, &patched); code != 200 || patched.Persistent {
		t.Fatalf("patch persistent=false failed: code=%d proc=%+v", code, patched)
	}
	if code := l.asLogin(l.s.webToken, master, "PATCH", "/v1/internal/procs/m-keep-stopped", api.ProcPatch{Persistent: &trueVal}, &patched); code != 200 || !patched.Persistent {
		t.Fatalf("patch persistent=true failed: code=%d proc=%+v", code, patched)
	}

	// Member clearing services only removes member's own stopped temporary service, never master's.
	var cleared api.ClearServicesReply
	if code := l.asLogin(l.s.webToken, member, "POST", "/v1/internal/procs/clear-services", nil, &cleared); code != 200 {
		t.Fatalf("member clear-services = %d", code)
	}
	if !cleared.OK || cleared.Removed != 1 {
		t.Fatalf("member clear-services = %+v, want removed=1", cleared)
	}
	l.want(404, "socket", "GET", "/v1/internal/procs/mem-temp-stopped/logs", nil, nil)
	l.want(200, "socket", "GET", "/v1/internal/procs/m-temp-stopped/logs", nil, nil)

	// Master clearing services removes master's stopped temporary service, keeps running temporary and stopped persistent.
	cleared = api.ClearServicesReply{}
	if code := l.asLogin(l.s.webToken, master, "POST", "/v1/internal/procs/clear-services", nil, &cleared); code != 200 {
		t.Fatalf("master clear-services = %d", code)
	}
	if !cleared.OK || cleared.Removed != 1 {
		t.Fatalf("master clear-services = %+v, want removed=1", cleared)
	}
	l.want(404, "socket", "GET", "/v1/internal/procs/m-temp-stopped/logs", nil, nil)
	l.want(200, "socket", "GET", "/v1/internal/procs/m-temp-running/logs", nil, nil)
	l.want(200, "socket", "GET", "/v1/internal/procs/m-keep-stopped/logs", nil, nil)
}
