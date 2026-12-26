package install

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/kumoSleeping/iridium/internal/store"
)

func writeTestConfigAndDB(t *testing.T, schemaVer int) string {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(map[string]string{"stateDir": state})
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if schemaVer > 0 {
		db, err := sql.Open("sqlite", filepath.Join(state, "iridium.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("PRAGMA user_version = " + string(itoa(schemaVer))); err != nil {
			t.Fatal(err)
		}
	}
	return cfgPath
}

func itoa(n int) []byte {
	if n == 0 {
		return []byte{'0'}
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return buf[i:]
}

func TestCheckDatabase(t *testing.T) {
	own := store.Schema()
	noDB := writeTestConfigAndDB(t, 0)
	if db, o, newer := CheckDatabase(noDB); db != 0 || o != own || newer {
		t.Fatalf("no db: got (%d,%d,%v)", db, o, newer)
	}
	same := writeTestConfigAndDB(t, own)
	if db, _, newer := CheckDatabase(same); db != own || newer {
		t.Fatalf("same schema: got (%d,%v)", db, newer)
	}
	older := writeTestConfigAndDB(t, own-1)
	if db, _, newer := CheckDatabase(older); db != own-1 || newer {
		t.Fatalf("older schema: got (%d,%v)", db, newer)
	}
	newerCfg := writeTestConfigAndDB(t, own+2)
	if db, _, newer := CheckDatabase(newerCfg); db != own+2 || !newer {
		t.Fatalf("newer schema: got (%d,%v)", db, newer)
	}
}

func TestDecidePlaceApp(t *testing.T) {
	same := func(a, b string) bool { return SameInstallDir(a, b, true) }
	if got := DecidePlaceApp(0, 10, true, `C:\dl\iridium.exe`, `C:\app\iridium.exe`, same); got != PlaceInstall {
		t.Fatalf("no db: %v", got)
	}
	if got := DecidePlaceApp(10, 10, true, `C:\dl\iridium.exe`, `C:\app\iridium.exe`, same); got != PlaceInstall {
		t.Fatalf("same: %v", got)
	}
	if got := DecidePlaceApp(9, 10, true, `C:\dl\iridium.exe`, `C:\app\iridium.exe`, same); got != PlaceInstall {
		t.Fatalf("self newer: %v", got)
	}
	if got := DecidePlaceApp(11, 10, true, `C:\dl\iridium.exe`, `C:\app\iridium.exe`, same); got != PlaceLaunchInstalled {
		t.Fatalf("newer with other installed: %v", got)
	}
	if got := DecidePlaceApp(11, 10, true, `c:\app\iridium.exe`, `C:\APP\iridium.exe`, same); got != PlaceKeepSelf {
		t.Fatalf("newer same as installed must not relaunch: %v", got)
	}
	if got := DecidePlaceApp(11, 10, true, `C:\dl\iridium.exe`, "", same); got != PlaceKeepSelf {
		t.Fatalf("newer without installed: %v", got)
	}
	if got := DecidePlaceApp(11, 10, false, `C:\dl\iridium.exe`, `C:\app\iridium.exe`, same); got != PlaceRefuseNewer {
		t.Fatalf("newer --place: %v", got)
	}
}

func TestDecideStart(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "prefix")
	inPrefix := filepath.Join(prefix, "iridium")
	global := filepath.Join(t.TempDir(), "global", "iridium")
	exists := func(want string) func(string) bool { return func(p string) bool { return p == want } }
	fallback := func() string { return global }

	if a, dst := DecideStart(0, 10, prefix, "iridium", true, exists(inPrefix), fallback); a != StartInstall || dst != "" {
		t.Fatalf("no db: %v %q", a, dst)
	}
	if a, dst := DecideStart(10, 10, prefix, "iridium", true, exists(inPrefix), fallback); a != StartInstall || dst != "" {
		t.Fatalf("same: %v %q", a, dst)
	}
	if a, dst := DecideStart(11, 10, prefix, "iridium", false, exists(inPrefix), fallback); a != StartUseInstalled || dst != inPrefix {
		t.Fatalf("newer in prefix: %v %q", a, dst)
	}
	if a, dst := DecideStart(11, 10, prefix, "iridium", false, exists(global), fallback); a != StartRefuseNewer || dst != "" {
		t.Fatalf("newer custom prefix must not use global: %v %q", a, dst)
	}
	if a, dst := DecideStart(11, 10, prefix, "iridium", true, exists(global), fallback); a != StartUseInstalled || dst != global {
		t.Fatalf("newer default prefix falls back to global: %v %q", a, dst)
	}
	if a, dst := DecideStart(11, 10, prefix, "iridium", true, exists(""), fallback); a != StartRefuseNewer || dst != "" {
		t.Fatalf("newer with no installed: %v %q", a, dst)
	}
}

func TestCheckDatabaseIgnoresUnknownConfigFields(t *testing.T) {
	own := store.Schema()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(state, "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = " + string(itoa(own+3))); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	cfgPath := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(map[string]any{"stateDir": state, "futureUnknownOption": true})
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if dbVer, _, newer := CheckDatabase(cfgPath); dbVer != own+3 || !newer {
		t.Fatalf("unknown config field hid newer schema: (%d, %v)", dbVer, newer)
	}
}
