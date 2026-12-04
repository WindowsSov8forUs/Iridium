package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The queue (Rhodium §6.1 "网页的待发队列"): a message sent while a turn runs waits for it to end,
// then goes as the next turn, all waiting ones together. Each can be steered into the running
// turn, edited or deleted meanwhile. An interrupt, a stop, or the agent's exit or crash pauses the
// queue: what waits then goes only on continue, or by its own steer. The queue is in the store
// (inputs not sent).

// Send gives the session a message from `from` (an interactive terminal's ID), starting its
// agent if it is not running: a new turn when idle; while a turn runs it waits in the queue.
// The agent sees "[name] " before it (the terminal's name then, Options.Tag), unless it is a slash
// command, which must reach the agent as typed.
func (m *Manager) Send(ctx context.Context, id, text, from string) (string, error) {
	input, _, err := m.SendWith(ctx, id, text, from, false)
	return input, err
}

// SendImages is Send with images for the agent to see; the text names their files.
func (m *Manager) SendImages(ctx context.Context, id, text, from string, images []agent.Image) (string, error) {
	input, _, err := m.SendWith(ctx, id, text, from, false, images...)
	return input, err
}

// SendWith is Send; steer: join the running turn rather than wait for it. queued: it waits.
// A session found on disk is taken up first. A queued message's images wait in memory only: after
// a restart it goes with its text, which names their files.
func (m *Manager) SendWith(ctx context.Context, id, text, from string, steer bool, images ...agent.Image) (input string, queued bool, err error) {
	return m.SendAs(ctx, id, "", text, from, steer, images...)
}

// inputID is what an input id a sender chooses looks like: a UUID, as Claude takes it.
var inputID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// SendAs is SendWith under the input id the sender chose (a UUID; "": one is made). The same id
// sent again is the same message: it is not written twice, what became of it is answered (a
// sender that lost the answer tries again safely). One whose writing failed may go again.
func (m *Manager) SendAs(ctx context.Context, id, want, text, from string, steer bool, images ...agent.Image) (input string, queued bool, err error) {
	if want != "" && !inputID.MatchString(want) {
		return "", false, fmt.Errorf("%w: an input id is a lowercase UUID", ErrBadRequest)
	}
	if strings.TrimSpace(text) == "" {
		return "", false, errors.New("an empty message")
	}
	// A command (/compact, /context…) waits for the turn's end: written into a running turn the
	// agent may take it as words, and Codex and pi cannot compact mid-turn.
	if strings.HasPrefix(strings.TrimSpace(text), "/") {
		text, steer = strings.TrimSpace(text), false
	}
	if done, err := m.handOver(ctx, id, text, from, steer, len(images) > 0); done {
		if err != nil {
			return "", false, err
		}
		return HandedInput, false, nil
	}
	h, err := m.take(ctx, id)
	if err != nil {
		return "", false, err
	}
	h.qmu.Lock()
	defer h.qmu.Unlock()
	if want != "" {
		if session, state, ok := m.o.Store.InputOf(want); ok {
			if session != h.id {
				return "", false, fmt.Errorf("%w: input %s is another session's", ErrBadRequest, want)
			}
			return want, state != "sent", nil
		}
	}
	h.shownLater() // a message for it: out of the archive
	terminal, tag, login, device := m.source(from)
	in := store.Input{ID: cmp.Or(want, newUUID()), Session: h.id, Terminal: terminal, Login: login, Tag: tag, Device: device, Text: text, State: "sent"}
	if !steer && h.busy() {
		in.State = "queued"
		if err := m.o.Store.AddInput(in); err != nil {
			return "", false, err
		}
		h.mu.Lock()
		h.queue = append(h.queue, api.Queued{ID: in.ID, Text: text, From: in.Tag, FromTerminal: terminal, FromLogin: login, FromDevice: api.Device(device), At: time.Now().UnixMilli()})
		if len(images) > 0 {
			h.qimages[in.ID] = images
		}
		h.mu.Unlock()
		h.publish()
		return in.ID, true, nil
	}
	// You went on: what an interrupt or a stop left paused goes first, in its order (no key
	// continues a queue any more: kumo, 2026-11-19).
	h.mu.Lock()
	idle := !(h.live && h.turn != agent.Idle)
	h.mu.Unlock()
	if idle {
		h.releaseLocked(ctx, true)
	}
	if err := m.o.Store.AddInput(in); err != nil {
		return "", false, err
	}
	if err := h.write(ctx, in, images); err != nil {
		// Not written: the same id sent again goes, not answered as gone.
		if derr := m.o.Store.ForgetInput(in.ID); derr != nil {
			m.o.Logf("session %s: forgetting input %s: %v", h.id, in.ID, derr)
		}
		return in.ID, false, err
	}
	return in.ID, false, nil
}

// SendIfRunning steers line into session id only if its agent is live and actively running a
// turn right now. It never starts a stopped process, never queues into an idle session, and
// leaves turn attribution (lastFrom, titleTurns, queue) untouched. Used for live channel
// overhearing so a busy agent sees relevant unmentioned human messages without false wakes.
func (m *Manager) SendIfRunning(ctx context.Context, id, want string, line assemble.Injection) (bool, error) {
	if want != "" && !inputID.MatchString(want) {
		return false, fmt.Errorf("%w: an input id is a lowercase UUID", ErrBadRequest)
	}
	if strings.TrimSpace(line.String()) == "" {
		return false, errors.New("an empty message")
	}
	h, err := m.get(id)
	if err != nil {
		return false, nil
	}
	h.qmu.Lock()
	defer h.qmu.Unlock()
	h.mu.Lock()
	running := h.live && h.drv != nil && h.turn == agent.Running
	drv, ready := h.drv, h.ready
	h.mu.Unlock()
	if !running {
		return false, nil
	}
	select {
	case <-ready:
	default:
		return false, nil
	}
	h.mu.Lock()
	still := h.live && h.drv == drv && h.turn == agent.Running
	h.mu.Unlock()
	if !still {
		return false, nil
	}
	msgID := cmp.Or(want, newUUID())
	if err := drv.Send(ctx, agent.Message{ID: msgID, Text: line, Human: false}); err != nil {
		return false, err
	}
	h.m.given(h.id, msgID, line)
	return true, nil
}

// busy: a message now would join a running turn, or wait behind others.
func (h *Hosted) busy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if slices.ContainsFunc(h.queue, func(q api.Queued) bool { return !q.Paused }) {
		return true
	}
	return h.live && h.turn != agent.Idle
}

// write gives the agent an input already in the store, starting the agent if need be: its
// words after "[tag] " (assemble.Message).
func (h *Hosted) write(ctx context.Context, in store.Input, images []agent.Image) error {
	line, err := assemble.Message(in.Tag, in.Terminal, in.Text, in.ID)
	if err != nil {
		return err
	}
	if hintsAfter(in.Text) {
		if t, ok := h.m.TakeHints(h.id); ok {
			line = line.Then(t)
		}
	}
	if t, ok := h.titleNow(in.Text); ok {
		line = line.Then(t)
	}
	return h.writeLine(ctx, in, line, images)
}

// titleEvery: a session's title is put after every this many messages to its agent, and after
// the first message following a compaction (assemble.TitleNow).
const titleEvery = 5

// channelTurn is how a channel's message given to an agent begins (assemble.ChannelTurn,
// ChannelReaction): its number.
var channelTurn = regexp.MustCompile(`^#\d+[: ]`)

// TitleDue: the title is due after the next message to session id (titleNow's rule), for a
// channel's message, which the server makes. TitleGiven tells it was put after one.
func (m *Manager) TitleDue(id string) bool {
	h, err := m.get(id)
	if err != nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.titleAfterCompact || h.titleTurns+1 >= titleEvery
}

// TitleGiven: the title goes after the message about to be written to session id.
func (m *Manager) TitleGiven(id string) {
	if h, err := m.get(id); err == nil {
		h.mu.Lock()
		h.titleTurns, h.titleAfterCompact = -1, false // the message's write counts it: 0
		h.mu.Unlock()
	}
}

// titleNow is the line with the session's title to put after a message of words, when it is due:
// every titleEvery messages and after a compaction; only where the agent titles the session (not
// in a channel with other agents, whose title is people's), and not once the user named it.
func (h *Hosted) titleNow(words string) (assemble.Injection, bool) {
	if strings.HasPrefix(words, "/") {
		return assemble.Injection{}, false
	}
	h.mu.Lock()
	h.titleTurns++
	due := h.titleAfterCompact || h.titleTurns >= titleEvery
	shown := h.said.title
	h.mu.Unlock()
	// A channel's message (#n…): the server says the title there, to one agent of those called
	// (TitleDue).
	if !due || channelTurn.MatchString(words) || h.meta.ForChannel || h.m.inChannel(h.id) {
		return assemble.Injection{}, false
	}
	o := h.m.o.Store.Overlay(h.id)
	h.mu.Lock()
	h.titleTurns, h.titleAfterCompact = 0, false
	h.mu.Unlock()
	if o.Name != "" && !o.AgentNamed {
		return assemble.Injection{}, false
	}
	t, err := assemble.TitleNow(cmp.Or(o.Name, shown))
	return t, err == nil
}

// writeLine gives the agent line, input in as the agent is to see it (assemble.Message),
// starting the agent if need be.
func (h *Hosted) writeLine(ctx context.Context, in store.Input, line assemble.Injection, images []agent.Image) error {
	if err := h.start(ctx); err != nil {
		return err
	}
	h.mu.Lock()
	h.lastFrom, h.lastVia = in.Terminal, viaOf(in.Tag)
	// Given is activity to the idle reaper (not to the list's time): an agent idle nearly its
	// idle reap that was given a message was stopped before it began the turn, the message lost
	// with it (TestIdleReap under load: reaped 200 ms after it started, the first words given).
	h.lastActive = time.Now()
	text := line.String()
	h.compact = text == "/compact" || text == "/压缩" || strings.HasPrefix(text, "/compact ")
	ready := h.ready
	h.mu.Unlock()
	// The process says its use so far first, so this turn's share can be told from it.
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
	case <-ctx.Done():
		return ctx.Err()
	}
	// Told before it is written: whatever the agent says to it is told after this. Given as the
	// agent's turn is over and its end not yet told: told after that end (takenLocked), the
	// turn it begins being the next.
	h.noteMu.Lock()
	h.mu.Lock()
	after := h.endUntold
	if after {
		h.heldTaken = append(h.heldTaken, in.ID)
	}
	h.mu.Unlock()
	if !after {
		h.m.notify(Notice{Session: h.id, Kind: NoticeTaken, Text: in.ID})
	}
	h.noteMu.Unlock()
	if err := h.drv.Send(ctx, agent.Message{ID: in.ID, Text: line, Human: true, Images: images}); err != nil {
		return err
	}
	h.m.given(h.id, in.ID, line)
	return nil
}

// release sends what waits in the queue, in order, as one turn: the queued ones, and the paused
// ones too if all. One that cannot be written stays, and so do those after it, paused.
func (h *Hosted) release(ctx context.Context, all bool) {
	h.qmu.Lock()
	defer h.qmu.Unlock()
	h.releaseLocked(ctx, all)
}

func (h *Hosted) releaseLocked(ctx context.Context, all bool) {
	h.mu.Lock()
	// The queue goes as a turn of its own: a release asked while the agent was idle (its Hello, a
	// turn's end) that runs once a turn has begun meanwhile waits for that turn's end, else what
	// waited would join it.
	if !all && h.live && h.turn != agent.Idle {
		h.mu.Unlock()
		return
	}
	var due []api.Queued
	for _, q := range h.queue {
		if all || !q.Paused {
			due = append(due, q)
		}
	}
	h.mu.Unlock()
	for i, q := range due {
		// Out of the queue before it is written: the agent may answer it (and its turn end be
		// shown) before this goes on, and a reply beside it still queued would show it twice.
		at, images := h.unqueue(q.ID)
		if err := h.write(ctx, queuedInput(h.id, q), images); err != nil {
			h.logf("queue: %v", err)
			h.requeue(at, q, images)
			h.pauseLocked(due[i:])
			return
		}
		if err := h.m.o.Store.SetInputState(q.ID, "sent"); err != nil {
			h.logf("queue: %v", err)
		}
	}
	if len(due) > 0 {
		h.publish()
	}
}

// unqueue takes input out of h's queue: where it was, and its images.
func (h *Hosted) unqueue(input string) (int, []agent.Image) {
	h.mu.Lock()
	defer h.mu.Unlock()
	at := slices.IndexFunc(h.queue, func(x api.Queued) bool { return x.ID == input })
	if at >= 0 {
		h.queue = slices.Delete(h.queue, at, at+1)
	}
	images := h.qimages[input]
	delete(h.qimages, input)
	return at, images
}

// requeue puts q back where unqueue took it from, as it could not be written.
func (h *Hosted) requeue(at int, q api.Queued, images []agent.Image) {
	if at < 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.queue = slices.Insert(h.queue, min(at, len(h.queue)), q)
	if images != nil {
		h.qimages[q.ID] = images
	}
}

// pause pauses what waits in the queue.
func (h *Hosted) pause() {
	h.qmu.Lock()
	defer h.qmu.Unlock()
	h.mu.Lock()
	q := slices.Clone(h.queue)
	h.mu.Unlock()
	h.pauseLocked(q)
}

func (h *Hosted) pauseLocked(items []api.Queued) {
	changed := false
	for _, it := range items {
		if it.Paused {
			continue
		}
		if err := h.m.o.Store.SetInputState(it.ID, "paused"); err != nil {
			h.logf("queue: %v", err)
			continue
		}
		h.mu.Lock()
		if i := slices.IndexFunc(h.queue, func(x api.Queued) bool { return x.ID == it.ID }); i >= 0 {
			h.queue[i].Paused = true
			changed = true
		}
		h.mu.Unlock()
	}
	if changed {
		h.publish()
	}
}

// Requeue lets these inputs of session id's queue go where a stop paused them: now if no turn
// runs, else when it ends. For a channel's message that waited for a turn another channel called
// (the server's): the stop was of that turn, not of what waited behind it. The rest of the queue
// stays as it is.
func (m *Manager) Requeue(ctx context.Context, id string, inputs []string) error {
	h, err := m.get(id)
	if err != nil {
		return err
	}
	h.qmu.Lock()
	defer h.qmu.Unlock()
	changed := false
	for _, in := range inputs {
		h.mu.Lock()
		i := slices.IndexFunc(h.queue, func(q api.Queued) bool { return q.ID == in && q.Paused })
		h.mu.Unlock()
		if i < 0 {
			continue
		}
		if err := m.o.Store.SetInputState(in, "queued"); err != nil {
			return err
		}
		h.mu.Lock()
		if i := slices.IndexFunc(h.queue, func(q api.Queued) bool { return q.ID == in }); i >= 0 {
			h.queue[i].Paused = false
			changed = true
		}
		h.mu.Unlock()
	}
	if !changed {
		return nil
	}
	h.publish()
	h.releaseLocked(ctx, false)
	return nil
}

// Continue lets the paused queue go: now if no turn runs, else when it ends.
func (m *Manager) Continue(ctx context.Context, id string) error {
	h, err := m.get(id)
	if err != nil {
		return err
	}
	h.qmu.Lock()
	defer h.qmu.Unlock()
	h.mu.Lock()
	running := h.live && h.turn != agent.Idle
	h.mu.Unlock()
	if !running {
		h.releaseLocked(ctx, true)
		return nil
	}
	if err := m.o.Store.MoveQueue(id, "paused", "queued"); err != nil {
		return err
	}
	h.mu.Lock()
	for i := range h.queue {
		h.queue[i].Paused = false
	}
	h.mu.Unlock()
	h.publish()
	return nil
}

// Steer sends a queued message now, into the running turn if there is one.
func (m *Manager) Steer(ctx context.Context, id, input string) error {
	h, err := m.get(id)
	if err != nil {
		return err
	}
	h.qmu.Lock()
	defer h.qmu.Unlock()
	h.mu.Lock()
	i := slices.IndexFunc(h.queue, func(q api.Queued) bool { return q.ID == input })
	var q api.Queued
	if i >= 0 {
		q = h.queue[i]
	}
	h.mu.Unlock()
	if i < 0 {
		return store.ErrNoInput
	}
	// Out of the queue before it is written (releaseLocked).
	at, images := h.unqueue(q.ID)
	if err := h.write(ctx, queuedInput(id, q), images); err != nil {
		h.requeue(at, q, images)
		return err
	}
	h.publish()
	return m.o.Store.SetInputState(q.ID, "sent")
}

// EditQueued changes a queued message's text.
func (m *Manager) EditQueued(id, input, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("an empty message")
	}
	return m.changeQueued(id, input, func(h *Hosted, i int) error {
		if err := m.o.Store.EditInput(input, text); err != nil {
			return err
		}
		h.queue[i].Text = text
		return nil
	})
}

// DeleteQueued drops a queued message.
func (m *Manager) DeleteQueued(id, input string) error {
	return m.changeQueued(id, input, func(h *Hosted, i int) error {
		if err := m.o.Store.DeleteInput(input); err != nil {
			return err
		}
		h.queue = slices.Delete(h.queue, i, i+1)
		delete(h.qimages, input)
		return nil
	})
}

func (m *Manager) changeQueued(id, input string, f func(h *Hosted, i int) error) error {
	h, err := m.get(id)
	if err != nil {
		return err
	}
	h.qmu.Lock()
	defer h.qmu.Unlock()
	h.mu.Lock()
	i := slices.IndexFunc(h.queue, func(q api.Queued) bool { return q.ID == input })
	if i < 0 {
		h.mu.Unlock()
		return store.ErrNoInput
	}
	err = f(h, i)
	h.mu.Unlock()
	if err == nil {
		h.publish()
	}
	return err
}

// loadQueue reads the session's queue from the store.
func (h *Hosted) loadQueue() {
	ins, err := h.m.o.Store.Queued(h.id)
	if err != nil {
		h.logf("queue: %v", err)
		return
	}
	for _, in := range ins {
		tag := in.Tag
		if tag == "" {
			tag = in.Terminal
		}
		h.queue = append(h.queue, api.Queued{ID: in.ID, Text: in.Text, From: tag, FromTerminal: in.Terminal, FromLogin: in.Login, FromDevice: api.Device(in.Device), Paused: in.State == "paused", At: in.Created})
	}
}

// queuedInput is a queued message as the input it was stored as: its terminal's ID, its tag.
func queuedInput(session string, q api.Queued) store.Input {
	terminal := q.FromTerminal
	if terminal == "" {
		terminal = q.From
	}
	return store.Input{ID: q.ID, Session: session, Terminal: terminal, Login: q.FromLogin, Tag: q.From, Device: string(q.FromDevice), Text: q.Text}
}

// HandedInput is the input SendWith gives for a message handed to whoever holds the session
// elsewhere (its channel's harness.Sender): none of Iridium's.
const HandedInput = "desktop"

// handOver gives a message for a session another process holds to that process, through the
// session's channel (harness.Sender), when it can take it: its work goes on there, its
// transcript mirrored here. done false: not such a session; the message goes the usual way.
func (m *Manager) handOver(ctx context.Context, id, text, from string, steer, images bool) (bool, error) {
	r, ok := m.ref(id)
	if !ok || r.Live {
		return false, nil
	}
	s, ok := channelOf[harness.Sender](m, r.Agent)
	if !ok {
		return false, nil
	}
	terminal, tag, _, _ := m.source(from)
	to, done, err := s.Send(ctx, r, text, harness.Source{Terminal: terminal, Tag: tag}, steer, images)
	if done && err == nil {
		m.o.Logf("session %s: handed to %s", id, to)
	}
	return done, err
}
