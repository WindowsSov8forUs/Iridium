package server

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Folders and files as a caller writes them (plan "ir"): ir api passes them on as given, the
// server makes them whole. A place is <computer>@<node>:<path>, host@<node>:<path> a node's host
// (placeRef; kumo #4457, #4483). There, ~ and ~/x are the home; ".", "" and a relative path go
// from the caller's session's folder when it runs at that computer, else from the home. No
// folder at all ("") and no session of the caller's there: that computer's scratch folder
// (scratchAt; kumo, 2026-12-03).

// errWhole: a relative folder with no session of the caller's at that computer to go from.
func errWhole(p string) error {
	return fmt.Errorf("%w: %q: a whole path (or ~/…); no session of yours there to go from", session.ErrBadRequest, p)
}

// base is the caller's own session's computer ("" here) and folder; ok false: none.
func (s *Server) base(c caller) (machine, cwd string, ok bool) {
	if c.session == "" {
		return "", "", false
	}
	st, err := s.ss.State(c.session)
	if err != nil {
		return "", "", false
	}
	return st.Computer, st.Cwd, true
}

// where makes req's folder whole: req.Computer the app's ID ("" here), req.Cwd a whole path
// there; req.Node this one's ("" only: another's agent joins a channel, addAgent).
func (s *Server) where(ctx context.Context, c caller, req *api.NewSession) error {
	if req.Node != "" {
		node, err := s.nodeRef(req.Node)
		if err != nil {
			return err
		}
		if node != "" {
			return fmt.Errorf("%w: %s's agents join a channel here (POST internal/channels/{id}/members {node, agent}); a session is started here, or there", session.ErrBadRequest, s.nodeName(node))
		}
		req.Node = ""
	}
	dir, machine := req.Cwd, ""
	bm, bcwd, hasBase := s.base(c)
	if req.Computer != "" {
		// Its computer apart (an ID, or a place's whole prefix), dir a path there.
		at, err := s.placeID(c, req.Computer)
		if err != nil {
			return err
		}
		if at.Kind != placeHere && at.Kind != placeComputer {
			return fmt.Errorf("%w: computer %s: a computer of this Iridium's (<computer>@%s)", session.ErrBadRequest, req.Computer, s.ownName())
		}
		machine = at.ID
	} else if name, path, ok := place.Split(dir); ok {
		at, err := s.placeRef(c, name)
		switch {
		case err != nil:
			return err
		case at.Kind == placeNode:
			// A folder at another node: its agents run there, joining a channel here.
			return fmt.Errorf("%w: %s is another Iridium: its agents join a channel here in a folder there (POST internal/channels/{id}/members {node, agent, cwd})", session.ErrBadRequest, s.nodeName(at.ID))
		case at.Kind == placeCaller:
			return fmt.Errorf("%w: %s is at the Iridium this turn was called from: a session is started there", session.ErrBadRequest, name)
		}
		dir, machine = path, at.ID
	} else if dir != "" {
		return s.bareWhole(c, dir)
	} else if hasBase {
		machine = bm // no folder: the scratch folder of the caller's computer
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
		req.Computer, req.Cwd = "", p
		return err
	}
	if machine == "" {
		p, err := s.hostPath(c, cmp.Or(dir, "."))
		if err != nil {
			return err
		}
		req.Computer, req.Cwd = "", p
		return nil
	}
	m := s.computerOf(machine)
	if m == nil { // never seen: its folder as given, for the checks after to judge
		req.Computer, req.Cwd = machine, dir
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
	case dir == ".":
		dir = m.Home
	case m.Sep == `\` && strings.HasPrefix(dir, `~\`):
		dir = remote.Join(m.Sep, m.Home, dir[2:])
	default:
		dir = remote.Native(m.Sep, m.Home, dir)
		if !remote.IsAbs(m.Sep, dir) {
			if own {
				dir = remote.Join(m.Sep, bcwd, dir)
			} else {
				dir = remote.Join(m.Sep, m.Home, dir)
			}
		}
	}
	req.Computer, req.Cwd = machine, dir
	return nil
}

// hostPath is p as a whole path here (host:p too): ~ the home, a relative path from the caller's
// session's folder when that runs here.
func (s *Server) hostPath(c caller, p string) (string, error) {
	return s.pathAt(c, folder.Host(s.files), p)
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
