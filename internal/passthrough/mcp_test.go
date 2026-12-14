package passthrough

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// A discovery probe precedes initialize on agy. Codex sends notifications
// between calls. Neither may swallow the next request or rewrite its ID.
func TestFileMCP(t *testing.T) {
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"server/discover"}
{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":3,"method":"tools/list"}
{"jsonrpc":"2.0","id":"pic","method":"tools/call","params":{"name":"read","arguments":{"file_path":"/@ir/pc@A/a.png","op":"write"}}}
{"jsonrpc":"2.0","id":"edit","method":"tools/call","params":{"name":"edit","arguments":{"file_path":"/@ir/pc@A/a","old_string":"one","new_string":""}}}
`)
	err := Serve(in, &out, func(r Request) (Result, error) {
		switch r.Op {
		case "read":
			return Result{Image: "data:image/png;base64,YQ==", MIME: "image/png"}, nil
		case "edit":
			if r.Old != "one" || r.New == nil || *r.New != "" {
				t.Fatalf("edit arguments: %+v", r)
			}
			return Result{}, ErrChanged
		}
		t.Fatalf("unexpected tool %q", r.Op)
		return Result{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	type response struct {
		ID     any
		Error  struct{ Code int }
		Result struct {
			ProtocolVersion string
			Tools           []struct{ Name string }
			Content         []struct{ Type, Data, MimeType, Text string }
			IsError         bool
		}
	}
	var got []response
	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		var msg response
		if err := json.Unmarshal(line, &msg); err != nil {
			t.Fatal(err)
		}
		got = append(got, msg)
	}
	if len(got) != 5 || got[0].Error.Code != -32601 || got[1].Result.ProtocolVersion != "2025-11-25" || len(got[2].Result.Tools) != 3 {
		t.Fatalf("handshake: %s", out.String())
	}
	image := got[3].Result.Content[0]
	if got[3].ID != "pic" || image.Type != "image" || image.MimeType != "image/png" || image.Data != "YQ==" {
		t.Fatalf("image reply: %s", out.String())
	}
	if !got[4].Result.IsError || got[4].Result.Content[0].Text != ErrChanged.Error() {
		t.Fatalf("conflict: %s", out.String())
	}
}
