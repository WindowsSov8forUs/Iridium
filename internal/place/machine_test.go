package place_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/kumoSleeping/iridium/internal/remote"
)

func TestMachinePaths(t *testing.T) {
	b, err := os.ReadFile("testdata/places.json")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Machine []struct {
			Sep, Home, In, Page, Native string
		} `json:"machine"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Machine) == 0 {
		t.Fatal("no machine cases in places.json")
	}
	for _, x := range c.Machine {
		if got := remote.Native(x.Sep, x.Home, x.In); got != x.Native {
			t.Errorf("remote.Native(%q, %q, %q) = %q, want %q", x.Sep, x.Home, x.In, got, x.Native)
		}
	}
}
