package link

import (
	"strings"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/satori"
)

// FromB is the content of a message of B's channel (Satori's elements, as B gives them to the
// login) as words for the mirror here: <at id="login"/>, the login it came to, is "@nick", which
// wakes the agent in the mirror as a person naming it here does; every other <at> (another person
// there, everyone, B's agents) is "＠name" (a full-width ＠), which names no one here; so are the
// words "@nick", "@全体成员", "@全体Agent" written as text, which would wake it unasked. Files
// are their titles: what B keeps is not here. The rest as Satori's plain words.
func FromB(content, login, nick string) string {
	els := fromB(satori.Parse(content), login, nick)
	return satori.Plain(els, func(e satori.Element) string {
		if t := e.Attr("title"); t != "" {
			return "[" + t + "]"
		}
		return "[" + e.Type + "]"
	})
}

func fromB(els []satori.Element, login, nick string) []satori.Element {
	out := make([]satori.Element, 0, len(els))
	for _, e := range els {
		switch e.Type {
		case "text":
			e = satori.Text(defuse(e.Attr("content"), nick))
		case "at":
			if login != "" && nick != "" && e.Attr("id") == login && e.Attr("type") == "" && e.Attr("role") == "" {
				// Standing by itself, as a call must (docs/channels.md "@nick").
				word := "@" + nick
				if len(out) > 0 && out[len(out)-1].Type == "text" && endsInWord(out[len(out)-1].Attr("content")) {
					word = " " + word
				}
				e = satori.Text(word)
				break
			}
			e = satori.Text("＠" + atName(e))
		default:
			if len(e.Children) > 0 {
				e.Children = fromB(e.Children, login, nick)
			}
		}
		out = append(out, e)
	}
	return out
}

// atName is the name an <at> calls, as Satori's plain words have it.
func atName(e satori.Element) string {
	switch {
	case e.Attr("name") != "":
		return e.Attr("name")
	case e.Attr("type") == "all":
		return "全体成员"
	case e.Attr("role") == "agent":
		return "全体Agent"
	}
	return e.Attr("id")
}

func endsInWord(s string) bool {
	r := []rune(s)
	if len(r) == 0 {
		return false
	}
	c := r[len(r)-1]
	return c == '_' || c == '-' || c == '.' || c == '/' || c == '@' || unicode.IsLetter(c) || unicode.IsDigit(c)
}

// defuse writes each "@" of s that starts nick, 全体成员 or 全体Agent (case not minded) as "＠".
func defuse(s, nick string) string {
	if !strings.Contains(s, "@") {
		return s
	}
	names := []string{"全体成员", "全体agent"}
	if nick != "" {
		names = append(names, strings.ToLower(nick))
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '@' {
			rest := strings.ToLower(s[i+1:])
			hit := false
			for _, n := range names {
				hit = hit || strings.HasPrefix(rest, n)
			}
			if hit {
				b.WriteString("＠")
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ToB is the content of a message of the mirror (as the channel gives it) as said in B's
// channel: what is this Iridium's own (<iridium:…>: what the agent did, its files) and the quotes
// of messages here, whose numbers are not B's, taken off.
func ToB(content string) string {
	return strings.TrimSpace(satori.String(toB(satori.Parse(content))))
}

func toB(els []satori.Element) []satori.Element {
	out := make([]satori.Element, 0, len(els))
	for _, e := range els {
		if strings.HasPrefix(e.Type, "iridium:") || e.Type == "quote" {
			continue
		}
		if len(e.Children) > 0 {
			e.Children = toB(e.Children)
		}
		out = append(out, e)
	}
	return out
}

// ToBLive is ToB for a message as it is now: its words, the work it carries as B is told it (an
// <iridium:work> with its steps, tool and times; where they are in the agent's record here is
// not B's to know) or "", and whether that work goes on.
func ToBLive(content string) (words, work string, running bool) {
	els := satori.Parse(content)
	for _, e := range els {
		if e.Type != satori.Adapter+":work" {
			continue
		}
		kv := []string{"steps", e.Attr("steps")}
		running = e.Attr("running") == "true"
		for _, k := range []string{"running", "tool", "agents", "at", "ms"} {
			if v := e.Attr(k); v != "" {
				kv = append(kv, k, v)
			}
		}
		work = satori.String([]satori.Element{satori.Tag(satori.Adapter+":work", kv)})
	}
	return strings.TrimSpace(satori.String(toB(els))), work, running
}
