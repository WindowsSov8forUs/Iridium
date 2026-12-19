package main

import (
	"log"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/kumoSleeping/iridium/internal/desktop"
	"github.com/kumoSleeping/iridium/internal/handoff"
	"github.com/kumoSleeping/iridium/internal/platform"
)

func init() {
	// A restarted daemon takes the sockets the old one hands it first (it waits for this), then
	// waits for it to end: it holds the daemon's lock till then.
	handoff.Adopt()
	if s := os.Getenv(handoff.WaitEnv); s != "" {
		os.Unsetenv(handoff.WaitEnv)
		if pid, err := strconv.Atoi(s); err == nil {
			for end := time.Now().Add(15 * time.Second); platform.Alive(pid) && time.Now().Before(end); {
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	hideConsole()
}

// handover runs the binary on disk (the new one, after an update) with this daemon's arguments,
// on its own, its sockets duplicated into it (docs/public.md "更新不断连"); this one ends once
// it has them, and the new one starts serving once this one has gone. The holders run on their
// own and keep running.
func handover(socks []handoff.Socket) int {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("update: %v", err)
		return 1
	}
	newCmd := func(flags uint32) *exec.Cmd {
		cmd := exec.Command(exe, os.Args[1:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
		return cmd
	}
	const noWindow = 0x08000000 // CREATE_NO_WINDOW
	cmd := newCmd(noWindow | windows.CREATE_BREAKAWAY_FROM_JOB)
	started, err := handoff.Spawn(cmd, socks)
	if !started {
		cmd = newCmd(noWindow)
		started, err = handoff.Spawn(cmd, socks)
	}
	if err != nil {
		log.Printf("update: hand the sockets over: %v", err)
	}
	if started {
		tellNext(cmd.Process.Pid)
		return 0
	}
	// Not started at all: on its own sockets, the old way.
	for _, s := range socks {
		s.L.Release()
	}
	cmd = newCmd(noWindow)
	cmd.Env = append(handoff.WithNext(os.Environ()), handoff.WaitEnv+"="+strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		log.Printf("update: start the new binary: %v", err)
		return 1
	}
	tellNext(cmd.Process.Pid)
	return 0
}

// tellNext tells the runtime that started this daemon (if one did) the process that goes on in
// its place: taken over, not a second daemon started beside it (handoff.NextEnv).
func tellNext(pid int) {
	if err := handoff.TellNext(pid); err != nil {
		log.Printf("update: tell the runtime: %v", err)
	}
}

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	procFreeConsole           = kernel32.NewProc("FreeConsole")
	procGetConsoleWindow      = kernel32.NewProc("GetConsoleWindow")
)

// hideConsole: the daemon or the runtime started by the logon task gets a console window of its
// own; it lets it go (the window closes) when no one else is at that console. In a terminal it
// stays. A console with no window (started with CREATE_NO_WINDOW, as the runtime starts its
// server) stays too: a process with no console at all gives every console program it starts
// without CREATE_NO_WINDOW a window of its own (WindowsSov8, 2026-12-18: 此电脑 opened with the
// service just started, its server's check of each agent's --version popped up five or six
// terminals). The runtime with none (let go, or started apart) writes its log and its server's to
// a file (desktop.RuntimeLog): its children are given its stderr, not a console's handle let go.
func hideConsole() {
	if len(os.Args) == 1 {
		if programName == "ir" || programName == "ir-cu" || programName == "gh" {
			return
		}
	} else if os.Args[1] != "serve" && os.Args[1] != "run" && os.Args[1] != "window" {
		return
	}
	var pids [2]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), 2)
	if w, _, _ := procGetConsoleWindow.Call(); n == 1 && w != 0 {
		_, _, _ = procFreeConsole.Call()
	}
	if len(os.Args) > 1 && os.Args[1] == "run" && n <= 1 {
		if f := desktop.RuntimeLog(); f != nil {
			os.Stdout, os.Stderr = f, f
			log.SetOutput(f)
		}
	}
}
