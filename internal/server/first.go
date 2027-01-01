package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// A channel's first screen in one answer (GET /v1/internal/sessions/{id}/first): its state,
// its members, how far each has read, its log's newest page, its agents' states and the work
// under their words; for a transcript-only view (?record=1, a subagent, or elsewhere), its
// state and its record's newest page alone.
// Each part is the answer of the API it stands for, asked here as the caller, so what a caller
// may read and how it is masked are those APIs' own; a part that failed is left out, and the
// page asks for it as before.

// firstKey is the handler the parts are asked of (withSatori), in the request's context.
type firstKey struct{}

// firstWorkMax is how many messages' work a first screen brings at most, the newest.
const firstWorkMax = 80

// firstBack is how many pages back the log is read at most, as the page does (alignBack).
const firstBack = 20

type firstPage struct {
	Data  []json.RawMessage `json:"data"`
	XData struct {
		Start  int64       `json:"start"`
		End    int64       `json:"end"`
		More   bool        `json:"more"`
		Blocks []api.Block `json:"blocks,omitempty"`
	} `json:"_data"`
}

// firstWork is the minimal work summary under a message of an agent: where it is from in that
// agent's record, and its blocks stripped to the fields needed to draw a collapsed work line
// (icons, counts, failures, edit diff stats, and single-step titles) without heavy inputs or tool
// outputs. Full blocks are fetched on demand via internal/block.get when the user inspects it.
type firstWork struct {
	Session string      `json:"session"`
	Block   string      `json:"block,omitempty"`
	From    *int64      `json:"from,omitempty"`
	To      int64       `json:"to,omitempty"`
	Brief   bool        `json:"brief,omitempty"`
	Blocks  []api.Block `json:"blocks"`
}

type firstScreen struct {
	Session  json.RawMessage            `json:"session"`
	Page     json.RawMessage            `json:"page,omitempty"`
	Members  json.RawMessage            `json:"members,omitempty"`
	Reads    json.RawMessage            `json:"reads,omitempty"`
	Log      *firstPage                 `json:"log,omitempty"`
	Sessions map[string]json.RawMessage `json:"sessions,omitempty"`
	Work     []firstWork                `json:"work,omitempty"`
}

// memWriter keeps an answer in memory.
type memWriter struct {
	h    http.Header
	code int
	buf  bytes.Buffer
}

func (m *memWriter) Header() http.Header { return m.h }
func (m *memWriter) WriteHeader(code int) {
	if m.code == 0 {
		m.code = code
	}
}
func (m *memWriter) Write(p []byte) (int, error) {
	m.WriteHeader(http.StatusOK)
	return m.buf.Write(p)
}

// line is the line of a block's at ("<line>.<n>").
func line(at string) int64 {
	s, _, _ := strings.Cut(at, ".")
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// workAt picks the blocks under a message from the page of its agent's record around it, as the
// page does (web chat/channel/lib.ts workOf): said with ir, those of lines from..to; said
// straight out, those after the last thing the agent said or was given before the block.
func workAt(blocks []api.Block, block string, from *int64, to int64) []int {
	var out []int
	if from != nil && *from >= 0 && to > 0 {
		for i, b := range blocks {
			if l := line(b.At); l >= *from && l < to && b.Kind != "user" && b.Kind != "system" {
				out = append(out, i)
			}
		}
		return out
	}
	if block == "" {
		return nil
	}
	end := line(block)
	for i := len(blocks) - 1; i >= 0; i-- {
		b := blocks[i]
		if line(b.At) >= end {
			continue
		}
		if b.Kind == "user" || b.Kind == "system" || (b.Kind == "assistant" && strings.TrimSpace(b.Text) != "") {
			break
		}
		out = append([]int{i}, out...)
	}
	return out
}

func (s *Server) firstAsk(w http.ResponseWriter, r *http.Request) (func(method, path string, body any) (json.RawMessage, int), bool) {
	h, _ := r.Context().Value(firstKey{}).(http.Handler)
	if h == nil {
		refuse(w, fault.NotFound, "no first screen here")
		return nil, false
	}
	// As the page speaks in Satori: its app and login (what /v1/internal/me says).
	hdr := r.Header.Clone()
	hdr.Del("Accept-Encoding")
	hdr.Del("Content-Length")
	hdr.Set("Content-Type", "application/json")
	if c, ok := (satoriBackend{s}).Who(r); ok && c.Login != "" {
		hdr.Set(satori.HeaderPlatform, c.App)
		hdr.Set(satori.HeaderUser, c.Login)
	}
	return func(method, path string, body any) (json.RawMessage, int) {
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req, err := http.NewRequestWithContext(r.Context(), method, path, bytes.NewReader(raw))
		if err != nil {
			return nil, http.StatusBadRequest
		}
		req.Header = hdr.Clone()
		req.RemoteAddr, req.RequestURI, req.Host = r.RemoteAddr, path, r.Host
		req.TLS = r.TLS
		m := &memWriter{h: http.Header{}}
		h.ServeHTTP(m, req)
		if m.code == 0 {
			m.code = http.StatusOK
		}
		return bytes.TrimSpace(m.buf.Bytes()), m.code
	}, true
}

func (s *Server) channelWorkGet(w http.ResponseWriter, r *http.Request) {
	if s.nodeChannel(w, r, "work") {
		return
	}
	ask, has := s.firstAsk(w, r)
	if !has {
		return
	}
	q := r.URL.Query()
	body := map[string]any{"channel_id": r.PathValue("id")}
	var dir string
	var next int64
	seenDir := 0
	for _, d := range []string{"before", "after"} {
		v := q.Get(d)
		if v == "" {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			refuse(w, fault.BadRequest, "bad "+d)
			return
		}
		seenDir++
		dir = d
		next = n
	}
	if seenDir > 1 {
		refuse(w, fault.BadRequest, "only one of before, after")
		return
	}
	if dir != "" {
		body["next"] = strconv.FormatInt(next, 10)
		body["direction"] = dir
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			refuse(w, fault.BadRequest, "bad limit")
			return
		}
		body["limit"] = n
	}
	// Narrowed as that page of message.list is.
	data := map[string]any{}
	for _, k := range []string{"by", "has", "is"} {
		if v := q[k]; len(v) > 0 {
			data[k] = v
		}
	}
	if v := q.Get("q"); v != "" {
		data["q"] = v
	}
	if len(data) > 0 {
		body["_data"] = data
	}
	raw, code := ask("POST", "/v1/message.list", body)
	if code != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(code)
		_, _ = w.Write(raw)
		return
	}
	var log firstPage
	if err := json.Unmarshal(raw, &log); err != nil {
		refuse(w, fault.BadRequest, err.Error())
		return
	}
	work := firstWorks(s.self, ask, &log, "", 0)
	if work == nil {
		work = []firstWork{}
	}
	reply(w, http.StatusOK, map[string]any{"work": work})
}

func (s *Server) first(w http.ResponseWriter, r *http.Request) {
	ask, has := s.firstAsk(w, r)
	if !has {
		return
	}
	id := r.PathValue("id")
	ok := func(raw json.RawMessage, code int) json.RawMessage {
		if code != http.StatusOK || !json.Valid(raw) {
			return nil
		}
		return raw
	}
	sessionPath := func(x string) string { return "/v1/internal/sessions/" + url.PathEscape(x) }
	channelPath := "/v1/internal/channels/" + url.PathEscape(id)

	// Its state, and either its record (?record=1) or its channel's members, reads and newest log.
	q := r.URL.Query()
	recordOnly := q.Get("record") == "1"
	var out firstScreen
	var stateCode int
	var wg sync.WaitGroup
	wg.Go(func() { out.Session, stateCode = ask("GET", sessionPath(id), nil) })
	if recordOnly {
		wg.Go(func() { out.Page = ok(ask("POST", "/v1/internal/block.list", map[string]any{"channel_id": id})) })
	} else {
		wg.Go(func() { out.Members = ok(ask("GET", channelPath+"/members", nil)) })
		wg.Go(func() { out.Reads = ok(ask("GET", channelPath+"/reads", nil)) })
		wg.Go(func() { out.Log = firstLog(ask, id, 0, false) })
	}
	wg.Wait()
	if stateCode != http.StatusOK {
		// No such session, or not the caller's to see: as its state's API says it.
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(stateCode)
		_, _ = w.Write(out.Session)
		return
	}
	if recordOnly {
		reply(w, http.StatusOK, out)
		return
	}
	// Subagents and external (elsewhere) sessions are read-only transcripts, not channels.
	var meta struct {
		Subagent bool       `json:"subagent"`
		Status   api.Status `json:"status"`
	}
	if json.Unmarshal(out.Session, &meta) == nil && (meta.Subagent || meta.Status == api.StatusElsewhere) {
		out.Page = ok(ask("POST", "/v1/internal/block.list", map[string]any{"channel_id": id}))
		out.Reads, out.Log = nil, nil
		reply(w, http.StatusOK, out)
		return
	}

	// Its agents' states (other than id, which is already in Session) and the work under all
	// agents' words in the log.
	var ms api.ChannelMembers
	_ = json.Unmarshal(out.Members, &ms)
	var others []string
	for _, m := range ms.Members {
		if m.Session != "" && m.Session != id {
			others = append(others, m.Session)
		}
	}
	if len(others) > 0 {
		var mu sync.Mutex
		out.Sessions = map[string]json.RawMessage{}
		for _, x := range others {
			wg.Go(func() {
				if st := ok(ask("GET", sessionPath(x), nil)); st != nil {
					mu.Lock()
					out.Sessions[x] = st
					mu.Unlock()
				}
			})
		}
	}
	if out.Log != nil {
		wg.Go(func() { out.Work = firstWorks(s.self, ask, out.Log, "", 0) })
	}
	wg.Wait()
	reply(w, http.StatusOK, out)
}

type logHead struct {
	ID      string `json:"id"`
	At      int64  `json:"created_at"`
	Content string `json:"content"`
	User    *struct {
		ID string `json:"id"`
	} `json:"user"`
	Data *struct {
		Session string `json:"session"`
		Block   string `json:"block"`
		From    *int64 `json:"from"`
		To      int64  `json:"to"`
	} `json:"_data"`
}

// firstLog is the channel's log as the page holds it at first: its newest page, and those
// before it until they reach back to since (known: there is a since to reach back to).
func firstLog(ask func(method, path string, body any) (json.RawMessage, int), id string, since int64, known bool) *firstPage {
	var log firstPage
	raw, code := ask("POST", "/v1/message.list", map[string]any{"channel_id": id})
	if code != http.StatusOK || json.Unmarshal(raw, &log) != nil {
		return nil
	}
	if log.Data == nil {
		log.Data = []json.RawMessage{}
	}
	for i := 0; known && i < firstBack && log.XData.More && len(log.Data) > 0; i++ {
		var head logHead
		if json.Unmarshal(log.Data[0], &head) != nil || head.At <= since {
			break
		}
		var p firstPage
		raw, code := ask("POST", "/v1/message.list", map[string]any{"channel_id": id, "next": head.ID, "direction": "before"})
		if code != http.StatusOK || json.Unmarshal(raw, &p) != nil {
			break
		}
		if len(p.Data) == 0 {
			log.XData.More = false
			break
		}
		log.Data = append(p.Data, log.Data...)
		log.XData.Start, log.XData.More = p.XData.Start, p.XData.More
	}
	return &log
}

// parseWorkTag reads the last <iridium:work .../> tag in content, matching web chat/channel/lib.ts workIn.
func parseWorkTag(content string) (from, to int64, steps int, ok bool) {
	at := strings.LastIndex(content, "<iridium:work")
	if at < 0 {
		return 0, 0, 0, false
	}
	rest := content[at:]
	end := strings.IndexByte(rest, '>')
	if end < 0 {
		return 0, 0, 0, false
	}
	head := rest[:end]
	attr := func(key string) (int64, bool) {
		needle := " " + key + `="`
		i := strings.Index(head, needle)
		if i < 0 {
			return 0, false
		}
		v := head[i+len(needle):]
		j := strings.IndexByte(v, '"')
		if j < 0 {
			return 0, false
		}
		n, err := strconv.ParseInt(v[:j], 10, 64)
		return n, err == nil
	}
	st, _ := attr("steps")
	fr, hasFrom := attr("from")
	t, _ := attr("to")
	if !hasFrom || st <= 0 {
		return 0, 0, 0, false
	}
	return fr, max(t, 0), int(st), true
}

// briefSpan selects the blocks in one work span, pairs separate result blocks onto their tool
// calls, caps by steps when to is unset, and returns their minimal brief forms.
// parentAt strips the synthetic child suffix from expanded ir_code block IDs
// ("10.0.2" -> "10.0") so live step limits count top-level tool calls.
func parentAt(at string) string {
	if i := strings.IndexByte(at, '.'); i >= 0 {
		if j := strings.IndexByte(at[i+1:], '.'); j >= 0 {
			return at[:i+1+j]
		}
	}
	return at
}

func briefSpan(blocks []api.Block, block string, from *int64, to int64, steps int) []api.Block {
	var picked []api.Block
	if from != nil && *from >= 0 {
		// Pair separate result blocks in the same window so error/timing stay attached.
		res := map[string]api.Block{}
		for _, b := range blocks {
			if b.Kind == api.BlockKindResult && b.ID != "" && line(b.At) >= *from && (to == 0 || line(b.At) < to) {
				res[b.ID] = b
			}
		}
		calls := 0
		lastParent := ""
		for _, b := range blocks {
			l := line(b.At)
			if l < *from || (to > 0 && l >= to) {
				continue
			}
			switch b.Kind {
			case api.BlockKindThinking:
				if b.Text == "" {
					continue
				}
			case api.BlockKindSystem:
				if b.Event != api.SystemEventCompact {
					continue
				}
			case api.BlockKindTool:
				p := parentAt(b.At)
				if p != lastParent {
					if to == 0 && steps > 0 && calls >= steps {
						return picked
					}
					calls++
					lastParent = p
				}
				if b.Result == nil && b.ID != "" {
					if r, ok := res[b.ID]; ok {
						b.Result = &api.Result{At: r.At, Time: r.Time, Error: r.Error, Images: r.Images}
					}
				}
			default:
				continue
			}
			picked = append(picked, b)
		}
		return picked
	}
	for _, j := range workAt(blocks, block, from, to) {
		b := blocks[j]
		if b.Kind == api.BlockKindTool || (b.Kind == api.BlockKindThinking && b.Text != "") {
			picked = append(picked, b)
		}
	}
	return picked
}

type workReq struct {
	session string
	block   string
	from    *int64
	to      int64
	steps   int
}

// firstWorks returns minimal brief tool summaries for the newest messages in log (both
// <iridium:work> spans and legacy _data.from/block spans), batching block.list per session.
func firstWorks(self string, ask func(method, path string, body any) (json.RawMessage, int), log *firstPage, own string, since int64) []firstWork {
	var want []workReq
	seen := map[string]bool{}
	for i := len(log.Data) - 1; i >= 0 && len(want) < firstWorkMax; i-- {
		var m logHead
		if json.Unmarshal(log.Data[i], &m) != nil || m.User == nil || !ident.IsAgent(m.User.ID) {
			continue
		}
		if m.At < since {
			continue
		}
		node, sess, _ := ident.Session(m.User.ID)
		if m.Data != nil && m.Data.Session != "" {
			sess = m.Data.Session
		}
		if sess == "" {
			continue
		}
		if node != "" && node != self && !strings.Contains(sess, "/") {
			sess = node + "/" + sess
		}
		if sess == own {
			continue
		}
		add := func(req workReq) {
			if len(want) >= firstWorkMax {
				return
			}
			fromKey := "-"
			if req.from != nil {
				fromKey = strconv.FormatInt(*req.from, 10)
			}
			key := req.session + "\x00" + req.block + "\x00" + fromKey + "\x00" + strconv.FormatInt(req.to, 10)
			if seen[key] {
				return
			}
			seen[key] = true
			want = append(want, req)
		}
		if wf, wt, ws, ok := parseWorkTag(m.Content); ok {
			from := wf
			add(workReq{session: sess, from: &from, to: wt, steps: ws})
		}
		if m.Data != nil && (m.Data.From != nil || m.Data.Block != "") {
			add(workReq{session: sess, block: m.Data.Block, from: m.Data.From, to: max(m.Data.To, 0)})
		}
	}
	if len(want) == 0 {
		return nil
	}
	// Group requests by session so multiple spans in the same agent transcript share fetched pages.
	bySess := map[string][]int{}
	for i, w := range want {
		bySess[w.session] = append(bySess[w.session], i)
	}
	results := make([]*firstWork, len(want))
	var wg sync.WaitGroup
	gate := make(chan struct{}, 8)
	for sess, idxs := range bySess {
		wg.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			// Start with the earliest offset, not the newest message. Extend
			// overlapping ranges only past the last page already read. Keep
			// results in log order and slice each request at its own bounds.
			start := func(i int) int64 {
				if w := want[i]; w.from != nil {
					return *w.from
				}
				return -1
			}
			slices.SortStableFunc(idxs, func(i, j int) int { return cmp.Compare(start(i), start(j)) })
			fetch := func(dir string, at int64) (api.MessagePage, bool) {
				body := map[string]any{"channel_id": sess, "next": strconv.FormatInt(at, 10), "direction": dir, "_data": map[string]bool{"brief": true}}
				var p struct {
					Page api.MessagePage `json:"_data"`
				}
				raw, code := ask("POST", "/v1/internal/block.list", body)
				if code != http.StatusOK || json.Unmarshal(raw, &p) != nil || !p.Page.Brief {
					return api.MessagePage{}, false
				}
				return p.Page, true
			}
			var pages []api.MessagePage
		requests:
			for _, idx := range idxs {
				w := want[idx]
				var collected []api.Block
				to := w.to
				if w.from == nil {
					p, ok := fetch("before", line(w.block)+1)
					if !ok {
						continue
					}
					collected = p.Blocks
				} else {
					cur := *w.from
					for len(pages) > 0 && pages[0].End <= cur {
						pages = pages[1:]
					}
					calls := 0
					lastParent := ""
					more := false
					for hop := 0; hop < 4; hop++ {
						var page api.MessagePage
						if hop < len(pages) {
							page = pages[hop]
						} else {
							var ok bool
							page, ok = fetch("after", cur)
							if !ok {
								continue requests
							}
							if page.End <= cur {
								more = false
								break
							}
							pages = append(pages, page)
						}
						collected = append(collected, page.Blocks...)
						cur = page.End
						more = page.More
						if w.to > 0 && cur >= w.to {
							break
						}
						if w.to == 0 {
							for _, b := range page.Blocks {
								if b.Kind == api.BlockKindTool && line(b.At) >= *w.from {
									if p := parentAt(b.At); p != lastParent {
										calls++
										lastParent = p
									}
								}
							}
							if calls >= w.steps {
								break
							}
						}
					}
					if w.to > 0 && cur < w.to && more {
						to = cur
					}
				}
				bs := briefSpan(collected, w.block, w.from, w.to, w.steps)
				if bs == nil {
					bs = []api.Block{}
				}
				results[idx] = &firstWork{
					Session: w.session,
					Block:   w.block,
					From:    w.from,
					To:      to,
					Brief:   true,
					Blocks:  bs,
				}
			}
		})
	}
	wg.Wait()
	out := make([]firstWork, 0, len(results))
	for _, r := range results {
		if r != nil {
			out = append(out, *r)
		}
	}
	return out
}
