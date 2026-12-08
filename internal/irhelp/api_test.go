package irhelp

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The reference has every route the server registers under /v1/internal and every Satori method,
// once each, and nothing else: ir api help is all an agent learns the API from.
func TestAPICoversRoutes(t *testing.T) {
	files, _ := filepath.Glob("../server/*.go")
	re := regexp.MustCompile(`HandleFunc\("(GET|POST|PUT|PATCH|DELETE) /v1/(internal/[^"]+)"`)
	want := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			want[m[1]+" "+m[2]] = true
		}
	}
	// satori.Features (read, not imported: satori imports this package by way of session).
	b, err := os.ReadFile("../satori/satori.go")
	if err != nil {
		t.Fatal(err)
	}
	feats := regexp.MustCompile(`(?s)var Features = \[\]string\{(.*?)\}`).FindSubmatch(b)
	if feats == nil {
		t.Fatal("no satori.Features")
	}
	for _, m := range regexp.MustCompile(`"([a-z.]+)"`).FindAllSubmatch(feats[1], -1) {
		want["POST "+string(m[1])] = true
	}
	want["POST meta"] = true
	want["POST internal/button"] = true // the satori package's own
	want["POST internal/block.list"] = true
	want["POST internal/block.get"] = true
	want["POST internal/block.outline"] = true
	if len(want) < 100 {
		t.Fatalf("only %d routes found in ../server", len(want))
	}
	got := map[string]bool{}
	for _, r := range Routes() {
		k := r.Method + " " + r.Path
		if got[k] {
			t.Errorf("%s twice", k)
		}
		got[k] = true
		if !want[k] {
			t.Errorf("%s: not a route", k)
		}
	}
	for k := range want {
		if !got[k] {
			t.Errorf("%s: not in api.txt", k)
		}
	}
}

func TestFindAndCommon(t *testing.T) {
	if r, ok := Match("POST", "internal/sessions/abc/stop"); !ok || r.Path != "internal/sessions/{id}/stop" {
		t.Errorf("Match: %+v %v", r, ok)
	}
	if r, ok := Match("POST", "channel.list"); !ok || !r.Satori || len(r.View) == 0 {
		t.Errorf("Match channel.list: %+v %v", r, ok)
	}
	o := Find(nil)
	if !strings.HasPrefix(o, Usage) || !strings.Contains(o, "Topics: common ") || strings.Contains(o, "# common\nchannel.create {") || strings.Contains(o, "internal/secrets/use") || len(o) > 2500 {
		t.Errorf("overview: %q", o)
	}
	if f := Find([]string{"secrets"}); !strings.HasPrefix(f, "# secrets\nGET internal/secrets ") || !strings.Contains(f, "# also\nPUT internal/secrets/{name}") || strings.Contains(f, "# common") {
		t.Errorf("a topic: %q", f)
	}
	if f := Find([]string{"queue", "resume"}); f != "# queue\nPOST internal/sessions/{id}/continue - -> {ok}  resume a paused queue\n" {
		t.Errorf("words: %q", f)
	}
	if f := Find([]string{"no-such-word"}); !strings.Contains(f, "topics: ") {
		t.Errorf("nothing found: %q", f)
	}
	// all: every route, notes left out, marked where there are some.
	if a := Find([]string{"all"}); !strings.Contains(a, "# settings (admin)\n") || strings.Contains(a, "\n  data.parent_id:") || !strings.Contains(a, "guild_id?} -> Channel") || strings.Count(a, "  [more]") < 5 {
		t.Errorf("all: %q", a)
	}
	// A route, by method and path, by path alone (as sent too), or a Satori method's name: its
	// line and notes.
	full := Find([]string{"GET", "internal/sessions/{id}"})
	if !strings.HasPrefix(full, "GET internal/sessions/{id} -") || !strings.Contains(full, "\n  --wait: holds your turn until its turn ends") || strings.Contains(full, "\nPOST internal/sessions") {
		t.Errorf("a route: %q", full)
	}
	if f := Find([]string{"/v1/internal/sessions/abc/rules"}); !strings.Contains(f, "GET internal/sessions/{id}/rules - ") || !strings.Contains(f, "DELETE internal/sessions/{id}/rules - ") {
		t.Errorf("a path, both methods: %q", f)
	}
	if f := Find([]string{"patch", "internal/guilds/7"}); !strings.HasPrefix(f, "PATCH internal/guilds/{id} ") {
		t.Errorf("a path as sent: %q", f)
	}
	if f := Find([]string{"channel.update"}); !strings.HasPrefix(f, "channel.update ") || !strings.Contains(f, "\n  data.name: a short name") {
		t.Errorf("a Satori method: %q", f)
	}
	// Notes stay out of lists; a word found in one brings that note along.
	if f := Find([]string{"common"}); strings.Contains(f, "\n  ") || !strings.Contains(f, "guild_id?} -> Channel  make a channel (a row in the list), with _data.agent that agent started in it as its first member; its id is the channel's, not the agent's session's; you are in it, as whoever makes a group is; _data.cwd=. your folder. Another agent to work with in this chat: invite it instead (POST internal/channels/{id}/members)  [more]\n") {
		t.Errorf("a topic with notes: %q", f)
	}
	if f := Find([]string{"launcher"}); !strings.Contains(f, "\n  data.parent_id: the session it hangs under") || !strings.Contains(f, "PATCH internal/sessions/{id} ") || strings.Contains(f, "\n  _data.cwd:") {
		t.Errorf("a word in notes: %q", f)
	}
	if n := strings.Count(Help, "\n"); n > 11 {
		t.Errorf("ir --help is %d lines", n)
	}
}

// ir api help takes several, split by commas, each in turn; a route without its METHOD or
// internal/ is every method of that path; a name that finds nothing, the closest routes and their
// topic (kumo, 2026-12-07).
func TestFindSeveralAndClosest(t *testing.T) {
	f := Find(strings.Fields("message.list, sessions/<id>, terms/run"))
	for _, want := range []string{"message.list {channel_id", "GET internal/sessions/{id} -", "PATCH internal/sessions/{id} {", "POST internal/terms/run {"} {
		if !strings.Contains(f, want) {
			t.Errorf("several: no %q in %q", want, f)
		}
	}
	if strings.Index(f, "message.list {") > strings.Index(f, "GET internal/sessions/{id} -") || strings.Index(f, "GET internal/sessions/{id} -") > strings.Index(f, "POST internal/terms/run {") {
		t.Errorf("several: not in turn: %q", f)
	}
	if f := Find([]string{"self"}); !strings.HasPrefix(f, "GET internal/self -") || !strings.Contains(f, "\nPATCH internal/self {") {
		t.Errorf("self: %q", f)
	}
	if f := Find([]string{"internal/machines"}); !strings.HasPrefix(f, "no internal/machines; closest: internal/computers/") || !strings.Contains(f, ")\n") || !strings.Contains(f, " (ir api help ") || strings.Contains(f, "/shell") {
		t.Errorf("an old name: %q", f)
	}
	if got := Closest("message.lst"); got != "no message.lst; closest: message.list, message.get (ir api help common)" && !strings.HasPrefix(got, "no message.lst; closest: message.list") {
		t.Errorf("a Satori method: %q", got)
	}
	if got := Closest("GET internal/sesions/abc"); !strings.HasPrefix(got, "no GET internal/sesions/abc; closest: internal/sessions/{id}") {
		t.Errorf("a typo: %q", got)
	}
	if got := Closest("internal/zzzzzzzzzzzzzzzz/qqqqqqqqqqqq/xxxxxxxxx"); !strings.Contains(got, "; topics: ") {
		t.Errorf("nothing near: %q", got)
	}
	if !Known("GET", "internal/sessions/abc") || Known("GET", "internal/machines") || !Known("POST", "message.list") {
		t.Error("Known")
	}
}

// A route marked "! " (GET internal/apps: an agent is told its person's computers, kumo
// 2026-12-08) is known, its view kept, printed when named, but in no list, search or closest name.
func TestHiddenRoute(t *testing.T) {
	const line = "GET internal/apps - -> Apps"
	r, ok := Match("GET", "internal/apps")
	if !ok || !r.Hidden || len(r.View) == 0 || !Known("GET", "internal/apps") {
		t.Fatalf("not known: %v %+v", ok, r)
	}
	if got := Find([]string{"GET", "internal/apps"}); !strings.HasPrefix(got, line) {
		t.Errorf("named: %q", got)
	}
	for _, words := range [][]string{{"all"}, {"common"}, {"apps"}, {"computer"}, {"owner"}, {"GET", "internal/app"}} {
		if got := Find(words); strings.Contains(got, line) {
			t.Errorf("%v lists it:\n%s", words, got)
		}
	}
	if strings.Contains(API, "GET internal/apps)") || strings.Contains(API, "GET internal/apps:") {
		t.Error("a note points to GET internal/apps")
	}
}
