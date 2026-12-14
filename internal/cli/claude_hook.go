package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kumoSleeping/iridium/internal/passthrough"
)

func init() {
	localTools["_claude-hook"] = func(args []string) int {
		return runClaudeHook(args, os.Stdin, os.Stdout, os.Stderr, fileCommand)
	}
}

type claudeHookInput struct {
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input"`
}

func runClaudeHook(args []string, stdin io.Reader, stdout, stderr io.Writer, call func(passthrough.Request) (passthrough.Result, error)) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "ir _claude-hook: expected pre, post, or fail")
		return exitError
	}
	phase := args[0]
	raw, err := io.ReadAll(io.LimitReader(stdin, 8<<20))
	if err != nil {
		fmt.Fprintf(stderr, "ir _claude-hook: read stdin: %v\n", err)
		return exitError
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return exitDone
	}
	var in claudeHookInput
	if err := json.Unmarshal(raw, &in); err != nil {
		fmt.Fprintf(stderr, "ir _claude-hook: parse stdin: %v\n", err)
		return exitError
	}
	switch phase {
	case "pre":
		return claudeHookPre(in, stdout, call)
	case "post":
		return claudeHookPost(in, stdout, call)
	case "fail":
		return claudeHookFail(in, call)
	default:
		fmt.Fprintf(stderr, "ir _claude-hook: unknown phase %q\n", phase)
		return exitError
	}
}

func claudeFileKey(tool string) (key, mode string, ok bool) {
	switch tool {
	case "Read":
		return "file_path", "read", true
	case "Edit":
		return "file_path", "edit", true
	case "Write":
		return "file_path", "write", true
	case "NotebookEdit":
		return "notebook_path", "edit", true
	default:
		return "", "", false
	}
}

func claudeHookPre(in claudeHookInput, stdout io.Writer, call func(passthrough.Request) (passthrough.Result, error)) int {
	if key, mode, ok := claudeFileKey(in.ToolName); ok {
		p, _ := in.ToolInput[key].(string)
		if !passthrough.IsVirtual(p) {
			return exitDone
		}
		res, err := call(passthrough.Request{Op: "prepare", Mode: mode, Path: p})
		if err != nil {
			writeClaudePreDeny(stdout, err.Error())
			return exitDone
		}
		updated := make(map[string]any, len(in.ToolInput))
		for k, v := range in.ToolInput {
			updated[k] = v
		}
		updated[key] = res.Shadow
		writeJSONNoEscape(stdout, map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName": "PreToolUse",
				"updatedInput":  updated,
			},
		})
		return exitDone
	}
	switch in.ToolName {
	case "Grep", "Glob":
		if p, _ := in.ToolInput["path"].(string); passthrough.IsVirtual(p) {
			writeClaudePreDeny(stdout, passthrough.Unsupported)
		}
	case "Bash":
		if cmd, _ := in.ToolInput["command"].(string); BashUsesVirtualPath(cmd) {
			writeClaudePreDeny(stdout, passthrough.Unsupported)
		}
	}
	return exitDone
}

func claudeHookPost(in claudeHookInput, stdout io.Writer, call func(passthrough.Request) (passthrough.Result, error)) int {
	key, mode, ok := claudeFileKey(in.ToolName)
	if !ok || mode == "read" {
		return exitDone
	}
	p, _ := in.ToolInput[key].(string)
	if _, ok := passthrough.Virtual(p); !ok {
		return exitDone
	}
	if _, err := call(passthrough.Request{Op: "commit", Shadow: p}); err != nil {
		msg := "Remote write-back failed (remote file was NOT updated): " + err.Error()
		writeJSONNoEscape(stdout, map[string]any{
			"decision": "block",
			"reason":   msg,
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "PostToolUse",
				"additionalContext": msg,
			},
		})
	}
	return exitDone
}

func claudeHookFail(in claudeHookInput, call func(passthrough.Request) (passthrough.Result, error)) int {
	key, mode, ok := claudeFileKey(in.ToolName)
	if !ok || mode == "read" {
		return exitDone
	}
	p, _ := in.ToolInput[key].(string)
	if _, ok := passthrough.Virtual(p); !ok {
		return exitDone
	}
	_, _ = call(passthrough.Request{Op: "discard", Shadow: p})
	return exitDone
}

func writeJSONNoEscape(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeClaudePreDeny(w io.Writer, reason string) {
	writeJSONNoEscape(w, map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "deny",
			"permissionDecisionReason": reason,
		},
	})
}

// BashUsesVirtualPath reports whether a shell command passes a valid /@ir/<place>/<path> virtual
// path as an argument or redirection to a non-ir command, without flagging prose or ir CLI calls.
func BashUsesVirtualPath(cmd string) bool {
	if !strings.Contains(cmd, passthrough.Prefix) {
		return false
	}
	for _, seg := range splitShellSegments(cmd) {
		words := splitShellWords(seg)
		if len(words) == 0 {
			continue
		}
		i := 0
		for i < len(words) && isEnvAssign(words[i]) {
			if _, val, ok := strings.Cut(words[i], "="); ok && isVirtualToken(val) {
				return true
			}
			i++
		}
		if i >= len(words) {
			continue
		}
		prog := strings.TrimSuffix(strings.ToLower(filepath.Base(words[i])), ".exe")
		if prog == "ir" || prog == "iridium" {
			continue
		}
		for _, w := range words[i:] {
			if isVirtualToken(w) {
				return true
			}
			if _, rhs, ok := strings.Cut(w, "="); ok && isVirtualToken(rhs) {
				return true
			}
			trimmed := strings.TrimLeft(w, "<>")
			if trimmed != w && isVirtualToken(trimmed) {
				return true
			}
		}
	}
	return false
}

func isVirtualToken(tok string) bool {
	if !passthrough.IsVirtual(tok) {
		return false
	}
	_, err := passthrough.Place(tok)
	return err == nil
}

func isEnvAssign(w string) bool {
	k, _, ok := strings.Cut(w, "=")
	if !ok || k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func splitShellSegments(s string) []string {
	var segs []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(s) {
				cur.WriteByte(c)
				i++
				cur.WriteByte(s[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			cur.WriteByte(c)
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			cur.WriteByte(c)
			continue
		}
		if c == '\\' && i+1 < len(s) {
			cur.WriteByte(c)
			i++
			cur.WriteByte(s[i])
			continue
		}
		if c == ';' || c == '|' || c == '&' || c == '\n' {
			segs = append(segs, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		segs = append(segs, cur.String())
	}
	return segs
}

func splitShellWords(s string) []string {
	var words []string
	var cur strings.Builder
	var quote byte
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
				continue
			}
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			inWord = true
		case '\\':
			if i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
				inWord = true
			}
		case ' ', '\t', '\r':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}
