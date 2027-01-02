//go:build !windows

package main

import (
	"bufio"
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/handoff"
	"github.com/kumoSleeping/iridium/internal/webterm"
)

// handover runs the binary now on disk in place of this process, its sockets kept open for it
// (connections made meanwhile wait, docs/public.md "更新不断连"): the same pid, so systemd and
// launchd see no restart. Under a systemd unit whose file changed since it started, the unit is
// restarted instead, to take the change. The holders run in units of their own either way.
func handover(socks []handoff.Socket) int {
	if unit := ownUnit(); unit != "" && unitChanged(unit) {
		release(socks)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, "systemctl", "--user", "restart", "--no-block", unit).Run(); err != nil {
			log.Printf("update: restart %s: %v", unit, err)
			return 1
		}
		return 0
	}
	exe, err := os.Executable()
	if err == nil {
		err = handoff.Exec(socks, append([]string{exe}, os.Args[1:]...), webterm.Keep(os.Environ()))
	}
	log.Printf("update: exec the new binary: %v", err)
	release(socks)
	return 1 // the service manager starts it again
}

func release(socks []handoff.Socket) {
	for _, s := range socks {
		s.L.Release()
	}
}

// unitChanged: the unit's file changed since systemd read it (NeedDaemonReload).
func unitChanged(unit string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "-p", "NeedDaemonReload", "--value", unit).Output()
	return err == nil && strings.TrimSpace(string(out)) == "yes"
}

// ownUnit is the user service this process runs in, from its cgroup; "" for none.
func ownUnit() string {
	if os.Getenv("INVOCATION_ID") == "" {
		return ""
	}
	f, err := os.Open("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		_, path, _ := strings.Cut(sc.Text(), "::")
		if name := filepath.Base(path); strings.HasSuffix(name, ".service") && strings.Contains(path, "/user@") {
			return name
		}
	}
	return ""
}
