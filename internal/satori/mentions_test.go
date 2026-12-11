package satori

import "testing"

// "@name" as <at> for an app (mentions.go): a word by itself, the longest name, not in code, a
// fence or a quoted line, nor inside an element; the escaped text left as it is.
func TestWithAts(t *testing.T) {
	ms := []Mention{{Name: "bot", ID: "bot"}, {Name: "bot two", ID: "b2"}, {Name: "claude", ID: "n1/agent:s1"}, {Name: "A&B", ID: "ab"}}
	for in, want := range map[string]string{
		"@bot hi":                  `<at id="bot" name="bot"/> hi`,
		"@bot two, @Claude":        `<at id="b2" name="bot two"/>, <at id="n1/agent:s1" name="claude"/>`,
		"x@bot @botty `@bot`":      "x@bot @botty `@bot`",
		"@全体成员 @全体Agent":           `<at type="all"/> <at role="agent"/>`,
		"```\n@bot\n```\n@bot":     "```\n@bot\n```\n" + `<at id="bot" name="bot"/>`,
		"&gt; @bot said\n@a&amp;b": "&gt; @bot said\n" + `<at id="ab" name="A&amp;B"/>`,
		`<quote id="3"/>@bot`:      `<quote id="3"/><at id="bot" name="bot"/>`,
		`<img src="x@bot"/>`:       `<img src="x@bot"/>`,
		"no one":                   "no one",
	} {
		if got := WithAts(in, ms); got != want {
			t.Errorf("%q:\n got %s\nwant %s", in, got, want)
		}
	}
}
