package irhelp

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
)

// API is the reference ir api help prints (api.txt): a route a line, under "# " headings; lines
// indented under a route are its notes, which only ir api help <that route> prints. A route line
// begun with "! " is the people's, not pointed out to agents (GET internal/apps: an agent is told
// its person's computers, kumo 2026-12-08): ir api knows it (its view, Known) and ir api help
// <that route> prints it, but no list, search or closest name has it.
//
//go:embed api.txt
var API string

// Usage is how ir api is written, what it shows, how --wait waits: the head of ir api help.
const Usage = `ir api [METHOD] <path|satori.method> [k=v | k:=json | k@=file | k==query]... [@file|@-] [--pick a,b] [--grep word] [--all] [--clip N] [--json] [--wait]
  path: internal/x is /v1/internal/x (GET without a body, POST with one, else as METHOD says); a bare name is a Satori method, POST /v1/<name>
  k=v a string, k:=json any JSON, k==v the query; a.b=... sets a's b; @file, @- the body as it is
  k@=file a string, that file's words (k@=- the standard input); k:=@file the JSON it holds. k=@file reads nothing and is refused
  shown: a line an item, the route's view= fields, values cut to 200 (--clip 0: whole); --pick other fields, --grep words, --all every page, --json as it came
  --wait: message.create, channel.create (the agent it started) and GET internal/sessions/{id} hold your turn till that session's turn ends and print its reply (for a session apart from your channel; never for an agent in it, whose words the channel already has); a command line for its output; a 202 {need} for a person to decide
  exit: 0 done, 2 needs the user (a question, an approval), 1 error
`

// Layers is how ir api help is read, a layer at a time, as ir api help prints it, with its
// topics and how many routes each has (the system prompt lists the routes by name:
// internal/prompts/templates/ir.tmpl).
func Layers() string {
	es, heads := entries()
	var ts []string
	for _, h := range heads {
		n := 0
		for _, e := range es {
			if e.head == "# "+h && !e.hidden {
				n++
			}
		}
		h, _, _ = strings.Cut(h, " (")
		ts = append(ts, fmt.Sprintf("%s %d", h, n))
	}
	return `ir api help, a layer at a time: read only what the next call needs.
  ir api help <route>[, <route>…] (message.list, sessions/<id>, GET internal/self; METHOD and internal/ may be left out): its line and notes; ` + More + ` on a line in a list: notes on its fields, read them before its first call.
  ir api help <topic>: its routes, a line each; ir api help <words>: the routes and notes they are in; ir api help all: every route.
  Topics: ` + strings.Join(ts, ", ") + `.
`
}

// More marks a route line that has notes.
const More = "[more]"

// entry is a route of API: its heading, its line, its notes (unindented); hidden: not listed
// ("! ").
type entry struct {
	head, line string
	notes      []string
	hidden     bool
}

// shown is e's line as listed: marked More when it has notes.
func (e entry) shown() string {
	if len(e.notes) > 0 {
		return e.line + "  " + More
	}
	return e.line
}

// full is e's line and its notes, as ir api help <route> prints them.
func (e entry) full() string {
	var b strings.Builder
	b.WriteString(e.line + "\n")
	for _, n := range e.notes {
		b.WriteString("  " + n + "\n")
	}
	return b.String()
}

// entries are API's routes past its preamble, in order; heads, its headings in order.
func entries() (out []entry, heads []string) {
	_, body, _ := strings.Cut(API, "\n\n")
	head := ""
	for _, l := range strings.Split(body, "\n") {
		switch {
		case strings.HasPrefix(l, "# "):
			head = l
			heads = append(heads, strings.TrimPrefix(l, "# "))
		case strings.HasPrefix(l, " "):
			if n := strings.TrimSpace(l); n != "" && len(out) > 0 {
				out[len(out)-1].notes = append(out[len(out)-1].notes, n)
			}
		case strings.HasPrefix(l, "! "):
			out = append(out, entry{head: head, line: strings.TrimPrefix(l, "! "), hidden: true})
		case strings.TrimSpace(l) != "":
			out = append(out, entry{head: head, line: l})
		}
	}
	return out, heads
}

// preamble is API's notes: its lines before the first blank one.
func preamble() string {
	pre, _, _ := strings.Cut(API, "\n\n")
	return pre + "\n"
}

// Overview is ir api help: Usage, Layers with the topics, API's notes; the routes under a topic
// only as it is asked for (ir api help common).
func Overview() string {
	return Usage + Layers() + preamble()
}

// Topics are API's headings past its notes.
func Topics() []string {
	_, heads := entries()
	return heads
}

// Section is the routes under heading topic (its start will do), the heading first; "" if none.
func Section(topic string) string {
	var b strings.Builder
	es, heads := entries()
	for _, h := range heads {
		if !strings.HasPrefix(strings.ToLower(h), strings.ToLower(topic)) {
			continue
		}
		b.WriteString("# " + h + "\n")
		for _, e := range es {
			if e.head == "# "+h && !e.hidden {
				b.WriteString(e.shown() + "\n")
			}
		}
	}
	return b.String()
}

// all is every route, under its heading, without notes.
func all() string {
	var b strings.Builder
	b.WriteString(preamble())
	head := ""
	es, _ := entries()
	for _, e := range es {
		if e.hidden {
			continue
		}
		if e.head != head {
			head = e.head
			b.WriteString("\n" + head + "\n")
		}
		b.WriteString(e.shown() + "\n")
	}
	return b.String()
}

// Route is a line of API: its method and path (a Satori method: POST and the method's name),
// the fields its answer shows by default (view=), the line as written and its notes; Hidden: the
// people's, not listed ("! ").
type Route struct {
	Method, Path string
	Satori       bool
	View         []string
	Line         string
	Notes        []string
	Hidden       bool
}

// Routes are API's routes, in order.
func Routes() []Route {
	es, _ := entries()
	out := make([]Route, 0, len(es))
	for _, e := range es {
		l := e.line
		f := strings.Fields(l)
		r := Route{Line: l, Notes: e.notes, Hidden: e.hidden}
		if isMethod(f[0]) && len(f) > 1 {
			r.Method, r.Path = f[0], f[1]
		} else {
			r.Method, r.Path, r.Satori = "POST", f[0], true
		}
		r.Path, _, _ = strings.Cut(r.Path, "?")
		if i := strings.LastIndex(l, " view="); i >= 0 {
			r.View = strings.Split(strings.Fields(l[i+len(" view="):])[0], ",")
		}
		out = append(out, r)
	}
	return out
}

func isMethod(s string) bool {
	switch s {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

// Match is the route of API that method and path (as sent, without /v1/) fall under, if any.
func Match(method, path string) (Route, bool) {
	r, _, ok := MatchSlots(method, path)
	return r, ok
}

// MatchSlots matches method and path (without /v1/) against API's routes and returns the matched
// route and one value per segment of r.Path. Compound ID slots ({id}, {member}, {who}, {ref}, {m}) may
// span two non-empty segments ("<node>/<id>"); 1-to-1 segment matches win over compound splits,
// and more literal segments win among candidates (ambiguous ties return false).
func MatchSlots(method, path string) (Route, []string, bool) {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return Route{}, nil, false
	}
	segs := strings.Split(trimmed, "/")
	var best Route
	var bestSegs []string
	bestScore, ties := -1, 0
	for _, r := range Routes() {
		if r.Method != method {
			continue
		}
		rs := strings.Split(r.Path, "/")
		cand, ok := matchSlots(rs, segs)
		if !ok {
			continue
		}
		score := 0
		if len(rs) == len(segs) {
			score = 100
		}
		for _, s := range rs {
			if !strings.HasPrefix(s, "{") {
				score++
			}
		}
		if score > bestScore {
			best, bestSegs, bestScore, ties = r, cand, score, 1
		} else if score == bestScore && !slices.Equal(cand, bestSegs) {
			ties++
		}
	}
	if bestScore < 0 || ties != 1 {
		return Route{}, nil, false
	}
	return best, bestSegs, true
}

func matchSlots(rs, segs []string) ([]string, bool) {
	if len(rs) == 0 || len(segs) == 0 {
		return nil, len(rs) == 0 && len(segs) == 0
	}
	tok := rs[0]
	if !strings.HasPrefix(tok, "{") {
		if segs[0] != tok {
			return nil, false
		}
		tail, ok := matchSlots(rs[1:], segs[1:])
		if !ok {
			return nil, false
		}
		return append([]string{tok}, tail...), true
	}
	var got []string
	hits := 0
	if tail, ok := matchSlots(rs[1:], segs[1:]); ok {
		got = append([]string{segs[0]}, tail...)
		hits++
	}
	if (tok == "{id}" || tok == "{member}" || tok == "{who}" || tok == "{ref}" || tok == "{m}") && len(segs) >= 2 && segs[0] != "" && segs[1] != "" {
		if tail, ok := matchSlots(rs[1:], segs[2:]); ok {
			got = append([]string{segs[0] + "/" + segs[1]}, tail...)
			hits++
		}
	}
	if hits != 1 {
		return nil, false
	}
	return got, true
}

// Find is ir api help <words>: the overview for none; every route for "all"; one route, with its
// notes, for a route (POST internal/sessions, internal/sessions/abc, sessions/<id>, self,
// channel.list: without METHOD every method of that path, without internal/ as well); a topic's
// section when the words name one (sessions, secrets…); else the routes every word is in (case
// aside), each under its heading, with the notes a word is in. Several, split by commas
// (message.list, sessions/<id>, terms/run): each in turn. A name that finds nothing: the closest
// routes and their topic (Closest).
func Find(words []string) string {
	if parts := strings.Split(strings.Join(words, " "), ","); len(parts) > 1 {
		var out []string
		for _, p := range parts {
			if ws := strings.Fields(p); len(ws) > 0 {
				out = append(out, find(ws))
			}
		}
		return strings.Join(out, "\n")
	}
	return find(words)
}

func find(words []string) string {
	switch {
	case len(words) == 0:
		return Overview()
	case len(words) == 1 && words[0] == "all":
		return all()
	}
	if r := route(words); r != "" {
		return r
	}
	if len(words) == 1 && words[0] != "" {
		sec := Section(words[0])
		if sec == "" {
			// A path without its internal/ (self, usage): every method of it.
			if r := route([]string{"internal/" + words[0]}); r != "" {
				return r
			}
		}
		if sec != "" {
			// And the routes elsewhere it is in (a common one, say).
			var more []string
			for _, l := range strings.Split(lines(words, false), "\n") {
				if l != "" && !strings.HasPrefix(l, "# ") && !strings.Contains(sec, l+"\n") {
					more = append(more, l)
				}
			}
			if len(more) > 0 {
				sec += "# also\n" + strings.Join(more, "\n") + "\n"
			}
			return sec
		}
	}
	if routeLike(words) {
		return Closest(strings.Join(words, " ")) + "\n"
	}
	if l := lines(words, true); l != "" {
		return l
	}
	return "no route has " + strings.Join(words, " ") + "; topics: " + strings.Join(Topics(), ", ") + "\n"
}

// routeLike: words are written as a route is ([METHOD] a/path, a satori.method), not words to find.
func routeLike(words []string) bool {
	switch {
	case len(words) == 2 && isMethod(strings.ToUpper(words[0])):
		return true
	case len(words) == 1:
		return strings.Contains(words[0], "/") || strings.Contains(words[0], ".")
	}
	return false
}

// route is the routes words name, each with its notes: [METHOD] path, the path as written in API
// or as sent (internal/sessions/abc/stop), /v1/ or not; a Satori method by its name. "" if none.
func route(words []string) string {
	method, path := "", ""
	switch {
	case len(words) == 2 && isMethod(strings.ToUpper(words[0])):
		method, path = strings.ToUpper(words[0]), words[1]
	case len(words) == 1 && (strings.Contains(words[0], "/") || strings.Contains(words[0], ".")):
		path = words[0]
	default:
		return ""
	}
	path = cleanPath(path)
	if b := routesOf(method, path); b != "" || strings.HasPrefix(path, "internal/") || strings.Contains(path, ".") && !strings.Contains(path, "/") {
		return b
	}
	// Written without its internal/ (sessions/<id>, terms/run).
	return routesOf(method, "internal/"+path)
}

// cleanPath is a path as API writes it: no /v1/, no query, a <name> as {name}.
func cleanPath(path string) string {
	path = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(path), "/"), "v1/")
	path, _, _ = strings.Cut(path, "?")
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
			segs[i] = "{" + strings.Trim(s, "<>") + "}"
		}
	}
	return strings.Join(segs, "/")
}

// routesOf is the routes method (any: "") and path name, as route has them.
func routesOf(method, path string) string {
	var b strings.Builder
	es, _ := entries()
	rs := Routes()
	for i, r := range rs {
		if r.Path == path && (method == "" || r.Method == method) {
			b.WriteString(es[i].full())
		}
	}
	if b.Len() == 0 {
		for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			if method != "" && m != method {
				continue
			}
			if r, ok := Match(m, path); ok {
				for i := range rs {
					if rs[i].Line == r.Line {
						b.WriteString(es[i].full())
					}
				}
			}
		}
	}
	return b.String()
}

// lines are the routes every word is in (case aside), line or notes, each under its heading; with
// notes, the notes a word is in under it.
func lines(words []string, notes bool) string {
	var b strings.Builder
	head := ""
	es, _ := entries()
	for _, e := range es {
		if e.hidden {
			continue
		}
		all := strings.ToLower(e.line + "\n" + strings.Join(e.notes, "\n"))
		hit := true
		for _, w := range words {
			if !strings.Contains(all, strings.ToLower(w)) {
				hit = false
				break
			}
		}
		if !hit {
			continue
		}
		if e.head != head {
			head = e.head
			b.WriteString(head + "\n")
		}
		b.WriteString(e.shown() + "\n")
		if !notes {
			continue
		}
		for _, n := range e.notes {
			low := strings.ToLower(n)
			for _, w := range words {
				if strings.Contains(low, strings.ToLower(w)) {
					b.WriteString("  " + n + "\n")
					break
				}
			}
		}
	}
	return b.String()
}

// renamed are the words of routes that changed (docs/node.md "接口"): an old one is tried as the
// new before any other is guessed.
var renamed = strings.NewReplacer("machines", "computers", "machine", "computer")

// Closest is what is said of name (a route as written: [METHOD] path, satori.method) that finds no
// route: the closest routes, at most three, and the topic of the first; ir api help and a 404
// from ir api both say it. "no internal/machines; closest: internal/computers/code, … (ir api
// help apps)".
func Closest(name string) string {
	words := strings.Fields(name)
	method := ""
	if len(words) == 2 && isMethod(strings.ToUpper(words[0])) {
		method, words = strings.ToUpper(words[0]), words[1:]
	}
	path := cleanPath(strings.Join(words, " "))
	shown := path
	if method != "" {
		shown = method + " " + path
	}
	rs := Routes()
	es, _ := entries()
	var near []int
	// The path renamed, or the start of others' (internal/computers): those.
	for _, p := range []string{renamed.Replace(path), "internal/" + renamed.Replace(path)} {
		for i, r := range rs {
			if (r.Path == p || strings.HasPrefix(r.Path, p+"/")) && !gone(r) && !r.Hidden && !slices.Contains(near, i) {
				near = append(near, i)
			}
		}
		if len(near) > 0 {
			break
		}
	}
	if len(near) == 0 {
		// Else the nearest by edit distance, a Satori method among Satori methods.
		satori := !strings.Contains(path, "/")
		type hit struct{ i, d int }
		var hits []hit
		for i, r := range rs {
			if r.Satori != satori || gone(r) || r.Hidden {
				continue
			}
			d := min(pathDistance(path, r.Path), pathDistance("internal/"+path, r.Path))
			if d <= max(3, min(len(path), literal(r.Path))/3) {
				hits = append(hits, hit{i, d})
			}
		}
		slices.SortStableFunc(hits, func(a, b hit) int { return a.d - b.d })
		for _, h := range hits {
			near = append(near, h.i)
		}
	}
	if len(near) == 0 {
		return "no " + shown + "; topics: " + strings.Join(Topics(), ", ")
	}
	var names []string
	for _, i := range near {
		if p := rs[i].Path; !slices.Contains(names, p) && len(names) < 3 {
			names = append(names, p)
		}
	}
	topic, _, _ := strings.Cut(strings.TrimPrefix(es[near[0]].head, "# "), " (")
	return "no " + shown + "; closest: " + strings.Join(names, ", ") + " (ir api help " + topic + ")"
}

// gone: r is a route that only answers 410 now.
func gone(r Route) bool { return strings.Contains(r.Line, " -> -  gone:") }

// pathDistance is how far path is from a route's: segment by segment when they have as many (a
// {name} takes any one), else the edit distance of the whole and one more.
// literal is how many bytes of route are its own words, its {placeholders} left out: what a
// distance to it is measured against (any word stands for a placeholder).
func literal(route string) int {
	n := 0
	for _, seg := range strings.Split(route, "/") {
		if !strings.HasPrefix(seg, "{") {
			n += len(seg)
		}
	}
	return n
}

func pathDistance(path, route string) int {
	ps, rs := strings.Split(path, "/"), strings.Split(route, "/")
	if len(ps) != len(rs) {
		return distance(path, route) + 1
	}
	d := 0
	for i := range ps {
		if !strings.HasPrefix(rs[i], "{") {
			d += distance(ps[i], rs[i])
		}
	}
	return d
}

// distance is the edit distance between a and b, by bytes.
func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			sub := prev[j-1]
			if a[i-1] != b[j-1] {
				sub++
			}
			cur[j] = min(sub, prev[j]+1, cur[j-1]+1)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// Known: method and path (as sent, without /v1/) fall under a route of API.
func Known(method, path string) bool {
	_, ok := Match(method, cleanPath(path))
	return ok
}
