package desktop

import (
	"context"
	"time"
)

// A page can fail after a navigation, or load the shell without the app.
// A slow paint or an expired side stream alone says nothing about the page.
func (p *pane) dead(address, current string) bool {
	return p.failed.Load() || p.empty.Load() ||
		(!p.loading.Load() && current != "" && originOf(current) != originOf(address))
}

// stopRecovery invalidates any probe already in flight. u.mu held.
func (p *pane) stopRecovery() {
	p.loads.Add(1)
	if p.recoverTimer != nil {
		p.recoverTimer.Stop()
		p.recoverTimer = nil
	}
}

// paneFailed keeps the cover up with a manual retry while the server is unreachable.
func (u *ui) paneFailed(p *pane, address string, empty bool) {
	u.mu.Lock()
	if u.shows[p.name] != address || u.quitting {
		u.mu.Unlock()
		return
	}
	p.failed.Store(!empty)
	p.empty.Store(empty)
	p.loading.Store(true)
	p.stuck.Store(true)
	u.scheduleRecovery(p, address, false)
	u.mu.Unlock()
	u.railRefresh()
}

// scheduleRecovery waits for the server before navigating again. Only a real
// paint resets the delay: WebView and the native HTTP client may use different proxies.
// u.mu held.
func (u *ui) scheduleRecovery(p *pane, address string, now bool) {
	p.stopRecovery()
	n := p.loads.Load()
	delay := []time.Duration{3, 6, 12, 30}[min(p.recoverFails, 3)] * time.Second
	if now {
		delay = 0
	}
	p.recoverTimer = time.AfterFunc(delay, func() {
		if p.loads.Load() != n || p.view.Load() == nil {
			return
		}
		u.probePane(p, address, n, p.page().LoadURL)
	})
}

func (u *ui) probePane(p *pane, address string, n int64, load func(string) error) {
	up := answers(context.Background(), address)
	u.mu.Lock()
	if p.loads.Load() != n || u.shows[p.name] != address || u.quitting {
		u.mu.Unlock()
		return
	}
	p.recoverFails++
	if !up {
		u.scheduleRecovery(p, address, false)
	}
	u.mu.Unlock()
	if up {
		u.recoverPane(p, address, n, load)
	}
}

// recoverPane navigates from a browser error URL to the last address on
// this server. A newer navigation or a closed pane supersedes the probe.
func (u *ui) recoverPane(p *pane, address string, n int64, load func(string) error) {
	localCookie(address, appLog())
	u.mu.Lock()
	if p.loads.Load() != n || u.shows[p.name] != address || u.quitting {
		u.mu.Unlock()
		return
	}
	target := address + "/"
	for _, m := range u.mains {
		if m.panes[address] == p {
			target = cleanPaneURL(m.lastURL[address], target)
			break
		}
	}
	p.stopRecovery()
	p.failed.Store(false)
	p.empty.Store(false)
	p.loading.Store(true)
	p.stuck.Store(false)
	u.bePatient(p)
	u.mu.Unlock()
	u.railRefresh()
	if err := load(themed(target)); err != nil {
		u.paneFailed(p, address, false)
	}
}

// wakePanes brings forward a probe on reconnection, for one server or all.
func (u *ui) wakePanes(address string) {
	for _, p := range u.everyPane() {
		u.mu.Lock()
		server := u.shows[p.name]
		n := p.loads.Load()
		u.mu.Unlock()
		if server == "" || address != "" && server != address || p.view.Load() == nil {
			continue
		}
		if !p.dead(server, p.page().URL()) {
			continue
		}
		u.mu.Lock()
		if p.loads.Load() == n && u.shows[p.name] == server && !u.quitting {
			u.scheduleRecovery(p, server, true)
		}
		u.mu.Unlock()
	}
}
