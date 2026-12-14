package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
)

func TestMergeInjectionsRemoteAndLocal(t *testing.T) {
	chText := "<channel id=\"c1\" ir=\"Kumo-2\">\n<guild id=\"1\" name=\"Dev\" folder=\"/w\"/>\n<message id=\"2\"><author name=\"kumo\"/>hi</message>\n</channel>"
	fullText := "<iridium>\n<todo>pick name</todo>\nkumo's computers: host@Kumo-2 (Linux)\n</iridium>\n" + chText

	localRec, _ := json.Marshal(assemble.Record{
		Kind:  assemble.KindChannel,
		Parts: []assemble.PartSize{{Kind: assemble.KindChannel, Chars: assemble.Chars(chText), Sections: []assemble.SectionSize{{Name: "guild", Chars: 36}, {Name: "messages", Chars: 45}}}},
		Chars: assemble.Chars(chText),
		Text:  chText,
	})
	// Simulate an older remote peer that flattened Linked into message/words, plus a remote system prompt.
	remoteFlattenedRec, _ := json.Marshal(assemble.Record{
		Kind:  assemble.KindMessage,
		Parts: []assemble.PartSize{{Kind: assemble.KindMessage, Chars: assemble.Chars(fullText), Sections: []assemble.SectionSize{{Name: "words", Chars: assemble.Chars(fullText)}}}},
		Chars: assemble.Chars(fullText),
		Text:  fullText,
	})
	remoteSysRec, _ := json.Marshal(assemble.Record{
		Kind:  assemble.KindSystem,
		Parts: []assemble.PartSize{{Kind: assemble.KindSystem, Chars: 10, Sections: []assemble.SectionSize{{Name: "self", Chars: 10}}}},
		Chars: 10,
		Text:  "<self/>\n",
	})
	toolRec, _ := json.Marshal(assemble.Record{
		Kind:  assemble.KindToolResult,
		Parts: []assemble.PartSize{{Kind: assemble.KindToolResult, Chars: 12, Sections: []assemble.SectionSize{{Name: "behind", Chars: 12}}}},
		Chars: 12,
		Text:  "behind check",
	})

	local := []api.Injection{
		{ID: 11, Channel: "c1", Input: "", At: 300, Record: toolRec},
		{ID: 10, Channel: "c1", Seq: 2, Input: "in-1", At: 200, Record: localRec},
	}
	remote := []api.Injection{
		{ID: 99, Input: "in-1", At: 205, Record: remoteFlattenedRec},
		{ID: 98, Input: "", At: 100, Record: remoteSysRec},
	}

	got := mergeInjections(local, remote)
	if len(got) != 3 {
		t.Fatalf("merged len = %d, want 3: %+v", len(got), got)
	}
	// Newest first: tool result (300), merged turn (200), remote system prompt (100).
	if got[0].ID != 11 || got[1].Input != "in-1" || !isSystemInjection(got[2].Record) {
		t.Fatalf("unexpected order/content: %+v", got)
	}
	if got[1].Channel != "c1" || got[1].Seq != 2 {
		t.Fatalf("lost local channel/seq: %+v", got[1])
	}
	var merged assemble.Record
	if err := json.Unmarshal(got[1].Record, &merged); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(merged.Text, "<iridium>") || !strings.Contains(merged.Text, "<channel ") {
		t.Fatalf("merged text missing iridium/channel: %q", merged.Text)
	}
	if len(merged.Parts) != 2 || merged.Parts[0].Kind != assemble.KindIridium || merged.Parts[1].Kind != assemble.KindChannel {
		t.Fatalf("merged parts not structured: %+v", merged.Parts)
	}
	if merged.Chars != assemble.Chars(fullText) {
		t.Fatalf("merged chars = %d, want %d", merged.Chars, assemble.Chars(fullText))
	}
}
