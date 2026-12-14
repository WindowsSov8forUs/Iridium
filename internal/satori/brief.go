package satori

import (
	"encoding/json"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
)

// BriefPage reduces the record at its owner. Keep the positions of words as
// boundaries for older messages, and result IDs for calls on a previous page.
// A peer that does not yet understand the view returns an ordinary page.
func BriefPage(p api.MessagePage, mask func(string) string) api.MessagePage {
	if p.Brief {
		return p
	}
	out := make([]api.Block, 0, len(p.Blocks))
	for _, b := range p.Blocks {
		x := api.Block{At: b.At, Kind: b.Kind, Time: b.Time}
		switch b.Kind {
		case api.BlockKindTool:
			x.ID, x.Name = b.ID, mask(b.Name)
			// Mask before clipping: a truncated credential cannot be matched later.
			x.Input = briefInput(b.Name, mask(b.Input))
			if r := b.Result; r != nil {
				x.Result = &api.Result{At: r.At, Time: r.Time, Error: r.Error, Images: briefImages(r.Images)}
			}
		case api.BlockKindSystem:
			if b.Event == api.SystemEventCompact {
				x.Event, x.Compact = b.Event, b.Compact
			}
		case api.BlockKindResult:
			x.ID, x.Error, x.Images = b.ID, b.Error, briefImages(b.Images)
		case api.BlockKindThinking:
			if strings.TrimSpace(b.Text) != "" {
				// Mask before clipping: a truncated credential cannot be matched later.
				x.Text = briefThinking(mask(b.Text))
			}
		case api.BlockKindAssistant:
			if strings.TrimSpace(b.Text) != "" {
				x.Text = "…"
			}
		}
		out = append(out, x)
	}
	p.Blocks, p.Brief = out, true
	return p
}

// briefThinking keeps one masked line of thinking prose for step rows without
// shipping full thinking bodies.
func briefThinking(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "…"
	}
	if len([]rune(s)) > 160 {
		return clipRunes(s, 159) + "…"
	}
	return s
}

// Keep the layout and image indices without retaining pixels or private
// storage handles in the summary, even on the node holding the record.
func briefImages(images []api.Image) []api.Image {
	var out []api.Image
	for _, im := range images {
		out = append(out, api.Image{Mime: im.Mime, W: im.W, H: im.H, Unsent: im.Unsent})
	}
	return out
}

// clipRunes truncates s to at most n runes.
func clipRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// lineDiff counts lines added and removed between a and b (matching web chat/fold.ts lineDiff).
func lineDiff(a, b string) (added, taken int) {
	x, y := splitLines(a), splitLines(b)
	s := 0
	for s < len(x) && s < len(y) && x[s] == y[s] {
		s++
	}
	e := 0
	for e < len(x)-s && e < len(y)-s && x[len(x)-1-e] == y[len(y)-1-e] {
		e++
	}
	p, q := x[s:len(x)-e], y[s:len(y)-e]
	common := 0
	if len(p) > 0 && len(q) > 0 && len(p)*len(q) <= 250_000 {
		prev := make([]int, len(q)+1)
		row := make([]int, len(q)+1)
		for _, u := range p {
			row[0] = 0
			for j, v := range q {
				if u == v {
					row[j+1] = prev[j] + 1
				} else if prev[j+1] >= row[j] {
					row[j+1] = prev[j+1]
				} else {
					row[j+1] = row[j]
				}
			}
			prev, row = row, prev
		}
		common = prev[len(q)]
	}
	return len(q) - common, len(p) - common
}

// patchDiff counts + and - lines in a unified or apply_patch diff (matching fold.ts patchDiff).
func patchDiff(text string) (added, taken int) {
	if text == "" {
		return 0, 0
	}
	ls := strings.Split(text, "\n")
	for i := 0; i < len(ls); i++ {
		l := ls[i]
		if strings.HasPrefix(l, "--- ") && i+1 < len(ls) && strings.HasPrefix(ls[i+1], "+++ ") {
			i++
		} else if strings.HasPrefix(l, "@@") || strings.HasPrefix(l, "*** ") || strings.HasPrefix(l, "diff --git ") || strings.HasPrefix(l, "index ") {
			continue
		} else if strings.HasPrefix(l, "+") {
			added++
		} else if strings.HasPrefix(l, "-") {
			taken++
		}
	}
	return added, taken
}

func editDiff(name string, in map[string]any, raw string) (added, taken int) {
	low := strings.ToLower(name)
	str := func(m map[string]any, keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	switch low {
	case "write":
		return len(splitLines(str(in, "content"))), 0
	case "notebookedit":
		if str(in, "edit_mode") == "delete" {
			return 0, 0
		}
		return len(splitLines(str(in, "new_source"))), 0
	case "apply_patch":
		if cs, ok := in["changes"].([]any); ok {
			for _, c := range cs {
				m, _ := c.(map[string]any)
				if m == nil {
					continue
				}
				kind := str(m, "type")
				if km, ok := m["kind"].(map[string]any); ok && kind == "" {
					kind = str(km, "type")
				}
				txt := str(m, "diff", "unified_diff", "content")
				switch kind {
				case "add":
					added += len(splitLines(txt))
				case "delete":
					taken += len(splitLines(txt))
				default:
					a, t := patchDiff(txt)
					added, taken = added+a, taken+t
				}
			}
			return added, taken
		}
		p := str(in, "input", "patch")
		if p == "" && in == nil {
			p = raw
		}
		return patchDiff(p)
	case "edit", "multiedit":
		if es, ok := in["edits"].([]any); ok {
			for _, e := range es {
				m, _ := e.(map[string]any)
				if m == nil {
					continue
				}
				a, t := lineDiff(str(m, "old_string", "oldText"), str(m, "new_string", "newText"))
				added, taken = added+a, taken+t
			}
			return added, taken
		}
		return lineDiff(str(in, "old_string", "oldText"), str(in, "new_string", "newText"))
	default:
		return 0, 0
	}
}

// briefInput reduces a tool call's JSON input to only the small fields needed to render a
// collapsed work row (icon classification, single-step argument, and edit diff counts).
func briefInput(name, raw string) string {
	if raw == "" {
		return ""
	}
	var in map[string]any
	if err := json.Unmarshal([]byte(raw), &in); err != nil || in == nil {
		return clipRunes(raw, 256)
	}
	out := map[string]any{}
	copyStr := func(limit int, keys ...string) {
		for _, k := range keys {
			if s, ok := in[k].(string); ok && s != "" {
				out[k] = clipRunes(s, limit)
			}
		}
	}
	copyStr(240, "file_path", "notebook_path", "path")
	copyStr(400, "command", "cmd")
	if in["run_in_background"] == true {
		out["run_in_background"] = true
	}
	if _, has := out["command"]; !has {
		if l, ok := in["command"].([]any); ok {
			var parts []string
			for _, x := range l {
				if s, ok := x.(string); ok {
					parts = append(parts, s)
				}
			}
			if len(parts) > 0 {
				out["command"] = clipRunes(strings.Join(parts, " "), 400)
			}
		}
	}
	copyStr(200, "pattern", "query", "url")
	copyStr(160, "description", "prompt", "subject", "plan")
	if todos, ok := in["todos"].([]any); ok {
		out["todos"] = make([]int, len(todos))
	}
	if cs, ok := in["changes"].([]any); ok {
		var paths []map[string]string
		for _, c := range cs {
			if m, ok := c.(map[string]any); ok {
				if p, ok := m["path"].(string); ok && p != "" {
					paths = append(paths, map[string]string{"path": clipRunes(p, 240)})
				}
			}
		}
		if len(paths) > 0 {
			out["changes"] = paths
		}
	}
	if add, del := editDiff(name, in, raw); add > 0 || del > 0 {
		out["_diff"] = map[string]int{"added": add, "taken": del}
	}
	if len(out) == 0 {
		for k, v := range in {
			if s, ok := v.(string); ok && s != "" {
				out[k] = clipRunes(s, 160)
				break
			}
		}
	}
	if len(out) == 0 {
		return "{}"
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "{}"
	}
	return string(b)
}
