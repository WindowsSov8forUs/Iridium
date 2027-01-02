package server

import (
	"context"
	"net"
	"os"

	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/term"
)

type socketPeerKey struct{}

// withSocketPeer records the kernel-verified peer PID of a unix-socket connection in ctx so
// hosted sessions, terminals, scripts and managed services cannot strip X-Iridium-* headers
// (e.g. via curl --unix-socket) to act as the bare host in person.
func withSocketPeer(ctx context.Context, c net.Conn) context.Context {
	if pid := netConnPeerPID(c); pid > 0 {
		return context.WithValue(ctx, socketPeerKey{}, pid)
	}
	return ctx
}

func socketPeerPID(ctx context.Context) int {
	pid, _ := ctx.Value(socketPeerKey{}).(int)
	return pid
}

func netConnPeerPID(c net.Conn) int {
	for c != nil {
		if uc, ok := c.(*net.UnixConn); ok {
			return connPeerPID(uc)
		}
		if u, ok := c.(interface{ NetConn() net.Conn }); ok {
			c = u.NetConn()
			continue
		}
		break
	}
	return 0
}

type socketPeerOwner struct {
	term    *term.Terminal
	script  string
	session string
	webTerm bool // from a person's web terminal, which one is not known
	// uncertain: caller cannot be proved not to come from a hosted agent.
	uncertain bool
	other     bool
}

// resolveSocketPeer maps a unix-socket peer PID to the local terminal, channel script, hosted
// agent session, or managed background service of this Server that spawned it.
func (s *Server) resolveSocketPeer(pid int) socketPeerOwner {
	selfPID := os.Getpid()
	if s == nil || pid <= 0 || pid == selfPID {
		return socketPeerOwner{}
	}

	termByPID := map[int]*term.Terminal{}
	if s.terms != nil {
		for _, t := range s.terms.List() {
			if t.Computer == "" {
				if p := t.Pid(); p > 0 {
					termByPID[p] = t
				}
			}
		}
	}

	scriptByPID := map[int]string{}
	s.scripts.mu.Lock()
	for _, jobs := range s.scripts.active {
		for j := range jobs {
			if j.pid > 0 && j.scriptID != "" {
				scriptByPID[j.pid] = j.scriptID
			}
		}
	}
	s.scripts.mu.Unlock()

	sessByPID := map[int]string{}
	sessByUnit := map[string]string{}
	if s.m != nil {
		for _, a := range s.m.LiveAgents() {
			if a.Unit != "" {
				sessByUnit[a.Unit+".service"] = a.ID
			}
			if a.Dir != "" {
				for _, p := range hold.LivePIDs(a.Dir) {
					if p > 0 {
						sessByPID[p] = a.ID
					}
				}
				if p := hold.ReadPID(a.Dir); p > 0 {
					sessByPID[p] = a.ID
				}
			}
		}
	}

	otherByPID := map[int]bool{}
	otherByUnit := map[string]bool{}
	if s.Procs != nil {
		units, pids := s.Procs.ManagedWork()
		for _, u := range units {
			otherByUnit[u+".service"] = true
		}
		for _, p := range pids {
			if p > 0 {
				otherByPID[p] = true
			}
		}
	}
	if s.Tunnel != nil {
		if running, p, u, _ := s.Tunnel.Info(); running {
			if u != "" {
				otherByUnit[u+".service"] = true
			}
			if p > 0 {
				otherByPID[p] = true
			}
		}
	}

	for cur, depth := pid, 0; depth < 64 && cur > 1 && cur != selfPID; depth++ {
		if t := termByPID[cur]; t != nil {
			return socketPeerOwner{term: t}
		}
		if sc := scriptByPID[cur]; sc != "" {
			return socketPeerOwner{script: sc}
		}
		if sid := sessByPID[cur]; sid != "" {
			return socketPeerOwner{session: sid}
		}
		if otherByPID[cur] {
			return socketPeerOwner{other: true}
		}
		cur = parentPID(cur)
	}

	return s.resolveSocketPeerOS(pid, sessByUnit, otherByUnit)
}
