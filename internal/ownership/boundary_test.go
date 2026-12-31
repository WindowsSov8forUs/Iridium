package ownership_test

import (
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/kumoSleeping/iridium/"

var forbiddenImports = []string{
	"database/sql",
	module + "internal/server",
	module + "internal/relay",
	module + "internal/channel",
	module + "internal/session",
	module + "internal/sessions",
	module + "internal/satori",
}

// Phase 2 boundary checks (decisions.md "模块边界"):
//   - internal/ownership never imports database/sql, server, relay, channel, session, sessions, or satori.
//   - session_ownership SQL and far-seq:/far-dirty:/far-ownership: keys stay inside
//     internal/store/ownership.go (with store.go only including ownershipSchema in schema[]).
//   - Legacy keys (spawned:, held:, drove:) are allowed only in explicitly listed
//     compatibility, adapter, atomic-move, and historical-upgrade files.
var legacyKeyAllowed = map[string]string{
	"internal/server/ownership.go":    "ownership adapter: backfill, LegacyFacts, old-peer fallback, far child createdBy",
	"internal/server/channels.go":     "spawnedKey helper + compat writes for mixed-version and s.own==nil fallback",
	"internal/server/linksessions.go": "heldKey/droveKey/wasPeerDriven compat for old peers and Open Resume",
	"internal/server/upgrade.go":      "historical upgrade steps",
	"internal/session/session.go":     "HeldKey constants and nil-hook fallback",
	"internal/store/channels.go":      "MoveAgent SQLite atomic rename of legacy spawned:",
	"internal/store/own.go":           "historical own-channel migration SQL",
	"internal/store/relay.go":         "historical migration dropMemberCopies",
}

func TestBoundary(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if n := d.Name(); n == "node_modules" || n == "testdata" || (strings.HasPrefix(n, ".") && rel != ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		if strings.HasPrefix(rel, "internal/ownership/") {
			f, err := parser.ParseFile(fset, rel, src, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, im := range f.Imports {
				p, _ := strconv.Unquote(im.Path.Value)
				for _, bad := range forbiddenImports {
					if p == bad {
						t.Errorf("%s imports %s: forbidden by ownership module boundary", rel, p)
					}
				}
			}
		}
		{
			var sc scanner.Scanner
			file := fset.AddFile(rel, fset.Base(), len(src))
			sc.Init(file, src, nil, 0)
			_, allowLegacy := legacyKeyAllowed[rel]
			for {
				_, tok, lit := sc.Scan()
				if tok == token.EOF {
					break
				}
				if tok != token.STRING {
					continue
				}
				val, err := strconv.Unquote(lit)
				if err != nil {
					val = lit
				}
				if rel != "internal/store/ownership.go" {
					if strings.Contains(val, "session_ownership") {
						t.Errorf("%s references session_ownership directly; use internal/store/ownership.go", rel)
					}
					for _, prefix := range []string{"far-seq:", "far-dirty:", "far-ownership:"} {
						if strings.HasPrefix(val, prefix) || strings.Contains(val, prefix) {
							t.Errorf("%s accesses %q directly; use internal/store/ownership.go", rel, prefix)
						}
					}
				}
				if !allowLegacy {
					for _, prefix := range []string{"spawned:", "held:", "drove:"} {
						if strings.HasPrefix(val, prefix) || strings.Contains(val, prefix) {
							t.Errorf("%s accesses legacy key %q directly; route through internal/ownership or document in legacyKeyAllowed", rel, prefix)
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Fatalf("only %d files checked", checked)
	}
}
