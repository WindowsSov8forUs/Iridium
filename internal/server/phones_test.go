package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ipo"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
)

type fakeADB struct {
	calls atomic.Int64
}

func (f *fakeADB) run(_ context.Context, _ string, args ...string) (string, error) {
	f.calls.Add(1)
	if len(args) >= 2 && args[0] == "devices" {
		return "List of devices attached\nemu-1\tdevice model:Pixel_8\n", nil
	}
	if len(args) >= 4 && args[0] == "-s" && args[2] == "shell" {
		return "34\n14\nPixel 8\n", nil
	}
	return "", nil
}

func TestPhonesPermissionsAndZeroCommand(t *testing.T) {
	w := newAccessWorld(t)
	if w.local == nil {
		w.local = map[byte]string{}
	}
	w.local['S'] = w.l.addGuest("pcadmin")
	w.local['N'] = w.l.addGuest("pcuser")
	if err := w.l.s.setHostAccess(w.local['S'], store.Access{Admin: true, Bash: true, All: true, Harness: []string{}}); err != nil {
		t.Fatal(err)
	}
	if err := w.l.s.setHostAccess(w.local['N'], store.Access{Bash: true, All: true, Harness: []string{}}); err != nil {
		t.Fatal(err)
	}
	adb := &fakeADB{}
	w.l.s.adbExecFor = func(string) adbExec { return adb }

	// Computer Master is kumo (M); computer roster admin is S; eligible user is N; guest G has no bash.
	if _, err := w.l.s.gate().SetOwner(w.pc.App.ID, w.kumo); err != nil {
		t.Fatal(err)
	}
	pcAdmin := store.Access{Admin: true, Bash: true, All: true, Harness: []string{}}
	if err := w.l.s.st.ChangeAccess(w.pc.App.ID, w.l.s.personID(w.login('S')), w.l.s.personID(w.kumo), &pcAdmin); err != nil {
		t.Fatal(err)
	}
	pcBash := store.Access{Bash: true, All: true, Harness: []string{}}
	if err := w.l.s.st.ChangeAccess(w.pc.App.ID, w.l.s.personID(w.login('N')), w.l.s.personID(w.kumo), &pcBash); err != nil {
		t.Fatal(err)
	}

	mustJSON := func(code int, raw string, out any) {
		t.Helper()
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			t.Fatalf("decode %d %s: %v", code, raw, err)
		}
	}

	// Bidirectional name uniqueness and duplicate (machine, serial) UNIQUE constraint.
	code, raw := w.do('M', "POST", "/v1/internal/phones", []byte(`{"machine":"`+w.pc.App.ID+`","serial":"emu-1","name":"pc"}`), "application/json")
	if code != http.StatusConflict || !strings.Contains(raw, `"name_taken"`) {
		t.Fatalf("phone taking computer name: want 409 name_taken, got %d %s", code, raw)
	}
	var pReady api.Phone
	code, raw = w.do('S', "POST", "/v1/internal/phones", []byte(`{"machine":"`+w.pc.App.ID+`","serial":"emu-1","name":"ReadyPhone"}`), "application/json")
	if code != http.StatusOK {
		t.Fatalf("roster admin add phone: %d %s", code, raw)
	}
	mustJSON(code, raw, &pReady)
	if _, err := w.l.s.gate().CheckName("ReadyPhone", gate.TypeComputer); err == nil {
		t.Fatal("expected computer name check to reject existing phone name")
	}
	if code, raw := w.do('S', "POST", "/v1/internal/phones", []byte(`{"machine":"`+w.pc.App.ID+`","serial":"emu-1","name":"DupPhone"}`), "application/json"); code != http.StatusConflict || !strings.Contains(raw, `"phone_taken"`) {
		t.Fatalf("duplicate serial: want 409 phone_taken, got %d %s", code, raw)
	}

	// Rename-only PATCH executes zero adb commands and omits state.
	adb.calls.Store(0)
	var renamed api.Phone
	code, raw = w.do('S', "PATCH", "/v1/internal/phones/"+pReady.ID, []byte(`{"name":"Renamed"}`), "application/json")
	if code != http.StatusOK {
		t.Fatalf("rename phone: %d %s", code, raw)
	}
	mustJSON(code, raw, &renamed)
	if adb.calls.Load() != 0 || renamed.State != "" {
		t.Fatalf("rename should run 0 adb calls and omit state, got calls=%d state=%q", adb.calls.Load(), renamed.State)
	}

	// Unauthorized callers (N, G, A) trigger zero adb calls across all routes.
	adb.calls.Store(0)
	for _, caller := range []byte{'N', 'G', 'A'} {
		if code, _ := w.do(caller, "GET", "/v1/internal/phones", nil, ""); code != http.StatusOK && code != http.StatusForbidden {
			t.Fatalf("caller %c GET phones: %d", caller, code)
		}
		if code, _ := w.do(caller, "GET", "/v1/internal/phones/attached?machine="+w.pc.App.ID, nil, ""); code != http.StatusForbidden {
			t.Fatalf("caller %c GET attached: want 403, got %d", caller, code)
		}
		if code, _ := w.do(caller, "POST", "/v1/internal/phones", []byte(`{"machine":"`+w.pc.App.ID+`","serial":"x1","name":"Bad"}`), "application/json"); code != http.StatusForbidden {
			t.Fatalf("caller %c POST phones: want 403, got %d", caller, code)
		}
		if code, _ := w.do(caller, "PATCH", "/v1/internal/phones/"+pReady.ID, []byte(`{"name":"X"}`), "application/json"); code != http.StatusForbidden {
			t.Fatalf("caller %c PATCH phones: want 403, got %d", caller, code)
		}
		if code, _ := w.do(caller, "DELETE", "/v1/internal/phones/"+pReady.ID, nil, ""); code != http.StatusForbidden {
			t.Fatalf("caller %c DELETE phones: want 403, got %d", caller, code)
		}
	}
	if n := adb.calls.Load(); n != 0 {
		t.Fatalf("unauthorized requests ran %d adb commands, want 0", n)
	}

	// Computer roster admin (S) has manage=true, use=false before grant and cannot edit self.
	code, raw = w.do('S', "GET", "/v1/internal/phones", nil, "")
	var sList api.Phones
	mustJSON(code, raw, &sList)
	if len(sList.Phones) != 1 || sList.Phones[0].Use || !sList.Phones[0].Manage {
		t.Fatalf("computer roster admin should have manage=true, use=false: %+v", sList.Phones)
	}
	if code, _ := w.do('S', "PUT", grantPath(store.PhoneMachine(pReady.ID), w.l.s.personID(w.login('S'))), []byte(`{"bash":true}`), "application/json"); code != http.StatusForbidden {
		t.Fatalf("roster admin editing self on phone: want 403, got %d", code)
	}

	// Ineligible user (G) and wildcard rejected.
	if code, _ := w.do('S', "PUT", grantPath(store.PhoneMachine(pReady.ID), w.l.s.personID(w.login('G'))), []byte(`{"bash":true}`), "application/json"); code != http.StatusForbidden {
		t.Fatalf("adding ineligible guest to phone: want 403, got %d", code)
	}
	if code, _ := w.do('S', "PUT", grantPath(store.PhoneMachine(pReady.ID), w.l.s.self+"/*"), []byte(`{"bash":true}`), "application/json"); code != http.StatusForbidden && code != http.StatusUnprocessableEntity {
		t.Fatalf("adding wildcard to phone: want 403/422, got %d", code)
	}

	// Grant N -> visible; revoke N's computer bash -> hidden with 0 adb calls; restore -> visible again.
	nID := w.l.s.personID(w.login('N'))
	if code, raw := w.do('S', "PUT", grantPath(store.PhoneMachine(pReady.ID), nID), []byte(`{"bash":true}`), "application/json"); code != http.StatusOK {
		t.Fatalf("grant N on phone: %d %s", code, raw)
	}
	var list api.Phones
	code, raw = w.do('N', "GET", "/v1/internal/phones", nil, "")
	mustJSON(code, raw, &list)
	if len(list.Phones) != 1 || list.Phones[0].ID != pReady.ID {
		t.Fatalf("N should see granted phone: %+v", list.Phones)
	}
	if err := w.l.s.st.ChangeAccess(w.pc.App.ID, nID, w.l.s.personID(w.kumo), nil); err != nil {
		t.Fatal(err)
	}
	adb.calls.Store(0)
	list = api.Phones{}
	code, raw = w.do('N', "GET", "/v1/internal/phones", nil, "")
	mustJSON(code, raw, &list)
	if len(list.Phones) != 0 || adb.calls.Load() != 0 {
		t.Fatalf("revoked N should see 0 phones with 0 adb calls, got %d / %d", len(list.Phones), adb.calls.Load())
	}
	if code, _ := w.do('N', "GET", "/v1/internal/machines/"+store.PhoneMachine(pReady.ID)+"/access", nil, ""); code != http.StatusForbidden {
		t.Fatalf("revoked N reading phone access: want 403, got %d", code)
	}
	if err := w.l.s.st.ChangeAccess(w.pc.App.ID, nID, w.l.s.personID(w.kumo), &pcBash); err != nil {
		t.Fatal(err)
	}
	list = api.Phones{}
	code, raw = w.do('N', "GET", "/v1/internal/phones", nil, "")
	mustJSON(code, raw, &list)
	if len(list.Phones) != 1 || list.Phones[0].ID != pReady.ID {
		t.Fatalf("restored N should see granted phone again: %+v", list.Phones)
	}

	// Cross-node Link members on a host phone: L (bash) eligible and allowed; K (no bash) 403.
	lID := w.l.s.loginID(w.peer.App.ID, "mio")
	kID := w.l.s.loginID(w.peer.App.ID, "reader")
	lGrant := store.Access{Admin: true, Bash: true, All: true, Harness: []string{api.AllHarness}}
	kGrant := store.Access{Guilds: []int64{w.groupA}, Harness: []string{api.AllHarness}}
	if err := w.l.s.st.ChangeAccess("link:peerlink", lID, "", &lGrant); err != nil {
		t.Fatal(err)
	}
	if err := w.l.s.st.ChangeAccess("link:peerlink", kID, "", &kGrant); err != nil {
		t.Fatal(err)
	}
	var hostPhone api.Phone
	code, raw = w.do('M', "POST", "/v1/internal/phones", []byte(`{"machine":"host","serial":"host-ser-1","name":"HostPhone"}`), "application/json")
	if code != http.StatusOK {
		t.Fatalf("create host phone: %d %s", code, raw)
	}
	mustJSON(code, raw, &hostPhone)
	var hostAccess api.MachineAccess
	code, raw = w.do('M', "GET", "/v1/internal/machines/"+store.PhoneMachine(hostPhone.ID)+"/access", nil, "")
	mustJSON(code, raw, &hostAccess)
	hasL, hasK := false, false
	for _, e := range hostAccess.Eligible {
		if e == lID {
			hasL = true
		}
		if e == kID {
			hasK = true
		}
	}
	if !hasL || hasK {
		t.Fatalf("host phone eligible want L=true K=false, got %v", hostAccess.Eligible)
	}
	if code, raw := w.do('M', "PUT", grantPath(store.PhoneMachine(hostPhone.ID), lID), []byte(`{"bash":true}`), "application/json"); code != http.StatusOK {
		t.Fatalf("grant cross-node L on host phone: %d %s", code, raw)
	}
	if code, _ := w.do('M', "PUT", grantPath(store.PhoneMachine(hostPhone.ID), kID), []byte(`{"bash":true}`), "application/json"); code != http.StatusForbidden {
		t.Fatalf("grant restricted cross-node K on host phone: want 403, got %d", code)
	}
}

func TestPhoneFollowsComputerTransferAndDelete(t *testing.T) {
	w := newAccessWorld(t)
	if w.local == nil {
		w.local = map[byte]string{}
	}
	w.local['N'] = w.l.addGuest("pcuser")
	if err := w.l.s.setHostAccess(w.local['N'], store.Access{Bash: true, All: true, Harness: []string{}}); err != nil {
		t.Fatal(err)
	}
	w.l.s.adbExecFor = func(string) adbExec { return &fakeADB{} }

	if _, err := w.l.s.gate().SetOwner(w.pc.App.ID, w.kumo); err != nil {
		t.Fatal(err)
	}
	nID := w.l.s.personID(w.login('N'))
	pcBash := store.Access{Bash: true, All: true, Harness: []string{}}
	if err := w.l.s.st.ChangeAccess(w.pc.App.ID, nID, w.l.s.personID(w.kumo), &pcBash); err != nil {
		t.Fatal(err)
	}

	var p api.Phone
	code, raw := w.do('M', "POST", "/v1/internal/phones", []byte(`{"machine":"`+w.pc.App.ID+`","serial":"ser-1","name":"TransferMe"}`), "application/json")
	if code != http.StatusOK {
		t.Fatalf("create phone: %d %s", code, raw)
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if code, raw := w.do('M', "PUT", grantPath(store.PhoneMachine(p.ID), nID), []byte(`{"bash":true}`), "application/json"); code != http.StatusOK {
		t.Fatalf("grant phone: %d %s", code, raw)
	}
	if code, _ := w.do('M', "PUT", "/v1/internal/machines/"+store.PhoneMachine(p.ID)+"/master", []byte(`{"who":"`+nID+`"}`), "application/json"); code != http.StatusBadRequest {
		t.Fatalf("phone master transfer: want 400, got %d", code)
	}
	if code, raw := w.do('M', "PUT", "/v1/internal/machines/"+w.pc.App.ID+"/master", []byte(`{"who":"`+nID+`"}`), "application/json"); code != http.StatusOK {
		t.Fatalf("computer transfer: %d %s", code, raw)
	}
	pa, err := w.l.s.st.AccessList(store.PhoneMachine(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	if pa.Master != nID || len(pa.Users) != 0 {
		t.Fatalf("after transfer: phone master=%q users=%v, want %q and empty", pa.Master, pa.Users, nID)
	}
	if code, raw := w.do('N', "DELETE", "/v1/internal/apps/"+w.pc.App.ID, nil, ""); code != http.StatusOK {
		t.Fatalf("delete computer: %d %s", code, raw)
	}
	if _, err := w.l.s.st.Phone(p.ID); err == nil {
		t.Fatal("expected phone to be deleted with its computer")
	}
	pa, err = w.l.s.st.AccessList(store.PhoneMachine(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	if len(pa.Users) != 0 || pa.Master != "" {
		t.Fatalf("expected phone roster cleared after computer delete, got %+v", pa)
	}
}

func TestADBCommonFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX host fallback test")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "Android", "Sdk", "platform-tools")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	adbBin := filepath.Join(binDir, "adb")
	if err := os.WriteFile(adbBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", dir)
	got, err := resolveHostADB("")
	if err != nil || got != adbBin {
		t.Fatalf("auto fallback: got (%q, %v), want (%q, nil)", got, err, adbBin)
	}
	if _, err := resolveHostADB(filepath.Join(dir, "missing-adb")); !errors.Is(err, errNoADB) {
		t.Fatalf("explicit missing path: got %v, want errNoADB", err)
	}
	if sh := remoteADBLine("linux", "", "shell", "echo a'b c"); !strings.Contains(sh, `"$HOME/"'Android/Sdk/platform-tools/adb'`) || !strings.Contains(sh, `'echo a'\''b c'`) {
		t.Fatalf("unexpected posix line: %s", sh)
	}
	if ps := remoteADBLine("windows", "", "shell", "echo a'b c"); !strings.Contains(ps, "Test-Path -LiteralPath $x -PathType Leaf") || !strings.Contains(ps, "'echo a''b c'") {
		t.Fatalf("unexpected ps line: %s", ps)
	}
	if shExp := remoteADBLine("linux", "/opt/my dir/it's/adb", "devices"); !strings.Contains(shExp, `'/opt/my dir/it'\''s/adb'`) || strings.Contains(shExp, "$HOME") {
		t.Fatalf("unexpected explicit posix line: %s", shExp)
	}
	if psExp := remoteADBLine("windows", `C:\my dir\it's\adb.exe`, "devices"); !strings.Contains(psExp, `'C:\my dir\it''s\adb.exe'`) || strings.Contains(psExp, "LOCALAPPDATA") {
		t.Fatalf("unexpected explicit ps line: %s", psExp)
	}
}

type aliasPhoneRunner struct {
	mu         sync.Mutex
	lastSerial string
	jpegB64    string
}

func (r *aliasPhoneRunner) Run(_ context.Context, _ string, args ...string) (string, error) {
	r.mu.Lock()
	if len(args) >= 2 && args[0] == "-s" {
		r.lastSerial = args[1]
	}
	r.mu.Unlock()
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "getprop ro.product.cpu.abi") {
		return "arm64-v8a\n", nil
	}
	if len(args) >= 4 && strings.HasPrefix(args[3], "echo ") && strings.HasSuffix(args[3], " | base64 -d | sh") {
		b64 := strings.TrimSuffix(strings.TrimPrefix(args[3], "echo "), " | base64 -d | sh")
		if decoded, err := base64.StdEncoding.DecodeString(b64); err == nil && strings.Contains(string(decoded), "IPO_INPUT_OK") {
			return "IPO_INPUT_OK\n", nil
		}
	}
	return "IPO_CUR_SIZE:720x1600\nIPO_FRONT_PKG:com.test\nIPO_FOCUS_WIN:w1\nIPO_HELPER_OK\n" +
		`{"origW":720,"origH":1600,"outW":2,"outH":2,"captures":1,"settled":true,"marks":[]}` + "\n" + r.jpegB64 + "\n", nil
}

func (r *aliasPhoneRunner) RunStream(ctx context.Context, _ io.Writer, _ string, _ ...string) error {
	<-ctx.Done()
	return ctx.Err()
}

func (r *aliasPhoneRunner) PushHelper(context.Context, string, string, []byte, string) error {
	return nil
}

func (r *aliasPhoneRunner) serial() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastSerial
}

func tinyJPEGB64(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestPhoneAliases(t *testing.T) {
	w := newAccessWorld(t)
	adb := &fakeADB{}
	w.l.s.adbExecFor = func(string) adbExec { return adb }
	helperGZ, jpegB64 := gzipBytes(t, []byte("fake-helper")), tinyJPEGB64(t)
	w.l.s.ipo.SetHelperForTest("arm64", helperGZ)
	runner := &aliasPhoneRunner{jpegB64: jpegB64}
	w.l.s.phoneRunnerFor = func(string) ipo.Runner { return runner }
	if _, err := w.l.s.gate().SetOwner(w.pc.App.ID, w.kumo); err != nil {
		t.Fatal(err)
	}
	own := w.l.s.ownName()
	phoneRun := func(caller byte, target string) (int, string) {
		return w.do(caller, "POST", "/v1/internal/phones/run", []byte(`{"phone":"`+target+`","script":"shot"}`), "application/json")
	}
	mustRunOK := func(label, target, wantSerial string) {
		t.Helper()
		code, raw := phoneRun('M', target)
		var res api.CUResult
		if code != http.StatusOK || json.Unmarshal([]byte(raw), &res) != nil || !res.OK || runner.serial() != wantSerial {
			t.Fatalf("%s: want 200 ok=true serial=%s, got code=%d ok=%v err=%q serial=%q raw=%s", label, wantSerial, code, res.OK, res.Error, runner.serial(), raw)
		}
	}
	phoneInput := func(caller byte, target string) (int, string) {
		return w.do(caller, "POST", "/v1/internal/phones/input", []byte(`{"phone":"`+target+`","kind":"home"}`), "application/json")
	}
	patchName := func(id, name string) api.Phone {
		t.Helper()
		code, raw := w.do('M', "PATCH", "/v1/internal/phones/"+id, []byte(`{"name":"`+name+`"}`), "application/json")
		if code != http.StatusOK {
			t.Fatalf("patch name %s -> %s: %d %s", id, name, code, raw)
		}
		var out api.Phone
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. Rename SamplePhone -> A56: list & cu/hosts show only A56; old name resolves run, input, stream, and 403.
	code, raw := w.do('M', "POST", "/v1/internal/phones", []byte(`{"machine":"`+w.pc.App.ID+`","serial":"emu-alias-1","name":"SamplePhone"}`), "application/json")
	if code != http.StatusOK {
		t.Fatalf("create SamplePhone: %d %s", code, raw)
	}
	var p1 api.Phone
	if err := json.Unmarshal([]byte(raw), &p1); err != nil {
		t.Fatal(err)
	}
	renamed := patchName(p1.ID, "A56")
	if renamed.Name != "A56" {
		t.Fatalf("want A56, got %+v", renamed)
	}
	if _, raw := w.do('M', "GET", "/v1/internal/phones", nil, ""); !strings.Contains(raw, `"A56"`) || strings.Contains(raw, `"SamplePhone"`) {
		t.Fatalf("GET phones should show only A56: %s", raw)
	}
	if _, raw := w.do('M', "GET", "/v1/internal/cu/hosts", nil, ""); !strings.Contains(raw, `"A56"`) || strings.Contains(raw, `"SamplePhone"`) {
		t.Fatalf("GET cu/hosts should show only A56: %s", raw)
	}
	mustRunOK("run via alias SamplePhone", place.At("SamplePhone", own), "emu-alias-1")
	if code, raw := phoneInput('M', place.At("SamplePhone", own)); code != http.StatusOK {
		t.Fatalf("input via alias SamplePhone: %d %s", code, raw)
	}
	if code, raw := w.do('G', "POST", "/v1/internal/phones/run", []byte(`{"phone":"`+place.At("SamplePhone", own)+`","script":"shot"}`), "application/json"); code != http.StatusForbidden {
		t.Fatalf("unauthorized guest via alias: want 403, got %d %s", code, raw)
	}
	streamCtx, streamCancel := context.WithCancel(t.Context())
	streamReq, _ := http.NewRequestWithContext(streamCtx, "GET", w.l.base+"/v1/internal/phones/stream?phone="+url.QueryEscape(place.At("SamplePhone", own)), nil)
	streamReq.Header.Set("Authorization", "Bearer "+w.webTok)
	streamReq.Header.Set(HeaderLogin, w.kumo)
	streamReq.Header.Set(satori.HeaderPlatform, w.l.s.self)
	streamResp, err := w.l.web.Do(streamReq)
	if err != nil {
		t.Fatalf("stream via alias: %v", err)
	}
	streamCancel()
	_ = streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusOK {
		t.Fatalf("stream via alias: want 200, got %d", streamResp.StatusCode)
	}
	// Case-only rename keeps old alias usable.
	patchName(p1.ID, "a56")
	mustRunOK("old alias SamplePhone after case-only rename", place.At("SamplePhone", own), "emu-alias-1")
	mustRunOK("current name a56 after case-only rename", place.At("a56", own), "emu-alias-1")
	// Cross-node call via old name resolves to the renamed phone.
	r := newFarRig(t)
	r.b.s.adbExecFor = func(string) adbExec { return &fakeADB{} }
	r.b.s.ipo.SetHelperForTest("arm64", helperGZ)
	farRunner := &aliasPhoneRunner{jpegB64: jpegB64}
	r.b.s.phoneRunnerFor = func(string) ipo.Runner { return farRunner }
	rCode := r.b.asLogin(r.b.s.webToken, r.kumo, "POST", "/v1/internal/phones", map[string]any{"machine": r.g.id, "serial": "emu-far-1", "name": "OldFar"}, nil)
	if rCode != http.StatusOK {
		t.Fatalf("create far phone: %d", rCode)
	}
	var farPh api.Phone
	if ps, err := r.b.s.st.Phones(); err != nil || len(ps) != 1 {
		t.Fatalf("far phones: %+v %v", ps, err)
	} else {
		farPh.ID = ps[0].ID
	}
	r.b.asLogin(r.b.s.webToken, r.kumo, "PATCH", "/v1/internal/phones/"+farPh.ID, map[string]any{"name": "NewFar"}, nil)
	r.call(r.kumo)
	var farRes api.CUResult
	if c, body := r.ir("POST", "/v1/internal/phones/run", api.PhoneRun{Phone: "OldFar@Bravo", Script: "shot"}); c != http.StatusOK || json.Unmarshal([]byte(body), &farRes) != nil || !farRes.OK || farRunner.serial() != "emu-far-1" {
		t.Fatalf("cross-node run via old name OldFar@Bravo: code=%d ok=%v err=%q serial=%q body=%s", c, farRes.OK, farRes.Error, farRunner.serial(), body)
	}

	// 2. Rename back to SamplePhone (keeps a56, no duplicate slot), then verify the 8-alias cap.
	patchName(p1.ID, "SamplePhone")
	mustRunOK("renamed back to SamplePhone", place.At("SamplePhone", own), "emu-alias-1")
	mustRunOK("alias a56 after rename back", place.At("a56", own), "emu-alias-1")
	for i := 0; i <= 6; i++ {
		patchName(p1.ID, fmt.Sprintf("N%d", i))
	}
	mustRunOK("a56 still within 8 aliases at N6", place.At("a56", own), "emu-alias-1")
	patchName(p1.ID, "N7")
	if code, raw := phoneRun('M', place.At("a56", own)); code == http.StatusOK {
		t.Fatalf("evicted alias a56 at N7 should fail, got %d %s", code, raw)
	}
	patchName(p1.ID, "N8")
	patchName(p1.ID, "N9")
	if code, raw := phoneRun('M', place.At("N0", own)); code == http.StatusOK {
		t.Fatalf("evicted alias N0 should fail, got %d %s", code, raw)
	}
	for i := 1; i <= 9; i++ {
		mustRunOK(fmt.Sprintf("recent name/alias N%d", i), place.At(fmt.Sprintf("N%d", i), own), "emu-alias-1")
	}

	// 3a. Alias taken by another phone is permanently dropped (even after deleting the second phone).
	code, raw = w.do('M', "POST", "/v1/internal/phones", []byte(`{"machine":"`+w.pc.App.ID+`","serial":"emu-alias-2","name":"N1"}`), "application/json")
	if code != http.StatusOK {
		t.Fatalf("create phone 2 taking N1: %d %s", code, raw)
	}
	var p2 api.Phone
	_ = json.Unmarshal([]byte(raw), &p2)
	if code, raw := w.do('M', "DELETE", "/v1/internal/phones/"+p2.ID, nil, ""); code != http.StatusOK {
		t.Fatalf("delete phone 2: %d %s", code, raw)
	}
	if code, raw := phoneRun('M', place.At("N1", own)); code == http.StatusOK {
		t.Fatalf("alias N1 should stay dead after deleting phone 2, got %d %s", code, raw)
	}

	// 3b. Alias taken by a computer is permanently dropped (even after revoking the computer).
	pc2Info, _, err := w.l.s.gate().CreateApp("N2", gate.TypeComputer)
	if err != nil {
		t.Fatalf("create computer taking N2: %v", err)
	}
	if code, raw := phoneRun('M', place.At("N2", own)); code != http.StatusUnprocessableEntity || !strings.Contains(raw, "是电脑") {
		t.Fatalf("N2 taken by computer: want 422 computer error, got %d %s", code, raw)
	}
	if err := w.l.s.gate().Revoke(pc2Info.ID); err != nil {
		t.Fatal(err)
	}
	if code, raw := phoneRun('M', place.At("N2", own)); code == http.StatusOK {
		t.Fatalf("alias N2 should stay dead after revoking computer, got %d %s", code, raw)
	}

	// 4. Current phone name always beats computer's old alias (including legacy DB coexistence).
	oldPC, _, err := w.l.s.gate().CreateApp("OldPC", gate.TypeComputer)
	if err != nil {
		t.Fatal(err)
	}
	newName := "NewPC"
	if _, err := w.l.s.gate().UpdateProfile(oldPC.ID, gate.Profile{Name: &newName}); err != nil {
		t.Fatal(err)
	}
	patchName(p1.ID, "OldPC")
	mustRunOK("phone taking computer old alias OldPC", place.At("OldPC", own), "emu-alias-1")
	// Simulate legacy coexistence where NewPC's aliases still contain OldPC in store.
	if err := w.l.s.st.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE apps SET aliases = '["OldPC"]' WHERE id = ?`, oldPC.ID)
		return err
	}); err != nil {
		t.Fatalf("inject legacy alias: %v", err)
	}
	if err := w.l.s.gate().Reload(); err != nil {
		t.Fatalf("reload gate: %v", err)
	}
	if _, ok := w.l.s.computerInfo("OldPC"); ok {
		t.Fatalf("computerInfo(OldPC) must yield to current phone name OldPC")
	}
	mustRunOK("legacy coexistence OldPC", place.At("OldPC", own), "emu-alias-1")

	// 5. Deleting phone invalidates its current name and all remaining aliases.
	if code, raw := w.do('M', "DELETE", "/v1/internal/phones/"+p1.ID, nil, ""); code != http.StatusOK {
		t.Fatalf("delete p1: %d %s", code, raw)
	}
	for _, gone := range []string{"OldPC", "N9", "N8"} {
		if code, raw := phoneRun('M', place.At(gone, own)); code == http.StatusOK {
			t.Fatalf("deleted phone name/alias %s should fail, got %d %s", gone, code, raw)
		}
	}
}
