package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/passthrough"
)

func TestClaudeHookLifecycle(t *testing.T) {
	t.Parallel()
	virt := "/@ir/host@Kumo-2/home/iridium/a.go"
	shadow := "/tmp/ir-shadow/" + passthrough.Hash([]byte("s1")) + "/" + passthrough.Hash([]byte(virt)) + virt

	var gotReqs []passthrough.Request
	fake := func(req passthrough.Request) (passthrough.Result, error) {
		gotReqs = append(gotReqs, req)
		switch req.Op {
		case "prepare":
			return passthrough.Result{Shadow: shadow}, nil
		case "commit", "discard":
			return passthrough.Result{Text: "Saved"}, nil
		default:
			return passthrough.Result{}, errors.New("unexpected")
		}
	}

	// 1. PreToolUse Read rewrites file_path to shadow without setting permissionDecision.
	var out, errBuf bytes.Buffer
	code := runClaudeHook([]string{"pre"}, strings.NewReader(`{"tool_name":"Read","tool_input":{"file_path":"`+virt+`","limit":50}}`), &out, &errBuf, fake)
	if code != 0 {
		t.Fatalf("pre read exit %d stderr=%s", code, errBuf.String())
	}
	var resp struct {
		HookSpecificOutput struct {
			HookEventName      string         `json:"hookEventName"`
			PermissionDecision string         `json:"permissionDecision"`
			UpdatedInput       map[string]any `json:"updatedInput"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal pre read: %v (%s)", err, out.String())
	}
	if resp.HookSpecificOutput.UpdatedInput["file_path"] != shadow || resp.HookSpecificOutput.PermissionDecision != "" {
		t.Fatalf("unexpected pre read output: %+v", resp)
	}
	if len(gotReqs) != 1 || gotReqs[0].Op != "prepare" || gotReqs[0].Mode != "read" || gotReqs[0].Path != virt {
		t.Fatalf("unexpected reqs: %+v", gotReqs)
	}

	// 2. PreToolUse NotebookEdit rewrites notebook_path with mode=edit.
	out.Reset()
	runClaudeHook([]string{"pre"}, strings.NewReader(`{"tool_name":"NotebookEdit","tool_input":{"notebook_path":"`+virt+`"}}`), &out, &errBuf, fake)
	if !strings.Contains(out.String(), shadow) || gotReqs[len(gotReqs)-1].Mode != "edit" {
		t.Fatalf("notebook edit: out=%s req=%+v", out.String(), gotReqs[len(gotReqs)-1])
	}

	// 3. Local paths pass through with zero _file calls.
	before := len(gotReqs)
	out.Reset()
	runClaudeHook([]string{"pre"}, strings.NewReader(`{"tool_name":"Read","tool_input":{"file_path":"/etc/hosts"}}`), &out, &errBuf, fake)
	if out.Len() != 0 || len(gotReqs) != before {
		t.Fatalf("local path should pass through: out=%q reqs=%d", out.String(), len(gotReqs)-before)
	}

	// 4. PreToolUse conflict/error returns permissionDecision=deny.
	out.Reset()
	runClaudeHook([]string{"pre"}, strings.NewReader(`{"tool_name":"Edit","tool_input":{"file_path":"`+virt+`"}}`), &out, &errBuf, func(passthrough.Request) (passthrough.Result, error) {
		return passthrough.Result{}, passthrough.ErrChanged
	})
	if !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), passthrough.ErrChanged.Error()) {
		t.Fatalf("expected deny on conflict: %s", out.String())
	}

	// 5. Grep/Glob/Bash with /@ir/... denied; git commit / ir api prose allowed.
	for _, payload := range []string{
		`{"tool_name":"Grep","tool_input":{"pattern":"foo","path":"` + virt + `"}}`,
		`{"tool_name":"Glob","tool_input":{"pattern":"*.go","path":"` + virt + `"}}`,
		`{"tool_name":"Bash","tool_input":{"command":"cat ` + virt + `"}}`,
		`{"tool_name":"Bash","tool_input":{"command":"rg foo \"` + virt + `\""}}`,
	} {
		out.Reset()
		runClaudeHook([]string{"pre"}, strings.NewReader(payload), &out, &errBuf, fake)
		if !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), passthrough.Unsupported) {
			t.Fatalf("expected deny for %s, got %s", payload, out.String())
		}
	}
	for _, cmd := range []string{
		`git commit -m "support /@ir/<place> passthrough"`,
		`ir api message.create channel_id=c1 content="see ` + virt + `"`,
		`echo "docs say /@ir/... only"`,
	} {
		if BashUsesVirtualPath(cmd) {
			t.Fatalf("false positive for Bash command: %s", cmd)
		}
	}

	// 6. PostToolUse commits shadow; commit failure blocks with clear error.
	out.Reset()
	runClaudeHook([]string{"post"}, strings.NewReader(`{"tool_name":"Edit","tool_input":{"file_path":"`+shadow+`"}}`), &out, &errBuf, fake)
	if out.Len() != 0 || gotReqs[len(gotReqs)-1].Op != "commit" || gotReqs[len(gotReqs)-1].Shadow != shadow {
		t.Fatalf("post commit ok: out=%q req=%+v", out.String(), gotReqs[len(gotReqs)-1])
	}
	out.Reset()
	runClaudeHook([]string{"post"}, strings.NewReader(`{"tool_name":"Write","tool_input":{"file_path":"`+shadow+`"}}`), &out, &errBuf, func(passthrough.Request) (passthrough.Result, error) {
		return passthrough.Result{}, errors.New("conflict")
	})
	if !strings.Contains(out.String(), `"decision":"block"`) || !strings.Contains(out.String(), "conflict") {
		t.Fatalf("post commit failure should block: %s", out.String())
	}

	// 7. PostToolUseFailure discards shadow.
	out.Reset()
	runClaudeHook([]string{"fail"}, strings.NewReader(`{"tool_name":"Edit","tool_input":{"file_path":"`+shadow+`"}}`), &out, &errBuf, fake)
	if gotReqs[len(gotReqs)-1].Op != "discard" || gotReqs[len(gotReqs)-1].Shadow != shadow {
		t.Fatalf("fail discard: req=%+v", gotReqs[len(gotReqs)-1])
	}
}
