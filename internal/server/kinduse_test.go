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
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/webapp"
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

	var recent []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent", nil, &recent)
	if len(recent) != 3 {
		t.Fatalf("expected 3 recent KindUse entries, got %+v", recent)
	}
	// Ordered by Used descending: carbon (2000) -> backfilled neon (1500) -> local dsh pro (1000).
	if recent[0].Node != "starfx" || recent[0].Model != "carbon" || recent[0].Effort != "high" || recent[0].Avatar != "" {
		t.Fatalf("unexpected recent[0]: %+v", recent[0])
	}
	if recent[1].Node != "starfx" || recent[1].Model != "neon" || recent[1].Effort != "medium" || recent[1].Avatar != "" {
		t.Fatalf("unexpected backfilled recent[1]: %+v", recent[1])
	}
	if recent[2].Node != "" || recent[2].Agent != api.AgentDsh || recent[2].Model != "pro" || recent[2].Effort != "high" || recent[2].Preset != "ptc" {
		t.Fatalf("unexpected recent[2]: %+v", recent[2])
	}

	// Deleting a backfilled linked-node KindUse removes it and suppresses backfill via a hidden tombstone.
	l.want(200, "web", "DELETE", "/v1/internal/model-uses?node=starfx&agent=agy&model=neon", nil, nil)
	// Deleting a saved KindUse also removes it and records a hidden tombstone.
	l.want(200, "web", "DELETE", "/v1/internal/model-uses?node=starfx&agent=agy&model=carbon", nil, nil)

	var afterDelete []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent", nil, &afterDelete)
	var active, hidden []api.KindUse
	for _, u := range afterDelete {
		if u.Hidden {
			hidden = append(hidden, u)
		} else {
			active = append(active, u)
		}
	}
	if len(active) != 1 || active[0].Agent != api.AgentDsh || active[0].Model != "pro" {
		t.Fatalf("expected only local dsh/pro active after deletes, got %+v", active)
	}
	if len(hidden) != 2 {
		t.Fatalf("expected 2 hidden tombstones, got %+v", hidden)
	}

	// Re-launching carbon explicitly clears its hide tombstone and restores it.
	if !l.s.noteKindUse(who, api.KindUse{Node: "starfx", Agent: api.Agent("agy"), Model: "carbon", Effort: "medium", Used: 3000}) {
		t.Fatal("noteKindUse restore failed")
	}
	var afterRestore []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent", nil, &afterRestore)
	foundCarbon := false
	for _, u := range afterRestore {
		if u.Node == "starfx" && u.Model == "carbon" {
			if u.Hidden {
				t.Fatalf("carbon tombstone should have been cleared: %+v", afterRestore)
			}
			foundCarbon = true
		}
	}
	if !foundCarbon {
		t.Fatalf("expected restored carbon entry in %+v", afterRestore)
	}
}

func TestKindUseCardsAndGlobalScope(t *testing.T) {
	l := start(t)
	who := l.s.personID(l.s.meID())

	// Same model with and without template/appearance stay independent slots.
	if !l.s.noteKindUse(who, api.KindUse{
		Agent:  api.AgentClaude,
		Model:  "opus",
		Effort: "high",
		Used:   1000,
	}) {
		t.Fatal("noteKindUse bare failed")
	}
	if !l.s.noteKindUse(who, api.KindUse{
		Agent:        api.AgentClaude,
		Model:        "opus",
		Effort:       "max",
		Template:     "tpl-1",
		TemplateNode: "otae",
		Used:         2000,
	}) {
		t.Fatal("noteKindUse templated failed")
	}

	// Another user's local entry (allowed for caller) and unlinked remote entry (filtered out).
	other := l.s.personID("alice")
	if !l.s.noteKindUse(other, api.KindUse{
		Agent:    api.AgentDsh,
		Model:    "v4",
		Template: "tpl-2",
		Used:     2500,
	}) {
		t.Fatal("noteKindUse other local failed")
	}
	if !l.s.noteKindUse(other, api.KindUse{
		Node:  "ghost-node",
		Agent: api.AgentClaude,
		Model: "opus",
		Used:  3000,
	}) {
		t.Fatal("noteKindUse other remote failed")
	}
	// Duplicate of caller's bare slot from another user should not shadow caller's own entry.
	if !l.s.noteKindUse(other, api.KindUse{
		Agent:  api.AgentClaude,
		Model:  "opus",
		Effort: "low",
		Used:   4000,
	}) {
		t.Fatal("noteKindUse other dup failed")
	}

	// Default scope=me returns only caller's two entries (templated + bare).
	var mine []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent", nil, &mine)
	if len(mine) != 2 || mine[0].Template != "tpl-1" || mine[0].TemplateNode != "otae" || mine[1].Template != "" {
		t.Fatalf("unexpected personal uses: %+v", mine)
	}

	// scope=all merges allowed entries from other users with By, filters ghost-node, and keeps caller's own slot.
	var all []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent&scope=all", nil, &all)
	if len(all) != 3 {
		t.Fatalf("expected 3 visible global uses, got %+v", all)
	}
	if all[0].Agent != api.AgentDsh || all[0].Template != "tpl-2" || all[0].By == "" {
		t.Fatalf("expected alice's dsh/tpl-2 first with By, got %+v", all[0])
	}
	if all[1].Template != "tpl-1" || all[1].By != "" {
		t.Fatalf("expected caller's templated entry second, got %+v", all[1])
	}
	if all[2].Agent != api.AgentClaude || all[2].Template != "" || all[2].Effort != "high" || all[2].By != "" {
		t.Fatalf("expected caller's own bare claude/opus preserved, got %+v", all[2])
	}

	// Deleting only the templated combo leaves the bare model entry untouched.
	l.want(200, "web", "DELETE", "/v1/internal/model-uses?agent=claude&model=opus&template=tpl-1&templateNode=otae", nil, nil)
	var afterDel []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent", nil, &afterDel)
	var active []api.KindUse
	for _, u := range afterDel {
		if !u.Hidden {
			active = append(active, u)
		}
	}
	if len(active) != 1 || active[0].Template != "" || active[0].Model != "opus" {
		t.Fatalf("expected bare claude/opus to remain after deleting templated combo, got %+v", active)
	}
}

func TestKindUseTemplateNoPhantomAndGuestScopeBlocked(t *testing.T) {
	l := start(t)

	// 1. Launching once with a template and no model fills in the session's resolved model into the single templated entry.
	var tpl api.Template
	l.want(200, "web", "POST", "/v1/internal/templates", api.NewTemplate{Name: "Supervisor", Persona: "watch"}, &tpl)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first", Template: tpl.ID})
	l.waitReply("web", ch, "ok: first")

	var recent []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent", nil, &recent)
	if len(recent) != 1 || recent[0].Template != tpl.ID || recent[0].Model == "" {
		t.Fatalf("expected 1 templated entry with resolved model filled in, got %+v", recent)
	}

	// 1b. Launching once without naming a model records only 1 bare entry with the actual model,
	// and switching models in that session updates it to the switched model.
	ch2 := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "second"})
	l.waitReply("web", ch2, "ok: second")
	var recent2 []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent", nil, &recent2)
	if len(recent2) != 2 || recent2[0].Template != "" || recent2[0].Model == "" {
		t.Fatalf("expected 2 entries (bare with resolved model + templated), got %+v", recent2)
	}
	for _, a := range l.memberIDs(ch2) {
		l.want(200, "web", "PUT", "/v1/internal/sessions/"+a+"/model", api.SetModel{Model: "haiku"}, nil)
	}
	l.send("web", ch2, api.Send{Text: "third"})
	l.waitReply("web", ch2, "ok: third")
	var afterSwitch []api.KindUse
	l.want(200, "web", "GET", "/v1/internal/model-uses?used=recent", nil, &afterSwitch)
	if len(afterSwitch) != 2 || afterSwitch[0].Model != "haiku" || afterSwitch[0].Template != "" {
		t.Fatalf("expected switched model haiku recorded without empty-model duplicate, got %+v", afterSwitch)
	}

	// 2. A guest (no host grant, or guild-only grant) calling scope=all never sees other users' history.
	other := l.s.personID("alice")
	l.s.noteKindUse(other, api.KindUse{Agent: api.AgentClaude, Model: "opus", Used: 1000})
	l.s.noteKindUse(other, api.KindUse{Agent: api.AgentDsh, Model: "pro", Template: "tpl-9", Used: 2000})

	info, err := l.s.gate().CreateWebLogin("guest")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: info})
	hdr := http.Header{HeaderLogin: {info.ID}, satori.HeaderPlatform: {l.s.self}}

	checkGuest := func(label string) {
		t.Helper()
		var got []api.KindUse
		if code := l.doWith(l.s.webToken, "GET", "/v1/internal/model-uses?used=recent&scope=all", nil, &got, hdr); code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", label, code)
		}
		if len(got) != 0 {
			t.Fatalf("%s: guest must not read other users' history, got %+v", label, got)
		}
	}
	checkGuest("guest without grants")

	g, err := l.s.st.AddWorkspace("g", l.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.s.setHostAccess(info.ID, store.Access{Guilds: []int64{g}}); err != nil {
		t.Fatal(err)
	}
	checkGuest("guest with guild-only grant")
}
