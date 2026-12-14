package store

import (
	"path/filepath"
	"testing"
)

func TestNamePoolScopedPriority(t *testing.T) {
	t.Parallel()
	st, err := Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	// Seeded starter names exist.
	all, err := st.NamePool()
	if err != nil || len(all) < 50 {
		t.Fatalf("seeded pool: len=%d err=%v", len(all), err)
	}
	// Clear seeded entries to test exact tier behavior deterministically.
	var seeded []string
	for _, e := range all {
		seeded = append(seeded, e.Name)
	}
	if _, err := st.RemoveNamePool(seeded); err != nil {
		t.Fatal(err)
	}

	added, updated, err := st.AddNamePool([]NamePoolEntry{
		{Name: "UniOne", Scopes: nil},
		{Name: "AgyOnly", Scopes: []string{"agy"}},
		{Name: "GeminiStar", Scopes: []string{"agy/gemini-*"}},
		{Name: "ClaudeOpus", Scopes: []string{"claude/opus"}},
	})
	if err != nil || added != 4 || updated != 0 {
		t.Fatalf("add: added=%d updated=%d err=%v", added, updated, err)
	}

	// Model-specific tier wins first for agy + gemini-4-neon.
	p1, rem1, err := st.DrawPoolName("agy", "gemini-4-neon")
	if err != nil || p1 != "GeminiStar" || rem1 != 2 {
		t.Fatalf("draw 1 (model tier): picked=%q rem=%d err=%v", p1, rem1, err)
	}
	// Mark it active so it's excluded from the next draw.
	if _, err := st.Show("agy", "s1"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentCalled("s1", p1); err != nil {
		t.Fatal(err)
	}

	// Next draw falls back to agent tier ("AgyOnly").
	p2, rem2, err := st.DrawPoolName("agy", "gemini-4-neon")
	if err != nil || p2 != "AgyOnly" || rem2 != 1 {
		t.Fatalf("draw 2 (agent tier): picked=%q rem=%d err=%v", p2, rem2, err)
	}
	if _, err := st.Show("agy", "s2"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentCalled("s2", p2); err != nil {
		t.Fatal(err)
	}

	// Next draw falls back to universal tier ("UniOne"), skipping ClaudeOpus.
	p3, rem3, err := st.DrawPoolName("agy", "gemini-4-neon")
	if err != nil || p3 != "UniOne" || rem3 != 0 {
		t.Fatalf("draw 3 (universal tier): picked=%q rem=%d err=%v", p3, rem3, err)
	}

	// Claude + claude-opus-4-6 matches substring "claude/opus".
	p4, _, err := st.DrawPoolName("claude", "claude-opus-4-6")
	if err != nil || p4 != "ClaudeOpus" {
		t.Fatalf("draw 4 (claude opus): picked=%q err=%v", p4, err)
	}

	// UsedEver is preserved across scope updates.
	added, updated, err = st.AddNamePool([]NamePoolEntry{{Name: "GeminiStar", Scopes: []string{"agy"}}})
	if err != nil || added != 0 || updated != 1 {
		t.Fatalf("update: added=%d updated=%d err=%v", added, updated, err)
	}
	entries, _ := st.NamePool()
	for _, e := range entries {
		if e.Name == "GeminiStar" && (!e.UsedEver || len(e.Scopes) != 1 || e.Scopes[0] != "agy") {
			t.Fatalf("expected UsedEver preserved & scope updated: %+v", e)
		}
	}
}
