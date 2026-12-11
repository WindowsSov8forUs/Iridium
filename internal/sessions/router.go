package sessions

import (
	"context"
	"sync"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Router is Sessions as the server holds them: each call made of this Iridium's own (Local), or
// of the Remote of the Iridium the session runs at. The one place that decides.
type Router struct {
	Local Sessions
	// OnRemote is given each Remote as it is made: where its states and drafts go.
	OnRemote func(*Remote)

	mu       sync.Mutex
	far      map[string]*Remote // a session another Iridium runs: that one's
	remotes  map[string]*Remote // by app
	watchers []func(session.Notice)
	turns    session.Turns // notices with no turn, stamped (notify); with mu held
}

// NewRouter is local's sessions, and none elsewhere yet.
func NewRouter(local Sessions) *Router {
	r := &Router{Local: local, far: map[string]*Remote{}, remotes: map[string]*Remote{}}
	local.Watch(r.notify)
	return r
}

func (r *Router) notify(n session.Notice) {
	r.mu.Lock()
	ws := r.watchers
	// Another Iridium's of before turns were told: stamped here (docs/route.md).
	r.turns.Stamp(&n)
	r.mu.Unlock()
	for _, w := range ws {
		w(n)
	}
}

// Remote is app's Iridium's sessions, made the first time it is asked for.
func (r *Router) Remote(app string) *Remote {
	r.mu.Lock()
	defer r.mu.Unlock()
	rm := r.remotes[app]
	if rm == nil {
		rm = NewRemote(app)
		rm.Notify = r.notify
		if r.OnRemote != nil {
			r.OnRemote(rm)
		}
		r.remotes[app] = rm
	}
	return rm
}

// Put says session id runs at app's Iridium; Drop, no more (its last state forgotten). Each
// says to that Iridium which it watches.
func (r *Router) Put(id, app string) {
	rm := r.Remote(app)
	r.mu.Lock()
	r.far[id] = rm
	r.mu.Unlock()
	r.follow(rm)
}

// Forget drops app's Iridium as this Router knows it, its app renamed (ErrRenamed): its Remote,
// nothing of it kept, its connection ended; and which sessions run there, each to be Put again by
// the app it is now. Its sessions: those it ran.
func (r *Router) Forget(app string) (sessions []string) {
	r.mu.Lock()
	rm := r.remotes[app]
	delete(r.remotes, app)
	for id, x := range r.far {
		if rm != nil && x == rm {
			delete(r.far, id)
			sessions = append(sessions, id)
		}
	}
	r.mu.Unlock()
	if rm != nil {
		rm.end(ErrRenamed)
	}
	return sessions
}

func (r *Router) Drop(id string) {
	r.mu.Lock()
	rm := r.far[id]
	delete(r.far, id)
	r.mu.Unlock()
	if rm != nil {
		rm.forget(id)
		r.follow(rm)
	}
}

func (r *Router) follow(rm *Remote) {
	r.mu.Lock()
	var ids []string
	for id, x := range r.far {
		if x == rm {
			ids = append(ids, id)
		}
	}
	r.mu.Unlock()
	rm.Follow(ids)
}

// Far is the app whose Iridium runs session id; "" this one.
func (r *Router) Far(id string) string {
	if rm := r.remoteOf(id); rm != nil {
		return rm.App
	}
	return ""
}

// Gives: the Iridium that runs session id sends what on here (Remote.Gives, Hello.Gives); false
// for this one's own.
func (r *Router) Gives(id, what string) bool {
	rm := r.remoteOf(id)
	return rm != nil && rm.Gives(what)
}

// FarLast is session id's last state as the Iridium that runs it said it (Remote.Last; nil, none
// said yet), ok where another one runs it.
func (r *Router) FarLast(id string) (*api.SessionState, bool) {
	rm := r.remoteOf(id)
	if rm == nil {
		return nil, false
	}
	return rm.Last(id), true
}

func (r *Router) remoteOf(id string) *Remote {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.far[id]
}

// FarStates are the last states of the sessions other Iridiums run, as each said them last
// (Remote.Last); Offline while that one is not connected.
func (r *Router) FarStates() []api.SessionState {
	r.mu.Lock()
	far := make(map[string]*Remote, len(r.far))
	for id, rm := range r.far {
		far[id] = rm
	}
	r.mu.Unlock()
	out := make([]api.SessionState, 0, len(far))
	for id, rm := range far {
		if st := rm.Last(id); st != nil {
			st.Offline = st.Offline || !rm.Online()
			out = append(out, *st)
		}
	}
	return out
}

func (r *Router) at(id string) Sessions {
	if rm := r.remoteOf(id); rm != nil {
		return rm
	}
	return r.Local
}

func (r *Router) atCard(card string) Sessions {
	id, _ := CardSession(card)
	return r.at(id)
}

func (r *Router) Watch(f func(session.Notice)) {
	r.mu.Lock()
	r.watchers = append(r.watchers, f)
	r.mu.Unlock()
}

func (r *Router) State(id string) (*api.SessionState, error) { return r.at(id).State(id) }
func (r *Router) End(id string) (int64, error)               { return r.at(id).End(id) }
func (r *Router) Where(id string) (api.Session, bool)        { return r.at(id).Where(id) }
func (r *Router) Messages(id string, before, after int64) (api.MessagePage, error) {
	return r.at(id).Messages(id, before, after)
}
func (r *Router) Raw(id string, before, after int64) (api.MessagePage, error) {
	return r.at(id).Raw(id, before, after)
}
func (r *Router) Full(id, at string) (string, error) { return r.at(id).Full(id, at) }
func (r *Router) Image(ctx context.Context, id, at string, n int) (string, []byte, error) {
	return r.at(id).Image(ctx, id, at, n)
}
func (r *Router) InTurn(id string) (bool, bool)     { return r.at(id).InTurn(id) }
func (r *Router) AskKind(id, request string) string { return r.at(id).AskKind(id, request) }
func (r *Router) IsCommand(id, text string) bool    { return r.at(id).IsCommand(id, text) }
func (r *Router) RunsItself(id, text string) bool   { return r.at(id).RunsItself(id, text) }
func (r *Router) Quota(ctx context.Context, id string, refresh bool) (*api.AgentQuota, error) {
	return r.at(id).Quota(ctx, id, refresh)
}
func (r *Router) Usage(ctx context.Context, id string, ask UsageAsk) (api.Usage, error) {
	return r.at(id).Usage(ctx, id, ask)
}

func (r *Router) SessionPresets(ctx context.Context, id string) (api.Presets, error) {
	return r.at(id).SessionPresets(ctx, id)
}
func (r *Router) FileRead(ctx context.Context, id, ref string, offset, length int64) (api.FileRef, []byte, error) {
	return r.at(id).FileRead(ctx, id, ref, offset, length)
}
func (r *Router) UploadPart(ctx context.Context, id, upload, name string, size, offset int64, data []byte, sum string) (api.Upload, error) {
	return r.at(id).UploadPart(ctx, id, upload, name, size, offset, data, sum)
}
func (r *Router) SendAs(ctx context.Context, id, want, text string, call session.Call, steer bool, images ...agent.Image) (string, bool, error) {
	return r.at(id).SendAs(ctx, id, want, text, call, steer, images...)
}
func (r *Router) SendIfRunning(ctx context.Context, id, want string, line assemble.Injection) (bool, error) {
	return r.at(id).SendIfRunning(ctx, id, want, line)
}
func (r *Router) EditQueued(id, input, text string) error {
	return r.at(id).EditQueued(id, input, text)
}
func (r *Router) DeleteQueued(id, input string) error { return r.at(id).DeleteQueued(id, input) }
func (r *Router) Requeue(ctx context.Context, id string, inputs []string) error {
	return r.at(id).Requeue(ctx, id, inputs)
}
func (r *Router) Continue(ctx context.Context, id string) error { return r.at(id).Continue(ctx, id) }
func (r *Router) Steer(ctx context.Context, id, input string) error {
	return r.at(id).Steer(ctx, id, input)
}
func (r *Router) Interrupt(ctx context.Context, id string) error { return r.at(id).Interrupt(ctx, id) }
func (r *Router) Stop(ctx context.Context, id string) error      { return r.at(id).Stop(ctx, id) }
func (r *Router) StopTask(ctx context.Context, id, task string) error {
	return r.at(id).StopTask(ctx, id, task)
}
func (r *Router) Answer(ctx context.Context, id string, a api.Answer) error {
	return r.at(id).Answer(ctx, id, a)
}
func (r *Router) AnswerCard(ctx context.Context, a api.CardAnswer) error {
	return r.atCard(a.Card).AnswerCard(ctx, a)
}
func (r *Router) Press(ctx context.Context, id, from, button string, u session.PressUser) (string, error) {
	return r.at(id).Press(ctx, id, from, button, u)
}
func (r *Router) SetModel(ctx context.Context, id, model string) error {
	return r.at(id).SetModel(ctx, id, model)
}
func (r *Router) SetEffort(ctx context.Context, id, effort string) error {
	return r.at(id).SetEffort(ctx, id, effort)
}
func (r *Router) SetPreset(ctx context.Context, id, preset string) error {
	return r.at(id).SetPreset(ctx, id, preset)
}
func (r *Router) SetUltracode(ctx context.Context, id string, on bool) error {
	return r.at(id).SetUltracode(ctx, id, on)
}
func (r *Router) SetMode(ctx context.Context, id, mode string) error {
	return r.at(id).SetMode(ctx, id, mode)
}
func (r *Router) Rules(ctx context.Context, id string) ([]api.AllowRule, error) {
	return r.at(id).Rules(ctx, id)
}
func (r *Router) ClearRules(ctx context.Context, id string) error {
	return r.at(id).ClearRules(ctx, id)
}
func (r *Router) Shell(ctx context.Context, id, line, cwd string) (api.ShellStarted, error) {
	return r.at(id).Shell(ctx, id, line, cwd)
}

// ShellRead, ShellStop: of run where it runs, the session its name says (Remote.Shell names one
// another Iridium runs; id: none needed of one here).
func (r *Router) ShellRead(ctx context.Context, id, run string, from int64) (api.ShellOutput, error) {
	if far, ok := r.FarRun(run); ok {
		id = far
	}
	return r.at(id).ShellRead(ctx, id, run, from)
}
func (r *Router) ShellStop(ctx context.Context, id, run string) error {
	if far, ok := r.FarRun(run); ok {
		id = far
	}
	return r.at(id).ShellStop(ctx, id, run)
}
func (r *Router) PatchAgent(ctx context.Context, id string, p AgentPatch) error {
	return r.at(id).PatchAgent(ctx, id, p)
}
func (r *Router) Card(ctx context.Context, id string) (AgentCard, error) {
	return r.at(id).Card(ctx, id)
}
func (r *Router) Memories(ctx context.Context, id string) ([]api.Memory, error) {
	return r.at(id).Memories(ctx, id)
}
func (r *Router) Face(ctx context.Context, id string) ([]byte, string, error) {
	return r.at(id).Face(ctx, id)
}
func (r *Router) ForgetMemory(ctx context.Context, id string, memory int64) error {
	return r.at(id).ForgetMemory(ctx, id, memory)
}
func (r *Router) Archive(ctx context.Context, id string, on bool) error {
	return r.at(id).Archive(ctx, id, on)
}

// FarRun is the session of run, a command line's run another Iridium runs for one of its
// sessions (Remote.Shell names it so), where that one runs it still; false: none such.
func (r *Router) FarRun(run string) (string, bool) {
	id, _, ok := cutRun(run)
	return id, ok && r.remoteOf(id) != nil
}
func (r *Router) AskApproval(ctx context.Context, id, reason string) (api.ApprovalState, error) {
	return r.at(id).AskApproval(ctx, id, reason)
}

var _ Sessions = (*Router)(nil)
