// Package storetest gives tests a database of the current schema without running its migrations
// each time: store.Open runs them once a process, into a database of its own, and Seeded copies that.
//
// The migrations are many (a hundred statements, ALTER TABLEs among them, each of which reads the
// whole schema again), about a tenth of a second of SQLite's work for one new database. That work is
// not done side by side: modernc's libc takes one lock for every allocation of every SQLite in the
// process, so a test package that opens a store in each of its parallel tests spent seconds in
// each test's setup queued on that lock (internal/server: 16 opens side by side took 2.9 s).
package storetest

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kumoSleeping/iridium/internal/store"
)

var (
	once  sync.Once
	image []byte
	err   error
)

// made opens a new database once, in a directory of its own, and keeps its file's bytes.
func made() ([]byte, error) {
	once.Do(func() {
		dir, e := os.MkdirTemp("", "iridium-storetest-*")
		if e != nil {
			err = e
			return
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "iridium.db")
		st, e := store.Open(path)
		if e != nil {
			err = e
			return
		}
		// No node ID: each database Seeded makes is a node of its own (made as it opens).
		if e := st.Keep(store.NodeKey, ""); e != nil {
			err = e
			return
		}
		if e := st.Close(); e != nil {
			err = e
			return
		}
		// Closed, the last connection has written the log back into the file and removed it: the
		// file alone is the database.
		if fi, e := os.Stat(path + "-wal"); e == nil && fi.Size() > 0 {
			err = fmt.Errorf("storetest: %s-wal left after close (%d bytes)", path, fi.Size())
			return
		}
		image, err = os.ReadFile(path)
	})
	return image, err
}

// Seeded writes a new, empty database of the current schema at path (0600, its directory made),
// as store.Open leaves a new one, and returns path: store.Open of it then has nothing to migrate.
func Seeded(t testing.TB, path string) string {
	t.Helper()
	b, err := made()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// SeededAs is Seeded with node for its node ID (store.NodeKey): a test that writes IDs whole
// ("<node>/agent:<session>") by a node it names.
func SeededAs(t testing.TB, path, node string) string {
	t.Helper()
	st, err := store.Open(Seeded(t, path))
	if err == nil {
		err = st.Keep(store.NodeKey, node)
		if e := st.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// Open is store.Open of a database Seeded made at path, closed when the test ends.
func Open(t testing.TB, path string) *store.Store {
	t.Helper()
	st, err := store.Open(Seeded(t, path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}
