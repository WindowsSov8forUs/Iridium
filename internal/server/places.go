package server

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Folders and files as a caller writes them (plan "ir"): ir api passes them on as given, the
// server makes them whole. A place is <app>:<path> at that app's computer, host:<path> here;
// without a prefix, the computer the caller's own session runs at (here, if none). There, ~ and
// ~/x are the home; ".", "" and a relative path go from the caller's session's folder, when it
// runs at that computer. No folder at all ("") and no session of the caller's there: that
// computer's scratch folder (scratchAt; kumo, 2026-12-03). Machine "host" (place.HostNames) is
// here, whatever computer the caller's session runs at.

// errWhole: a relative folder with no session of the caller's at that computer to go from.
func errWhole(p string) error {
	return fmt.Errorf("%w: %q: a whole path (or ~/…); no session of yours there to go from", session.ErrBadRequest, p)
}

// base is the caller's own session's computer ("" here) and folder; ok false: none.
func (s *Server) base(c caller) (machine, cwd string, ok bool) {
	if c.session == "" {
		return "", "", false
	}
	st, err := s.m.State(c.session)
	if err != nil {
		return "", "", false
	}
	return st.Machine, st.Cwd, true
}

// where makes req's folder whole: req.Machine the app's ID ("" here), req.Cwd a whole path there.
func (s *Server) where(ctx context.Context, c caller, req *api.NewSession) error {
	dir, machine := req.Cwd, req.Machine
	host := place.IsHost(machine)
	if host {
		machine = ""
	}
	bm, bcwd, hasBase := s.base(c)
	if machine == "" {
		if name, path, ok := place.Split(dir); ok {
			dir = path
			if !place.IsHost(name) {
				machine = name
			}
		} else if hasBase && !host {
			machine = bm // no prefix: the caller's computer
		}
	}
	if machine != "" {
		info, ok := s.gate().Find(machine)
		if !ok {
			return fmt.Errorf("%w: no computer %s (ir api internal/apps lists them)", session.ErrBadRequest, machine)
		}
		machine = info.ID
	}
	// An agent is driven by the Iridium of its own computer alone (kumo, 2026-12-04): none is
	// started at another one from here.
	if machine != "" && (req.Agent != "" || req.Role != "") {
		return fmt.Errorf("%w: agents run on this Iridium's own computer, not at %s: its own Iridium offers them here by a server connection (docs/link.md)", session.ErrBadRequest, machine)
	}
	own := hasBase && bm == machine
	if machine != "" && !own {
		if err := s.usesComputer(c, machine); err != nil {
			return err
		}
	}
	if machine == "" && dir == "" && !own {
		p, err := s.scratchAt(ctx, "")
		req.Machine, req.Cwd = "", p
		return err
	}
	if machine == "" {
		p, err := s.hostPath(c, dir)
		if err != nil {
			return err
		}
		req.Machine, req.Cwd = "", p
		return nil
	}
	m := s.computerOf(machine)
	if m == nil { // never seen: its folder as given, for the checks after to judge
		req.Machine, req.Cwd = machine, dir
		return nil
	}
	switch {
	case (dir == "." || dir == "") && own:
		dir = bcwd
	case dir == "":
		p, err := s.scratchAt(ctx, machine)
		if err != nil {
			return err
		}
		dir = p
	case dir == "." || dir == "~":
		dir = m.Home
	case strings.HasPrefix(dir, "~/") || (m.Sep == `\` && strings.HasPrefix(dir, `~\`)):
		dir = remote.Join(m.Sep, m.Home, dir[2:])
	case remote.IsAbs(m.Sep, dir):
	case own:
		dir = remote.Join(m.Sep, bcwd, dir)
	default:
		return errWhole(dir)
	}
	req.Machine, req.Cwd = machine, dir
	return nil
}

// hostPath is p as a whole path here (host:p too): ~ the home, a relative path from the caller's
// session's folder when that runs here.
func (s *Server) hostPath(c caller, p string) (string, error) {
	if name, path, ok := place.Split(p); ok {
		if !place.IsHost(name) {
			return "", fmt.Errorf("%w: %s is at %s, not here", session.ErrBadRequest, p, name)
		}
		p = path
	}
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, p[1:]), nil
	case filepath.IsAbs(p):
		return filepath.Clean(p), nil
	}
	if bm, cwd, ok := s.base(c); ok && bm == "" {
		return filepath.Join(cwd, p), nil
	}
	return "", errWhole(p)
}

// scratchAt is the scratch folder of computer machine ("" here): Iridium in its home (~/Iridium,
// %USERPROFILE%\Iridium), where an agent started with no folder chosen works (kumo, 2026-12-03);
// made if it is not there (here mkdir, there its executor's fs.mkdir). Its group is 临时 in the
// list (discover: Workspace.Scratch). Nothing in it is ever cleaned away.
func (s *Server) scratchAt(ctx context.Context, machine string) (string, error) {
	if machine == "" {
		home, err := s.hostHome()
		if err != nil {
			return "", err
		}
		p := filepath.Join(home, api.ScratchDir)
		if err := os.MkdirAll(p, 0o755); err != nil {
			return "", fmt.Errorf("the scratch folder %s: %w", p, err)
		}
		return p, nil
	}
	m := s.computerOf(machine)
	if m == nil || m.Home == "" {
		return "", fmt.Errorf("%w: cwd: a folder at %s", session.ErrBadRequest, machine)
	}
	p := remote.Join(cmp.Or(m.Sep, "/"), m.Home, api.ScratchDir)
	var mc *remote.Machine
	if s.Remote != nil {
		mc = s.Remote.Find(machine)
	}
	if mc == nil {
		return p, nil // not connected: starting it there says so
	}
	if _, ok := mc.Hello(); !ok {
		return p, nil
	}
	if err := mc.Mkdir(ctx, p); err != nil && !wire.IsCode(err, wire.CodeExists) {
		return "", fmt.Errorf("the scratch folder %s at %s: %w", p, machine, err)
	}
	return p, nil
}

// hostHome is the home folder here: Home if set (tests), else the user's.
func (s *Server) hostHome() (string, error) {
	if s.Home != "" {
		return s.Home, nil
	}
	return os.UserHomeDir()
}
