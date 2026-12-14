package satori

import (
	"regexp"
	"strings"
)

// TurnStatus is the channel status declared inline by an agent or bot via Satori extension tags:
// <iridium:done/> or <iridium:need [to="..."]>one short line</iridium:need>.
type TurnStatus struct {
	Has  bool
	Need string
	To   string
}

var (
	reDoneTag = regexp.MustCompile(`^<iridium:done(?:\s*/>|\s*>\s*</iridium:done>)`)
	reNeedTag = regexp.MustCompile(`^<iridium:need(?:\s+to=(?:"([^"]*)"|'([^']*)'))?\s*(?:/>|>([\s\S]*?)</iridium:need>)`)
)

// ExtractStatus scans text outside Markdown fenced code blocks and inline code spans for
// <iridium:done/> and <iridium:need [to="..."]>...</iridium:need>. Matched tags are stripped from
// the returned text. When multiple tags appear, any non-empty <iridium:need> takes precedence over
// <iridium:done/> (last non-empty <iridium:need> wins).
func ExtractStatus(text string) (string, TurnStatus) {
	if !strings.Contains(text, "<iridium:") {
		return text, TurnStatus{}
	}
	var out strings.Builder
	var st TurnStatus
	var hasNeed bool
	n := len(text)
	i := 0
	atLineStart := true
	var fenceChar byte
	fenceLen := 0
	inCode := 0

	for i < n {
		// Track fenced code blocks at line starts (``` or ~~~).
		if atLineStart && inCode == 0 {
			j := i
			for j < n && j-i < 3 && text[j] == ' ' {
				j++
			}
			if j < n && (text[j] == '`' || text[j] == '~') {
				ch := text[j]
				k := j
				for k < n && text[k] == ch {
					k++
				}
				runLen := k - j
				if fenceLen == 0 && runLen >= 3 {
					fenceChar, fenceLen = ch, runLen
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
				if fenceLen > 0 && ch == fenceChar && runLen >= fenceLen {
					rest := text[k:]
					lineEnd := strings.IndexByte(rest, '\n')
					tail := rest
					if lineEnd >= 0 {
						tail = rest[:lineEnd]
					}
					if strings.TrimSpace(tail) == "" {
						fenceChar, fenceLen = 0, 0
						if lineEnd < 0 {
							out.WriteString(text[i:])
							break
						}
						out.WriteString(text[i : k+lineEnd+1])
						i = k + lineEnd + 1
						atLineStart = true
						continue
					}
				}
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

		// Track inline code spans (`...`).
		if text[i] == '`' {
			k := i
			for k < n && text[k] == '`' {
				k++
			}
			runLen := k - i
			if inCode == 0 {
				inCode = runLen
			} else if inCode == runLen {
				inCode = 0
			}
			out.WriteString(text[i:k])
			i = k
			atLineStart = false
			continue
		}

		// Outside code: match <iridium:done/> or <iridium:need ...>.
		if inCode == 0 && text[i] == '<' && strings.HasPrefix(text[i:], "<iridium:") {
			if m := reDoneTag.FindStringIndex(text[i:]); m != nil {
				st.Has = true
				i += m[1]
				i = skipTrailingTagSpace(&out, text, i, atLineStart)
				atLineStart = i == 0 || text[i-1] == '\n'
				continue
			}
			if m := reNeedTag.FindStringSubmatchIndex(text[i:]); m != nil {
				st.Has = true
				to := ""
				if m[2] >= 0 {
					to = Unescape(text[i+m[2] : i+m[3]])
				} else if m[4] >= 0 {
					to = Unescape(text[i+m[4] : i+m[5]])
				}
				body := ""
				if m[6] >= 0 {
					body = strings.Join(strings.Fields(Unescape(text[i+m[6]:i+m[7]])), " ")
				}
				if body != "" {
					st.Need = body
					st.To = strings.TrimSpace(to)
					hasNeed = true
				} else if !hasNeed {
					st.Need = ""
					st.To = ""
				}
				i += m[1]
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

	if !st.Has {
		return text, TurnStatus{}
	}
	return strings.TrimRight(out.String(), " \t\r\n"), st
}

// skipTrailingTagSpace removes horizontal spaces and at most one newline left behind when a
// status tag occupied its own line or sat at the end of a line.
func skipTrailingTagSpace(out *strings.Builder, text string, i int, startedLine bool) int {
	j := i
	for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
		j++
	}
	if startedLine && j < len(text) && text[j] == '\n' {
		return j + 1
	}
	if startedLine && j+1 < len(text) && text[j] == '\r' && text[j+1] == '\n' {
		return j + 2
	}
	if !startedLine {
		// Trim trailing spaces immediately preceding an inline tag if we're at end-of-line or EOF.
		if j == len(text) || text[j] == '\n' || text[j] == '\r' {
			s := strings.TrimRight(out.String(), " \t")
			out.Reset()
			out.WriteString(s)
		}
	}
	return i
}

// StripPendingStatusTail strips both completed status tags and any incomplete trailing
// <iridium:done / <iridium:need fragment during live streaming so users do not see status XML
// flicker while an agent is finishing its reply.
func StripPendingStatusTail(text string) string {
	clean, _ := ExtractStatus(text)
	// Fast path: nothing resembling a tag start near the end.
	idx := strings.LastIndexByte(clean, '<')
	if idx < 0 {
		return clean
	}
	// Do not touch text inside an unclosed fenced code block or inline code span.
	if inOpenCode(clean[:idx]) {
		return clean
	}
	tail := clean[idx:]
	if isPendingStatusPrefix(tail) {
		return strings.TrimRight(clean[:idx], " \t\r\n")
	}
	return clean
}

func isPendingStatusPrefix(tail string) bool {
	const (
		pDone = "<iridium:done"
		pNeed = "<iridium:need"
	)
	if strings.HasPrefix(pDone, tail) || strings.HasPrefix(pNeed, tail) {
		return true
	}
	if strings.HasPrefix(tail, pDone) || strings.HasPrefix(tail, pNeed) {
		// Unclosed tag or unclosed <iridium:need>...</iridium:need> still streaming.
		return true
	}
	return false
}

func inOpenCode(s string) bool {
	var fenceChar byte
	fenceLen := 0
	inCode := 0
	atLineStart := true
	for i := 0; i < len(s); {
		if atLineStart && inCode == 0 {
			j := i
			for j < len(s) && j-i < 3 && s[j] == ' ' {
				j++
			}
			if j < len(s) && (s[j] == '`' || s[j] == '~') {
				ch := s[j]
				k := j
				for k < len(s) && s[k] == ch {
					k++
				}
				runLen := k - j
				if fenceLen == 0 && runLen >= 3 {
					fenceChar, fenceLen = ch, runLen
					nl := strings.IndexByte(s[i:], '\n')
					if nl < 0 {
						return true
					}
					i += nl + 1
					atLineStart = true
					continue
				}
				if fenceLen > 0 && ch == fenceChar && runLen >= fenceLen {
					rest := s[k:]
					nl := strings.IndexByte(rest, '\n')
					tail := rest
					if nl >= 0 {
						tail = rest[:nl]
					}
					if strings.TrimSpace(tail) == "" {
						fenceChar, fenceLen = 0, 0
						if nl < 0 {
							return false
						}
						i = k + nl + 1
						atLineStart = true
						continue
					}
				}
			}
		}
		if fenceLen > 0 {
			nl := strings.IndexByte(s[i:], '\n')
			if nl < 0 {
				return true
			}
			i += nl + 1
			atLineStart = true
			continue
		}
		if s[i] == '`' {
			k := i
			for k < len(s) && s[k] == '`' {
				k++
			}
			runLen := k - i
			if inCode == 0 {
				inCode = runLen
			} else if inCode == runLen {
				inCode = 0
			}
			i = k
			atLineStart = false
			continue
		}
		atLineStart = s[i] == '\n'
		i++
	}
	return fenceLen > 0 || inCode > 0
}
