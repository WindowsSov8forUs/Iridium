package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/passthrough"
)

func testShadow(session, virtual string) string {
	return "/tmp/ir-shadow/" + passthrough.Hash([]byte(session)) + "/" + passthrough.Hash([]byte(virtual)) + virtual
}

func TestShadowRestore(t *testing.T) {
	t.Parallel()
	virt := "/@ir/host@Kumo-2/home/iridium/a.go"
	winVirt := "/@ir/win-pc/C/work/b.go"
	shadow := testShadow("sess-1", virt)
	winShadow := testShadow("sess-1", winVirt)

	// Claude JSONL: truncated Write input still restores file_path before clipping, and tool result text restores embedded shadow path.
	dir := t.TempDir()
	path := filepath.Join(dir, "claude.jsonl")
	big := strings.Repeat("x", Clip+200)
	line1 := `{"type":"assistant","timestamp":"2026-01-01T00:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"` + shadow + `","content":"` + big + `"}}]}}`
	line2 := `{"type":"user","timestamp":"2026-01-01T00:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"Wrote ` + shadow + ` and ` + winShadow + `."}]}}`
	if err := os.WriteFile(path, []byte(line1+"\n"+line2+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := Open(path, nil)
	page, err := f.Latest()
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Blocks) != 1 || page.Blocks[0].Kind != api.BlockKindTool {
		t.Fatalf("blocks: %+v", page.Blocks)
	}
	b := page.Blocks[0]
	if !strings.Contains(b.Input, `"file_path": "/@ir/host@Kumo-2/home/iridium/a.go"`) {
		t.Fatalf("input not restored: %s", b.Input[:min(len(b.Input), 200)])
	}
	if strings.Contains(b.Input, "/ir-shadow/") {
		t.Fatalf("shadow leaked in input: %s", b.Input[:min(len(b.Input), 200)])
	}
	if b.Result == nil || b.Result.Text != "Wrote /@ir/host@Kumo-2/home/iridium/a.go and /@ir/win-pc/C/work/b.go." {
		t.Fatalf("result not restored: %+v", b.Result)
	}

	// Non-shadow path with /ir-shadow/ fake hash is untouched.
	fake := "/tmp/ir-shadow/not-a-valid-hash/abc/@ir/host@Kumo-2/a.go"
	if got := RestoreShadowText(fake); got != fake {
		t.Fatalf("invalid shadow mutated: %q", got)
	}
}
