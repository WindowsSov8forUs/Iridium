package version

import (
	"strings"
	"testing"
)

func TestBetaTags(t *testing.T) {
	for _, h := range []string{"1a2b3c4", strings.Repeat("e", 40)} {
		if tag := "b." + h; !IsTagged(tag) || IsRelease(tag) || Short(tag) != tag || TagCommit(tag) != h {
			t.Errorf("beta tag %q", tag)
		}
	}
	for _, tag := range []string{"b.abcdef", "b.123ABCD", "b." + strings.Repeat("f", 41), "b.abcdefg", "b.123abcd.extra", "v1.2.3"} {
		if IsBeta(tag) {
			t.Errorf("%q recognized as a beta", tag)
		}
	}
	if !IsBeta("v1.2.3-beta+g123abcd") || !SameCommit(TagCommit("v1.2.3-dev.1+g123abcd.dirty"), "123abcd0") {
		t.Fatal("legacy build metadata")
	}
}
