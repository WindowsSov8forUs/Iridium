// Package prompts is the text layer of what Iridium tells an agent (docs/inputs.md): every fixed
// word of Iridium's that reaches an agent's context is in templates/, one file for each kind of
// text, and nothing else. Which parts go when is the middle layer's (internal/relay with its
// ledger), putting them together the assembly layer's (internal/ctx/assemble), handing them over
// the drivers'.
//
// The system prompt is five templates, one for each of its sections (self, glossary, rules, ir,
// profile: <role>); Iridium's words one (iridium); a channel's words one (channel).
// A template defines its pieces as named blocks ({{define "name"}}), rendered one at a time, so
// that each section's size is known.
package prompts

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"strings"
	"text/template"
)

//go:embed templates/*.tmpl
var files embed.FS

var funcs = template.FuncMap{
	"attr": Attr,
	"body": Body,
	"join": strings.Join,
}

var tmpl = template.Must(template.New("").Funcs(funcs).ParseFS(files, "templates/*.tmpl"))

// Render is the block name of the templates with data, its ends trimmed of blank lines.
func Render(name string, data any) (string, error) {
	var b bytes.Buffer
	if err := tmpl.ExecuteTemplate(&b, name, data); err != nil {
		return "", fmt.Errorf("prompts: %s: %w", name, err)
	}
	return strings.Trim(b.String(), "\n"), nil
}

// Must is Render for a block whose data cannot fail it: a broken template is a broken build,
// which the tests catch.
func Must(name string, data any) string {
	s, err := Render(name, data)
	if err != nil {
		panic(err)
	}
	return s
}

// Blocks are the names of the templates' blocks, for the tests.
func Blocks() []string {
	var out []string
	for _, t := range tmpl.Templates() {
		if n := t.Name(); n != "" && !strings.HasSuffix(n, ".tmpl") {
			out = append(out, n)
		}
	}
	return out
}

// Attr is s as an attribute's value: &, < and " escaped, on one line.
func Attr(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;", "\n", " ").Replace(s)
}

// Body is s as an element's words: & and < escaped (Satori).
func Body(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(s)
}

// Unbody is the words Body made, as they were.
func Unbody(s string) string {
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&amp;", "&").Replace(s)
}

// Hash names a text: the first 12 hex digits of its SHA-256.
func Hash(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:6])
}
