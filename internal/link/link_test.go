package link

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// B's words as the mirror's: the login they came to is the agent's @nick, standing by itself;
// every other call, and the words that would call it, name no one here.
func TestFromB(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`<at id="helper" name="alpha"/> hello`, "@claude hello"},
		{`hi<at id="helper" name="alpha"/>`, "hi @claude"},
		{`<at id="kumo" name="Kumo"/> look`, "＠Kumo look"},
		{`<at type="all"/> all`, "＠全体成员 all"},
		{`<at role="agent"/> agents`, "＠全体Agent agents"},
		{`<at id="helper2" name="beta"/> not mine`, "＠beta not mine"},
		{`just so you know @claude and @Claude, @全体成员`, "just so you know ＠claude and ＠Claude, ＠全体成员"},
		{`mail a@b.c and @someone`, "mail a@b.c and @someone"},
		{`a &lt;b&gt; &amp; c`, "a <b> & c"},
		{`<p>one</p><p><at id="helper"/> two</p>`, "one\n@claude two"},
		{`see <img src="internal:x/y/files/z/1" title="a.png"/>`, "see [a.png]"},
	} {
		if got := FromB(c.in, "helper", "claude"); got != c.want {
			t.Errorf("FromB(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// No agent in the mirror (taken out by hand): its login calls no one.
	if got := FromB(`<at id="helper" name="alpha"/> hi`, "helper", ""); got != "＠alpha hi" {
		t.Errorf("no nick: %q", got)
	}
}

// The mirror's words as B's: this Iridium's own elements and quotes of its numbers off.
func TestToB(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`ok: done`, "ok: done"},
		{`<quote id="3"/>yes`, "yes"},
		{`did it<iridium:activity bash="2"><iridium:file path="a.go" add="1"/></iridium:activity>`, "did it"},
		{`a &lt;b&gt;`, "a &lt;b&gt;"},
		{`<b>bold</b> <at id="x" name="y"/>`, `<b>bold</b> <at id="x" name="y"/>`},
	} {
		if got := ToB(c.in); got != c.want {
			t.Errorf("ToB(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCheck(t *testing.T) {
	ok := NewLink{URL: "https://b.example.com/v1/", Token: "ir_secret", Offered: []OfferState{{Role: "reviewer"}, {Agent: api.AgentCodex, Login: "cx"}}}
	l, err := Check(ok)
	if err != nil {
		t.Fatal(err)
	}
	if l.URL != "https://b.example.com" || l.Name != "b.example.com" || l.ID == "" || l.Offered[0].Login != "reviewer" || l.Offered[1].Login != "cx" {
		t.Errorf("checked: %+v", l)
	}
	for _, n := range []NewLink{
		{URL: "ftp://b", Token: "t", Offered: ok.Offered},
		{URL: "https://b", Token: "a b", Offered: ok.Offered},
		{URL: "https://b", Token: "t"},
		{URL: "https://b", Token: "t", Offered: []OfferState{{Login: "x"}}},
		{URL: "https://b", Token: "t", Offered: []OfferState{{Login: "a/b", Agent: api.AgentClaude}}},
		{URL: "https://b", Token: "t", Offered: []OfferState{{Agent: api.AgentClaude}, {Agent: api.AgentClaude}}},
	} {
		if _, err := Check(n); !errors.Is(err, ErrBad) {
			t.Errorf("Check(%+v): %v", n, err)
		}
	}
}

// fakeLocal is a Local that does nothing.
type fakeLocal struct{}

func (fakeLocal) Peer(app, name string) (string, error) { return "app", nil }
func (fakeLocal) Exists(string) bool                    { return true }
func (fakeLocal) Mirror(context.Context, string, string, Offer) (string, error) {
	return "here", nil
}
func (fakeLocal) Nick(string) string { return "claude" }
func (fakeLocal) Speak(context.Context, string, string, string, string, string, string) error {
	return nil
}
func (fakeLocal) Stop(context.Context, string, string, string, string) error { return nil }
func (fakeLocal) Answer(context.Context, string, string, int64, string, string, api.CardAnswer) error {
	return nil
}
func (fakeLocal) Origin() string { return "" }
func (fakeLocal) Back(string, string, []api.PairLogin) (string, string, error) {
	return "app", "tok", nil
}
func (fakeLocal) Face() []byte                                      { return nil }
func (fakeLocal) OfferFace(Offer) []byte                            { return nil }
func (fakeLocal) PeerFace(string, []byte) error                     { return nil }
func (fakeLocal) UserFace(string, string, []byte) error             { return nil }
func (fakeLocal) Follow(ctx context.Context, _ int64, _ func(Said)) { <-ctx.Done() }
func (fakeLocal) Last() int64                                       { return 7 }

// The links kept: 0600, TOKEN and all, read back as written; given out with no TOKEN.
func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", FileName)
	m, err := New(path, fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Check(NewLink{URL: "http://127.0.0.1:1", Token: "ir_TOPSECRETTOKEN", Offered: []OfferState{{Agent: api.AgentClaude}}})
	if err != nil {
		t.Fatal(err)
	}
	told := 0
	m.OnTokens = func() { told++ }
	v, err := m.Add(l)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %v %v", fi, err)
	}
	for _, x := range []any{v, m.List()} {
		b, _ := json.Marshal(x)
		if strings.Contains(string(b), "TOPSECRET") || strings.Contains(strings.ToLower(string(b)), "token") {
			t.Errorf("given out: %s", b)
		}
	}
	if m.Tokens()[l.ID] != "ir_TOPSECRETTOKEN" || told != 1 {
		t.Errorf("tokens: %v, told %d", m.Tokens(), told)
	}
	again, err := New(path, fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.List(); len(got) != 1 || got[0].ID != l.ID || got[0].Offered[0].Login != "claude" {
		t.Errorf("read back: %+v", got)
	}
	if k, ok := again.get(l.ID); !ok || k.Token != "ir_TOPSECRETTOKEN" || k.Local != 7 {
		t.Errorf("kept: %+v", k)
	}
	if err := m.Remove("nosuch"); !errors.Is(err, ErrNoLink) {
		t.Errorf("remove none: %v", err)
	}
	if err := m.Remove(l.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "TOPSECRET") || told != 2 {
		t.Errorf("after removing: %s, told %d", b, told)
	}
}

// The same message of B gives the same input here; another, another.
func TestInputID(t *testing.T) {
	a, b := inputID("l", "c", "x", 1), inputID("l", "c", "x", 2)
	if a == b || a != inputID("l", "c", "x", 1) || len(a) != 36 || strings.Count(a, "-") != 4 {
		t.Errorf("%s %s", a, b)
	}
}
