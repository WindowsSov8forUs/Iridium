package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/store"
)

// PlaceAction says what desktop installation should do before touching disk or shortcuts.
type PlaceAction int

const (
	PlaceInstall PlaceAction = iota
	PlaceLaunchInstalled
	PlaceKeepSelf
	PlaceRefuseNewer
)

// StartAction says what ir start should do before placing its own binary.
type StartAction int

const (
	StartInstall StartAction = iota
	StartUseInstalled
	StartRefuseNewer
)

// DatabaseSchema returns the user_version of iridium.db for configPath, or 0 if absent/unreadable.
// Reads only stateDir loosely so unknown fields added by a newer version never hide the schema.
func DatabaseSchema(configPath string) int {
	if configPath == "" {
		configPath = config.DefaultPath()
	}
	stateDir := ""
	if b, err := os.ReadFile(configPath); err == nil {
		var raw struct {
			StateDir string `json:"stateDir"`
		}
		if json.Unmarshal(b, &raw) == nil {
			stateDir = raw.StateDir
		}
	}
	if stateDir == "" {
		stateDir = config.Default().StatePath()
	}
	v, _ := store.VersionAt(filepath.Join(stateDir, "iridium.db"))
	return v
}

// DatabaseNewer reports whether an existing database schema is newer than ownSchema.
func DatabaseNewer(dbSchema, ownSchema int) bool {
	return dbSchema > 0 && dbSchema > ownSchema
}

// CheckDatabase compares the local database schema for configPath against this binary's schema.
func CheckDatabase(configPath string) (dbSchema, ownSchema int, newer bool) {
	dbSchema = DatabaseSchema(configPath)
	ownSchema = store.Schema()
	return dbSchema, ownSchema, DatabaseNewer(dbSchema, ownSchema)
}

// SameInstallDir compares two install directories, folding ASCII/Unicode case on Windows.
func SameInstallDir(a, b string, foldCase bool) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if foldCase {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// DecidePlaceApp chooses what PlaceApp does before overwriting files, tasks, or registry entries.
func DecidePlaceApp(dbSchema, ownSchema int, launch bool, self, installed string, samePath func(a, b string) bool) PlaceAction {
	if !DatabaseNewer(dbSchema, ownSchema) {
		return PlaceInstall
	}
	if !launch {
		return PlaceRefuseNewer
	}
	if installed != "" && (samePath == nil || !samePath(self, installed)) {
		return PlaceLaunchInstalled
	}
	return PlaceKeepSelf
}

// DecideStart chooses what ir start does before placing its own binary into prefix.
// fallback is only consulted when useGlobal is true (the default install prefix).
func DecideStart(dbSchema, ownSchema int, prefix, name string, useGlobal bool, exists func(string) bool, fallback func() string) (StartAction, string) {
	if !DatabaseNewer(dbSchema, ownSchema) {
		return StartInstall, ""
	}
	if prefix != "" {
		cand := filepath.Join(prefix, name)
		if exists != nil && exists(cand) {
			return StartUseInstalled, cand
		}
	}
	if useGlobal && fallback != nil {
		if p := fallback(); p != "" && (exists == nil || exists(p)) {
			return StartUseInstalled, p
		}
	}
	return StartRefuseNewer, ""
}

// CheckStart compares configPath's database against this binary and finds an installed program to
// keep when the database is newer.
func CheckStart(configPath, prefix string, useGlobal bool) (StartAction, string, int, int) {
	db, own, _ := CheckDatabase(configPath)
	action, target := DecideStart(db, own, prefix, exeName, useGlobal, regularFile, newerProgramPath)
	return action, target, db, own
}

// NewerDatabaseError formats the refusal message shared by --place and ir start.
func NewerDatabaseError(dbSchema, ownSchema int, noInstalled bool) error {
	if noInstalled {
		return fmt.Errorf("本机数据库版本为 %d，高于当前程序支持的 %d，且未找到已安装的程序；请先更新程序", dbSchema, ownSchema)
	}
	return fmt.Errorf("local database schema %d is newer than this binary's %d; refusing to overwrite installed program", dbSchema, ownSchema)
}

func regularFile(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func isDefaultPrefix(prefix, defPrefix string) bool {
	return SameInstallDir(prefix, defPrefix, runtime.GOOS == "windows")
}

// IsDefaultPrefix compares prefix against defPrefix using the current OS's path rules.
func IsDefaultPrefix(prefix, defPrefix string) bool {
	return isDefaultPrefix(prefix, defPrefix)
}

// NewerProgramPath locates an installed binary (including Windows uninstall registry entries) and
// is only intended to be called once the local database is confirmed newer than this binary.
func NewerProgramPath() string { return newerProgramPath() }

// ListenOf loosely reads only "listen" from configPath (defaulting to config.Default().Listen)
// so newer-database startup paths are not blocked by unknown fields added by a newer version.
func ListenOf(configPath string) string {
	if configPath == "" {
		configPath = config.DefaultPath()
	}
	if b, err := os.ReadFile(configPath); err == nil {
		var raw struct {
			Listen string `json:"listen"`
		}
		if json.Unmarshal(b, &raw) == nil && raw.Listen != "" {
			return raw.Listen
		}
	}
	return config.Default().Listen
}

// Swap puts tmp in dst's place using the platform's replacement logic.
func Swap(tmp, dst string) error { return swap(tmp, dst) }
