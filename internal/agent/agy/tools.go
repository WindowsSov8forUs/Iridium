package agy

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/passthrough"
)

// names are agy's tools by the names the page knows (Claude's, pi's): seen in agy 1.5.9's
// run_command, write_file, read_file and edit_file; the others as its binary names them.
var names = map[string]string{
	"run_command":          "bash",
	"write_file":           "write",
	"write_to_file":        "write",
	"create_file":          "write",
	"read_file":            "read",
	"view_file":            "read",
	"edit_file":            "edit",
	"replace_file_content": "edit",
	"grep_search":          "grep",
	"find_by_name":         "find",
	"list_dir":             "ls",
	"search_web":           "websearch",
	"read_url_content":     "webfetch",
}

var fileKeys = []string{"Path", "AbsolutePath", "TargetFile", "File"}

// aliases are agy's input fields by the names the page reads (file_path, command...), each
// given the first of its own that is there.
var aliases = []struct {
	to   string
	from []string
}{
	{"file_path", fileKeys},
	{"command", []string{"CommandLine"}},
	{"cwd", []string{"Cwd"}},
	{"content", []string{"Content", "CodeContent"}},
	{"old_string", []string{"Target", "TargetContent"}},
	{"new_string", []string{"Replacement", "ReplacementContent"}},
	{"pattern", []string{"Query", "Pattern"}},
	{"path", []string{"SearchPath", "SearchDirectory", "DirectoryPath"}},
	{"url", []string{"Url", "URL"}},
	{"description", []string{"toolSummary"}},
}

// toolOf is a call as Iridium shows it: its name and its input, agy's fields renamed where the
// page reads others (the rest kept as they are). A call agy names nothing is its title's.
func toolOf(u *update) (string, any) {
	name := u.Name
	if n, ok := names[name]; ok {
		name = n
	} else if n, ok := passthrough.CanonicalTool(name); ok {
		name = n
	}
	if name == "" {
		name = u.Title
	}
	var in map[string]any
	if json.Unmarshal(u.RawInput, &in) != nil || in == nil {
		return name, map[string]any{}
	}
	if name != u.Name {
		for _, a := range aliases {
			for _, f := range a.from {
				if v, ok := in[f]; ok {
					if _, taken := in[a.to]; !taken {
						in[a.to] = v
					}
					delete(in, f)
					break
				}
			}
		}
		delete(in, "WaitMsBeforeAsync")
	}
	return name, in
}

// resultOf is a call's result as text: what its content says (a command that exited 0: its output
// past agy's header of times and exit code), else its raw output's.
func resultOf(u *update) string {
	var pieces []piece
	_ = json.Unmarshal(u.Content, &pieces)
	var parts []string
	for _, p := range pieces {
		switch p.Type {
		case "content":
			var c piece
			if json.Unmarshal(p.Content, &c) == nil && c.Type == "text" {
				parts = append(parts, c.Text)
			}
		case "text":
			parts = append(parts, p.Text)
		}
	}
	text := strings.Join(parts, "\n\n")
	if text == "" {
		var out struct {
			Output string `json:"output"`
			Error  string `json:"error"`
		}
		if json.Unmarshal(u.RawOutput, &out) == nil {
			text = out.Output + out.Error
		}
	}
	// The header goes where the command did well; an exit code of another number stays said.
	if head, rest, ok := strings.Cut(text, "\nCommand output:\n"); ok && strings.HasPrefix(text, "Created At:") && strings.Contains(head, "exited with code 0.") {
		text = rest
	}
	return strings.ReplaceAll(text, "\r\n", "\n")
}

// pictureMax is the most of a picture agy read that is kept with its result.
const pictureMax = 8 << 20

// pictureTypes are the pictures by the end of their name, as the model is given them.
var pictureTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}

// readTextMax caps the raw file size read for a text read_file result, and readLinesMax /
// readBytesMax mirror agy's read_file window (800 lines, 46 KiB).
const (
	readTextMax  = 2 << 20
	readLinesMax = 800
	readBytesMax = 46080
)

// ACP may give only a path. Snapshot it on a live completion, including
// after a daemon restart. Replaying a call must never read today's file.
func readResult(u *update, t tool, text string) (string, json.RawMessage) {
	if u.Status != "completed" || (u.ToolKind != "read" && t.name != "read") {
		return text, nil
	}
	path := ""
	if len(u.Locations) > 0 {
		path = u.Locations[0].Path
	}
	// The final update need not repeat the input from tool_call.
	in, _ := t.input.(map[string]any)
	var last map[string]any
	if len(u.RawInput) > 0 {
		_ = json.Unmarshal(u.RawInput, &last)
	}
	file := func(m map[string]any) string {
		if p, _ := m["file_path"].(string); p != "" {
			return p
		}
		for _, k := range fileKeys {
			if p, _ := m[k].(string); p != "" {
				return p
			}
		}
		return ""
	}
	if path == "" {
		path = cmp.Or(file(last), file(in))
	}
	mime := pictureTypes[strings.ToLower(filepath.Ext(path))]
	if path == "" || (mime == "" && text != "") {
		return text, nil
	}
	limit := readTextMax
	if mime != "" {
		limit = pictureMax
	}
	f, err := os.Open(path)
	if err != nil {
		return text, nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		return text, nil
	}
	if mime != "" {
		b, _ := json.Marshal([]map[string]string{{"type": "image", "data": base64.StdEncoding.EncodeToString(data), "mimeType": mime}})
		return text, b
	}
	line := func(k string) int {
		v, ok := last[k].(float64)
		if !ok {
			v, _ = in[k].(float64)
		}
		return max(0, int(v))
	}
	return readText(data, line("StartLine"), line("EndLine")), nil
}

func readText(data []byte, startLine, endLine int) string {
	sample := data[:min(len(data), 4096)]
	if bytes.IndexByte(sample, 0) >= 0 || !utf8.Valid(sample) {
		return ""
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	from := max(1, startLine)
	if from > len(lines) {
		return ""
	}
	to := len(lines)
	if endLine > 0 && endLine < to {
		to = endLine
	}
	if to-from+1 > readLinesMax {
		to = from + readLinesMax - 1
	}
	var sb strings.Builder
	for i := from; i <= to; i++ {
		line := strconv.Itoa(i) + ": " + lines[i-1]
		if sb.Len() > 0 {
			if sb.Len()+1+len(line) > readBytesMax {
				break
			}
			sb.WriteByte('\n')
		} else if len(line) > readBytesMax {
			sb.WriteString(line[:readBytesMax])
			break
		}
		sb.WriteString(line)
	}
	return sb.String()
}
