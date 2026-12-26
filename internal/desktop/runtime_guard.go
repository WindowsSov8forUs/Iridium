package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/install"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/version"
)

// probeTimeout bounds each schema/version probe; antivirus scanning a new binary on Windows can
// take several seconds. Tests override it.
var probeTimeout = 30 * time.Second

type guardAction int

const (
	guardAllow guardAction = iota
	guardBlock
	guardDefer
)

// probeBinarySchema asks exe for its database schema version via `exe schema`.
// If exe does not understand `schema`, it falls back to `exe version`.
// A timeout returns an error immediately without running a second probe.
func probeBinarySchema(ctx context.Context, exe string) (schema int, known bool, ver string, err error) {
	c1, cancel1 := context.WithTimeout(ctx, probeTimeout)
	defer cancel1()
	cmd := exec.CommandContext(c1, exe, "schema")
	quiet(cmd)
	out, e := cmd.Output()
	if e == nil {
		s := strings.TrimSpace(string(out))
		if n, perr := strconv.Atoi(s); perr == nil && n > 0 {
			return n, true, "", nil
		}
	}
	if c1.Err() != nil {
		return 0, false, "", c1.Err()
	}
	c2, cancel2 := context.WithTimeout(ctx, probeTimeout)
	defer cancel2()
	vcmd := exec.CommandContext(c2, exe, "version")
	quiet(vcmd)
	vout, ve := vcmd.Output()
	if ve != nil {
		return 0, false, "", ve
	}
	v := strings.TrimSpace(string(vout))
	v = strings.TrimSpace(strings.TrimPrefix(v, "iridium "))
	return 0, false, v, nil
}

// shouldBlockReplacement decides whether the runtime must stay on its current binary instead of
// handing over to the replacement at self. A slow/errored probe defers handover until the next tick.
func shouldBlockReplacement(self, selfVersion string, dbSchema int, refused []string, probe func(string) (int, bool, string, error)) (guardAction, string) {
	if dbSchema <= 0 {
		return guardAllow, ""
	}
	// A beta that failed StartTrial put Prev back and listed itself in .refused; allow handover so
	// the two versions do not bounce back and forth.
	if version.IsBeta(selfVersion) && slices.Contains(refused, selfVersion) {
		return guardAllow, ""
	}
	if probe == nil {
		return guardAllow, ""
	}
	schema, known, ver, err := probe(self)
	if known {
		if schema < dbSchema {
			return guardBlock, fmt.Sprintf("schema %d < database %d", schema, dbSchema)
		}
		return guardAllow, ""
	}
	if err != nil || ver == "" {
		if err != nil {
			return guardDefer, err.Error()
		}
		return guardDefer, "unknown binary version"
	}
	if update.Stable(ver) && !update.Newer(ver, "v0.3.1") {
		return guardBlock, fmt.Sprintf("stable %s lacks schema command for database %d", ver, dbSchema)
	}
	return guardAllow, ""
}

// restoreSelf atomically puts the contents of the running binary handle back at dst.
func restoreSelf(f *os.File, dst string) error {
	if f == nil {
		return errors.New("running binary handle unavailable")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".iridium-restore-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, err = io.Copy(tmp, f)
	if err == nil {
		err = tmp.Chmod(0o755)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = install.Swap(tmpName, dst)
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// guardReplacement blocks replacing self with a binary that cannot open the current database,
// restores selfFile outside macOS .app bundles, and returns the disk modTime to avoid repeating
// probes once blocked. On guardDefer, handover is skipped for this tick and retried next tick.
func guardReplacement(ctx context.Context, self string, selfFile *os.File, dbSchema int, logf func(string, ...any)) (guardAction, time.Time, bool, string) {
	action, why := shouldBlockReplacement(self, version.Version, dbSchema, update.Refused(self), func(exe string) (int, bool, string, error) {
		return probeBinarySchema(ctx, exe)
	})
	if action != guardBlock {
		return action, time.Time{}, false, why
	}
	restored := false
	if inBundle(self) {
		// Replacing a single executable inside a macOS .app bundle breaks its signature.
		logf("runtime: %s replaced with older binary (%s): keeping current app bundle without restoring single file", self, why)
	} else if err := restoreSelf(selfFile, self); err != nil {
		logf("runtime: %s replaced with older binary (%s): keeping current runtime; restore failed: %v", self, why, err)
	} else {
		restored = true
		logf("runtime: %s replaced with older binary (%s): restored running binary", self, why)
	}
	return guardBlock, modTime(self), restored, why
}
