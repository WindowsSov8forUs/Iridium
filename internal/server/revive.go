package server

// revive (internal/revive): the agents this Iridium ran at another computer, carried on by that
// computer's own Iridium over its link. Delete with that package.

import (
	"encoding/json"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/session"
)

// reviveAt (B): app's Iridium, connected to drive its agents here, is at computer machine
// (machineid.Hash): the sessions that ran at that computer's executor, of a kind it shares (a
// login named as the kind), become ones it runs; their next start asks it to carry each on.
func (s *Server) reviveAt(app, machine string) {
	if err := s.revive(app, machine); err != nil {
		s.logf("server: revive: %v", err)
		return
	}
	if err := s.st.Keep(reviveDone(app), time.Now().UTC().Format(time.RFC3339)); err != nil {
		s.logf("server: revive: %v", err)
	}
}

// reviveDone is the mark that app's Iridium was looked for the sessions it may carry on: done
// once, never again.
func reviveDone(app string) string { return upgradePrefix + "0.2.107-revive:" + app }

func (s *Server) revive(app, machine string) error {
	ran := s.m.RanElsewhere()
	if len(ran) == 0 { // all carried on, or none ever: nothing read, nothing asked
		return nil
	}
	rows, err := s.st.Machines()
	if err != nil {
		return err
	}
	there := map[string]bool{}
	for _, r := range rows {
		var k keptComputer
		if json.Unmarshal(r.Info, &k) == nil && k.MachineID == machine {
			there[r.Terminal] = true
		}
	}
	if len(there) == 0 {
		return nil
	}
	shared := map[string]bool{}
	for _, l := range s.sharesOf(app) {
		shared[l] = true
	}
	var done []string
	for _, r := range ran {
		if !there[r.Machine] || !shared[string(r.Agent)] {
			continue
		}
		if err := s.keepFar(r.ID, farRow{App: app, Login: string(r.Agent), Kind: r.Agent, Pending: true}); err != nil {
			s.logf("server: revive %s: %v", r.ID, err)
			continue
		}
		if err := s.m.Release(r.ID); err != nil {
			s.logf("server: revive %s: %v", r.ID, err)
		}
		s.logf("server: revive: %s is run by app %s's Iridium now", r.ID, app)
		done = append(done, r.ID)
	}
	if len(done) > 0 {
		s.m.Refresh(done)
		if rm := s.far.Remote(app); rm.Online() {
			s.openPending(rm)
		}
	}
	return nil
}

// reviveDrive (A): B's session id asks to be this computer's session open.Resume, which ran
// here for B (link.Serve has checked that, revive.RanFor), of the kind offer o is: that session,
// driven for B from now on, unless something else drives it.
func (s *Server) reviveDrive(app, id string, o serverlink.Offer, resume string) (string, bool) {
	here := resume
	if here == "" {
		return "", false
	}
	st, err := s.ss.State(here)
	if err != nil || (o.Agent != "" && st.Agent != api.Agent(o.Agent)) {
		return "", false
	}
	hs := []string(nil)
	if s.own != nil {
		hs = s.own.SeatPeers(here)
	} else {
		hs, _ = s.holdersOf(here)
	}
	if len(hs) > 0 && (len(hs) != 1 || hs[0] != app || here != id) {
		return "", false
	}
	if err := s.st.Keep(drivesKey(app, id), here); err != nil {
		return "", false
	}
	if err := s.st.Keep(heldKey(here, app), session.HeldPeer); err != nil {
		return "", false
	}
	if s.own != nil {
		if err := s.own.RecordPeerHold(here, app, true); err != nil {
			s.logf("ownership: record peer hold %s for %s: %v", here, app, err)
		}
	}
	s.m.Refresh([]string{here})
	s.logf("server: revive: session %s here carried on for %s of app %s", here, id, app)
	return here, true
}
