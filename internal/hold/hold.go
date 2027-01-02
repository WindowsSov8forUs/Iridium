// Package hold is the holder: one small process per agent process, started away from the daemon
// (systemd-run --user on Linux, a supervisor of its own on macOS) so that restarting Iridium never cuts a turn short. It uses files
// only: a named pipe it reads lines from and writes to the agent's stdin, and the
// files below in the hold directory. It never parses the agent's protocol.
//
// The holder's half is Run and StopPost; the daemon's half (Prepare, Input, Tail, ReadExit) is in
// client.go. Both halves share the file names and formats defined here, which only ever gain
// fields, since a holder started by an older binary may outlive it.
package hold

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/webterm"
)

// Files of a hold directory.
const (
	FileSpec      = "spec.json"  // what to run, written by the daemon before the holder starts (0600); its env is gone once read
	FileIn        = "in"         // named pipe: lines for the agent's stdin (on Windows a pipe of its own, pipeName)
	FileInLog     = "in.log"     // each line written to stdin, after the size of out.log at the time and a space
	FileOutLog    = "out.log"    // the agent's stdout, byte for byte; appended to by every agent process
	FileErrLog    = "err.log"    // the agent's stderr, and the holder's own complaints
	FileExit      = "exit"       // one JSON line: how the agent (or the holder) ended
	FilePID       = "pid"        // the agent's pid, once it runs
	FileHolderPID = "holder.pid" // the holder supervisor's own pid, while it holds FileLock
	FileLock      = "lock"       // flocked while a holder runs here
)

// Spec is what the holder runs. Env is the agent's whole environment: none of the holder's own
// is passed down. Argv[0] without a slash is looked up on Env's PATH.
type Spec struct {
	Argv []string `json:"argv"`
	Env  []string `json:"env"`
	Cwd  string   `json:"cwd"`
	// How long SIGTERM waits after closing stdin before it signals the process group, and again
	// before SIGKILL. 0: DefaultStopGrace.
	StopGraceMS int `json:"stopGraceMs,omitempty"`
	// DirectTerm: on stop signal, close stdin and immediately send SIGTERM to the child's
	// process group (skipping the stdin-only wait used by interactive agents).
	DirectTerm bool `json:"directTerm,omitempty"`
	// StopCmd, when non-empty, is written as a line to the child's stdin on stop signal
	// before closing stdin and waiting StopGrace prior to SIGTERM (e.g. "stop" for game servers).
	StopCmd string `json:"stopCmd,omitempty"`
	// MaxLogBytes, when > 0, caps out.log and err.log by rotating each to .1 at this size.
	MaxLogBytes int64 `json:"maxLogBytes,omitempty"`
	// NoStdin binds the child's stdin to /dev/null and skips opening the input pipe
	// (for one-shot shell commands that expect immediate EOF on stdin).
	NoStdin bool `json:"noStdin,omitempty"`
	// Tmp is the child's TMPDIR, made where it is not ("" the environment's own). It stays past the
	// child's end, for the next one: whoever gave it removes it.
	Tmp string `json:"tmp,omitempty"`
}

// DefaultStopGrace leaves Claude time to finish its transcript after stdin closes (Rhodium §6.2).
const DefaultStopGrace = 5 * time.Second

// Exit is the exit file. From is "agent" when the holder saw its agent end (Code, or Signal if a
// signal killed it), "holder" when the holder itself ended without writing one (StopPost, from
// systemd's view of the holder). Signal names go without "SIG", as systemd writes them: KILL, TERM.
type Exit struct {
	From   string  `json:"from"`
	Code   *int    `json:"code"`
	Signal *string `json:"signal"`
	// Stopped: the holder was told to stop, and the agent ended by that and not of itself. Who told
	// it may be the machine shutting down.
	Stopped bool `json:"stopped,omitempty"`
}

// goneEvery is how often a holder looks whether its directory is still there.
var goneEvery = time.Minute

// CodeCannotStart is the agent's code when the holder could not start it (no program, bad spec).
const CodeCannotStart = 127

// Main is `iridium hold ...`: `hold <dir>` holds one agent process; `hold --stop-post <dir>` is the
// unit's ExecStopPost; `hold --unit <file>` is the supervisor of a platform.Detached unit.
func Main(args []string) int {
	// Holders reuse the main Iridium binary; tighten GC and heap limit so N idle holders
	// keep a small RSS footprint instead of growing to default 20-35 MB each.
	debug.SetMemoryLimit(16 << 20)
	debug.SetGCPercent(50)
	if code, ok := platform.Supervise(args); ok {
		return code
	}
	switch {
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		return Run(args[0])
	case len(args) == 2 && args[0] == "--stop-post":
		return StopPost(args[1])
	case len(args) == 1 && args[0] == webterm.Arg:
		return webterm.Main()
	}
	fmt.Fprintln(os.Stderr, "usage: iridium hold <dir> | iridium hold --stop-post <dir> | iridium hold --web-terminals")
	return 2
}

// OpenInput opens the hold directory's input channel (a Unix FIFO or a Windows named pipe).
func OpenInput(dir string) (io.ReadCloser, error) { return openInput(dir) }

// Run holds one agent process in dir until it exits, then writes the exit file. SIGTERM closes the
// agent's stdin, so an idle agent exits by itself; if it has not after the grace, its process
// group gets SIGTERM, then SIGKILL. The holder's own exit code is 0 whenever it wrote the exit file.
func Run(dir string) int {
	errLog, err := os.OpenFile(filepath.Join(dir, FileErrLog), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "iridium-hold: %v\n", err)
		return 1
	}
	logf := func(format string, a ...any) { fmt.Fprintf(errLog, "iridium-hold: "+format+"\n", a...) }

	// One holder per directory: a second would interleave two agents' output.
	unlock, err := platform.TryLock(filepath.Join(dir, FileLock))
	for i := 0; err != nil && i < 50 && !Alive(dir); i++ { // somebody only looks (Alive)
		time.Sleep(time.Millisecond)
		unlock, err = platform.TryLock(filepath.Join(dir, FileLock))
	}
	if err != nil {
		logf("another holder holds %s: %v", dir, err)
		return 1
	}
	defer unlock()
	if err := writeFile(filepath.Join(dir, FileHolderPID), []byte(strconv.Itoa(os.Getpid())+"\n")); err != nil {
		logf("writing the holder pid file: %v", err)
	}

	cannot := func(format string, a ...any) int {
		logf(format, a...)
		if err := writeExit(dir, Exit{From: "agent", Code: ptr(CodeCannotStart)}, true); err != nil {
			logf("writing the exit file: %v", err)
			return 1
		}
		return 0
	}

	spec, err := readSpec(dir)
	if err != nil {
		return cannot("bad spec: %v", err)
	}
	// Read once: the environment, which has secrets in it, does not stay on the disk.
	if err := forgetEnv(dir, spec); err != nil {
		logf("taking the environment out of the spec file: %v", err)
	}
	var stdoutW io.Writer
	var stderrW io.Writer = errLog
	var outSize func() int64
	if spec.MaxLogBytes > 0 {
		bwOut, berr := newBoundedWriter(filepath.Join(dir, FileOutLog), spec.MaxLogBytes)
		if berr != nil {
			return cannot("%v", berr)
		}
		defer bwOut.Close()
		_ = errLog.Close()
		bwErr, berr := newBoundedWriter(filepath.Join(dir, FileErrLog), spec.MaxLogBytes)
		if berr != nil {
			return cannot("%v", berr)
		}
		defer bwErr.Close()
		logf = func(format string, a ...any) { fmt.Fprintf(bwErr, "iridium-hold: "+format+"\n", a...) }
		stdoutW = bwOut
		stderrW = bwErr
		outSize = bwOut.Size
	} else {
		out, oerr := os.OpenFile(filepath.Join(dir, FileOutLog), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if oerr != nil {
			return cannot("%v", oerr)
		}
		defer out.Close()
		// A line the last agent left without its newline would swallow this one's first line.
		if err := endLine(out, filepath.Join(dir, FileOutLog)); err != nil {
			return cannot("%v", err)
		}
		stdoutW = out
		outSize = func() int64 {
			if st, err := out.Stat(); err == nil {
				return st.Size()
			}
			return -1
		}
	}
	var inLog *os.File
	if !spec.NoStdin {
		inLog, err = os.OpenFile(filepath.Join(dir, FileInLog), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			return cannot("%v", err)
		}
		defer inLog.Close()
	}
	fifo, err := openInput(dir)
	if err != nil {
		return cannot("%v", err)
	}
	defer fifo.Close()

	path, err := LookPath(spec.Argv[0], spec.Env)
	if err != nil {
		return cannot("cannot start %s: %v", spec.Argv[0], err)
	}
	env := spec.Env
	if spec.Tmp != "" {
		if err := os.MkdirAll(spec.Tmp, 0o700); err != nil {
			return cannot("making its TMPDIR: %v", err)
		}
		env = withTmp(env, spec.Tmp)
	}

	// Stdout and stderr are the files themselves: byte for byte, nothing to drain, and an agent
	// that writes while no one reads (pi) never stalls.
	cmd := &exec.Cmd{
		Path: path, Args: spec.Argv, Env: env, Dir: spec.Cwd,
		Stdout: stdoutW, Stderr: stderrW,
		SysProcAttr: groupAttr(spec.Argv),
	}
	if spec.MaxLogBytes > 0 {
		// Bounded writers use pipes; bound how long Wait waits for inherited grandchild FDs
		// after the main process exits so the holder always writes exit and terminates.
		cmd.WaitDelay = 3 * time.Second
	}
	var stdin io.WriteCloser
	if !spec.NoStdin {
		stdin, err = cmd.StdinPipe()
		if err != nil {
			return cannot("%v", err)
		}
	}
	// Handled before the agent starts, so a stop that comes at once is not lost.
	sigs := make(chan os.Signal, 1)
	notifyStop(sigs)
	if err := cmd.Start(); err != nil {
		return cannot("cannot start %s: %v", spec.Argv[0], err)
	}
	pid := cmd.Process.Pid
	grp := newGroup(pid, logf)
	defer grp.close()
	if err := writeFile(filepath.Join(dir, FilePID), []byte(strconv.Itoa(pid)+"\n")); err != nil {
		logf("writing the pid file: %v", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	if !spec.NoStdin {
		go pump(fifo, stdin, inLog, outSize, logf)
	} else {
		go func() { _, _ = io.Copy(io.Discard, fifo) }()
	}

	grace := DefaultStopGrace
	if spec.StopGraceMS > 0 {
		grace = time.Duration(spec.StopGraceMS) * time.Millisecond
	}
	var next <-chan time.Time
	stage := 0 // 1: stdin closed; 2: the group got SIGTERM; 3: SIGKILL
	stop := func() {
		if stage != 0 {
			return
		}
		stage = 1
		switch {
		case stdin == nil:
			stage = 2
			grp.term()
		case spec.StopCmd != "":
			// Write stop command asynchronously so a full/unread stdin pipe can never
			// block the stop escalation timer (SIGTERM -> SIGKILL).
			cmdLine := strings.TrimRight(spec.StopCmd, "\r\n") + "\n"
			go func() {
				_, _ = io.WriteString(stdin, cmdLine)
				_ = stdin.Close()
			}()
		default:
			_ = stdin.Close()
			if spec.DirectTerm {
				stage = 2
				grp.term()
			}
		}
		next = time.After(grace)
	}
	look := time.NewTicker(goneEvery)
	defer look.Stop()
	gone := false
	for {
		select {
		case <-done:
			x := exitOf(cmd.ProcessState)
			x.Stopped = stage > 0
			if err := writeExit(dir, x, true); err != nil {
				logf("writing the exit file: %v", err)
				return 1
			}
			return 0
		case <-sigs:
			stop()
		case <-look.C:
			// Its directory gone, no daemon can find this holder or stop it: it ends by itself.
			// Seen twice, so that a disk away for a moment is not taken for that.
			_, err := os.Stat(dir)
			was := gone
			if gone = errors.Is(err, os.ErrNotExist); gone && was {
				stop()
			}
		case <-next:
			stage++
			if stage == 2 {
				logf("agent %d still running %v after its stdin closed: SIGTERM to its group", pid, grace)
				grp.term()
				next = time.After(grace)
			} else {
				logf("agent %d still running: SIGKILL to its group", pid)
				grp.kill()
				next = nil
			}
		}
	}
}

// pump copies whole lines from the pipe to the agent's stdin, splitting on 0x0A only and never
// decoding, recording each in in.log first (Rhodium's recording format: out.log's size, a space,
// the line). A line of any length is taken.
func pump(fifo io.Reader, stdin io.Writer, inLog *os.File, outSize func() int64, logf func(string, ...any)) {
	r := bufio.NewReaderSize(fifo, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if !errors.Is(err, os.ErrClosed) { // closed: the holder is ending
				logf("reading the input pipe: %v", err)
			}
			return
		}
		size := outSize()
		rec := append(strconv.AppendInt(make([]byte, 0, len(line)+21), size, 10), ' ')
		if _, err := inLog.Write(append(rec, line...)); err != nil {
			logf("writing in.log: %v", err)
		}
		if _, err := stdin.Write(line); err != nil {
			logf("writing the agent's stdin: %v", err)
			return
		}
	}
}

// StopPost is the unit's ExecStopPost: an exit file for a holder that ended without writing one,
// from systemd's EXIT_CODE (exited, killed, dumped) and EXIT_STATUS (the code, or the signal's
// name). It never replaces one that is there.
func StopPost(dir string) int {
	e := Exit{From: "holder"}
	status := os.Getenv("EXIT_STATUS")
	switch os.Getenv("EXIT_CODE") {
	case "exited":
		if n, err := strconv.Atoi(status); err == nil {
			e.Code = &n
		}
	case "killed", "dumped":
		if status != "" {
			e.Signal = &status
		}
	}
	if err := writeExit(dir, e, false); err != nil {
		fmt.Fprintf(os.Stderr, "iridium-hold: %v\n", err)
		return 1
	}
	return 0
}

func readSpec(dir string) (Spec, error) {
	var s Spec
	b, err := os.ReadFile(filepath.Join(dir, FileSpec))
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if len(s.Argv) == 0 || s.Argv[0] == "" {
		return s, errors.New("no argv")
	}
	return s, nil
}

// forgetEnv writes s to dir's spec file without its environment.
func forgetEnv(dir string, s Spec) error {
	s.Env = nil
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, FileSpec), b)
}

// ForgetEnv takes the environment out of the spec file of a dir whose holder has read it: one of a
// holder from before holders did so themselves.
func ForgetEnv(dir string) error {
	if ReadPID(dir) == 0 {
		if e, _ := ReadExit(dir); e == nil {
			return nil // not started yet: it will read it
		}
	}
	s, err := readSpec(dir)
	if errors.Is(err, os.ErrNotExist) || err == nil && s.Env == nil {
		return nil
	}
	if err != nil {
		return err
	}
	return forgetEnv(dir, s)
}

// endLine appends a newline to path unless it is empty or ends with one.
func endLine(out *os.File, path string) error {
	r, err := os.Open(path)
	if err != nil {
		return err
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil || st.Size() == 0 {
		return err
	}
	last := make([]byte, 1)
	if _, err := r.ReadAt(last, st.Size()-1); err != nil {
		return err
	}
	if last[0] != '\n' {
		_, err = out.Write([]byte{'\n'})
	}
	return err
}

// writeExit writes the exit file whole or not at all. replace: the agent's, which the holder
// writes once per run; otherwise an exit file already there is kept.
func writeExit(dir string, e Exit, replace bool) error {
	final := filepath.Join(dir, FileExit)
	if !replace {
		if _, err := os.Lstat(final); err == nil {
			return nil
		}
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", final, os.Getpid())
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if replace {
		return os.Rename(tmp, final)
	}
	defer os.Remove(tmp)
	if err := os.Link(tmp, final); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// writeFile replaces path with data at once.
func writeFile(path string, data []byte) error {
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ptr[T any](v T) *T { return &v }

// withTmp is env with tmpDir as its temporary directory.
func withTmp(env []string, tmpDir string) []string {
	out := make([]string, 0, len(env)+3)
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if k == "TMPDIR" || (runtime.GOOS == "windows" && (strings.EqualFold(k, "TMP") || strings.EqualFold(k, "TEMP"))) {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "TMPDIR="+tmpDir)
	if runtime.GOOS == "windows" {
		out = append(out, "TMP="+tmpDir, "TEMP="+tmpDir)
	}
	return out
}
