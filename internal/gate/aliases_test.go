package gate

import (
	"path/filepath"
	"slices"
	"testing"
)

// An app renamed keeps its old name as an alias (docs/node.md "名字"): it still finds the app,
// answers say the new name, till another app takes the old name. A pairing is a new app always;
// this node's own name is taken.
func TestAliases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.json")
	st, err := OpenJSONStore(path)
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(Config{Self: testSelf, Store: st, NodeName: func() string { return "kumo-2" }})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	mac, _, err := g.CreateApp("mac", "computer")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.CreateApp("MAC", "computer"); err != ErrNameTaken {
		t.Fatalf("a second pairing by a name taken: %v", err)
	}
	if _, _, err := g.CreateApp("Kumo-2", TypeIridium); err != ErrNameTaken {
		t.Fatalf("this node's name taken by a node: %v", err)
	}
	for _, n := range []string{"studio", "work"} {
		if _, err := g.UpdateProfile(mac.ID, Profile{Name: &n}); err != nil {
			t.Fatal(err)
		}
	}
	for _, ref := range []string{"mac", "Studio", "work", mac.ID} {
		info, ok := g.FindApp(ref)
		if !ok || info.ID != mac.ID || info.Name != "work" {
			t.Fatalf("FindApp(%q) = %+v %v", ref, info, ok)
		}
	}
	if info, _ := g.Endpoint(mac.ID); !slices.Equal(info.Aliases, []string{"mac", "studio"}) {
		t.Fatalf("aliases %v", info.Aliases)
	}
	// Another app takes an old name: it is that one's now, and no longer an alias.
	other, _, err := g.CreateApp("mac", "computer")
	if err != nil {
		t.Fatalf("an old name is free to take: %v", err)
	}
	if info, _ := g.FindApp("mac"); info.ID != other.ID {
		t.Fatalf("mac finds %+v", info)
	}
	n := "studio"
	if _, err := g.UpdateProfile(other.ID, Profile{Name: &n}); err != nil {
		t.Fatal(err)
	}
	if info, _ := g.FindApp("studio"); info.ID != other.ID {
		t.Fatalf("studio finds %+v", info)
	}
	if info, _ := g.FindApp("mac"); info.ID != other.ID {
		t.Fatalf("mac, other's old name, finds %+v", info)
	}
	if info, _ := g.Endpoint(mac.ID); len(info.Aliases) != 0 {
		t.Fatalf("aliases left %v", info.Aliases)
	}
	// Back to its old name: no alias of the name it has.
	n = "mac"
	if _, err := g.UpdateProfile(other.ID, Profile{Name: &n}); err != nil {
		t.Fatal(err)
	}
	if info, _ := g.Endpoint(other.ID); !slices.Equal(info.Aliases, []string{"studio"}) {
		t.Fatalf("aliases %v", info.Aliases)
	}
	// Kept.
	g.Close()
	st2, err := OpenJSONStore(path)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := New(Config{Self: testSelf, Store: st2})
	if err != nil {
		t.Fatal(err)
	}
	defer g2.Close()
	if info, ok := g2.FindApp("studio"); !ok || info.ID != other.ID {
		t.Fatalf("after a restart studio finds %+v", info)
	}
}

// Names are unique among their type's (kumo #4310): this node's name is a node's, not a
// computer's; a computer and a node may share one, two of a type may not; each is found among
// its type's.
func TestNamesPerType(t *testing.T) {
	st, err := OpenJSONStore(filepath.Join(t.TempDir(), "gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(Config{Self: testSelf, Store: st, NodeName: func() string { return "kumo-2" }})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	mac, _, err := g.CreateApp("mac", "computer")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.CreateApp("Kumo-2", "computer"); err != nil {
		t.Fatalf("a computer by this node's name: %v", err)
	}
	if _, _, err := g.CreateApp("mac", TypeIridium); err != nil {
		t.Fatalf("a node by a computer's name: %v", err)
	}
	if _, _, err := g.CreateApp("mac", TypeIridium); err != ErrNameTaken {
		t.Fatalf("a second node by a node's name: %v", err)
	}
	if _, err := g.CheckName("mac", "computer"); err != ErrNameTaken {
		t.Fatalf("CheckName of a computer's name for a computer: %v", err)
	}
	if info, ok := g.FindAppWhere("mac", func(i EndpointInfo) bool { return i.Type == TypeIridium }); !ok || info.Type != TypeIridium {
		t.Fatalf("the node mac: %+v %v", info, ok)
	}
	if info, ok := g.FindAppWhere("mac", func(i EndpointInfo) bool { return i.Type == "computer" }); !ok || info.ID != mac.ID {
		t.Fatalf("the computer mac: %+v %v", info, ok)
	}
	if _, err := g.CheckName("mac", ""); err != nil {
		t.Fatalf("an app by a computer's and a node's name: %v", err)
	}
	// By the name alone: neither at random.
	if info, ok := g.Find("mac"); ok {
		t.Fatalf("Find(mac) picked %+v", info)
	}
	if info, ok := g.FindApp("mac"); ok {
		t.Fatalf("FindApp(mac) picked %+v", info)
	}
}
