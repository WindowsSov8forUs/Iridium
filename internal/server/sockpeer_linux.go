//go:build linux

package server

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/procmon"
)

func connPeerPID(uc *net.UnixConn) int {
	rc, err := uc.SyscallConn()
	if err != nil {
		return 0
	}
	var pid int
	_ = rc.Control(func(fd uintptr) {
		if cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED); err == nil && cred != nil && cred.Pid > 0 {
			pid = int(cred.Pid)
		}
	})
	return pid
}

func parentPID(pid int) int {
	ppid, _, ok := linuxProcStat(pid)
	if !ok {
		return 0
	}
	return ppid
}

func linuxProcStat(pid int) (ppid, tty int, ok bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, false
	}
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return 0, 0, false
	}
	fields := bytes.Fields(raw[end+1:]) // fields[0] is field 3 (state)
	if len(fields) < 5 {
		return 0, 0, false
	}
	p, err := strconv.Atoi(string(fields[1]))
	if err != nil {
		return 0, 0, false
	}
	t, _ := strconv.Atoi(string(fields[4]))
	return p, t, true
}

func linuxCgroupPath(pid int) string {
	path := "/proc/self/cgroup"
	if pid > 0 {
		path = "/proc/" + strconv.Itoa(pid) + "/cgroup"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if cg, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok && cg != "" {
			return cg
		}
	}
	return ""
}

func userManagerPrefix(cg string) string {
	const marker = "/user@"
	i := strings.Index(cg, marker)
	if i < 0 {
		return ""
	}
	rest := cg[i+len(marker):]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 || !strings.HasSuffix(rest[:slash], ".service") {
		return ""
	}
	return cg[:i+len(marker)+slash+1]
}

func (s *Server) resolveSocketPeerOS(pid int, sessByUnit map[string]string, otherByUnit map[string]bool) socketPeerOwner {
	cg := linuxCgroupPath(pid)
	if s.detached {
		// Before an empty cg: cgroup v1 alone has none.
		if !s.PeerMarked {
			return socketPeerOwner{uncertain: true}
		}
		o := platform.OriginOf(pid)
		return socketPeerOwner{webTerm: o == platform.OriginWebTerminal, uncertain: o == platform.OriginUnknown}
	}
	if cg == "" {
		return socketPeerOwner{}
	}
	unit := filepath.Base(cg)
	if rest, ok := strings.CutPrefix(unit, "iridium-term-"); ok && strings.HasSuffix(rest, ".scope") && s.terms != nil {
		core := strings.TrimSuffix(rest, ".scope")
		if dash := strings.LastIndexByte(core, '-'); dash > 0 {
			if t := s.terms.Get(core[:dash]); t != nil && t.Computer == "" {
				return socketPeerOwner{term: t}
			}
		}
	}
	if sid := sessByUnit[unit]; sid != "" {
		return socketPeerOwner{session: sid}
	}
	if otherByUnit[unit] {
		return socketPeerOwner{other: true}
	}
	if strings.HasSuffix(unit, ".scope") && s.m != nil {
		if sid := s.scopeSession(filepath.Join("/sys/fs/cgroup", cg)); sid != "" && s.m.Known(sid) {
			return socketPeerOwner{session: sid}
		}
	}
	if ownUnit := procmon.OwnUnit(); ownUnit != "" && unit != ownUnit+".service" {
		if mgr := userManagerPrefix(linuxCgroupPath(0)); mgr != "" && strings.HasPrefix(cg, mgr) {
			_, tty, ok := linuxProcStat(pid)
			if strings.HasPrefix(unit, "run-") || (ok && tty == 0) {
				return socketPeerOwner{other: true}
			}
		}
	}
	return socketPeerOwner{}
}

func (s *Server) scopeSession(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return ""
	}
	wantSock := s.cfg.SocketPath()
	for field := range strings.FieldsSeq(string(raw)) {
		p, err := strconv.Atoi(field)
		if err != nil || p <= 0 {
			continue
		}
		env, err := os.ReadFile("/proc/" + strconv.Itoa(p) + "/environ")
		if err != nil || len(env) == 0 {
			continue
		}
		var sock, sid string
		for kv := range strings.SplitSeq(string(env), "\x00") {
			switch k, v, _ := strings.Cut(kv, "="); k {
			case "IRIDIUM_SOCKET":
				sock = v
			case "IRIDIUM_SESSION":
				sid = v
			}
		}
		if sid != "" && (sock == "" || sock == wantSock) {
			return sid
		}
	}
	return ""
}
