package executor

import "testing"

func TestRuneEnd(t *testing.T) {
	b := []byte("a图")
	for i, want := range []int{0, 1, 1, 1, 4} {
		if got := runeEnd(b[:i]); got != want {
			t.Errorf("%q: %d, want %d", b[:i], got, want)
		}
	}
}
