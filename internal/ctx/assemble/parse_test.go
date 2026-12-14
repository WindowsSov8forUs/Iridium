package assemble

import "testing"

func TestParseFramed(t *testing.T) {
	in := Of(
		IridiumPart(Iridium{
			Update:    UpdateBlock(Update{Reason: "updated", Agent: "claude", IR: true, Channel: "dev", ChannelID: "c1"}),
			Computers: "kumo's computers: host@Kumo-2 (Linux)",
			Events:    []string{"hello event"},
		}),
		ChannelPart(Channel{
			ID:        "c1",
			Ir:        "Kumo-2",
			Guild:     &Guild{ID: "115", Name: "Iridium", Folder: "/w"},
			Members:   []Member{{Name: "kumo", ID: "n/kumo"}},
			TodoTitle: true,
			More:      2,
			Msgs:      []Msg{{Seq: 1, Author: "kumo", Body: "hi"}},
		}),
	)
	got, ok := ParseFramed(in.String())
	if !ok || len(got) != 2 {
		t.Fatalf("ParseFramed: ok=%v parts=%+v", ok, got)
	}
	if got[0].Kind != KindIridium || got[1].Kind != KindChannel {
		t.Fatalf("kinds: %+v", got)
	}
	wantIridium := []string{"prompt", "computers", "events"}
	if len(got[0].Sections) != len(wantIridium) {
		t.Fatalf("iridium sections: %+v", got[0].Sections)
	}
	for i, name := range wantIridium {
		if got[0].Sections[i].Name != name {
			t.Fatalf("iridium section %d = %q, want %q", i, got[0].Sections[i].Name, name)
		}
	}
	wantChan := []string{"guild", "members", "todo", "more", "messages"}
	if len(got[1].Sections) != len(wantChan) {
		t.Fatalf("channel sections: %+v", got[1].Sections)
	}
	for i, name := range wantChan {
		if got[1].Sections[i].Name != name {
			t.Fatalf("channel section %d = %q, want %q", i, got[1].Sections[i].Name, name)
		}
	}
}
