package ident

import (
	"errors"
	"testing"
)

const (
	self = "aaaaaaaaaaaaaaaa"
	peer = "bbbbbbbbbbbbbbbb"
)

func known() Known {
	return Known{
		Self:   self,
		Linked: func(n string) bool { return n == peer },
		Bot:    func(app string) bool { return app == "bot1" },
		Login:  func(l string) bool { return l == "kumo" },
	}
}

// What each form is, and the way back from it.
func TestForms(t *testing.T) {
	for id, want := range map[string]string{
		self + "/kumo":     self,
		self + "/agent:s1": self,
		peer + "/kumo":     peer,
		"local":            "",
		"system":           "",
		"*":                "",
		"agent:*":          "",
		"kumo":             "",
		"/kumo":            "",
		self + "/":         "",
		"":                 "",
	} {
		if got := Node(id); got != want {
			t.Errorf("Node(%q) = %q, want %q", id, got, want)
		}
	}
	for id, want := range map[string]Kind{
		self + "/kumo":          Person,
		self + "/agent:s1":      Agent,
		self + "/script:build":  Script,
		self + "/bot1/u1":       Bot,
		peer + "/agent:s2":      Agent,
		"*":                     None,
		"agent:*":               None,
		self + "/*":             None,
		self + "/bot1/*":        None,
		"local":                 None,
		"system":                None,
		"agent:s1":              None,
		"kumo":                  None,
		self + "/agent:s1/oops": None,
	} {
		if got := KindOf(id); got != want {
			t.Errorf("KindOf(%q) = %v, want %v", id, got, want)
		}
	}
	if app, login, ok := AppLogin(self, self+"/bot1/u1"); !ok || app != "bot1" || login != "u1" || known().LoginID(app, login) != self+"/bot1/u1" {
		t.Errorf("a bot's login: %q %q %v", app, login, ok)
	}
	if app, login, ok := AppLogin(self, peer+"/kumo"); !ok || app != peer || login != "kumo" || known().LoginID(app, login) != peer+"/kumo" {
		t.Errorf("another node's person: %q %q %v", app, login, ok)
	}
	if _, _, ok := AppLogin(self, self+"/agent:s1"); ok {
		t.Error("an agent of this node as a login")
	}
	if s, ok := LocalSession(self, self+"/agent:s1"); !ok || s != "s1" {
		t.Errorf("its session: %q %v", s, ok)
	}
	if _, ok := LocalSession(self, peer+"/agent:s2"); ok {
		t.Error("another node's agent as a session here")
	}
	for _, c := range []struct {
		set, id string
		want    bool
	}{
		{"*", self + "/kumo", true},
		{"*", self + "/bot1/u1", true},
		{"*", self + "/agent:s1", false},
		{"agent:*", peer + "/agent:s2", true},
		{self + "/*", self + "/kumo", true},
		{self + "/*", peer + "/kumo", false},
		{self + "/*", self + "/bot1/u1", false},
		{self + "/bot1/*", self + "/bot1/u1", true},
		{self + "/bot1/*", self + "/bot2/u1", false},
	} {
		if got := Matches(c.set, c.id); got != c.want {
			t.Errorf("Matches(%q, %q) = %v", c.set, c.id, got)
		}
	}
}

// One parser for every ID taken as input: whole IDs and wildcards as they are; a short form a
// ShortError (bad_id) that says the whole one where there is one.
func TestParse(t *testing.T) {
	k := known()
	for _, id := range []string{self + "/kumo", self + "/agent:s1", peer + "/kumo", peer + "/agent:s2", self + "/bot1/u1",
		self + "/script:build", "*", "agent:*", self + "/*", self + "/bot1/*", "local", "system"} {
		if got, err := k.Parse(id); err != nil || got != id {
			t.Errorf("Parse(%q) = %q, %v", id, got, err)
		}
	}
	for id, full := range map[string]string{
		"agent:s1":     self + "/agent:s1",
		"script:build": self + "/script:build",
		"kumo":         self + "/kumo",
		"ir_web/kumo":  self + "/kumo",
		"bot1/u1":      self + "/bot1/u1",
	} {
		_, err := k.Parse(id)
		var e *ShortError
		if !errors.Is(err, ErrShort) || !errors.As(err, &e) || e.Full != full {
			t.Errorf("Parse(%q): %v, want the whole form %q", id, err, full)
		}
	}
	// One that has no whole form (of no node here, no ID at all): as it is, for what takes it to
	// find no one by.
	for _, id := range []string{"cccccccccccccccc", "nobody/u1", "dddddddddddddddd/kumo", self + "/", ""} {
		if got, err := k.Parse(id); err != nil || got != id {
			t.Errorf("Parse(%q) = %q, %v: want it as it is", id, got, err)
		}
	}
}
