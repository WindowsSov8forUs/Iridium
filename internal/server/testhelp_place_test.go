package server

import (
	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/place"
)

// atHost is path p at this test's Iridium's host, written whole (/@ir/host@<node>/p): every live of a
// test goes by this machine's name (join.MachineName) unless it is given one.
func atHost(p string) string { return place.Join(place.At("", join.MachineName()), p) }

// atComputer is path p at computer name of this test's Iridium, written whole.
func atComputer(name, p string) string { return place.Join(place.At(name, join.MachineName()), p) }

// atRef is computer name's place of this test's Iridium, written whole ("": its host).
func atRef(name string) string { return place.At(name, join.MachineName()) }
