package discover

import (
	"fmt"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// said is a line of what the user said, n its seq.
func said(n int) string {
	return fmt.Sprintf(`{"type":"user/message","seq":%d,"data":{"content":[{"type":"text","text":"hi"}],"source":{"kind":"user"}}}`, n)
}

// unsaid is what DSH Desktop writes in a new session before anything is said: its settings, the
// approval mode run as a command of the user's.
var unsaid = []string{`{"type":"permission/preset","seq":0,"data":{"preset":"workspace-write"}}`, `{"type":"command/run","seq":1,"data":{"commandId":"c1","name":"permission","args":" danger-full-access","source":{"kind":"user"}}}`}

// zlines is a dsh transcript: its header, then lines, a zstd frame each.
func zlines(t *testing.T, head string, lines ...string) string {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	out := enc.EncodeAll([]byte(head+"\n"), nil)
	for _, l := range lines {
		out = enc.EncodeAll([]byte(l+"\n"), out)
	}
	return string(out)
}

func quote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}
