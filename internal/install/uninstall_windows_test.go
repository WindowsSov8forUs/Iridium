package install

import (
	"os"
	"path/filepath"
	"testing"
)

// The install directory also holds state, pairings and files the user may
// have placed beside the executable. Ordinary removal must preserve them.
func TestRemoveInstalledImages(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Iridium")
	keep := []string{"join/tokens/host", "state/iridium.exe", "iridium.exe.old.notes", "other.exe"}
	images := []string{
		"iridium.exe", "iridium.exe.old.12345", "iridium.exe.prev",
		"iridium.exe.trial", "iridium.exe.refused", "iridium.exe.next",
		".iridium-update-123.exe", ".iridium-install-123",
	}
	for _, name := range append(images, keep...) {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeImages(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range images {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("left %s: %v", name, err)
		}
	}
	for _, name := range keep {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "fixture" {
			t.Errorf("lost %s: %v", name, err)
		}
	}
}
