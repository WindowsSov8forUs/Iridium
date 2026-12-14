package transcript

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/passthrough"
)

const shadowNeedle = "/ir-shadow/"

// formatToolInput restores any passthrough shadow paths in raw JSON before indenting and clipping,
// so even truncated Write/Edit payloads show the readable remote place.
func formatToolInput(raw json.RawMessage, max int) (string, int) {
	input := "{}"
	if len(raw) > 0 {
		raw = restoreShadowJSON(raw)
		var buf bytes.Buffer
		if json.Indent(&buf, raw, "", "  ") == nil {
			input = buf.String()
		}
	}
	return clip(input, max)
}

// restoreShadowJSON replaces passthrough shadow paths inside JSON string literals while preserving
// exact object key order (so file_path stays first before content when clipped).
func restoreShadowJSON(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte("ir-shadow")) {
		return raw
	}
	var out bytes.Buffer
	out.Grow(len(raw))
	changed := false
	i := 0
	for i < len(raw) {
		if raw[i] != '"' {
			out.WriteByte(raw[i])
			i++
			continue
		}
		start := i
		i++
		for i < len(raw) {
			if raw[i] == '\\' && i+1 < len(raw) {
				i += 2
				continue
			}
			if raw[i] == '"' {
				i++
				break
			}
			i++
		}
		tok := raw[start:i]
		if bytes.Contains(tok, []byte("ir-shadow")) {
			var s string
			if json.Unmarshal(tok, &s) == nil {
				var rep string
				if disp, ok := passthrough.DisplayShadow(s); ok {
					rep = disp
				} else {
					rep = RestoreShadowText(s)
				}
				if rep != s {
					if enc, err := json.Marshal(rep); err == nil {
						out.Write(enc)
						changed = true
						continue
					}
				}
			}
		}
		out.Write(tok)
	}
	if !changed {
		return raw
	}
	return out.Bytes()
}

// RestoreShadowValue deep-clones any map/slice containing passthrough shadow paths and replaces
// each shadow path with its readable remote place. The original value is never mutated.
func RestoreShadowValue(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		if disp, ok := passthrough.DisplayShadow(x); ok {
			return disp, true
		}
		if r := RestoreShadowText(x); r != x {
			return r, true
		}
		return x, false
	case map[string]any:
		var out map[string]any
		for k, val := range x {
			nv, changed := RestoreShadowValue(val)
			if changed {
				if out == nil {
					out = make(map[string]any, len(x))
					for k2, v2 := range x {
						out[k2] = v2
					}
				}
				out[k] = nv
			}
		}
		if out != nil {
			return out, true
		}
		return x, false
	case []any:
		var out []any
		for i, val := range x {
			nv, changed := RestoreShadowValue(val)
			if changed {
				if out == nil {
					out = make([]any, len(x))
					copy(out, x)
				}
				out[i] = nv
			}
		}
		if out != nil {
			return out, true
		}
		return x, false
	default:
		return v, false
	}
}

// RestoreShadowText replaces passthrough shadow paths embedded in free-form text (tool results,
// descriptions, patterns) with their readable remote places.
func RestoreShadowText(s string) string {
	if !strings.Contains(s, shadowNeedle) && !strings.Contains(s, `\ir-shadow\`) {
		return s
	}
	if disp, ok := passthrough.DisplayShadow(s); ok {
		return disp
	}
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		idx := indexShadowNeedle(s[i:])
		if idx < 0 {
			b.WriteString(s[i:])
			break
		}
		needleAt := i + idx
		// Walk backward to the start of the path token.
		start := needleAt
		for start > i && !isPathStop(s[start-1]) {
			start--
		}
		// Walk forward to the end of the path token.
		end := needleAt + len(shadowNeedle)
		for end < len(s) && !isPathStop(s[end]) {
			end++
		}
		// Trim trailing sentence punctuation that is not part of a valid shadow path.
		candEnd := end
		disp := ""
		matched := false
		for candEnd > needleAt+len(shadowNeedle) {
			if d, ok := passthrough.DisplayShadow(s[start:candEnd]); ok {
				disp, matched = d, true
				break
			}
			c := s[candEnd-1]
			if c == '.' || c == ',' || c == ';' || c == ':' || c == ')' || c == ']' || c == '}' {
				candEnd--
				continue
			}
			break
		}
		if matched {
			b.WriteString(s[i:start])
			b.WriteString(disp)
			i = candEnd
		} else {
			b.WriteString(s[i : needleAt+len(shadowNeedle)])
			i = needleAt + len(shadowNeedle)
		}
	}
	return b.String()
}

func indexShadowNeedle(s string) int {
	a := strings.Index(s, shadowNeedle)
	b := strings.Index(s, `\ir-shadow\`)
	switch {
	case a < 0:
		return b
	case b < 0:
		return a
	case a < b:
		return a
	default:
		return b
	}
}

func isPathStop(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '"', '\'', '`', '<', '>', '(', '[', '{':
		return true
	}
	return false
}

func restoreShadowBlocks(blocks []api.Block) []api.Block {
	for i := range blocks {
		if blocks[i].Kind == api.BlockKindResult && blocks[i].Text != "" {
			blocks[i].Text = RestoreShadowText(blocks[i].Text)
		}
	}
	return blocks
}
