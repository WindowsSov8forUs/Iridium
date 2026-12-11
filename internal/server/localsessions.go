package server

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// localSessions is this Iridium's own sessions as Sessions: the manager's, and the files their
// records name (the file service's).
type localSessions struct {
	*session.Manager
	s *Server
}

// fileOf is file ref of session id's record here: what it is, its path.
func (l localSessions) fileOf(id, ref string) (api.FileRef, string, error) {
	fs := l.s.files
	p, err := fs.Lookup(id, ref)
	if err != nil {
		return api.FileRef{}, "", err
	}
	var info api.FileRef
	if files.IsLink(ref) {
		info, err = fs.LinkInfo(ref)
	} else {
		info, err = fs.Info(p)
	}
	if err != nil {
		return api.FileRef{}, "", err
	}
	info.Ref = ref
	return info, p, nil
}

// FileRead: what the file is, and a piece of it (sessions.MaxFolderRead at most).
func (l localSessions) FileRead(ctx context.Context, id, ref string, offset, length int64) (api.FileRef, []byte, error) {
	if offset < 0 || length < 0 {
		return api.FileRef{}, nil, fmt.Errorf("%w: offset, length: not below 0", session.ErrBadRequest)
	}
	info, p, err := l.fileOf(id, ref)
	if err != nil || length == 0 {
		return info, nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return api.FileRef{}, nil, err
	}
	defer f.Close()
	b := make([]byte, min(length, sessions.MaxFolderRead))
	n, err := f.ReadAt(b, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return api.FileRef{}, nil, err
	}
	return info, b[:n], nil
}

// UploadPart: a piece of an upload into session id's uploads, its page's upload's (CreateUpload,
// Put, Complete); one of another session's is none. One that fails at its end is dropped.
func (l localSessions) UploadPart(ctx context.Context, id, upload, name string, size, offset int64, data []byte, sum string) (api.Upload, error) {
	if len(data) > sessions.MaxFolderRead {
		return api.Upload{}, fmt.Errorf("%w: a piece of %d bytes, at most %d", session.ErrBadRequest, len(data), sessions.MaxFolderRead)
	}
	if _, ok := l.Where(id); !ok {
		return api.Upload{}, session.ErrNotFound
	}
	fs := l.s.files
	var u api.Upload
	var err error
	if upload == "" {
		u, err = fs.CreateUpload(id, api.NewUpload{Name: name, Size: size})
	} else if u, err = fs.UploadState(upload); err == nil && u.Session != id {
		err = files.ErrNoUpload
	}
	if err != nil {
		return api.Upload{}, err
	}
	if u, err = fs.Put(u.ID, offset, bytes.NewReader(data), int64(len(data))); err != nil {
		if upload == "" {
			_ = fs.Cancel(u.ID)
		}
		return api.Upload{}, err
	}
	if sum == "" {
		return u, nil
	}
	if u, err = fs.Complete(u.ID, sum); err == nil && u.File == nil {
		err = fmt.Errorf("upload %s: no file", u.ID)
	}
	if err != nil {
		_ = fs.Cancel(u.ID)
		return api.Upload{}, err
	}
	return u, nil
}

var _ sessions.Sessions = localSessions{}

// SendAs gives a session here text for call. A call of another Iridium (call.Ir: a link here
// whose Iridium runs no session of its own here but drives this one) is kept as this Iridium's
// call too (route.Call with its Ir): the turn that takes it is that Iridium's, and its agent's
// ir goes there. Its words are written there, by that Iridium (no channel here is call.Channel).
//
// The turn it begins or joins is that Iridium's person's (linkCallOrigin; origin.go): never this
// one's host's, nor its opener's (kumo, 2026-12-08: an approval goes to whoever woke the turn).
func (l localSessions) SendAs(ctx context.Context, id, want, text string, call session.Call, steer bool, images ...agent.Image) (string, bool, error) {
	if call.Ir == "" {
		return l.Manager.SendAs(ctx, id, want, text, call, steer, images...)
	}
	s := l.s
	o := s.linkCallOrigin(call)
	if want != "" {
		s.noteInput(id, want, o)
	}
	input, queued, err := l.sendLinked(ctx, id, want, text, call, steer, images...)
	switch {
	case err != nil && want != "":
		s.unnoteInput(want)
	case err == nil && want == "":
		s.noteInput(id, input, o)
	}
	return input, queued, err
}

// linkCallOrigin is whose words call, another Iridium's (call.Ir; its From as linkPeer.From made
// it), are here: that Iridium's person, the login of its app here they came by
// ("<app>/<login>", as their use is counted: Owner).
func (s *Server) linkCallOrigin(call session.Call) gate.Identity {
	app, _, login := session.FromParts(call.From)
	name := []rune(strings.TrimSpace(call.Name))
	return s.identity(app, login, cmp.Or(string(name[:min(len(name), 64)]), login))
}

// sendLinked is SendAs of call, another Iridium's.
func (l localSessions) sendLinked(ctx context.Context, id, want, text string, call session.Call, steer bool, images ...agent.Image) (string, bool, error) {
	if want == "" {
		return l.Manager.SendAs(ctx, id, want, text, call, steer, images...)
	}
	s := l.s
	// As a channel's call here (deliverAs): its turn's end is not looked at between.
	defer s.relay.Lock(id)()
	c, err := s.route.Add(route.Call{Session: id, Input: want, Ir: call.Ir, Channel: call.Channel, Seq: call.Seq, Computers: call.Computers})
	if err != nil {
		s.logf("server: %s: keeping the call of %s from %s: %v", id, call.Channel, call.Ir, err)
	}
	// A channel's words or Iridium's from there: this Iridium's of the session with them. Into a
	// turn of that Iridium's calls alone; one of another's (this one's own) it waits for.
	steer = steer && s.relay.Joins(id, call.Ir)
	o := s.linkCallOrigin(call)
	text, keep := s.relay.Linked(id, call, text, &o, steer)
	input, queued, err := l.Manager.SendAs(ctx, id, want, text, call, steer, images...)
	if err != nil && c.ID != 0 {
		s.route.Drop(c)
	}
	if err == nil {
		keep()
	}
	return input, queued, err
}

// Quota is the account session id's agent runs under here: the one of its kind given, the
// account it is logged in to now (Manager.Quota).
func (l localSessions) Quota(ctx context.Context, id string, refresh bool) (*api.AgentQuota, error) {
	st, err := l.State(id)
	if err != nil {
		return nil, err
	}
	if refresh {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := l.RefreshQuota(ctx, st.Agent); err != nil && ctx.Err() == nil {
			l.s.logf("server: quota of %s: %v", st.Agent, err)
		}
		cancel()
	}
	var out *api.AgentQuota
	for _, q := range l.Manager.Quota().Agents {
		if q.Agent == st.Agent && (out == nil || q.At > out.At) {
			out = &q
		}
	}
	return out, nil
}

// Usage is the tokens used here where session id's agent runs: for one run for another Iridium
// (session.DrivenKey), or one that put itself in a channel of the one asking (ask.Ir, joinedKey),
// the turns that Iridium called of the sessions run here for it or put in its channels, of none
// else (it asks by a session of its own); else those at the computer it runs at.
func (l localSessions) Usage(ctx context.Context, id string, ask sessions.UsageAsk) (api.Usage, error) {
	at, ok := l.Where(id)
	if !ok {
		return api.Usage{}, session.ErrNotFound
	}
	if ask.Days < 1 || ask.Days > maxUsageDays || !slices.Contains([]string{"", "hour", "weekhour"}, ask.By) {
		return api.Usage{}, fmt.Errorf("%w: days is 1 to %d, by hour or weekhour", session.ErrBadRequest, maxUsageDays)
	}
	s := l.s
	var of store.UsageOf
	whose, only := s.drivenFor(id), []string(nil)
	// Asked by an Iridium it put itself in a channel of (Joined): the turns that one called alone.
	if w := s.callerApp(ask.Ir); whose == "" && w != "" && s.st.Kept(joinedKey(w, id)) != "" {
		whose, only = w, []string{w}
	}
	if whose == "" {
		of.Keep = func(m string) bool { return m == at.Computer }
		return s.usageOf(ask.Days, ask.By, of)
	}
	runFor := map[string]bool{}
	of.Sessions = func(x string) bool {
		v, seen := runFor[x]
		if !seen {
			v = s.drivenFor(x) == whose || s.st.Kept(joinedKey(whose, x)) != ""
			runFor[x] = v
		}
		return v
	}
	return s.usageOf(ask.Days, ask.By, of, only...)
}

// Rules, ClearRules: the manager's (its own take no context).
func (l localSessions) Rules(_ context.Context, id string) ([]api.AllowRule, error) {
	return l.Manager.Rules(id)
}
func (l localSessions) ClearRules(_ context.Context, id string) error {
	return l.Manager.ClearRules(id)
}

// ShellRead, ShellStop: of run, as the manager has it (its id random, as GET internal/shell/{run}
// takes it).
func (l localSessions) ShellRead(_ context.Context, _, run string, from int64) (api.ShellOutput, error) {
	return l.Manager.ShellRead(run, from)
}
func (l localSessions) ShellStop(ctx context.Context, _, run string) error {
	return l.Manager.ShellStop(ctx, run)
}

// PatchAgent names and colours session id's agent here: its name (channel.Service.SetName, which
// settles its channels) and its colour (its session's tag, as its row's menu sets it); its
// state, which says both, told again (another Iridium that has it run here reads them there).
func (l localSessions) PatchAgent(ctx context.Context, id string, p sessions.AgentPatch) error {
	s := l.s
	if p.Color != nil && *p.Color != "" && !slices.Contains(api.Colors, *p.Color) {
		return errColor
	}
	if p.Persona != nil || p.Avatar != nil {
		st, err := l.Manager.State(id)
		if err != nil {
			return err
		}
		key := store.ChannelProfileKey(id)
		prof := s.st.Profile(key)
		if p.Persona != nil {
			v, err := persona(*p.Persona)
			if err != nil {
				return err
			}
			prof.Persona = v
		}
		if p.Avatar != nil {
			extra := ""
			if p.Avatar.Model {
				extra = modelAvatarKey(st)
			}
			if err := s.putFace(key, &prof, *p.Avatar, extra); err != nil {
				return err
			}
		}
		if err := s.st.SetProfile(key, prof); err != nil {
			return err
		}
		s.cardsChanged(p.Avatar != nil)
	}
	if p.Color != nil && api.Color(s.st.Overlay(id).Color) != *p.Color {
		if err := s.patch(ctx, id, api.SessionPatch{Color: p.Color}); err != nil {
			return err
		}
	}
	if p.Name != nil && *p.Name != s.ch.Name(id) {
		if err := s.ch.SetName(id, *p.Name); err != nil {
			return err
		}
	}
	s.m.Refresh([]string{id})
	return nil
}

// Card is session id's agent's card here: its persona, its own face (a glyph, or its image's
// version).
func (l localSessions) Card(_ context.Context, id string) (sessions.AgentCard, error) {
	s := l.s
	if _, err := l.Manager.State(id); err != nil {
		return sessions.AgentCard{}, err
	}
	key := store.ChannelProfileKey(id)
	p := s.st.Profile(key)
	_, v, _ := faceIn(s.knownFaces(), key, "")
	return sessions.AgentCard{Persona: p.Persona, Glyph: p.Avatar, Face: v}, nil
}

// Memories is what session id's agent remembers here, the latest first.
func (l localSessions) Memories(_ context.Context, id string) ([]api.Memory, error) {
	if _, err := l.Manager.State(id); err != nil {
		return nil, err
	}
	return l.s.memoriesOf(id, 0), nil
}

// Face is the face session id's agent is drawn with here (avatarOf).
func (l localSessions) Face(_ context.Context, id string) ([]byte, string, error) {
	st, err := l.Manager.State(id)
	if err != nil {
		return nil, "", err
	}
	img, v, ok := l.s.avatarOf(id, st)
	if !ok {
		return nil, "", fmt.Errorf("%w: %s has no face", session.ErrNotFound, id)
	}
	return img, v, nil
}

// ForgetMemory forgets memory of what session id's agent remembers here.
func (l localSessions) ForgetMemory(_ context.Context, id string, memory int64) error {
	s := l.s
	ok, err := s.st.DeleteMemory(store.ChannelProfileKey(id), memory)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: no memory %d of %s", session.ErrNotFound, memory, id)
	}
	s.hub.Set("memory", s.memorySeq.Add(1))
	return nil
}

// Archive: the manager's (ArchiveTree: those hung under it with it).
func (l localSessions) Archive(ctx context.Context, id string, on bool) error {
	return l.Manager.ArchiveTree(ctx, id, on)
}
