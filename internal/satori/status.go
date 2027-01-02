package satori

import (
	"cmp"
	"regexp"
	"strings"

	"github.com/kumoSleeping/iridium/internal/markdown"
)

// MaxReplyButtons is the maximum number of quick-action <button> tags extracted from one reply.
const MaxReplyButtons = 4

// WaitTarget is one <iridium:next ...>...</iridium:next> (or legacy <at ... wait="..."/>) target
// extracted from an agent's reply.
type WaitTarget struct {
	Name        string `json:"name,omitempty"`
	Platform    string `json:"platform,omitempty"`
	HasPlatform bool   `json:"-"`
	ID          string `json:"id,omitempty"`
	Wait        string `json:"wait,omitempty"`
}

// ReplyButton is an interactive quick-action button attached below an agent's reply:
// <button [text="..."]>Label</button>, <button type="send" [text="..."]>Label</button>, or
// <button [type="secret"] name="..." [note="..."]>Label</button>.
type ReplyButton struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	Text  string `json:"text,omitempty"`
	Name  string `json:"name,omitempty"`
	Note  string `json:"note,omitempty"`
}

// TurnStatus is the channel status and optional quick buttons declared inline by an agent:
// <iridium:next name="..." [platform="..."] [id="..."]>short summary</iridium:next>,
// <iridium:working/> (Working: its own background work goes on and it reports by itself; nobody
// is waited on, kumo, 2026-12-15), <iridium:done/>, legacy <at [name="..."] [platform="..."]
// [id="..."] wait="one short line"/>, and up to MaxReplyButtons <button ...>Label</button> tags.
type TurnStatus struct {
	Has     bool
	Working bool
	Need    string
	Waits   []WaitTarget
	Buttons []ReplyButton
}

var reIridiumTag = regexp.MustCompile(`^<iridium:(done|working)(?:\s*/>|\s*>\s*</iridium:(?:done|working)>)`)

// ExtractStatus scans text outside Markdown fenced code blocks and CommonMark inline code spans for
// <iridium:next ...>...</iridium:next>, <iridium:done/>, <iridium:working/>, legacy
// <at ... wait="..."/>, and <button ...>Label</button>.
//
//   - <iridium:done/> is stripped and sets Has=true; <iridium:working/> too, and Working.
//     Between <iridium:done/> and <iridium:working/> the last one wins.
//   - <iridium:next ...>summary</iridium:next> (and legacy <at ... wait="..."/>) sets Has=true
//     and records a WaitTarget; handoff/wait takes precedence over both <iridium:done/> and
//     <iridium:working/> regardless of order (last non-empty summary wins for Need).
//     <iridium:next> is always stripped from the displayed body. When a
//     legacy <at ... wait="..."/> stands alone on its own line (or omits both name and id), it is
//     stripped from the displayed body; when it appears inline inside prose, a clean <at .../>
//     without the wait attribute stays in the sentence so prose reads naturally while the wait
//     footer renders below the message.
//   - Plain <at .../> without a non-empty wait attribute is left untouched.
//   - <button ...>Label</button> reply/secret tags (up to MaxReplyButtons) are extracted and
//     stripped from the displayed body; Satori action/attach buttons (id="..." or non-send/secret
//     type="...") are left untouched.
//   - A status tag alone in an inline code span on the text's last line is read as the bare tag.
func ExtractStatus(text string) (string, TurnStatus) {
	if !strings.Contains(text, "<iridium:") && !strings.Contains(text, "<at") && !strings.Contains(text, "<button") {
		return text, TurnStatus{}
	}
	var out strings.Builder
	var st TurnStatus
	changed := false
	n := len(text)
	i := 0
	atLineStart := true
	var fenceChar byte
	fenceLen := 0
	fenceIndent := 0

	for i < n {
		// Track fenced code blocks at line starts (``` or ~~~).
		if atLineStart {
			if fenceLen == 0 {
				if ch, rLen, indent, lineEnd, ok := markdown.FenceOpen(text, i, false); ok {
					fenceChar, fenceLen, fenceIndent = ch, rLen, indent
					out.WriteString(text[i:lineEnd])
					i = lineEnd
					atLineStart = true
					continue
				}
			} else if lineEnd, ok := markdown.FenceClose(text, i, fenceChar, fenceLen, fenceIndent); ok {
				fenceChar, fenceLen, fenceIndent = 0, 0, 0
				out.WriteString(text[i:lineEnd])
				i = lineEnd
				atLineStart = true
				continue
			}
		}

		// Inside a fenced code block: copy full line untouched.
		if fenceLen > 0 {
			lineEnd := strings.IndexByte(text[i:], '\n')
			if lineEnd < 0 {
				out.WriteString(text[i:])
				break
			}
			out.WriteString(text[i : i+lineEnd+1])
			i += lineEnd + 1
			atLineStart = true
			continue
		}

		// CommonMark §6.1 inline code spans (`...`): match exact closing backtick run length
		// within the current paragraph; unmatched backtick runs are literal characters.
		if text[i] == '`' {
			k := i
			for k < n && text[k] == '`' {
				k++
			}
			if end := markdown.SpanEnd(text, k, k-i); end >= 0 {
				if inner := strings.TrimSpace(text[k : end-(k-i)]); onlySpacesSinceNewline(out.String()) &&
					strings.TrimSpace(text[end:]) == "" && isStatusTags(inner) {
					text = text[:i] + inner
					n = len(text)
					continue
				}
				out.WriteString(text[i:end])
				i = end
			} else {
				out.WriteString(text[i:k])
				i = k
			}
			atLineStart = false
			continue
		}

		// Outside code: match <iridium:done/>, <iridium:working/>, <iridium:next ...>, legacy <at ... wait="..."/>, or <button ...>.
		if text[i] == '<' {
			if strings.HasPrefix(text[i:], "<iridium:") {
				if m := reIridiumTag.FindStringSubmatchIndex(text[i:]); m != nil {
					st.Has = true
					st.Working = len(st.Waits) == 0 && text[i+m[2]:i+m[3]] == "working"
					changed = true
					i += m[1]
					i = skipTrailingTagSpace(&out, text, i, atLineStart)
					atLineStart = i == 0 || text[i-1] == '\n'
					continue
				}
				if wt, tagLen, ok := scanIridiumNextTag(text[i:]); ok {
					st.Has = true
					changed = true
					if wt.Wait != "" {
						st.Need = wt.Wait
					}
					st.Working = false
					st.Waits = append(st.Waits, wt)
					lineStart := onlySpacesSinceNewline(out.String())
					i += tagLen
					i = skipTrailingTagSpace(&out, text, i, lineStart)
					atLineStart = i == 0 || text[i-1] == '\n'
					continue
				}
			}
			if el, wait, tagLen, ok := scanStatusAtTag(text[i:]); ok {
				st.Has = true
				changed = true
				st.Need = wait
				wt := WaitTarget{
					Name:        strings.TrimSpace(el.Attr("name")),
					Platform:    strings.TrimSpace(el.Attr("platform")),
					HasPlatform: el.Has("platform"),
					ID:          strings.TrimSpace(el.Attr("id")),
					Wait:        wait,
				}
				st.Working = false
				st.Waits = append(st.Waits, wt)
				after := i + tagLen
				lineStart := onlySpacesSinceNewline(out.String())
				standalone := (wt.Name == "" && wt.ID == "") ||
					(lineStart && restOfLineOnlyStatusTags(text, after)) ||
					(endsWithSentenceBoundary(out.String()) && restOfTextOnlyStatusTags(text, after))
				if standalone {
					i = skipTrailingTagSpace(&out, text, after, lineStart)
					atLineStart = i == 0 || text[i-1] == '\n'
				} else {
					out.WriteString(cleanAtTag(el))
					i = after
					atLineStart = false
				}
				continue
			}
			if btn, tagLen, ok := scanButtonTag(text[i:]); ok {
				changed = true
				if len(st.Buttons) < MaxReplyButtons {
					st.Buttons = append(st.Buttons, btn)
				}
				i += tagLen
				i = skipTrailingTagSpace(&out, text, i, atLineStart)
				atLineStart = i == 0 || text[i-1] == '\n'
				continue
			}
		}

		b := text[i]
		out.WriteByte(b)
		atLineStart = b == '\n'
		i++
	}

	if !changed {
		return text, TurnStatus{}
	}
	return strings.TrimRight(out.String(), " \t\r\n"), st
}

// isStatusTags reports whether s consists of one or more <iridium:done/>, <iridium:working/>,
// <iridium:next ...>...</iridium:next>, or legacy <at ... wait="..."/> tags separated by whitespace.
func isStatusTags(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for len(s) > 0 {
		if m := reIridiumTag.FindStringIndex(s); m != nil {
			s = strings.TrimSpace(s[m[1]:])
			continue
		}
		if _, end, ok := scanIridiumNextTag(s); ok {
			s = strings.TrimSpace(s[end:])
			continue
		}
		if _, _, end, ok := scanStatusAtTag(s); ok {
			s = strings.TrimSpace(s[end:])
			continue
		}
		return false
	}
	return true
}

func hasBlankLine(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' && markdown.BlankLine(s, i+1) {
			return true
		}
	}
	return false
}

func hasTagPrefix(s, prefix string) bool {
	if !strings.HasPrefix(s, prefix) {
		return false
	}
	if len(s) == len(prefix) {
		return true
	}
	c := s[len(prefix)]
	return isSpace(c) || c == '/' || c == '>'
}

// scanAtElement scans a quote-aware <at .../> or <at ...>...</at> element at the start of s,
// permitting unescaped '<' and '>' inside quoted attribute values.
func scanAtElement(s string) (Element, int, bool) {
	if !hasTagPrefix(s, "<at") {
		return Element{}, 0, false
	}
	var noQuote [2]bool
	t, openEnd, ok := lexTag(s, &noQuote)
	if !ok || t.close || t.name != "at" {
		return Element{}, 0, false
	}
	attrs := make([]Attr, len(t.attrs))
	for i, a := range t.attrs {
		a.Key = strings.ToLower(a.Key)
		attrs[i] = a
	}
	if t.empty {
		return Element{Type: "at", Attrs: attrs}, openEnd, true
	}
	rel := strings.IndexByte(s[openEnd:], '<')
	if rel < 0 {
		return Element{}, 0, false
	}
	var cNoQuote [2]bool
	tc, closeLen, cok := lexTag(s[openEnd+rel:], &cNoQuote)
	if !cok || !tc.close || tc.name != "at" {
		return Element{}, 0, false
	}
	var children []Element
	if inner := Unescape(s[openEnd : openEnd+rel]); strings.TrimSpace(inner) != "" {
		children = []Element{Text(inner)}
	}
	return Element{Type: "at", Attrs: attrs, Children: children}, openEnd + rel + closeLen, true
}

func scanStatusAtTag(s string) (Element, string, int, bool) {
	el, end, ok := scanAtElement(s)
	if !ok || len(el.Children) > 0 {
		return Element{}, "", 0, false
	}
	wait := oneLineText(el.Attr("wait"))
	if wait == "" {
		return Element{}, "", 0, false
	}
	return el, wait, end, true
}

// scanIridiumNextTag scans <iridium:next name="..." [platform="..."] [id="..."]>summary</iridium:next>
// (and self-closing fallback forms with note/wait/summary/reason/text attributes).
func scanIridiumNextTag(s string) (WaitTarget, int, bool) {
	if !hasTagPrefix(s, "<iridium:next") {
		return WaitTarget{}, 0, false
	}
	var noQuote [2]bool
	t, openEnd, ok := lexTag(s, &noQuote)
	if !ok || t.close || t.name != "iridium:next" {
		return WaitTarget{}, 0, false
	}
	var wt WaitTarget
	var attrSummary, attrWait, attrNote, attrReason, attrText string
	for _, a := range t.attrs {
		switch strings.ToLower(a.Key) {
		case "name":
			wt.Name = strings.TrimSpace(a.Value)
		case "platform":
			wt.Platform = strings.TrimSpace(a.Value)
			wt.HasPlatform = true
		case "id":
			wt.ID = strings.TrimSpace(a.Value)
		case "summary":
			attrSummary = a.Value
		case "wait":
			attrWait = a.Value
		case "note":
			attrNote = a.Value
		case "reason":
			attrReason = a.Value
		case "text":
			attrText = a.Value
		}
	}
	rawBody := ""
	end := openEnd
	if !t.empty {
		bodyEnd, closeEnd, found := findIridiumNextClose(s, openEnd)
		if !found {
			return WaitTarget{}, 0, false
		}
		rawBody = s[openEnd:bodyEnd]
		end = closeEnd
	}
	wt.Wait = cmp.Or(
		oneLineText(Unescape(rawBody)),
		oneLineText(attrSummary),
		oneLineText(attrWait),
		oneLineText(attrNote),
		oneLineText(attrReason),
		oneLineText(attrText),
	)
	if wt.Wait == "" && wt.Name == "" && wt.ID == "" {
		return WaitTarget{}, 0, false
	}
	return wt, end, true
}

func findIridiumNextClose(s string, from int) (bodyEnd, closeEnd int, ok bool) {
	const closeName = "iridium:next"
	n := len(s)
	for p := from; p < n; p++ {
		if s[p] == '\n' {
			if markdown.BlankLine(s, p+1) || lineStartsWithStatusOrButtonTag(s, p+1) {
				return 0, 0, false
			}
			continue
		}
		if s[p] == '<' && p+2 < n && s[p+1] == '/' {
			rest := s[p+2:]
			if len(rest) >= len(closeName)+1 && strings.EqualFold(rest[:len(closeName)], closeName) {
				j := p + 2 + len(closeName)
				for j < n && isSpace(s[j]) {
					j++
				}
				if j < n && s[j] == '>' {
					return p, j + 1, true
				}
			}
		}
	}
	return 0, 0, false
}

func lineStartsWithStatusOrButtonTag(s string, i int) bool {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return hasTagPrefix(s[i:], "<button") || strings.HasPrefix(s[i:], "<iridium:")
}

// scanButtonTag scans a forgiving quick-action <button> tag at the start of s:
//   - <button [text="..."]>Full reply sentence</button> -> send button (simplified syntax)
//   - <button type="send" [text="..."]>Full reply sentence</button> -> send button
//   - <button [type="secret"] name="..." [note="..."]>Label</button> -> secret button
//   - Any <button> with id="...", href="...", or another type (e.g. type="action", type="input")
//     is left untouched so Satori card/attach buttons never collide.
//   - Body text between '>' and '</button>' is extracted as raw text with HTML/XML entities
//     unescaped, tolerating raw '<', '>', '&', and '"' inside the sentence.
func scanButtonTag(s string) (ReplyButton, int, bool) {
	if !hasTagPrefix(s, "<button") {
		return ReplyButton{}, 0, false
	}
	var noQuote [2]bool
	t, openEnd, ok := lexTag(s, &noQuote)
	if !ok || t.close || t.name != "button" {
		return ReplyButton{}, 0, false
	}
	kind, textAttr, nameAttr, noteAttr, eligible := classifyReplyButtonAttrs(t.attrs)
	if !eligible {
		return ReplyButton{}, 0, false
	}
	rawBody := ""
	end := openEnd
	if !t.empty {
		bodyEnd, closeEnd, found := findButtonClose(s, openEnd)
		if !found {
			return ReplyButton{}, 0, false
		}
		rawBody = s[openEnd:bodyEnd]
		end = closeEnd
	}
	label := oneLineText(Unescape(rawBody))
	switch kind {
	case "send":
		text := oneLineText(textAttr)
		if label == "" {
			label = text
		}
		if label == "" {
			return ReplyButton{}, 0, false
		}
		if text == "" {
			text = label
		}
		return ReplyButton{Type: "send", Label: label, Text: text}, end, true
	case "secret":
		name := strings.TrimSpace(nameAttr)
		if name == "" {
			return ReplyButton{}, 0, false
		}
		if label == "" {
			label = name
		}
		note := oneLineText(noteAttr)
		return ReplyButton{Type: "secret", Label: label, Name: name, Note: note}, end, true
	default:
		return ReplyButton{}, 0, false
	}
}

func classifyReplyButtonAttrs(attrs []Attr) (kind, textAttr, nameAttr, noteAttr string, ok bool) {
	var typ, id, href string
	for _, a := range attrs {
		switch strings.ToLower(a.Key) {
		case "type":
			typ = strings.ToLower(strings.TrimSpace(a.Value))
		case "id":
			id = strings.TrimSpace(a.Value)
		case "href":
			href = strings.TrimSpace(a.Value)
		case "text":
			textAttr = a.Value
		case "name":
			nameAttr = a.Value
		case "note":
			noteAttr = a.Value
		}
	}
	if id != "" || href != "" {
		return "", "", "", "", false
	}
	switch typ {
	case "":
		if strings.TrimSpace(nameAttr) != "" {
			kind = "secret"
		} else {
			kind = "send"
		}
	case "send":
		kind = "send"
	case "secret":
		if strings.TrimSpace(nameAttr) == "" {
			return "", "", "", "", false
		}
		kind = "secret"
	default:
		return "", "", "", "", false
	}
	return kind, textAttr, nameAttr, noteAttr, true
}

func findButtonClose(s string, from int) (bodyEnd, closeEnd int, ok bool) {
	n := len(s)
	for p := from; p < n; p++ {
		if s[p] == '\n' {
			if markdown.BlankLine(s, p+1) || lineStartsWithButtonTag(s, p+1) {
				return 0, 0, false
			}
			continue
		}
		if s[p] == '<' && p+2 < n && s[p+1] == '/' {
			rest := s[p+2:]
			if len(rest) >= 7 && strings.EqualFold(rest[:6], "button") {
				j := p + 8
				for j < n && isSpace(s[j]) {
					j++
				}
				if j < n && s[j] == '>' {
					return p, j + 1, true
				}
			}
		}
	}
	return 0, 0, false
}

func lineStartsWithButtonTag(s string, i int) bool {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return hasTagPrefix(s[i:], "<button")
}

func oneLineText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func cleanAtTag(el Element) string {
	var attrs []Attr
	for _, a := range el.Attrs {
		if a.Key == "wait" {
			continue
		}
		attrs = append(attrs, a)
	}
	return String([]Element{{Type: "at", Attrs: attrs}})
}

func onlySpacesSinceNewline(s string) bool {
	for i := len(s) - 1; i >= 0; i-- {
		switch s[i] {
		case '\n':
			return true
		case ' ', '\t':
			continue
		default:
			return false
		}
	}
	return true
}

func endsWithSentenceBoundary(s string) bool {
	s = strings.TrimRight(s, " \t")
	if s == "" {
		return true
	}
	for _, suf := range []string{"\n", ".", "!", "?", ":", "。", "！", "？", "：", "）", ")", "]", "」", "”", "\""} {
		if strings.HasSuffix(s, suf) {
			return true
		}
	}
	return false
}

func restOfTextOnlyStatusTags(text string, i int) bool {
	n := len(text)
	for i < n {
		for i < n && (text[i] == ' ' || text[i] == '\t' || text[i] == '\n' || text[i] == '\r') {
			i++
		}
		if i == n {
			return true
		}
		if text[i] != '<' {
			return false
		}
		if strings.HasPrefix(text[i:], "<iridium:") {
			if m := reIridiumTag.FindStringIndex(text[i:]); m != nil {
				i += m[1]
				continue
			}
			if _, end, ok := scanIridiumNextTag(text[i:]); ok {
				i += end
				continue
			}
		}
		if _, _, end, ok := scanStatusAtTag(text[i:]); ok {
			i += end
			continue
		}
		if _, end, ok := scanButtonTag(text[i:]); ok {
			i += end
			continue
		}
		return false
	}
	return true
}

func restOfLineOnlyStatusTags(text string, i int) bool {
	n := len(text)
	for i < n {
		for i < n && (text[i] == ' ' || text[i] == '\t') {
			i++
		}
		if i == n || text[i] == '\n' || text[i] == '\r' {
			return true
		}
		if text[i] != '<' {
			return false
		}
		if strings.HasPrefix(text[i:], "<iridium:") {
			if m := reIridiumTag.FindStringIndex(text[i:]); m != nil {
				i += m[1]
				continue
			}
			if _, end, ok := scanIridiumNextTag(text[i:]); ok {
				i += end
				continue
			}
		}
		if _, _, end, ok := scanStatusAtTag(text[i:]); ok {
			i += end
			continue
		}
		if _, end, ok := scanButtonTag(text[i:]); ok {
			i += end
			continue
		}
		return false
	}
	return true
}

// skipTrailingTagSpace removes horizontal spaces and at most one newline left behind when a
// status or button tag occupied its own line or sat at the end of a line.
func skipTrailingTagSpace(out *strings.Builder, text string, i int, startedLine bool) int {
	j := i
	for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
		j++
	}
	if startedLine {
		if j < len(text) && text[j] == '\n' {
			s := strings.TrimRight(out.String(), " \t")
			out.Reset()
			out.WriteString(s)
			return j + 1
		}
		if j+1 < len(text) && text[j] == '\r' && text[j+1] == '\n' {
			s := strings.TrimRight(out.String(), " \t")
			out.Reset()
			out.WriteString(s)
			return j + 2
		}
		if j == len(text) {
			s := strings.TrimRight(out.String(), " \t")
			out.Reset()
			out.WriteString(s)
			return j
		}
		return j
	}
	if j == len(text) || text[j] == '\n' || text[j] == '\r' {
		s := strings.TrimRight(out.String(), " \t")
		out.Reset()
		out.WriteString(s)
	}
	return i
}

// StripPendingStatusTail strips completed status/button tags and any incomplete trailing
// <iridium:done, <iridium:working, <iridium:next, <button, or <at ... wait= fragment during live
// streaming so users do not see raw status XML flicker while an agent is finishing its reply.
func StripPendingStatusTail(text string) string {
	clean, _ := ExtractStatus(text)
	if idx := findPendingStatusTail(clean); idx >= 0 {
		return strings.TrimRight(clean[:idx], " \t\r\n")
	}
	return clean
}

// findPendingStatusTail is where in s, outside code, an unclosed trailing status or button tag
// starts; -1 none.
func findPendingStatusTail(s string) int {
	at := -1
	if !strings.Contains(s, "<") {
		return at
	}
	markdown.OutsideCode(s, func(i int) bool {
		if s[i] == '<' && isPendingStatusTail(s[i:]) {
			at = i
		}
		return at < 0
	})
	return at
}

func isPendingStatusTail(tail string) bool {
	if hasBlankLine(tail) {
		return false
	}
	const (
		pDone    = "<iridium:done"
		pWorking = "<iridium:working"
		pNext    = "<iridium:next"
		pButton  = "<button"
		pAt      = "<at"
	)
	if strings.HasPrefix(pDone, tail) || strings.HasPrefix(pWorking, tail) || strings.HasPrefix(pNext, tail) || strings.HasPrefix(pButton, tail) || strings.HasPrefix(pAt, tail) {
		return true
	}
	if hasTagPrefix(tail, pDone) || hasTagPrefix(tail, pWorking) {
		return !strings.Contains(tail, "\n")
	}
	if hasTagPrefix(tail, pNext) {
		if isUnclosedStartTag(tail) {
			return true
		}
		var noQuote [2]bool
		t, openEnd, ok := lexTag(tail, &noQuote)
		if !ok || t.close || t.name != "iridium:next" || t.empty {
			return false
		}
		for p := openEnd; p < len(tail); p++ {
			if tail[p] == '\n' && lineStartsWithStatusOrButtonTag(tail, p+1) {
				return false
			}
		}
		_, _, closed := findIridiumNextClose(tail, openEnd)
		return !closed
	}
	if hasTagPrefix(tail, pAt) {
		return isUnclosedStartTag(tail)
	}
	if hasTagPrefix(tail, pButton) {
		if isUnclosedStartTag(tail) {
			return true
		}
		var noQuote [2]bool
		t, openEnd, ok := lexTag(tail, &noQuote)
		if !ok || t.close || t.name != "button" || t.empty {
			return false
		}
		if _, _, _, _, eligible := classifyReplyButtonAttrs(t.attrs); !eligible {
			return false
		}
		for p := openEnd; p < len(tail); p++ {
			if tail[p] == '\n' && lineStartsWithButtonTag(tail, p+1) {
				return false
			}
		}
		_, _, closed := findButtonClose(tail, openEnd)
		return !closed
	}
	return false
}

// isUnclosedStartTag reports whether a tag starting at tail[0] ('<') has not yet encountered a
// closing '>' outside quoted attribute values.
func isUnclosedStartTag(tail string) bool {
	var quote byte
	for i := 1; i < len(tail); i++ {
		c := tail[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '>':
			return false
		}
	}
	return true
}
