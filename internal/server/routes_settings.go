package server

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/fault"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/reserve"
	"github.com/kumoSleeping/iridium/internal/session"
)

// settingsRoutes are the settings page's (docs/api.md "设置"): the config file's fields it edits,
// saved to the file and in force at once.
func (s *Server) settingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/settings", s.nonGuestOnly(func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, s.settingsFor(callerOf(r)))
	}))
	mux.HandleFunc("PUT /v1/internal/settings", s.bashPerson(s.putSettings))
}

// settingsFor returns the live settings scoped to c; LinkDirect details require host Member.
func (s *Server) settingsFor(c caller) api.Settings {
	t := s.m.Tuned()
	s.cmu.Lock()
	beta, sync, linkOrder := s.cfg.Update.Beta, slices.Clone(s.cfg.Update.Sync), slices.Clone(s.cfg.LinkOrder)
	apply := s.cfg.Public.Apply
	ld := s.cfg.LinkDirect
	ld.Nets = slices.Clone(ld.Nets)
	var ql []api.QuotaLimit
	if s.isMasterCaller(c) {
		ql = quotaLimitsFromConfig(s.cfg.QuotaLimits)
	}
	s.cmu.Unlock()
	if sync == nil {
		sync = []string{}
	}
	if linkOrder == nil {
		linkOrder = []string{}
	}
	modes := t.Modes
	if modes == nil {
		modes = map[string]string{}
	}
	direct := api.LinkDirectSettings{Nets: []api.DirectNet{}}
	if s.adminBash(c) {
		nets := make([]api.DirectNet, 0, len(ld.Nets))
		for _, n := range ld.Nets {
			nets = append(nets, api.DirectNet{GW: n.GW, Name: n.Name})
		}
		direct = api.LinkDirectSettings{On: ld.On, Port: ld.Port, Nets: nets, AnyNet: ld.AnyNet, Current: s.links.CurrentNets()}
	}
	return api.Settings{IdleReap: shortDuration(t.IdleReap), Modes: modes, Lang: t.Lang, Beta: beta, Apply: apply, Sync: sync, LinkOrder: linkOrder, LinkDirect: direct, Reserve: s.reserveNow(t.Reserve), QuotaLimits: ql}
}

// reserveNow is c on this machine; nil where work cannot be limited.
func (s *Server) reserveNow(c reserve.Config) *api.ReserveSettings {
	m := s.m.Machine()
	if m == (platform.Limits{}) {
		return nil
	}
	now, auto, most := c.Of(m), reserve.Auto(m), reserve.Max(m)
	return &api.ReserveSettings{
		Memory: api.ReserveAmount{Now: now.MemoryMB, Auto: auto.MemoryMB, Max: most.MemoryMB, Total: int(m.Memory >> 20), Set: c.MemoryMB != nil},
		CPU:    api.ReserveAmount{Now: now.CPUCores, Auto: auto.CPUCores, Max: most.CPUCores, Total: m.CPU, Set: c.CPUCores != nil},
	}
}

// reserveOf is v as the config keeps it: -1 is none set.
func reserveOf(v int) *int {
	if v < 0 {
		return nil
	}
	return &v
}

// linkOrder returns a copy of the configured Link display order.
func (s *Server) linkOrder() []string {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	return slices.Clone(s.cfg.LinkOrder)
}

func cleanLinkOrder(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var p api.SettingsPatch
	if !readJSON(w, r, &p) {
		return
	}
	var reap time.Duration
	if p.IdleReap != nil {
		c := callerOf(r)
		if !s.inPerson(c) || !s.isMasterCaller(c) {
			s.forbid(w, r, errHarnessMasterOnly)
			return
		}
		d, err := parseDuration(*p.IdleReap)
		if err != nil {
			refuse(w, fault.BadRequest, "idleReap: "+err.Error())
			return
		}
		reap = d
	}
	if p.Lang != nil && *p.Lang != "zh" && *p.Lang != "en" {
		refuse(w, fault.BadRequest, `lang: "zh" or "en"`)
		return
	}
	if p.LinkDirect != nil {
		if !s.adminBash(callerOf(r)) {
			s.forbid(w, r, errAdminBashOnly)
			return
		}
		if p.LinkDirect.Nets != nil {
			for _, n := range *p.LinkDirect.Nets {
				gw := strings.ToLower(strings.TrimSpace(n.GW))
				if gw != "" && !isValidDirectGW(gw) {
					refuse(w, fault.BadRequest, fmt.Sprintf("linkDirect.nets: invalid gateway id %q", n.GW))
					return
				}
			}
		}
	}
	if p.QuotaLimit != nil {
		c := callerOf(r)
		if !s.inPerson(c) || !s.isMasterCaller(c) {
			s.forbid(w, r, errMasterOnly)
			return
		}
		if _, err := cleanQuotaLimits([]api.QuotaLimit{*p.QuotaLimit}); err != nil {
			refuse(w, fault.BadRequest, err.Error())
			return
		}
	}
	if p.Reserve != nil {
		most := reserve.Max(s.m.Machine())
		if v := p.Reserve.MemoryMB; v != nil && (*v < -1 || *v > most.MemoryMB) {
			refuse(w, fault.BadRequest, fmt.Sprintf("reserve.memoryMB: 0 to %d, or -1 for automatic", most.MemoryMB))
			return
		}
		if v := p.Reserve.CPUCores; v != nil && (*v < -1 || *v > most.CPUCores) {
			refuse(w, fault.BadRequest, fmt.Sprintf("reserve.cpuCores: 0 to %d, or -1 for automatic", most.CPUCores))
			return
		}
	}
	if len(p.Modes) > 0 {
		c := callerOf(r)
		if !s.inPerson(c) || !s.isMasterCaller(c) {
			s.forbid(w, r, errHarnessMasterOnly)
			return
		}
	}
	for a, mode := range p.Modes {
		info, ok := agents.Get(api.Agent(a))
		if !ok {
			refuse(w, fault.BadRequest, "modes: no agent "+a)
			return
		}
		if mode != "" && !slices.Contains(info.Caps.Modes, mode) {
			refuse(w, fault.BadRequest, fmt.Sprintf("modes: %s has no approval mode %q (%s)", info.Name, mode, strings.Join(info.Caps.Modes, ", ")))
			return
		}
	}
	err := s.SaveConfig(func(c *config.Config) {
		if p.IdleReap != nil {
			c.IdleReap = config.Duration(reap)
		}
		if len(p.Modes) > 0 {
			modes := maps.Clone(c.Modes)
			if modes == nil {
				modes = map[string]string{}
			}
			for a, mode := range p.Modes {
				if mode == "" {
					delete(modes, a)
				} else {
					modes[a] = mode
				}
			}
			c.Modes = modes
		}
		if p.Lang != nil {
			c.Lang = *p.Lang
		}
		if p.Beta != nil {
			c.Update.Beta = *p.Beta
		}
		if p.Apply != nil {
			c.Public.Apply = *p.Apply
		}
		if p.LinkOrder != nil {
			c.LinkOrder = cleanLinkOrder(*p.LinkOrder)
		}
		if p.Reserve != nil {
			if v := p.Reserve.MemoryMB; v != nil {
				c.Reserve.MemoryMB = reserveOf(*v)
			}
			if v := p.Reserve.CPUCores; v != nil {
				c.Reserve.CPUCores = reserveOf(*v)
			}
		}
		if p.LinkDirect != nil {
			if p.LinkDirect.On != nil {
				c.LinkDirect.On = *p.LinkDirect.On
			}
			if p.LinkDirect.AnyNet != nil {
				c.LinkDirect.AnyNet = *p.LinkDirect.AnyNet
			}
			if p.LinkDirect.Nets != nil {
				c.LinkDirect.Nets = cleanDirectNets(*p.LinkDirect.Nets)
			}
		}
		if p.QuotaLimit != nil {
			if merged, err := upsertQuotaLimit(c.QuotaLimits, *p.QuotaLimit); err == nil {
				c.QuotaLimits = merged
			}
		}
	})
	if err != nil {
		s.error(w, r, err)
		return
	}
	if p.Reserve != nil {
		if err := s.m.LimitWork(context.WithoutCancel(r.Context())); err != nil {
			s.error(w, r, err)
			return
		}
	}
	if p.LinkOrder != nil {
		s.terminalsChanged()
	}
	if p.Apply != nil {
		s.asks.poke()
	}
	if p.QuotaLimit != nil {
		go s.onQuotaLimitsChanged()
	}
	if p.LinkDirect != nil {
		s.cmu.Lock()
		ld := s.cfg.LinkDirect
		ld.Nets = slices.Clone(ld.Nets)
		s.cmu.Unlock()
		s.applyDirect(ld)
	}
	// Beta 更新 turned: what is offered looked for again (a beta found with it on is not offered
	// once it is off), as the settings' look would.
	if p.Beta != nil && s.Updater != nil {
		if !*p.Beta {
			s.Updater.Discard() // a beta downloaded goes, none is installed by itself
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s.Updater.Check(ctx)
		}()
	}
	s.logf("server: %s changed the settings", callerOf(r).Name)
	reply(w, http.StatusOK, s.settingsFor(callerOf(r)))
}

// Beta says whether Beta 更新 is on: betas offered as updates too (the updater's Options.Beta).
func (s *Server) Beta() bool {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	return s.cfg.Update.Beta
}

// SaveConfig changes the config: in memory, the session manager's live values, and the file at
// ConfigPath as it is there now (what change leaves alone stays as the file has it). One change
// at a time.
func (s *Server) SaveConfig(change func(*config.Config)) error {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if s.ConfigPath != "" {
		c, err := config.Load(s.ConfigPath)
		if err != nil {
			return err
		}
		change(&c)
		if err := c.Save(s.ConfigPath); err != nil {
			return err
		}
	}
	change(&s.cfg)
	s.m.Tune(session.TunablesOf(s.cfg))
	return nil
}

// parseDuration takes "1h30m"; "" and "0" are 0, never.
func parseDuration(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == "0" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, fmt.Errorf("%q is below 0", v)
	}
	return d, nil
}

// shortDuration writes d as the settings page offers it: "1h", "15m", "1h30m"; "0" for 0.
func shortDuration(d time.Duration) string {
	if d <= 0 {
		return "0"
	}
	v := d.String()
	if strings.HasSuffix(v, "m0s") {
		v = strings.TrimSuffix(v, "0s")
	}
	if strings.HasSuffix(v, "h0m") {
		v = strings.TrimSuffix(v, "0m")
	}
	return v
}

func isValidDirectGW(gw string) bool {
	if name, ok := strings.CutPrefix(gw, "if:"); ok {
		return name != "" && !strings.ContainsFunc(name, unicode.IsSpace)
	}
	hw, err := net.ParseMAC(gw)
	return err == nil && len(hw) == 6
}

func cleanDirectNets(in []api.DirectNet) []config.LinkDirectNet {
	seen := make(map[string]bool, len(in))
	out := make([]config.LinkDirectNet, 0, len(in))
	for _, n := range in {
		gw := strings.ToLower(strings.TrimSpace(n.GW))
		if gw == "" || seen[gw] || !isValidDirectGW(gw) {
			continue
		}
		seen[gw] = true
		out = append(out, config.LinkDirectNet{GW: gw, Name: strings.TrimSpace(n.Name)})
	}
	return out
}

func (s *Server) applyDirect(cfg config.LinkDirect) {
	nets := make([]api.DirectNet, 0, len(cfg.Nets))
	for _, n := range cfg.Nets {
		nets = append(nets, api.DirectNet{GW: n.GW, Name: n.Name})
	}
	port := cfg.Port
	if port < 0 || port > 65535 {
		s.logf("server: direct links: invalid port %d, picking a new port", port)
		port = 0
	}
	dc := serverlink.DirectConfig{On: cfg.On, Port: port, Nets: nets, AnyNet: cfg.AnyNet}
	if _, err := s.links.ConfigureDirect(dc, func(port int) {
		if err := s.SaveConfig(func(c *config.Config) {
			c.LinkDirect.Port = port
		}); err != nil {
			s.logf("server: save direct port: %v", err)
		}
	}); err != nil {
		s.logf("server: direct links: %v", err)
	}
}
