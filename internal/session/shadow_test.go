package session

import (
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/passthrough"
)

func TestCardAndSubjectRestoreShadow(t *testing.T) {
	t.Parallel()
	virt := "/@ir/host@Kumo-2/home/iridium/app.go"
	shadow := "/tmp/ir-shadow/" + passthrough.Hash([]byte("s1")) + "/" + passthrough.Hash([]byte(virt)) + virt
	origInput := map[string]any{"file_path": shadow, "old_string": "a", "new_string": "b"}
	ask := api.Ask{
		RequestID:   "req-1",
		Kind:        "permission",
		Tool:        "Edit",
		Input:       origInput,
		Description: "Edit " + shadow,
	}

	card := CardOf("s1", ask)
	if len(card.Summary) == 0 || card.Summary[0] != "/@ir/host@Kumo-2/home/iridium/app.go" {
		t.Fatalf("card summary: %+v", card.Summary)
	}
	for _, s := range card.Summary {
		if strings.Contains(s, "/ir-shadow/") {
			t.Fatalf("shadow leaked in card summary: %q", s)
		}
	}
	if got := subjectOf(ask); got != "/@ir/host@Kumo-2/home/iridium/app.go" {
		t.Fatalf("subjectOf: %q", got)
	}
	// Crucial: original driver input map must NOT be mutated (Claude Answer needs shadow updatedInput).
	if origInput["file_path"] != shadow {
		t.Fatalf("original ask.Input was mutated: %v", origInput["file_path"])
	}
}
