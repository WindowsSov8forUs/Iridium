package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/procmon"
)

func readJoinToken(address string) string {
	base, err := join.BaseDir()
	if err != nil {
		return ""
	}
	p := filepath.Join(base, "tokens", join.Key(address))
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Only the runtime writes this file. Remember the exact automatic Link so
// turning a switch off cannot disable a separately administered Link.
type desktopLink struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	On    bool   `json:"on"`
	// Kinds: the owner's row as a former version made it, these alone; on again, it is a Member's.
	Kinds []string `json:"kinds,omitempty"`
}

// linkOwner is the row a Link's owner gets, the pairing login's as any Link's (docs/access.md 新配对).
var linkOwner = api.MachineGrant{Admin: true, Bash: true, All: true, Harness: []string{api.AllHarness}}

// Serialize changes, keeping one pending wake-up while pairing. The daemon
// socket and the computer token can both arrive after the settings change.
func watchPeerLinks(ctx context.Context, cfgPath string, changed <-chan struct{}, logf func(string, ...any)) {
	var retry <-chan time.Time
	delay := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
			delay = time.Second
		case <-retry:
		}
		retry = nil
		c, err := loadConfig()
		if err == nil {
			err = syncPeerLinks(ctx, cfgPath, c, logf)
		}
		if err != nil && ctx.Err() == nil {
			if logf != nil && delay == time.Second {
				logf("runtime: Agent Link: %v", err)
			}
			retry = time.After(delay)
			delay = min(2*delay, 30*time.Second)
		}
	}
}

// linkRequest is apiRequest with a TOKEN ("": none).
func linkRequest(ctx context.Context, hc *http.Client, method, base, path, token string, in, out any) error {
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return apiRequest(ctx, hc, method, base, path, h, in, out)
}

// apiRequest asks an Iridium's internal API. A refusal is a *requestError: what its Error says never
// holds a response body or credentials, so that the log may.
func apiRequest(ctx context.Context, hc *http.Client, method, base, path string, h http.Header, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/v1/internal/"+path, body)
	if err != nil {
		return err
	}
	req.Header = h
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var said api.Error
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&said)
		return &requestError{What: fmt.Sprintf("%s %s: HTTP %d", method, path, resp.StatusCode), Msg: said.Message, Status: resp.StatusCode}
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
	}
	return nil
}

// readDesktopLinks are the automatic Links by address, as the runtime wrote them; no file: none.
func readDesktopLinks(path string) (map[string]desktopLink, error) {
	managed := map[string]desktopLink{}
	data, err := readAppFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return managed, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &managed) != nil || managed == nil {
		return nil, errors.New("invalid desktop Link record")
	}
	return managed, nil
}

func syncPeerLinks(ctx context.Context, cfgPath string, c Config, logf func(string, ...any)) error {
	if c.effectiveServerMode() == "off" {
		return nil
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	path := filepath.Join(cfg.StatePath(), "desktop-links.json")
	managed, err := readDesktopLinks(path)
	if err != nil {
		return err
	}
	if len(managed) == 0 && !slices.ContainsFunc(c.Servers, c.offersAgents) {
		return nil
	}

	hc := socketClient(cfg.SocketPath(), 10*time.Second)
	defer hc.CloseIdleConnections()
	local := func(method, path string, in, out any) error {
		return linkRequest(ctx, hc, method, "http://ir", path, "", in, out)
	}
	var me api.Me
	if err := local("GET", "me", nil, &me); err != nil {
		return err
	}
	if !ident.ValidNode(me.Node) {
		return errors.New("local node ID unavailable")
	}
	var links []api.ServerLink
	if err := local("GET", "serverlinks", nil, &links); err != nil {
		return err
	}
	byURL := map[string]api.ServerLink{}
	for _, l := range links {
		if address, err := normalize(l.URL); err == nil {
			byURL[address] = l
		}
	}
	save := func() error {
		b, err := json.Marshal(managed)
		if err != nil {
			return err
		}
		return writeWhole(path, b)
	}
	// Process revocations before making any network requests to new peers.
	var pending error
	for address, old := range managed {
		l, exists := byURL[address]
		if !exists || l.ID != old.ID {
			// A deleted Link stays deleted until the desktop switch is turned off.
			if s := c.server(address); s == nil || !c.offersAgents(*s) {
				delete(managed, address)
				if err := save(); err != nil {
					return err
				}
			}
			continue
		}
		s := c.server(address)
		on := s != nil && c.offersAgents(*s)
		if old.On == on {
			continue
		}
		if on && len(old.Kinds) > 0 {
			if err := raiseOwner(local, l.ID, old); err != nil {
				pending = err
				continue
			}
			old.Kinds = nil
		}
		patch := api.ServerLinkPatch{On: &on}
		if err := local("PATCH", "serverlinks/"+url.PathEscape(l.ID), patch, nil); err != nil {
			pending = err
			continue
		}
		old.On = on
		managed[address] = old
		if err := save(); err != nil {
			return err
		}
	}

	offered := make([]string, 0, len(api.Agents))
	for _, a := range api.Agents {
		offered = append(offered, string(a))
	}
	peer := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, s := range c.Servers {
		if !c.offersAgents(s) {
			continue
		}
		if _, exists := byURL[s.URL]; exists {
			continue
		}
		if _, removed := managed[s.URL]; removed {
			continue
		}
		tok := readJoinToken(s.URL)
		if tok == "" {
			pending = errors.New("waiting for computer pairing")
			continue
		}
		var reply struct{ Node, Owner, App, Token string }
		req := map[string]any{"node": me.Node, "name": s.computerName(), "offered": offered}
		if err := linkRequest(ctx, peer, "POST", s.URL, "exec/upgrade", tok, req, &reply); err != nil {
			pending = err
			continue
		}
		node, _, ok := ident.Login(reply.Owner)
		if !ok || !ident.ValidNode(node) || node != reply.Node || node == me.Node || reply.App != me.Node || reply.Token == "" {
			pending = errors.New("invalid computer upgrade response")
			continue
		}
		g := linkOwner
		payload := api.NewServerLink{URL: s.URL, Token: reply.Token, Users: []api.MachineMember{{Who: reply.Owner, Admin: g.Admin, Bash: g.Bash, All: g.All, Harness: g.Harness}}}
		var link api.ServerLink
		if err := local("POST", "serverlinks", payload, &link); err != nil {
			pending = err
			continue
		}
		if link.ID == "" {
			return errors.New("missing desktop Link ID")
		}
		managed[s.URL] = desktopLink{ID: link.ID, Owner: reply.Owner, On: true}
		byURL[s.URL] = link
		if err := save(); err != nil {
			// Do not leave a share enabled if the runtime cannot track it.
			off := false
			stop := local("PATCH", "serverlinks/"+url.PathEscape(link.ID), api.ServerLinkPatch{On: &off}, nil)
			return errors.Join(err, stop)
		}
		if logf != nil {
			logf("runtime: upgraded %s in-place to outbound Agent Link", s.URL)
		}
	}
	return pending
}

// raiseOwner makes the owner's row of a Link of before a Member's, unless it was changed since.
func raiseOwner(local func(method, path string, in, out any) error, id string, old desktopLink) error {
	path := "machines/link:" + url.PathEscape(id) + "/access"
	var list api.MachineAccess
	if err := local("GET", path, nil, &list); err != nil {
		return err
	}
	for _, u := range list.Users {
		if u.Who == old.Owner && !u.Admin && !u.Bash && !u.All && len(u.Guilds) == 0 && slices.Equal(u.Harness, old.Kinds) {
			return local("PUT", path+"/"+url.PathEscape(old.Owner), linkOwner, nil)
		}
	}
	return nil
}

func localAgentPIDs() []int {
	dcfg, err := config.Load(localPath())
	if err != nil {
		return nil
	}
	holdRoot := filepath.Join(dcfg.StatePath(), "hold")
	entries, err := os.ReadDir(holdRoot)
	if err != nil {
		return nil
	}
	var pids []int
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasPrefix(name, "sh-") || strings.HasPrefix(name, "models-") || strings.HasPrefix(name, "quota-") || strings.HasPrefix(name, "once-") {
			continue
		}
		pids = append(pids, hold.LivePIDs(filepath.Join(holdRoot, name))...)
	}
	return pids
}

func (u *ui) syncProcTargets(reg *procmon.Registry) {
	c, _ := loadConfig()
	rec, ok := RuntimeRecord()

	icuState := "sleeping"
	if !c.icuEnabled() {
		icuState = "off"
	} else if ok && rec.ICUState != "" {
		icuState = rec.ICUState
	} else if u.joins != nil && u.joins.CUHost != nil {
		st, _ := u.joins.CUHost.State()
		if st != "" {
			icuState = st
		}
	}

	agentPIDs := localAgentPIDs()
	agentState := "sleeping"
	if len(agentPIDs) > 0 {
		agentState = "running"
	} else if !c.AgentOn && c.effectiveServerMode() == "off" {
		agentState = "off"
	} else if ok && rec.ServerPID > 0 {
		agentState = "running"
	}

	webState := "off"
	if c.serverOn() {
		webState = "running"
	}

	reg.SetTarget(procmon.TargetSpec{
		ID:       "ir:runtime",
		Name:     "监测底座",
		Kind:     procmon.KindInternal,
		State:    "running",
		SelfOnly: true,
		PIDs: func() []int {
			pids := []int{os.Getpid()}
			if r, ok := RuntimeRecord(); ok && r.PID > 0 && r.PID != os.Getpid() {
				pids = append(pids, r.PID)
			}
			return pids
		},
	})
	reg.SetTarget(procmon.TargetSpec{
		ID:    "ir:icu",
		Name:  "Computer Use",
		Kind:  procmon.KindInternal,
		State: icuState,
		ExtraMem: func() uint64 {
			var mem uint64
			if u.joins != nil && u.joins.CUHost != nil {
				mem += u.joins.CUHost.MemoryBytes()
			}
			if r, ok := RuntimeRecord(); ok && r.PID != os.Getpid() {
				mem += r.ICUMemBytes
			}
			return mem
		},
	})
	reg.SetTarget(procmon.TargetSpec{
		ID:    "ir:agents",
		Name:  "Link",
		Kind:  procmon.KindInternal,
		State: agentState,
		PIDs:  localAgentPIDs,
	})
	reg.SetTarget(procmon.TargetSpec{
		ID:    "ir:server",
		Name:  "网页服务",
		Kind:  procmon.KindInternal,
		State: webState,
		PIDs: func() []int {
			cfg, _ := loadConfig()
			if cfg.serverOn() {
				if r, ok := RuntimeRecord(); ok && r.ServerPID > 0 {
					return []int{r.ServerPID}
				}
			}
			return nil
		},
	})
}

// initProcmon starts the default process-tree telemetry registry in the desktop UI and wires
// live 2s console snapshots while #console is open (15s low-overhead background tick otherwise).
func (u *ui) initProcmon() {
	reg := procmon.NewRegistry(procmon.Options{})
	u.proc = reg
	u.syncProcTargets(reg)

	u.console.mu.Lock()
	u.console.procFn = func() *ConsoleProcSnapshot {
		u.syncProcTargets(reg)
		return convertProcSnapshot(reg.Snapshot())
	}
	u.console.mu.Unlock()

	pctx, cancel := context.WithCancel(context.Background())
	u.procStop = cancel
	reg.Start(pctx)
	go u.loopConsoleTelemetry(pctx)
}

func convertProcSample(s procmon.Sample) ConsoleProcSample {
	return ConsoleProcSample{
		At:           s.At,
		CPUPercent:   s.CPUPercent,
		MemBytes:     s.MemBytes,
		ReadBPS:      s.ReadBPS,
		WriteBPS:     s.WriteBPS,
		PhysReadBPS:  s.PhysReadBPS,
		PhysWriteBPS: s.PhysWriteBPS,
		Procs:        s.Procs,
	}
}

func convertProcSnapshot(snap procmon.Snapshot) *ConsoleProcSnapshot {
	hist := make([]ConsoleProcSample, len(snap.History))
	for i, s := range snap.History {
		hist[i] = convertProcSample(s)
	}
	targets := make([]ConsoleProcTarget, len(snap.Targets))
	for i, t := range snap.Targets {
		th := make([]ConsoleProcSample, len(t.History))
		for j, s := range t.History {
			th[j] = convertProcSample(s)
		}
		targets[i] = ConsoleProcTarget{
			ID:        t.ID,
			Name:      t.Name,
			Kind:      string(t.Kind),
			State:     t.State,
			AutoStart: t.AutoStart,
			Restart:   t.Restart,
			Cron:      t.Cron,
			Latest:    convertProcSample(t.Latest),
			History:   th,
		}
	}
	return &ConsoleProcSnapshot{
		At:      snap.At,
		Total:   convertProcSample(snap.Total),
		History: hist,
		Targets: targets,
	}
}

func (u *ui) openConsolePages() []*pane {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []*pane
	for _, m := range u.mains {
		if m.shown == "" && m.view == "console" && m.home != nil {
			out = append(out, m.home)
		}
	}
	return out
}

func (u *ui) loopConsoleTelemetry(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	wasOpen := false
	lastLinuxCaps := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if runtime.GOOS == "linux" {
				u.mu.Lock()
				hasTray := u.tray != nil
				u.mu.Unlock()
				if hasTray {
					if sig := captureSignature(queryAllCaptures(ctx).Active); sig != lastLinuxCaps {
						lastLinuxCaps = sig
						if c, err := loadConfig(); err == nil {
							u.drawMenu(c)
						}
					}
				}
			}
			panes := u.openConsolePages()
			open := len(panes) > 0
			if open != wasOpen {
				wasOpen = open
				if u.proc != nil {
					u.proc.SetActive(open)
				}
			}
			if !open {
				continue
			}
			c, err := loadConfig()
			if err != nil {
				continue
			}
			for _, hp := range panes {
				if p := hp.page(); p != nil {
					u.pushConsole(p, c)
				}
			}
			u.rosterReread()
		}
	}
}
