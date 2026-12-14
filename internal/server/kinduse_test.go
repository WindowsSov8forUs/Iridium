package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 120, G: 80, B: 220, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestKindUseRecentAndModelAvatar(t *testing.T) {
	l := start(t)
	meID := l.s.meID()
	who := l.s.personID(meID)

	// Save a model-level avatar for agy:carbon and verify modelFaceURL + GET /agents/agy/avatar + choices.
	pic := testPNG(t)
	if err := l.s.st.PutAvatar("m:agy:carbon", pic, "vcarbon"); err != nil {
		t.Fatal(err)
	}

	// Serve model avatar route directly.
	var raw string
	code := l.do("web", "GET", "/v1/internal/agents/agy/avatar?model=carbon&v=vcarbon", nil, &raw)
	if code != http.StatusOK || len(raw) == 0 {
		t.Fatalf("GET model avatar = %d (len %d), want 200 non-empty", code, len(raw))
	}

	// Choices should include Model.Avatar for carbon when cached choices contain carbon.
	if err := l.s.st.Keep(choicesKey(api.Agent("agy"), ""), `{"models":[{"value":"hydrogen","name":"Gemini 4 Hydrogen","default":true},{"value":"carbon","name":"Carbon"}],"efforts":["low","high"]}`); err != nil {
		t.Fatal(err)
	}
	var ch api.AgentChoices
	l.want(200, "web", "GET", "/v1/internal/agents/agy/choices", nil, &ch)
	var carbonAvatar string
	for _, m := range ch.Models {
		if m.Value == "carbon" {
			carbonAvatar = m.Avatar
		}
	}
	if carbonAvatar == "" {
		t.Fatalf("expected Model.Avatar for carbon in choices, got %+v", ch.Models)
	}

	// Record a local KindUse (dsh + pro + high) and a linked-node KindUse (starfx + agy + carbon + high).
	if !l.s.noteKindUse(who, api.KindUse{
		Agent:  api.AgentDsh,
		Model:  "pro",
		Effort: "high",
		Preset: "ptc",
		Used:   1000,
	}) {
		t.Fatal("noteKindUse local failed")
	}
	if !l.s.noteKindUse(who, api.KindUse{
		Node:   "starfx",
		Agent:  api.Agent("agy"),
		Model:  "carbon",
		Effort: "high",
		Avatar: "/v1/internal/agents/agy/avatar?model=carbon&node=starfx&v=vcarbon",
		Used:   2000,
	}) {
		t.Fatal("noteKindUse far failed")
	}

	// Simulate a historical linked-node non-role session in far-state: for backfill (opened by meID).
	farSess := "far-hist-1"
	if err := l.s.st.SetOpener(farSess, meID); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.Keep(farPrefix+farSess, `{"app":"starfx","login":"agy"}`); err != nil {
		t.Fatal(err)
	}
	histState, _ := json.Marshal(api.SessionState{
		Session: api.Session{ID: farSess, Agent: api.Agent("agy"), UpdatedAt: 1500},
		Pick:    "neon",
		Effort:  "medium",
		Face:    "vf1",
	})
	if err := l.s.st.Keep(farStatePrefix+farSess, string(histState)); err != nil {
		t.Fatal(err)
	}

	// Simulate a linked-node role session (farRow.Role != ""): must NOT be backfilled as a bare kind card.
	farRoleSess := "far-role-1"
	if err := l.s.st.SetOpener(farRoleSess, meID); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.Keep(farPrefix+farRoleSess, `{"app":"starfx","login":"agy","role":"naimao"}`); err != nil {
		t.Fatal(err)
	}
	roleState, _ := json.Marshal(api.SessionState{
		Session: api.Session{ID: farRoleSess, Agent: api.Agent("agy"), UpdatedAt: 2500},
		Pick:    "hydrogen",
		Effort:  "low",
		Face:    "vrole",
	})
	if err := l.s.st.Keep(farStatePrefix+farRoleSess, string(roleState)); err != nil {
		t.Fatal(err)
	}

	var recent []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/roles?used=recent", nil, &recent)
	if len(recent) != 3 {
		t.Fatalf("expected 3 recent KindUse entries, got %+v", recent)
	}
	// Ordered by Used descending: carbon (2000) -> backfilled neon (1500) -> local dsh pro (1000).
	if recent[0].Node != "starfx" || recent[0].Model != "carbon" || recent[0].Effort != "high" || recent[0].Avatar == "" {
		t.Fatalf("unexpected recent[0]: %+v", recent[0])
	}
	if recent[1].Node != "starfx" || recent[1].Model != "neon" || recent[1].Effort != "medium" || recent[1].Avatar == "" {
		t.Fatalf("unexpected backfilled recent[1]: %+v", recent[1])
	}
	if recent[2].Node != "" || recent[2].Agent != api.AgentDsh || recent[2].Model != "pro" || recent[2].Effort != "high" || recent[2].Preset != "ptc" {
		t.Fatalf("unexpected recent[2]: %+v", recent[2])
	}
}
