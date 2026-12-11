package version

import (
	"strings"
	"testing"
)

// A beta is b.<commit> (#161); the prereleases published before it (v0.2.126-beta+g1a2b3c4) are
// not betas to this binary: an Iridium with Beta 更新 on never goes back to one.
func TestBetaTags(t *testing.T) {
	for _, h := range []string{"1a2b3c4", strings.Repeat("e", 40)} {
		if tag := "b." + h; !IsTagged(tag) || IsRelease(tag) || Short(tag) != tag || TagCommit(tag) != h {
			t.Errorf("beta tag %q", tag)
		}
	}
	for _, tag := range []string{"b.abcdef", "b.123ABCD", "b." + strings.Repeat("f", 41), "b.abcdefg", "b.123abcd.extra", "v1.2.3", "v0.2.126-beta+g1a2b3c4"} {
		if IsBeta(tag) {
			t.Errorf("%q recognized as a beta", tag)
		}
	}
	if !SameCommit(TagCommit("v1.2.3-dev.1+g123abcd.dirty"), "123abcd0") {
		t.Fatal("a build from source's commit")
	}
}
