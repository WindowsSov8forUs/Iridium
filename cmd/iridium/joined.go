package main

import (
	"errors"
	"net/url"
	"slices"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/desktop"
	"github.com/kumoSleeping/iridium/internal/server"
)

// joins is the server's Joins over the settings the runtime follows (internal/desktop): this
// computer as a computer of other Iridiums. The daemon only writes the settings; the runtime
// (ir start) does the joining.
type joins struct{}

func joinedOf(s desktop.JoinState) api.Joined {
	out := api.Joined{URL: s.URL, Host: s.URL, Connected: s.Up, Status: s.Status}
	if u, err := url.Parse(s.URL); err == nil && u.Host != "" {
		out.Host = u.Host
	}
	if s.Up {
		out.Status = ""
	}
	return out
}

var errNoRuntime = errors.New("nothing follows this computer's settings here: ir start")

func (joins) List() ([]api.Joined, error) {
	states, running := desktop.JoinStates()
	if !running {
		return nil, errNoRuntime
	}
	out := make([]api.Joined, 0, len(states))
	for _, s := range states {
		out = append(out, joinedOf(s))
	}
	return out, nil
}

func (j joins) Join(address string) (api.Joined, error) {
	a, err := desktop.Normalize(address)
	if err != nil {
		return api.Joined{}, err
	}
	if _, running := desktop.RuntimeRecord(); !running {
		return api.Joined{}, errNoRuntime
	}
	// Joined already: asked for again, its terms untouched (one stopped, declined there or its
	// name refused, tries again).
	if !slices.Contains(desktop.Joined(), a) {
		if err := desktop.Join(desktop.Terms{Addrs: []string{a}, Card: true}); err != nil {
			return api.Joined{}, err
		}
	} else if !desktop.Paired(a) {
		if err := desktop.Rejoin(a); err != nil {
			return api.Joined{}, err
		}
	}
	states, _ := desktop.JoinStates()
	for _, s := range states {
		if s.URL == a {
			return joinedOf(s), nil
		}
	}
	return api.Joined{URL: a}, nil
}

func (joins) Leave(address string) error {
	a, err := desktop.Normalize(address)
	if err != nil {
		return err
	}
	if !slices.Contains(desktop.Joined(), a) {
		return server.ErrNotJoined
	}
	return desktop.Leave(a)
}
