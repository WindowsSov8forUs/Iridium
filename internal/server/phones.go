package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cmdline"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ipo"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

const (
	adbTimeout     = 10 * time.Second
	minAndroidSDK  = 30
	phonePropsExpr = "getprop ro.build.version.sdk; getprop ro.build.version.release; getprop ro.product.model"
)

var (
	errNoADB      = errors.New("adb not found") // internal: mapped to api.PhoneNoADB
	phoneSerialRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

// adbStartError marks failures where a command could not be launched on the target computer.
type adbStartError struct{ err error } // internal: wraps underlying rpc/capability error

func (e adbStartError) Error() string { return e.err.Error() }
func (e adbStartError) Unwrap() error { return e.err }

type adbExec interface {
	run(ctx context.Context, adbPath string, args ...string) (string, error)
}

type hostADBExec struct{}

func (h hostADBExec) run(ctx context.Context, adbPath string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	err := h.runStream(ctx, &stdout, &stderr, adbPath, args...)
	if err != nil {
		if errors.Is(err, errNoADB) {
			return "", err
		}
		return stdout.String() + "\n" + stderr.String(), err
	}
	return stdout.String(), nil
}

type commonADB struct{ env, rel, abs string }

func commonADBPaths(goos string) []commonADB {
	if goos == "windows" {
		return []commonADB{
			{env: "LOCALAPPDATA", rel: `Android\Sdk\platform-tools\adb.exe`},
			{env: "USERPROFILE", rel: `scoop\shims\adb.exe`},
			{abs: `C:\Program Files\scrcpy\adb.exe`},
			{abs: `C:\ProgramData\chocolatey\bin\adb.exe`},
		}
	}
	return []commonADB{
		{env: "HOME", rel: "Library/Android/sdk/platform-tools/adb"},
		{env: "HOME", rel: "Android/Sdk/platform-tools/adb"},
		{abs: "/opt/homebrew/bin/adb"},
		{abs: "/usr/local/bin/adb"},
		{abs: "/usr/lib/android-sdk/platform-tools/adb"},
		{abs: "/snap/bin/adb"},
	}
}

func resolveHostADB(adbPath string) (string, error) {
	if adbPath != "" {
		p, err := exec.LookPath(adbPath)
		if err != nil {
			return "", errNoADB
		}
		return p, nil
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p, nil
	}
	for _, c := range commonADBPaths(runtime.GOOS) {
		p := c.abs
		if c.env != "" {
			base := os.Getenv(c.env)
			if base == "" {
				continue
			}
			p = filepath.Join(base, c.rel)
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			if found, err := exec.LookPath(p); err == nil {
				return found, nil
			}
		}
	}
	return "", errNoADB
}

func remoteADBLine(osName, adbPath string, args ...string) string {
	if osName != "windows" {
		qArgs := make([]string, len(args))
		for i, a := range args {
			qArgs[i] = shQuote(a)
		}
		if adbPath != "" {
			q := shQuote(adbPath)
			return "[ -f " + q + " ] && [ -x " + q + " ] || exit 127; " + q + " " + strings.Join(qArgs, " ")
		}
		var b strings.Builder
		b.WriteString(`_adb=$(command -v adb 2>/dev/null || true); _try() { [ -z "$_adb" ] && [ -f "$1" ] && [ -x "$1" ] && _adb="$1"; }`)
		for _, c := range commonADBPaths(osName) {
			if c.env != "" {
				b.WriteString(`; [ -n "$` + c.env + `" ] && _try "$` + c.env + `/"` + shQuote(c.rel))
			} else {
				b.WriteString(`; _try ` + shQuote(c.abs))
			}
		}
		b.WriteString(`; [ -n "$_adb" ] || exit 127; "$_adb" ` + strings.Join(qArgs, " "))
		return b.String()
	}
	qArgs := make([]string, len(args))
	for i, a := range args {
		qArgs[i] = psQuote(a)
	}
	if adbPath != "" {
		q := psQuote(adbPath)
		return "if (-not (Test-Path -LiteralPath " + q + " -PathType Leaf)) { exit 127 }; & " + q + " " + strings.Join(qArgs, " ")
	}
	var b strings.Builder
	b.WriteString(`$adb = (Get-Command adb -ErrorAction SilentlyContinue | Select-Object -First 1).Source; if (-not $adb) { $c = @(`)
	for i, c := range commonADBPaths(osName) {
		if i > 0 {
			b.WriteString(", ")
		}
		if c.env != "" {
			b.WriteString("$(if ($env:" + c.env + ") { Join-Path $env:" + c.env + " " + psQuote(c.rel) + " })")
		} else {
			b.WriteString(psQuote(c.abs))
		}
	}
	b.WriteString(`); foreach ($x in $c) { if ($x -and (Test-Path -LiteralPath $x -PathType Leaf)) { $adb = $x; break } } }; if (-not $adb) { exit 127 }; & $adb ` + strings.Join(qArgs, " "))
	return b.String()
}

func (hostADBExec) runStream(ctx context.Context, out, errOut io.Writer, adbPath string, args ...string) error {
	prog, err := resolveHostADB(adbPath)
	if err != nil {
		return err
	}
	cmd := cmdline.Background(exec.CommandContext(ctx, prog, args...))
	cmd.Stdout = out
	cmd.Stderr = errOut
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return errNoADB
		}
		return err
	}
	return nil
}

type remoteADBExec struct {
	s       *Server
	machine string
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func (r remoteADBExec) run(ctx context.Context, adbPath string, args ...string) (string, error) {
	var stdout, stderr strings.Builder
	err := r.runStream(ctx, &stdout, &stderr, adbPath, args...)
	if err != nil {
		if errors.Is(err, session.ErrOffline) || errors.Is(err, session.ErrNoShell) || errors.Is(err, errNoADB) {
			return "", err
		}
		var se adbStartError
		if errors.As(err, &se) {
			return "", err
		}
		return stdout.String() + "\n" + stderr.String(), err
	}
	return stdout.String(), nil
}

func (r remoteADBExec) runStream(ctx context.Context, out, errOut io.Writer, adbPath string, args ...string) error {
	if r.s.Remote == nil {
		return session.ErrOffline
	}
	mc := r.s.Remote.Find(r.machine)
	if mc == nil {
		return session.ErrOffline
	}
	hi, ok := mc.Hello()
	if !ok || hi == nil {
		return session.ErrOffline
	}
	if !hi.ShellOn() {
		return session.ErrNoShell
	}
	if !mc.Has(wire.CapRun) {
		return adbStartError{errNoTerm}
	}
	var shell, line string
	if hi.OS != "windows" {
		shell = cmdline.Sh
	} else {
		if !mc.Has(wire.CapRunPS) {
			return adbStartError{session.ErrNoPS}
		}
		shell = cmdline.PS
	}
	line = remoteADBLine(hi.OS, adbPath, args...)
	run, err := mc.Run(ctx, shell, line, "", nil)
	if err != nil {
		switch {
		case errors.Is(err, wire.ErrOffline):
			return session.ErrOffline
		case wire.IsCode(err, wire.CodeDenied):
			return session.ErrNoShell
		default:
			return adbStartError{err}
		}
	}
	for {
		ev, err := run.Next(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = run.Stop(stopCtx)
			cancel()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if ev.Gone {
			return session.ErrOffline
		}
		if ev.Data != "" {
			if ev.Err {
				if errOut != nil {
					_, _ = io.WriteString(errOut, ev.Data)
				}
			} else {
				if _, werr := io.WriteString(out, ev.Data); werr != nil {
					stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					_ = run.Stop(stopCtx)
					cancel()
					return werr
				}
			}
		}
		if ev.Exit != nil {
			if ev.Exit.Code != nil && *ev.Exit.Code == 127 {
				return errNoADB
			}
			if ev.Exit.Code == nil || *ev.Exit.Code != 0 {
				code := -1
				if ev.Exit.Code != nil {
					code = *ev.Exit.Code
				}
				return fmt.Errorf("adb exit %d", code)
			}
			return nil
		}
	}
}

func (s *Server) adbOn(machine string) adbExec {
	if s.adbExecFor != nil {
		return s.adbExecFor(machine)
	}
	if machine == store.Host {
		return hostADBExec{}
	}
	return remoteADBExec{s: s, machine: machine}
}

func validADBPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", fault.New(fault.BadPath, "adb path contains control characters")
		}
	}
	return p, nil
}

func validPhoneSerial(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if !phoneSerialRe.MatchString(s) {
		return "", fault.New(fault.BadSerial, "invalid adb serial")
	}
	return s, nil
}

type adbDeviceRow struct {
	serial string
	state  api.PhoneState
	reason string
	model  string
	online bool
}

func parseADBDevices(out string) []adbDeviceRow {
	var rows []adbDeviceRow
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "*") || strings.HasPrefix(line, "List of devices attached") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		row := adbDeviceRow{serial: fields[0]}
		status := fields[1]
		switch {
		case status == "device":
			row.online = true
			row.state = api.PhoneReady
		case status == "unauthorized":
			row.state = api.PhoneUnauthorized
		case status == "no" && len(fields) >= 3 && fields[2] == "permissions":
			row.state = api.PhoneDisconnected
			row.reason = "no_usb_permission"
		default:
			row.state = api.PhoneDisconnected
			row.reason = "offline"
		}
		for _, f := range fields[2:] {
			if v, ok := strings.CutPrefix(f, "model:"); ok && v != "" {
				row.model = strings.ReplaceAll(v, "_", " ")
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func probeDeviceProps(ctx context.Context, execer adbExec, adbPath, serial, fallbackModel string) (api.PhoneState, string, string) {
	pctx, cancel := context.WithTimeout(ctx, adbTimeout)
	defer cancel()
	out, err := execer.run(pctx, adbPath, "-s", serial, "shell", phonePropsExpr)
	if err != nil {
		st, rsn, _ := classifyADBCommandError(out, err)
		return st, rsn, fallbackModel
	}
	var vals []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(strings.TrimSuffix(l, "\r"))
		if strings.HasPrefix(l, "*") {
			continue
		}
		vals = append(vals, l)
	}
	var sdk int
	var release, model string
	if len(vals) > 0 {
		sdk, _ = strconv.Atoi(vals[0])
	}
	if len(vals) > 1 {
		release = vals[1]
	}
	if len(vals) > 2 {
		model = vals[2]
	}
	if model == "" {
		model = fallbackModel
	}
	if sdk > 0 && sdk < minAndroidSDK {
		reason := ""
		if release != "" {
			reason = "Android " + release
		}
		return api.PhoneTooOld, reason, model
	}
	return api.PhoneReady, "", model
}

type adbGroupResult struct {
	state  api.PhoneState
	reason string
	start  error
	rows   map[string]adbDeviceRow
	order  []string
}

func (s *Server) listADBGroup(ctx context.Context, machine, adbPath string) adbGroupResult {
	pctx, cancel := context.WithTimeout(ctx, adbTimeout)
	defer cancel()
	execer := s.adbOn(machine)
	out, err := execer.run(pctx, adbPath, "devices", "-l")
	if err != nil {
		var se adbStartError
		switch {
		case errors.Is(err, errNoADB):
			return adbGroupResult{state: api.PhoneNoADB}
		case errors.Is(err, session.ErrOffline):
			return adbGroupResult{state: api.PhoneComputerOffline}
		case errors.Is(err, session.ErrNoShell):
			return adbGroupResult{state: api.PhoneNoShell}
		case errors.As(err, &se):
			return adbGroupResult{state: api.PhoneDisconnected, reason: "command_failed", start: se.err}
		default:
			return adbGroupResult{state: api.PhoneDisconnected}
		}
	}
	parsed := parseADBDevices(out)
	res := adbGroupResult{
		state: api.PhoneReady,
		rows:  make(map[string]adbDeviceRow, len(parsed)),
		order: make([]string, 0, len(parsed)),
	}
	for _, row := range parsed {
		if _, dup := res.rows[row.serial]; !dup {
			res.order = append(res.order, row.serial)
		}
		res.rows[row.serial] = row
	}
	return res
}

func resolvePhoneFromGroup(ctx context.Context, execer adbExec, adbPath, serial string, grp adbGroupResult) (api.PhoneState, string, string) {
	if grp.state != api.PhoneReady {
		return grp.state, grp.reason, ""
	}
	row, ok := grp.rows[serial]
	if !ok {
		return api.PhoneDisconnected, "", ""
	}
	if !row.online {
		return row.state, row.reason, row.model
	}
	return probeDeviceProps(ctx, execer, adbPath, serial, row.model)
}

func (s *Server) probeOnePhone(ctx context.Context, p store.Phone) (api.PhoneState, string, string) {
	grp := s.listADBGroup(ctx, p.Machine, p.ADB)
	return resolvePhoneFromGroup(ctx, s.adbOn(p.Machine), p.ADB, p.Serial, grp)
}

func (s *Server) phoneMachineName(machine string) string {
	if machine == store.Host {
		return s.ownName()
	}
	if info, ok := s.gate().Endpoint(machine); ok {
		return cmp.Or(info.Name, info.ID)
	}
	return machine
}

func (s *Server) parsePhoneMachine(raw string) (id string, ok bool) {
	m := strings.TrimSpace(raw)
	if m == store.Host || m == "local" {
		return store.Host, true
	}
	info, found := s.computerInfo(m)
	if !found {
		return "", false
	}
	return info.ID, true
}

func (s *Server) checkPhoneName(raw, exceptID string) (string, error) {
	n, err := gate.NormalizeName(raw)
	if err != nil {
		return "", err
	}
	k := gate.NameKey(n)
	for _, e := range s.gate().Access().Endpoints {
		if e.Kind == gate.KindChannel && e.Type == api.TypeComputer && gate.NameKey(e.Name) == k {
			return "", gate.ErrNameTaken
		}
	}
	if s.st.PhoneNameTaken(n, exceptID) {
		return "", gate.ErrNameTaken
	}
	return n, nil
}

func (s *Server) phoneError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, gate.ErrNameTaken):
		refuse(w, fault.NameTaken, "name is already taken by a computer or phone")
	case errors.Is(err, store.ErrPhoneTaken):
		refuse(w, fault.PhoneTaken, "that phone is added on that computer already")
	case errors.Is(err, store.ErrNoPhone):
		refuse(w, fault.NoSuchPhone, "no such phone")
	default:
		s.gateDone(w, r, err)
	}
}

func (s *Server) phoneAPI(p store.Phone, state api.PhoneState, reason, model string, use, manage bool) api.Phone {
	adb := ""
	if manage {
		adb = p.ADB
	}
	return api.Phone{
		ID:               p.ID,
		Name:             p.Name,
		Machine:          p.Machine,
		MachineName:      s.phoneMachineName(p.Machine),
		Serial:           p.Serial,
		Model:            model,
		ADB:              adb,
		State:            state,
		Reason:           reason,
		Master:           s.phoneMaster(p.Machine),
		Use:              use,
		Manage:           manage,
		HelperFallback:   s.ipo.FallbackReason(p.ID),
		VideoUnavailable: s.ipo.VideoUnavailable(p.ID),
	}
}

func (s *Server) phoneMaster(machine string) string {
	if list, err := s.st.AccessList(machine); err == nil {
		return list.Master
	}
	return ""
}

func (s *Server) phoneRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/phones", s.listPhones)
	mux.HandleFunc("GET /v1/internal/phones/attached", s.attachedPhones)
	mux.HandleFunc("POST /v1/internal/phones", s.createPhone)
	mux.HandleFunc("PATCH /v1/internal/phones/{id}", s.patchPhone)
	mux.HandleFunc("DELETE /v1/internal/phones/{id}", s.deletePhone)
}

func (s *Server) listPhones(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.Host() && !c.Web() && !c.socket && !c.commandSocket {
		s.forbid(w, r, access.ErrManage)
		return
	}
	all, err := s.st.Phones()
	if err != nil {
		s.error(w, r, err)
		return
	}
	type visible struct {
		p      store.Phone
		use    bool
		manage bool
	}
	var vis []visible
	for _, p := range all {
		use := s.may(c, store.PhoneMachine(p.ID), access.NeedBash) == nil
		manage := s.canManagePhone(c, p)
		if use || manage {
			vis = append(vis, visible{p: p, use: use, manage: manage})
		}
	}
	if len(vis) == 0 {
		reply(w, http.StatusOK, api.Phones{Phones: []api.Phone{}})
		return
	}
	type grpKey struct{ machine, adb string }
	uniqueKeys := make([]grpKey, 0, len(vis))
	seen := make(map[grpKey]bool, len(vis))
	for _, v := range vis {
		k := grpKey{machine: v.p.Machine, adb: v.p.ADB}
		if !seen[k] {
			seen[k] = true
			uniqueKeys = append(uniqueKeys, k)
		}
	}
	grpResults := make([]adbGroupResult, len(uniqueKeys))
	var wg sync.WaitGroup
	for i, k := range uniqueKeys {
		wg.Add(1)
		go func(idx int, key grpKey) {
			defer wg.Done()
			grpResults[idx] = s.listADBGroup(r.Context(), key.machine, key.adb)
		}(i, k)
	}
	wg.Wait()
	groups := make(map[grpKey]adbGroupResult, len(uniqueKeys))
	for i, k := range uniqueKeys {
		groups[k] = grpResults[i]
	}
	out := make([]api.Phone, len(vis))
	for i, v := range vis {
		wg.Add(1)
		go func(idx int, item visible) {
			defer wg.Done()
			p := item.p
			grp := groups[grpKey{machine: p.Machine, adb: p.ADB}]
			state, reason, probedModel := resolvePhoneFromGroup(r.Context(), s.adbOn(p.Machine), p.ADB, p.Serial, grp)
			model := p.Model
			if probedModel != "" {
				if model == "" {
					_ = s.st.SetPhoneModel(p.ID, probedModel)
				}
				model = probedModel
			}
			out[idx] = s.phoneAPI(p, state, reason, model, item.use, item.manage)
		}(i, v)
	}
	wg.Wait()
	reply(w, http.StatusOK, api.Phones{Phones: out})
}

func (s *Server) attachedPhones(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		s.forbid(w, r, errApprove)
		return
	}
	rawMachine := strings.TrimSpace(r.URL.Query().Get("machine"))
	if rawMachine == "" {
		refuse(w, fault.BadRequest, "missing machine")
		return
	}
	machine, ok := s.parsePhoneMachine(rawMachine)
	if !ok {
		refuse(w, fault.NoSuchComputer, "no such computer")
		return
	}
	if !s.canManageComputerPhones(c, machine) {
		s.forbid(w, r, access.ErrManage)
		return
	}
	adbPath, err := validADBPath(r.URL.Query().Get("adb"))
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	grp := s.listADBGroup(r.Context(), machine, adbPath)
	if grp.start != nil {
		s.phoneError(w, r, grp.start)
		return
	}
	if grp.state != api.PhoneReady {
		reply(w, http.StatusOK, api.AttachedPhones{State: grp.state, Devices: []api.AttachedPhone{}})
		return
	}
	existing := map[string]string{}
	if phones, err := s.st.Phones(); err == nil {
		for _, p := range phones {
			if p.Machine == machine {
				existing[p.Serial] = p.ID
			}
		}
	}
	devices := make([]api.AttachedPhone, len(grp.order))
	execer := s.adbOn(machine)
	var wg sync.WaitGroup
	for i, serial := range grp.order {
		wg.Add(1)
		go func(idx int, sr string) {
			defer wg.Done()
			state, reason, model := resolvePhoneFromGroup(r.Context(), execer, adbPath, sr, grp)
			devices[idx] = api.AttachedPhone{
				Serial:  sr,
				Model:   model,
				State:   state,
				Reason:  reason,
				PhoneID: existing[sr],
			}
		}(i, serial)
	}
	wg.Wait()
	reply(w, http.StatusOK, api.AttachedPhones{State: api.PhoneReady, Devices: devices})
}

func (s *Server) createPhone(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		s.forbid(w, r, errApprove)
		return
	}
	var req api.NewPhone
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Machine) == "" {
		refuse(w, fault.BadRequest, "missing machine")
		return
	}
	machine, ok := s.parsePhoneMachine(req.Machine)
	if !ok {
		refuse(w, fault.NoSuchComputer, "no such computer")
		return
	}
	if !s.canManageComputerPhones(c, machine) {
		s.forbid(w, r, access.ErrManage)
		return
	}
	serial, err := validPhoneSerial(req.Serial)
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	adbPath, err := validADBPath(req.ADB)
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	name, err := s.checkPhoneName(req.Name, "")
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	state, reason, model := s.probeOnePhone(r.Context(), store.Phone{Machine: machine, Serial: serial, ADB: adbPath})
	created, err := s.st.CreatePhone(store.Phone{
		Machine: machine,
		Serial:  serial,
		Name:    name,
		Model:   model,
		ADB:     adbPath,
	})
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	s.gate().DropComputerAlias(created.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, s.phoneAPI(created, state, reason, created.Model, s.may(c, store.PhoneMachine(created.ID), access.NeedBash) == nil, true))
}

func (s *Server) patchPhone(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		s.forbid(w, r, errApprove)
		return
	}
	p, err := s.st.Phone(r.PathValue("id"))
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	if !s.canManagePhone(c, p) {
		s.forbid(w, r, access.ErrManage)
		return
	}
	var req api.PhonePatch
	if !readJSON(w, r, &req) {
		return
	}
	name, serial, adbPath, model := p.Name, p.Serial, p.ADB, p.Model
	serialChanged, adbChanged := false, false
	if req.Name != nil {
		n, err := s.checkPhoneName(*req.Name, p.ID)
		if err != nil {
			s.phoneError(w, r, err)
			return
		}
		name = n
	}
	if req.Serial != nil {
		sr, err := validPhoneSerial(*req.Serial)
		if err != nil {
			s.phoneError(w, r, err)
			return
		}
		if sr != p.Serial {
			serialChanged = true
			model = ""
		}
		serial = sr
	}
	if req.ADB != nil {
		ap, err := validADBPath(*req.ADB)
		if err != nil {
			s.phoneError(w, r, err)
			return
		}
		if ap != p.ADB {
			adbChanged = true
		}
		adbPath = ap
	}
	var state api.PhoneState
	var reason, outModel string
	if serialChanged || adbChanged {
		var probedModel string
		state, reason, probedModel = s.probeOnePhone(r.Context(), store.Phone{ID: p.ID, Machine: p.Machine, Serial: serial, ADB: adbPath})
		if serialChanged || (model == "" && probedModel != "") {
			model = probedModel
		}
		outModel = model
		if probedModel != "" {
			outModel = probedModel
		}
	}
	updated, err := s.st.UpdatePhone(p.ID, name, serial, model, adbPath)
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	if serialChanged || adbChanged {
		s.ipo.DropPhone(p.ID)
		if serialChanged {
			go s.cleanupPhoneHelper(p)
		}
	}
	if req.Name != nil {
		s.gate().DropComputerAlias(updated.Name)
	}
	s.updatePhoneStream(updated)
	if !serialChanged && !adbChanged {
		outModel = updated.Model
	}
	reply(w, http.StatusOK, s.phoneAPI(updated, state, reason, outModel, s.may(c, store.PhoneMachine(updated.ID), access.NeedBash) == nil, true))
}

func (s *Server) deletePhone(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		s.forbid(w, r, errApprove)
		return
	}
	p, err := s.st.Phone(r.PathValue("id"))
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	if !s.canManagePhone(c, p) {
		s.forbid(w, r, access.ErrManage)
		return
	}
	if err := s.st.DeletePhone(p.ID); err != nil {
		s.phoneError(w, r, err)
		return
	}
	s.ipo.DropPhone(p.ID)
	s.stopPhoneStream(p.ID)
	go s.cleanupPhoneHelper(p)
	s.recheckLeases()
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) findPhoneByName(name string) (store.Phone, bool) {
	if s.st == nil {
		return store.Phone{}, false
	}
	all, err := s.st.Phones()
	if err != nil {
		return store.Phone{}, false
	}
	want := gate.NameKey(name)
	var byAlias *store.Phone
	for i := range all {
		p := &all[i]
		if gate.NameKey(p.Name) == want {
			return *p, true
		}
		if byAlias == nil {
			for _, a := range p.Aliases {
				if gate.NameKey(a) == want {
					byAlias = p
					break
				}
			}
		}
	}
	if byAlias == nil {
		return store.Phone{}, false
	}
	return *byAlias, true
}

func (s *Server) phoneNoTermErr(ref, phoneID string) error {
	label := ref
	compRef := ""
	if s.st != nil {
		if ph, err := s.st.Phone(phoneID); err == nil {
			label = place.At(ph.Name, s.ownName())
			compRef = place.At(s.phoneMachineName(ph.Machine), s.ownName())
		}
	}
	if compRef != "" {
		return fault.New(fault.BadPlace, label+" 是手机，没有独立终端和文件目录；查看屏幕请用 ipo，如需直接运行 adb 请在 "+compRef+" 上操作")
	}
	return fault.New(fault.BadPlace, label+" 是手机，没有独立终端和文件目录；查看屏幕请用 ipo")
}

func (s *Server) phoneUseICUMsg(ref, phoneID string) string {
	if s.st != nil {
		if ph, err := s.st.Phone(phoneID); err == nil {
			return place.At(ph.Name, s.ownName()) + " 是安卓手机，请改用 ipo"
		}
	}
	return ref + " 是安卓手机，请改用 ipo"
}

func (s *Server) phoneExecTarget(p store.Phone) (ipo.Target, ipo.Runner) {
	return ipo.Target{ID: p.ID, Name: p.Name, Serial: p.Serial, ADBPath: p.ADB}, s.phoneRunner(p.Machine)
}

func (s *Server) cleanupPhoneHelper(p store.Phone) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target, runner := s.phoneExecTarget(p)
	ipo.CleanupHelper(ctx, target, runner)
}

func (s *Server) phoneRunner(machine string) ipo.Runner {
	if s.phoneRunnerFor != nil {
		return s.phoneRunnerFor(machine)
	}
	if machine == store.Host {
		return hostIPORunner{}
	}
	return remoteIPORunner{s: s, machine: machine}
}

type hostIPORunner struct{}

// classifyADBCommandError maps connection/start errors and recognizable adb output to Step 1
// phone states. matched is false when only a generic non-zero exit was returned.
func classifyADBCommandError(out string, err error) (state api.PhoneState, reason string, matched bool) {
	var se adbStartError
	low := strings.ToLower(out)
	switch {
	case errors.Is(err, session.ErrOffline):
		return api.PhoneComputerOffline, "", true
	case errors.Is(err, session.ErrNoShell):
		return api.PhoneNoShell, "", true
	case errors.Is(err, errNoADB):
		return api.PhoneNoADB, "", true
	case errors.As(err, &se):
		return api.PhoneDisconnected, "command_failed", true
	case strings.Contains(low, "unauthorized"):
		return api.PhoneUnauthorized, "", true
	case strings.Contains(low, "no permissions"):
		return api.PhoneDisconnected, "no_usb_permission", true
	case strings.Contains(low, "device offline"):
		return api.PhoneDisconnected, "offline", true
	case isADBDeviceMissing(low):
		return api.PhoneDisconnected, "", true
	default:
		return api.PhoneDisconnected, "offline", false
	}
}

// isADBDeviceMissing reports whether adb itself said the target phone is missing,
// avoiding false matches on phone-side shell errors such as "sh: foo: not found".
func isADBDeviceMissing(low string) bool {
	if strings.Contains(low, "no devices/emulators found") || strings.Contains(low, "no devices found") {
		return true
	}
	for _, line := range strings.Split(low, "\n") {
		t := strings.TrimSpace(line)
		if (strings.HasPrefix(t, "adb:") || strings.HasPrefix(t, "error:")) &&
			strings.Contains(t, "device ") && strings.Contains(t, " not found") {
			return true
		}
	}
	return false
}

// phoneStateCodeText returns the canonical error code and Chinese Step 1 text (matching zh.ts).
func phoneStateCodeText(state api.PhoneState, reason string) (code, text string) {
	switch state {
	case api.PhoneComputerOffline:
		return "computer_offline", "电脑离线"
	case api.PhoneNoShell:
		return "no_shell", "电脑未开命令行"
	case api.PhoneUnauthorized:
		return "unauthorized", "手机上还没允许调试"
	case api.PhoneNoADB:
		return "no_adb", "电脑上没有 adb"
	}
	switch reason {
	case "no_usb_permission":
		return "no_usb_permission", "手机没连上 · 没有 USB 权限"
	case "offline":
		return "offline", "手机没连上 · 设备离线"
	case "command_failed":
		return "command_failed", "电脑命令启动失败"
	default:
		return "disconnected", "手机没连上"
	}
}

func classifyIPOFailure(ctx context.Context, execer adbExec, t ipo.Target, out string, err error) (string, string) {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", "手机响应超时"
	}
	if st, rsn, matched := classifyADBCommandError(out, err); matched {
		return phoneStateCodeText(st, rsn)
	}
	// Generic non-zero exit (e.g. shell exited 1 with no stderr): run one short devices -l probe.
	dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	devOut, devErr := execer.run(dctx, t.ADBPath, "devices", "-l")
	if devErr != nil {
		if errors.Is(devErr, context.DeadlineExceeded) {
			return "timeout", "手机响应超时"
		}
		if st, rsn, matched := classifyADBCommandError(devOut, devErr); matched {
			return phoneStateCodeText(st, rsn)
		}
		return phoneStateCodeText(api.PhoneDisconnected, "")
	}
	for _, row := range parseADBDevices(devOut) {
		if row.serial == t.Serial {
			if row.state == api.PhoneReady {
				return "phone_command_failed", "手机上的命令执行失败"
			}
			return phoneStateCodeText(row.state, row.reason)
		}
	}
	return phoneStateCodeText(api.PhoneDisconnected, "")
}

func (hostIPORunner) Run(ctx context.Context, adbPath string, args ...string) (string, error) {
	return (hostADBExec{}).run(ctx, adbPath, args...)
}

func (hostIPORunner) RunStream(ctx context.Context, out io.Writer, adbPath string, args ...string) error {
	return (hostADBExec{}).runStream(ctx, out, io.Discard, adbPath, args...)
}

func (hostIPORunner) ClassifyError(ctx context.Context, t ipo.Target, out string, err error) (string, string) {
	return classifyIPOFailure(ctx, hostADBExec{}, t, out, err)
}

func (hostIPORunner) PushHelper(ctx context.Context, adbPath, serial string, gz []byte, remoteGzPath string) error {
	f, err := os.CreateTemp("", ".iridium-ipo-*.gz")
	if err != nil {
		return err
	}
	path := f.Name()
	defer os.Remove(path)
	if _, err := f.Write(gz); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_, err = (hostADBExec{}).run(ctx, adbPath, "-s", serial, "push", path, remoteGzPath)
	return err
}

type remoteIPORunner struct {
	s       *Server
	machine string
}

func (r remoteIPORunner) Run(ctx context.Context, adbPath string, args ...string) (string, error) {
	return (remoteADBExec{s: r.s, machine: r.machine}).run(ctx, adbPath, args...)
}

func (r remoteIPORunner) RunStream(ctx context.Context, out io.Writer, adbPath string, args ...string) error {
	return (remoteADBExec{s: r.s, machine: r.machine}).runStream(ctx, out, io.Discard, adbPath, args...)
}

func (r remoteIPORunner) ClassifyError(ctx context.Context, t ipo.Target, out string, err error) (string, string) {
	return classifyIPOFailure(ctx, remoteADBExec{s: r.s, machine: r.machine}, t, out, err)
}

func (r remoteIPORunner) PushHelper(ctx context.Context, adbPath, serial string, gz []byte, remoteGzPath string) error {
	if r.s.Remote == nil {
		return session.ErrOffline
	}
	mc := r.s.Remote.Find(r.machine)
	if mc == nil {
		return session.ErrOffline
	}
	hi, ok := mc.Hello()
	if !ok || hi == nil {
		return session.ErrOffline
	}
	if len(hi.Roots) == 1 && hi.Roots[0] == "" {
		return ipo.ErrNoWriteRoot
	}
	var tok [16]byte
	_, _ = rand.Read(tok[:])
	upload := hex.EncodeToString(tok[:])
	fname := ".iridium-ipo-" + upload[:12] + ".gz"
	var tmpPath string
	var scope []string
	if len(hi.Roots) == 0 {
		if hi.OS == "windows" {
			tmpPath = strings.TrimRight(hi.Home, "\\/") + "\\AppData\\Local\\Temp\\" + fname
		} else {
			tmpPath = "/tmp/" + fname
		}
	} else {
		sep := cmp.Or(hi.Sep, "/")
		tmpPath = strings.TrimRight(hi.Roots[0], "\\/") + sep + fname
		scope = hi.Roots
	}
	if mc.Has(wire.CapWritePart) {
		drop := func() {
			dropCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = mc.WriteDrop(dropCtx, tmpPath, upload)
		}
		const chunkSize = 256 * 1024
		for off := 0; off < len(gz); off += chunkSize {
			end := min(off+chunkSize, len(gz))
			if err := mc.WritePart(ctx, tmpPath, upload, int64(off), gz[off:end], scope...); err != nil {
				drop()
				return err
			}
		}
		sum := sha256.Sum256(gz)
		if err := mc.WriteDone(ctx, tmpPath, upload, hex.EncodeToString(sum[:]), true, scope...); err != nil {
			drop()
			return err
		}
	} else {
		if err := mc.WriteFile(ctx, tmpPath, gz, true, scope...); err != nil {
			return err
		}
	}
	defer func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var shell, line string
		if hi.OS == "windows" {
			shell = cmdline.PS
			line = "Remove-Item -LiteralPath " + psQuote(tmpPath) + " -Force -ErrorAction SilentlyContinue"
		} else {
			shell = cmdline.Sh
			line = "rm -f " + shQuote(tmpPath)
		}
		if run, err := mc.Run(rmCtx, shell, line, "", nil); err == nil {
			for {
				if _, err := run.Next(rmCtx); err != nil {
					break
				}
			}
		}
	}()
	_, err := (remoteADBExec{s: r.s, machine: r.machine}).run(ctx, adbPath, "-s", serial, "push", tmpPath, remoteGzPath)
	return err
}
