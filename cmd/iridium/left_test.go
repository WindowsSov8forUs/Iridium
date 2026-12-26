package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/server"
)

// What a daemon left is taken once, and only by the binary it was left for, of the same fields and
// database version; anything else is started without.
func TestTakeLeft(t *testing.T) {
	state := t.TempDir()
	p := filepath.Join(state, leftFile)
	self, err := binaryMark()
	if err != nil {
		t.Fatal(err)
	}
	good := left{For: self, Fields: fieldsMark(), Schema: 7, Server: server.Left{Unread: map[string]api.ChannelUnreads{"ann": {"c": {Read: 1, End: 2, N: 1}}}}}
	put := func(l left) []byte {
		t.Helper()
		b, err := json.Marshal(l)
		if err == nil {
			err = os.WriteFile(p, b, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	taken := func() bool {
		t.Helper()
		l := takeLeft(state, 7)
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("still there: %v", err)
		}
		return l.Server.Unread["ann"]["c"].N == 1
	}
	if taken() {
		t.Fatal("none left, one taken")
	}
	whole := put(good)
	if !taken() {
		t.Fatal("not taken")
	}
	if taken() {
		t.Fatal("taken twice")
	}
	for what, change := range map[string]func(*left){
		"another binary":           func(l *left) { l.For = "1-2" },
		"other fields":             func(l *left) { l.Fields = "x" },
		"another database version": func(l *left) { l.Schema = 6 },
	} {
		l := good
		change(&l)
		put(l)
		if taken() {
			t.Errorf("taken, left for %s", what)
		}
	}
	if err := os.WriteFile(p, bytes.TrimSuffix(whole, []byte("}")), 0o600); err != nil {
		t.Fatal(err)
	}
	if taken() {
		t.Error("taken, cut short")
	}
}
