package executor

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

func TestGrant(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var asked []string
	var told []Denial
	answer := false
	e, err := New(Options{State: t.TempDir(), Roots: []string{root},
		Ask: func(_ context.Context, q string) bool {
			asked = append(asked, q)
			return answer
		},
		Denied: func(d Denial) { told = append(told, d) },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	f := filepath.Join(other, "f")

	// Outside its roots: denied, the reason said, the terminal told once a minute.
	for range 2 {
		if _, err := e.read(f, 0, 10, fileRead{}); !wire.IsCode(err, wire.CodeDenied) || !strings.Contains(err.Error(), "not under the folders") {
			t.Fatalf("read outside the roots: %v", err)
		}
	}
	if len(told) != 1 || told[0] != (Denial{What: DeniedPath, Path: f}) {
		t.Fatalf("told %v", told)
	}
	if _, err := e.startRun(nil, wire.RunParams{Run: "r", Line: "id"}); !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("a command line ran: %v", err)
	}
	if len(told) != 2 || told[1].What != DeniedShell {
		t.Fatalf("told %v", told)
	}

	// Declined there: nothing changes.
	yes := true
	if _, err := e.grant(ctx, wire.GrantParams{Shell: &yes, Roots: []string{other}, By: "kumo"}); !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("declined grant: %v", err)
	}
	if len(asked) != 1 || !strings.Contains(asked[0], "kumo") || !strings.Contains(asked[0], "命令行") || !strings.Contains(asked[0], other) {
		t.Fatalf("asked %q", asked)
	}
	if e.Shell() || len(e.Roots()) != 1 {
		t.Fatal("a declined grant changed it")
	}

	// Allowed: the folder is served, command lines run, the hello says so.
	answer = true
	res, err := e.grant(ctx, wire.GrantParams{Shell: &yes, Roots: []string{other}})
	if err != nil {
		t.Fatal(err)
	}
	if g := res.(wire.Grant); !g.Shell || !slices.Equal(g.Roots, []string{root, other}) {
		t.Fatalf("grant %+v", g)
	}
	if _, err := e.read(f, 0, 10, fileRead{}); err != nil {
		t.Fatalf("read after the grant: %v", err)
	}
	if hi := e.hello(); !hi.ShellOn() || len(hi.Roots) != 2 || !slices.Contains(hi.Caps, wire.CapGrant) {
		t.Fatalf("hello %+v", hi)
	}

	// What it has already is not asked again; turning command lines off is not asked.
	n := len(asked)
	no := false
	if _, err := e.grant(ctx, wire.GrantParams{Shell: &no, Roots: []string{filepath.Join(other, "sub")}}); err != nil {
		t.Fatal(err)
	}
	if len(asked) != n || e.Shell() || len(e.Roots()) != 2 {
		t.Fatalf("asked %d more, shell %v, roots %v", len(asked)-n, e.Shell(), e.Roots())
	}
	if _, err := e.grant(ctx, wire.GrantParams{Roots: []string{"rel/dir"}}); !wire.IsCode(err, wire.CodeBadRequest) {
		t.Fatalf("a relative root: %v", err)
	}
}

// Only: its folders set whole. Narrower is not asked (from all of them to some, a folder taken
// off); all of them again, or a folder more, is asked item by item; what is changed is kept
// (Widened), narrower too.
func TestGrantOnly(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	var asked [][]Item
	answer := true
	var kept [][]string
	e, err := New(Options{State: t.TempDir(), Shell: true,
		AskEach: func(_ context.Context, _ string, items []Item) []bool {
			asked = append(asked, items)
			yes := make([]bool, len(items))
			for i := range yes {
				yes[i] = answer
			}
			return yes
		},
		Widened: func(_ bool, roots []string) { kept = append(kept, roots) },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	grant := func(roots ...string) (wire.Grant, error) {
		res, err := e.grant(ctx, wire.GrantParams{Roots: roots, Only: true})
		if err != nil {
			return wire.Grant{}, err
		}
		return res.(wire.Grant), nil
	}
	if !slices.Contains(e.hello().Caps, wire.CapGrantOnly) {
		t.Fatal("the hello does not say grant.only")
	}
	// All of them to a and b: narrower, not asked.
	if g, err := grant(a, b); err != nil || !slices.Equal(g.Roots, []string{a, b}) || len(asked) != 0 {
		t.Fatalf("narrowed to a, b: %+v %v, asked %v", g, err, asked)
	}
	// b taken off: not asked.
	if g, err := grant(a); err != nil || !slices.Equal(g.Roots, []string{a}) || len(asked) != 0 {
		t.Fatalf("b taken off: %+v %v, asked %v", g, err, asked)
	}
	// All of them again, declined: as it was.
	answer = false
	if _, err := grant(); !wire.IsCode(err, wire.CodeDenied) || !slices.Equal(e.Roots(), []string{a}) {
		t.Fatalf("all declined: %v, roots %v", err, e.Roots())
	}
	if len(asked) != 1 || asked[0][0].Kind != ItemAll {
		t.Fatalf("asked %v", asked)
	}
	// b again, allowed; then all of them, allowed.
	answer = true
	if g, err := grant(a, b); err != nil || !slices.Equal(g.Roots, []string{a, b}) || len(asked) != 2 || asked[1][0] != (Item{Kind: ItemFolder, Value: b}) {
		t.Fatalf("b again: %+v %v, asked %v", g, err, asked)
	}
	if g, err := grant(); err != nil || len(g.Roots) != 0 || len(e.Roots()) != 0 {
		t.Fatalf("all of them: %+v %v", g, err)
	}
	if want := [][]string{{a, b}, {a}, {a, b}, nil}; !slices.EqualFunc(kept, want, slices.Equal) {
		t.Fatalf("kept %v, want %v", kept, want)
	}
}

func TestBrowseDenialNotice(t *testing.T) {
	base := t.TempDir()
	project, denied := filepath.Join(base, "project"), filepath.Join(base, "blocked")
	for _, dir := range []string{project, denied} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var told []Denial
	e, err := New(Options{
		State: t.TempDir(), Roots: []string{denied, project}, Deny: []string{denied},
		Denied: func(d Denial) { told = append(told, d) },
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := e.browse(base, nil)
	if err != nil || list.Open || len(list.Entries) != 1 || list.Entries[0].Name != "project" {
		t.Fatalf("browsing a closed parent: %+v, %v", list, err)
	}
	if len(told) != 0 {
		t.Fatalf("checking candidate roots reported denial: %v", told)
	}
	if _, err := e.browse(project, []string{filepath.Join(base, "other")}); !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("browsing outside the login's scope: %v", err)
	}
	if len(told) != 0 {
		t.Fatalf("login scope check reported denial: %v", told)
	}
	if _, err := e.browse(denied, nil); !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("browsing a blocked directory: %v", err)
	}
	if !slices.Equal(told, []Denial{{What: DeniedSecret, Path: denied}}) {
		t.Fatalf("request denial was not reported: %v", told)
	}
}

// With no one at its terminal, or no answer in time, a grant of more is declined.
func TestGrantNoOne(t *testing.T) {
	yes := true
	e, err := New(Options{State: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.grant(context.Background(), wire.GrantParams{Shell: &yes}); !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("no one asked: %v", err)
	}
	was := askFor
	askFor = 50 * time.Millisecond
	defer func() { askFor = was }()
	e.o.Ask = func(ctx context.Context, _ string) bool {
		<-ctx.Done()
		return true
	}
	if _, err := e.grant(context.Background(), wire.GrantParams{Shell: &yes}); !wire.IsCode(err, wire.CodeDenied) || e.Shell() {
		t.Fatalf("no answer: %v", err)
	}
}

// A folder the system refuses is said as such (CodeNoPermission), not as the computer's folders
// refusing it (CodeDenied, which asks to allow the folder); one in the way as there already.
func TestMkdirError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	base := t.TempDir()
	locked := filepath.Join(base, "locked")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := mkdirError(os.MkdirAll(filepath.Join(locked, "x"), 0o755)); !wire.IsCode(err, wire.CodeNoPermission) {
		t.Errorf("refused: %v", err)
	}
	file := filepath.Join(base, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mkdirError(os.Mkdir(file, 0o755)); !wire.IsCode(err, wire.CodeExists) {
		t.Errorf("in the way: %v", err)
	}
	if err := mkdirError(nil); err != nil {
		t.Error(err)
	}
}
