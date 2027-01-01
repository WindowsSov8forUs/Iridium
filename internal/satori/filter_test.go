package satori

import (
	"strings"
	"testing"
)

// An excerpt has the words looked for, and no tag or link in half: a half one is read as words.
func TestExcerpt(t *testing.T) {
	pad := strings.Repeat("字", excerptMax)
	link := "[a file](file:///tmp/a/very/long/path/to/some/place/or/other/that/is/of/its/own/file.md)"
	for _, c := range []struct{ name, text, words, want string }{
		{"short", "看 " + link, "看", "看 " + link},
		{"the start", pad + pad, "", pad + "…"},
		{"code out", "```go\n" + pad + "\n```之后" + pad, "", " 之后" + pad[:3*(excerptMax-3)] + "…"},
		{"from after a link", pad + link + "目标", "目标", "目标"},
		{"a link that has it", pad + link, "own", link},
		{"a tag not cut", pad[:3*(excerptMax-5)] + `<at id="x" name="y"/>` + pad, "", pad[:3*(excerptMax-5)] + "…"},
		{"whatever its case", pad + "İ Name", "name", pad[:3*(excerptLead-2)] + "İ Name"},
	} {
		if got := excerpt(c.text, c.words); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
