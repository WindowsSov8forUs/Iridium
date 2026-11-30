package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// A new folder where the file browser shows (kumo, 2026-11-30): anywhere in scope, the home's
// outside too; what the system refuses is said as such (no_permission), one there as exists, a
// hidden name refused.
func TestMakeFolderWhereShown(t *testing.T) {
	t.Parallel()
	l := start(t)
	outside := t.TempDir()
	var made api.FolderReply
	l.want(200, "socket", "POST", "/v1/internal/folders", api.NewFolder{Path: outside, Name: "DreamPrism"}, &made)
	if st, err := os.Stat(filepath.Join(outside, "DreamPrism")); err != nil || !st.IsDir() || made.Path != filepath.Join(outside, "DreamPrism") {
		t.Fatalf("made: %+v %v", made, err)
	}
	var e api.Error
	if l.want(409, "socket", "POST", "/v1/internal/folders", api.NewFolder{Path: outside, Name: "DreamPrism"}, &e); e.Code != "exists" {
		t.Errorf("one there: %+v", e)
	}
	l.want(400, "socket", "POST", "/v1/internal/folders", api.NewFolder{Path: outside, Name: ".hidden"}, nil)
	if os.Geteuid() != 0 {
		locked := filepath.Join(outside, "locked")
		os.Mkdir(locked, 0o555)
		e = api.Error{}
		if l.want(403, "socket", "POST", "/v1/internal/folders", api.NewFolder{Path: locked, Name: "x"}, &e); e.Code != "no_permission" {
			t.Errorf("read only: %+v", e)
		}
		var ls api.DirListing
		if l.want(200, "socket", "GET", "/v1/internal/files?path="+locked, nil, &ls); !ls.ReadOnly {
			t.Errorf("listing of a read-only folder: %+v", ls)
		}
	}
}

// An executor from before CodeNoPermission says a folder the system refused as CodeFailed and
// the error's words: taken as no_permission all the same.
func TestRefusedThere(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]bool{
		&wire.Error{Code: wire.CodeFailed, Message: "mkdir /srv/x: permission denied"}:   true,
		&wire.Error{Code: wire.CodeFailed, Message: `mkdir C:\x: Access is denied.`}:     true,
		&wire.Error{Code: wire.CodeFailed, Message: "mkdir /x: no space left on device"}: false,
		&wire.Error{Code: wire.CodeDenied, Message: "permission denied"}:                 false,
	} {
		if got := refusedThere(err); got != want {
			t.Errorf("%v: %v", err, got)
		}
	}
}
