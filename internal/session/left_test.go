package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/hold"
)

// What a daemon leaves of its ended sessions is what the next one would read: taken up from it,
// none of their files read, each is as it is taken up from them; and so again at the start after,
// left by a daemon that was itself given them. One whose agent runs is not left.
func TestLeft(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	ctx := t.Context()
	endedWithContext := func(text string) string {
		t.Helper()
		id, err := r.m.Create(ctx, api.NewSession{Cwd: r.cwd, Text: text}, "网页")
		if err != nil {
			t.Fatal(err)
		}
		r.waitState(id, "the context", func(s *api.SessionState) bool {
			return s.Context != nil && s.Context.Max == 1000 && s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok: "+text
		})
		if err := r.m.Stop(ctx, id); err != nil {
			t.Fatal(err)
		}
		r.waitState(id, "the stop", func(s *api.SessionState) bool { return !s.Live })
		return id
	}
	plain, set := endedWithContext("plain"), endedWithContext("set")
	for _, err := range []error{
		r.m.SetModel(ctx, set, "sonnet"), r.m.SetMode(ctx, set, "plan"), r.m.SetEffort(ctx, set, "low"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	crashed, err := r.m.Create(ctx, api.NewSession{Cwd: r.cwd, Text: "crash"}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(crashed, "the crash", func(s *api.SessionState) bool { return !s.Live && s.Status == api.StatusError })
	running, err := r.m.Create(ctx, api.NewSession{Cwd: r.cwd, Text: "running"}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(running, "the reply", func(s *api.SessionState) bool { return s.Last != nil && s.Last.Text == "ok: running" })
	ended := []string{plain, set, crashed}
	states := func() map[string]api.SessionState {
		out := map[string]api.SessionState{}
		for _, id := range ended {
			waitFor(t, "its record looked at", func() bool { _, known := r.m.InTurn(id); return known })
			s, err := r.m.State(id)
			if err != nil {
				t.Fatal(err)
			}
			out[id] = *s
		}
		return out
	}
	// As the file between the two daemons has it.
	leave := func() Left {
		r.m.Close()
		b, err := json.Marshal(r.m.Left())
		var l Left
		if err == nil {
			err = json.Unmarshal(b, &l)
		}
		if err != nil {
			t.Fatal(err)
		}
		return l
	}

	first := leave()
	if len(first) != len(ended) {
		t.Fatalf("%d sessions left, want %d", len(first), len(ended))
	}
	r.start(r.options())
	read := states()
	if read[set].Model != "sonnet" || read[set].Mode != "plan" || read[crashed].Error == "" || read[plain].Context == nil {
		t.Fatalf("read from their files: %+v", read)
	}
	r.m.Close()

	// Files that say nothing any more: what is known of the sessions is what was left.
	for _, id := range ended {
		for _, name := range []string{fileMeta, fileProc, fileSaid, hold.FileExit} {
			p := filepath.Join(r.cfg.StatePath(), "hold", id, name)
			if err := os.WriteFile(p, []byte("?"), 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		}
	}
	for range 2 {
		o := r.options()
		o.Left = first
		r.start(o)
		if got := states(); !reflect.DeepEqual(got, read) {
			t.Fatalf("as left:\n%+v\nread from their files:\n%+v", got, read)
		}
		if s, err := r.m.State(running); err != nil || !s.Live {
			t.Fatalf("the running one: %+v, %v", s, err)
		}
		first = leave()
	}
}
