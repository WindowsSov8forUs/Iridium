package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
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

// Messages applies the requested view before the page crosses the link.
// Collapsed work needs no file annotations or output bodies.
func (l localSessions) Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error) {
	if view.Brief {
		page, err := l.Raw(id, before, after)
		if err != nil {
			return api.MessagePage{}, err
		}
		page = l.expandCode(id, page, false)
		return satori.BriefPage(page, l.s.MaskText), nil
	}
	page, err := l.Manager.Messages(id, before, after)
	if err != nil {
		return page, err
	}
	page = l.expandCode(id, page, true)
	if view.At != "" {
		b, ok := page.BlockAt(view.At)
		page.Blocks = nil
		if ok {
			page.Blocks = []api.Block{b}
		}
	}
	return page, nil
}

// expandCode hydrates clipped ir_code inputs (and full results when needed)
// before projecting them into standard native tool blocks.
func (l localSessions) expandCode(id string, page api.MessagePage, fullResult bool) api.MessagePage {
	codeIDs := map[string]bool{}
	for i := range page.Blocks {
		b := &page.Blocks[i]
		if b.Kind != api.BlockKindTool || !satori.IsCodeTool(b.Name) {
			continue
		}
		if b.ID != "" {
			codeIDs[b.ID] = true
		}
		if b.Length > 0 {
			if full, err := l.Full(id, b.At); err == nil && full != "" {
				b.Input = full
				b.Length = 0
			}
		}
		if fullResult && b.Result != nil && b.Result.Length > 0 {
			if full, err := l.Full(id, b.Result.At); err == nil && full != "" {
				b.Result.Text = full
				b.Result.Length = 0
			}
		}
	}
	if fullResult && len(codeIDs) > 0 {
		for i := range page.Blocks {
			b := &page.Blocks[i]
			if b.Kind == api.BlockKindResult && b.ID != "" && codeIDs[b.ID] && b.Length > 0 {
				if full, err := l.Full(id, b.At); err == nil && full != "" {
					b.Text = full
					b.Length = 0
				}
			}
		}
	}
	return satori.ExpandCodeBlocks(id, page)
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
	// Quota limits only gate starting a new turn; mid-turn steer messages and commands the
	// session's own driver executes locally without calling the model pass through.
	if !(steer && l.Manager.IsRunning(id)) && !l.Manager.IsLocalCommand(id, text) {
		payerWho := call.Who
		payerVia := call.Ir
		if payerWho == "" {
			if call.Ir != "" {
				payerWho = l.s.linkCallOrigin(call).ID()
			} else if from, _, login := session.FromParts(call.From); from != "" && from != api.SourceIridium && from != "Iridium" {
				payerWho = api.Sender(from, login)
			} else {
				payerWho = l.Manager.WorkFor(id, "")
			}
		}
		if ql := l.s.checkSessionQuotaLimit(ctx, id, "", payerWho, payerVia, call.Continuation); ql != nil {
			return "", false, ql
		}
	}
	if call.Ir == "" {
		return l.Manager.SendAs(ctx, id, want, text, call, steer, images...)
	}
	s := l.s
	o := s.linkCallOrigin(call)
	if want != "" {
		s.noteInput(id, want, o)
	}
	input, queued, err := l.sendLinked(ctx, id, want, text, call, o, steer, images...)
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
	o := s.identity(app, login, cmp.Or(string(name[:min(len(name), 64)]), login))
	o.Limited = call.Limited
	return o
}

// sendLinked is SendAs of call, another Iridium's.
func (l localSessions) sendLinked(ctx context.Context, id, want, text string, call session.Call, o gate.Identity, steer bool, images ...agent.Image) (string, bool, error) {
	if want == "" {
		return l.Manager.SendAs(ctx, id, want, text, call, steer, images...)
	}
	s := l.s
	// As a channel's call here (deliverAs): its turn's end is not looked at between.
	defer s.relay.Lock(id)()
	c, err := s.route.Add(route.Call{Session: id, Input: want, Ir: call.Ir, Channel: call.Channel, Seq: call.Seq, Computers: call.Computers, Peers: call.Peers})
	if err != nil {
		s.logf("server: %s: keeping the call of %s from %s: %v", id, call.Channel, call.Ir, err)
	}
	// A channel's words or Iridium's from there: this Iridium's of the session with them. Into a
	// turn of that Iridium's calls alone; one of another's (this one's own) it waits for.
	steer = steer && s.relay.Joins(id, call.Ir)
	// Key the computer reminder by its person, independently of billing.
	if p := call.ComputersFor; p != nil {
		o.Login = strings.TrimPrefix(p.ID, o.App+"/")
		o.Name = p.Name
	}
	text, rec, keep := s.relay.LinkedRecord(id, call, text, &o, steer)
	addedInj := false
	if rec != nil {
		if b, err := json.Marshal(rec); err == nil {
			if err := s.st.AddInjection(store.Injection{Session: id, Input: want, Seq: call.Seq, Record: string(b)}); err == nil {
				addedInj = true
			}
		}
	}
	input, queued, err := l.Manager.SendAs(ctx, id, want, text, call, steer, images...)
	if err != nil {
		if c.ID != 0 {
			s.route.Drop(c)
		}
		if addedInj {
			_ = s.st.RemoveInjection(id, want)
		}
	}
	if err == nil {
		keep()
	}
	return input, queued, err
}

// Quota is the account session id's agent runs under here: session-isolated (Manager.QuotaOf),
// nil when id ran at another computer.
func (l localSessions) Quota(ctx context.Context, id string, refresh bool) (*api.AgentQuota, error) {
	st, err := l.State(id)
	if err != nil {
		return nil, err
	}
	if st.Computer != "" {
		return nil, nil
	}
	if refresh {
		rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := l.Manager.RefreshSessionQuota(rctx, id); err != nil && rctx.Err() == nil {
			l.s.logf("server: quota of %s (%s): %v", st.Agent, id, err)
		}
		cancel()
	}
	return l.Manager.QuotaOf(id)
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
	s := l.s
	var of store.UsageOf
	whose, only := "", []string(nil)
	if w := s.callerApp(ask.Ir); w != "" && s.peerDrives(w, id) {
		whose = w
		hs, forPeer := s.peerHolders(id)
		if !forPeer || s.ch != nil && len(s.ch.Of(id)) > 0 || len(hs) > 1 {
			only = []string{w}
		}
	} else {
		whose = s.remoteHolder(id)
	}
	if whose == "" {
		of.Keep = func(m string) bool { return m == at.Computer }
		return s.askedUsage(ask, of)
	}
	runFor := map[string]bool{}
	of.Sessions = func(x string) bool {
		v, seen := runFor[x]
		if !seen {
			v = s.peerDrives(whose, x)
			runFor[x] = v
		}
		return v
	}
	return s.askedUsage(ask, of, only...)
}

// Rules, ClearRules: the manager's (its own take no context).
func (l localSessions) Rules(_ context.Context, id string) ([]api.AllowRule, error) {
	return l.Manager.Rules(id)
}
func (l localSessions) ClearRules(_ context.Context, id string) error {
	return l.Manager.ClearRules(id)
}
func (l localSessions) Injections(_ context.Context, id string) ([]api.Injection, error) {
	rows, err := l.s.st.Injections(id, 0)
	if err != nil {
		return nil, err
	}
	out := make([]api.Injection, 0, len(rows))
	for _, in := range rows {
		out = append(out, api.Injection{ID: in.ID, Channel: in.Channel, Seq: in.Seq, Input: in.Input, At: in.At, Record: json.RawMessage(in.Record)})
	}
	return out, nil
}

// ShellRead, ShellStop: of run, as the manager has it (its id random, as GET internal/shell/{run}
// takes it).
func (l localSessions) ShellRead(_ context.Context, _, run string, from int64) (api.ShellOutput, error) {
	return l.Manager.ShellRead(run, from)
}
func (l localSessions) ShellStop(ctx context.Context, _, run string) error {
	return l.Manager.ShellStop(ctx, run)
}

func (l localSessions) PatchAgent(_ context.Context, id string, p sessions.AgentPatch) error {
	s := l.s
	var tpl api.Template
	if p.Template != nil && *p.Template != "" {
		t, err := s.templateBy(*p.Template)
		if err != nil {
			return err
		}
		tpl = t
	}
	if p.Appearance != nil && *p.Appearance != "" {
		if _, err := s.appearanceBy(*p.Appearance); err != nil {
			return err
		}
	}
	if p.Name != nil {
		return errFixedAgentName
	}
	if p.Persona != nil || p.Avatar != nil || p.Template != nil || p.Appearance != nil {
		if _, err := l.Manager.State(id); err != nil {
			return err
		}
		key := store.ChannelProfileKey(id)
		prof := s.st.Profile(key)
		if p.Template != nil {
			prof.Role, prof.Persona, prof.FaceTemplate = tpl.Name, tpl.Persona, tpl.ID
		}
		if p.Appearance != nil {
			prof.FaceAppearance = *p.Appearance
		}
		if p.Persona != nil {
			v, err := persona(*p.Persona)
			if err != nil {
				return err
			}
			prof.Persona = v
		}
		if p.Avatar != nil {
			if err := s.putFace(key, &prof, *p.Avatar); err != nil {
				return err
			}
		}
		if err := s.st.SetProfile(key, prof); err != nil {
			return err
		}
		if p.Template != nil {
			if err := s.st.DropProfile(store.SessionTemplateProfileKey(id)); err != nil {
				return err
			}
		}
		s.cardsChanged(p.Avatar != nil || p.Template != nil || p.Appearance != nil)
	}
	if p.Color != nil {
		if err := s.agentColors.Recolor(id, *p.Color, p.UsedColors); err != nil {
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
	st, err := l.Manager.State(id)
	if err != nil {
		return sessions.AgentCard{}, err
	}
	key := store.ChannelProfileKey(id)
	p := s.st.Profile(key)
	faces := s.knownFaces()
	_, ownV, _ := faceIn(faces, key, "")
	_, _, from, faceGlyph, _ := agentFaceIn(faces, id, st)
	return sessions.AgentCard{
		Role:      p.Role,
		Persona:   p.Persona,
		Glyph:     p.Avatar,
		Face:      ownV,
		FaceInfo:  &api.FaceInfo{From: from, Appearance: p.FaceAppearance, Template: p.FaceTemplate, Model: resolvedModelID(st)},
		FaceGlyph: faceGlyph,
	}, nil
}

// Face is the face session id's agent is drawn with here (avatarOf).
func (l localSessions) Face(_ context.Context, id string, size ...string) ([]byte, string, error) {
	st, err := l.Manager.State(id)
	if err != nil {
		return nil, "", err
	}
	large := len(size) > 0 && size[0] == "large"
	img, v, ok := l.s.avatarOf(id, st, large)
	if !ok {
		return nil, "", fmt.Errorf("%w: %s has no face", session.ErrNotFound, id)
	}
	return img, v, nil
}

// Archive: the manager's (ArchiveTree: those hung under it with it).
func (l localSessions) Archive(ctx context.Context, id string, on bool) error {
	if !on && l.s != nil {
		defer l.s.bringingLocks.lock(id)()
	}
	err := l.Manager.ArchiveTree(ctx, id, on)
	if err == nil && on && l.s != nil {
		l.s.forgetFarSession(id)
	}
	return err
}
