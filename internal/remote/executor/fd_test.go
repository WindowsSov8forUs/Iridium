package executor

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"

	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

func openFor(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ent := range entries {
		path, err := os.Readlink("/proc/self/fd/" + ent.Name())
		if err == nil && filepath.Dir(path) == dir {
			count++
		}
	}
	return count
}

func TestChildOwnsLogs(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc/self/fd")
	}
	e, err := New(Options{State: t.TempDir(), Shell: true, MachineID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, err = e.start("fd", spec{Argv: []string{"/bin/sh", "-c", `read line; echo "$line"; echo done >&2`}}); err != nil {
		t.Fatal(err)
	}
	h := e.holder("fd")
	if n := openFor(t, h.dir); n != 0 {
		t.Errorf("executor kept %d log descriptors while child was alive", n)
	}
	if _, err = h.write(1, "hello"); err != nil {
		t.Fatal(err)
	}
	<-h.ended
	for file, want := range map[string]string{fileOut: "hello\n", fileErr: "done\n"} {
		if b, err := os.ReadFile(filepath.Join(h.dir, file)); err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", file, b, err)
		}
	}
}

func TestLateLogClose(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc/self/fd")
	}
	synctest.Test(t, func(t *testing.T) {
		h := (&Executor{o: Options{State: t.TempDir()}}).newHolder("late")
		if err := os.MkdirAll(h.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		c := new(wire.Conn)
		h.tail(c, 0)
		synctest.Wait()
		// A partial line keeps the reader active without sending a frame.
		if err := os.WriteFile(filepath.Join(h.dir, fileOut), []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
		h.poke()
		synctest.Wait()
		if n := openFor(t, h.dir); n != 1 {
			t.Errorf("active reader descriptors=%d", n)
		}
		h.untail(c)
		synctest.Wait()
		if n := openFor(t, h.dir); n != 0 {
			t.Fatalf("stopped reader kept %d late log descriptor", n)
		}
	})
}

func TestIdleReadAlloc(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := (&Executor{o: Options{State: t.TempDir()}}).newHolder("idle")
		if err := os.MkdirAll(h.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(h.dir, fileOut), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		c := new(wire.Conn)
		h.tail(c, 0)
		synctest.Wait()
		// Exclude the initial read window. TotalAlloc is process-wide, so allow
		// ample room for timers and other activity during the 32 idle polls.
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < 32; i++ {
			h.poke()
			synctest.Wait()
		}
		runtime.ReadMemStats(&after)
		h.untail(c)
		synctest.Wait()
		n := after.TotalAlloc - before.TotalAlloc
		t.Logf("allocated %d bytes in 32 empty polls", n)
		if n > 4<<20 {
			t.Fatalf("allocated a read window per poll: %d bytes in 32 polls", n)
		}
	})
}
