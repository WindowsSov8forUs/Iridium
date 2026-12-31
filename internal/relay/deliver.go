package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Agents are channel ch's agents as the rules see them (those that count: one whose session
// is in the archive is given nothing), and every agent's member row, its name and what calls it
// there with it (channel.Service.Named).
func (r *Relay) Agents(ch string) ([]deliver.Agent, map[string]channel.Member) {
	ms, _ := r.log.Named(ch)
	var out []deliver.Agent
	by := map[string]channel.Member{}
	// A wake list naming one login of a pair bound across a Link names the other too: the one
	// person said it from either side (docs/link.md "账号绑定").
	var pairs map[string][]string
	read := false
	for _, m := range ms {
		if m.Agent() {
			by[m.Session] = m
			if r.Counts(m.Session) {
				on := m.On()
				if !read && slices.ContainsFunc(on, func(t api.Trigger) bool { return t.Message != nil && len(t.Message.From) > 0 }) {
					pairs, read = r.host.Pairs(), true
				}
				member := r.agentID(m.Session)
				out = append(out, deliver.Agent{Session: m.Session, Member: member, Call: m.Shown(), Platform: r.Platform(member), On: deliver.PairedOn(on, pairs)})
			}
		}
	}
	return out, by
}

// BehindMax is how many messages an agent may not have seen of a channel and still speak in it
// with ir; with more, or with one that names it, it is told to read them first. Only people's
// words and agents' replies count (Weighs), not the lines an agent writes on its way (kumo,
// 2026-12-07: 97 unseen, most of them two agents' progress, refused a message). A backstop: an
// agent is told to read a channel before it speaks there (<rules>); ten, so two quick speakers
// do not trip it.
const BehindMax = 10

// BehindError refuses an agent's ir: what it has not seen of the channel, as it is told.
type BehindError struct{ Text string }

func (e *BehindError) Error() string { return e.Text }

// Fault: behind.
func (e *BehindError) Fault() *fault.Kind { return fault.Behind }

// ErrNoMention refuses an agent's ir: its words mention, by <at>, no member of the channel
// (docs/inputs.md "@"); its error lists the members' names.
var ErrNoMention = fault.New(fault.NoSuchMember, "no such member")

// Wakes are the agents of ch a message with words text wakes (deliver.Route), said by from,
// whose turn (an agent's, a script's) stands at l in the channel's run. Whom it names is read from
// its mentions (named: an agent's <at> elements alone, a person's plain "@name" too); a person's
// that names people and no agent wakes none. A person's
// begins a run and wakes whom the rules give it; past MaxIdle turns in a row of words alone,
// nobody is woken. paused: someone was to be woken and nobody is, for that.
func (r *Relay) Wakes(text string, from deliver.From, l Link, list []deliver.Agent) (wake, named []string, texts map[string][]api.Trigger, paused bool) {
	return r.wakes(text, from, l, list, nil)
}

// Route inline mentions and handoffs together so each target is called once.
func (r *Relay) wakes(text string, from deliver.From, l Link, list []deliver.Agent, handoffs []string) (wake, named []string, texts map[string][]api.Trigger, paused bool) {
	mentions := r.named(text, from.Session == "" && !ident.IsAgent(from.Member), list)
	d := deliver.Route(text, append(mentions, handoffs...), from, list)
	// A person's words that name a person and no agent are said to that person: no agent's
	// subscription wakes it (kumo, 2026-12-07: "@麻婆豆腐 …" woke the agent that hears kumo).
	if from.Session == "" && !from.Quiet && len(d.Named) == 0 && len(d.Wake) > 0 && r.host.NamesPerson(text) {
		return nil, nil, nil, false
	}
	if !Passes(from) || len(d.Wake) == 0 || l.Idle < deliver.MaxIdle {
		return d.Wake, d.Named, d.Texts, false
	}
	return nil, d.Named, nil, true
}

// errPaused refuses an agent's ir: MaxIdle agents in a row passed the message on with words alone.
func errPaused() error {
	return fmt.Errorf("%w: agents have woken one another %d times in a row with words alone; paused till a person goes on (继续)", session.ErrBadRequest, deliver.MaxIdle)
}

// Stopped says in channel ch that message seq was not passed on: MaxIdle agents in a row had,
// with words alone. A person goes on with 继续 (goOn).
func (r *Relay) Stopped(ch string, seq int64, origin string) {
	r.noteStopped(ch, seq)
	r.out.Happened(ch, satori.User{}, fmt.Sprintf("已连续 %d 轮只有对话，已暂停 #%d", deliver.MaxIdle, seq), origin,
		&channel.Event{Type: "stopped", Seq: seq, Count: deliver.MaxIdle, Reason: "idle"})
}

// irGiven keeps what session's ir was answered with in channel ch (what was said there since it
// last read it, a send refused): it is in the agent's context as much as a message is.
func (r *Relay) irGiven(session, ch string, in assemble.Injection) {
	b, err := json.Marshal(in.Record())
	if err != nil {
		return
	}
	if err := r.st.AddInjection(store.Injection{Session: session, Channel: ch, Record: string(b)}); err != nil {
		r.logf("relay: channel %s: keeping what %s's ir was answered: %v", ch, session, err)
	}
}

// titleFor: channel ch's title is agent me's to give (session to) as it gets message said, and
// it has none: to one agent only, the first the message names (any it reaches, named by none);
// not at a greeting, not once people named it (kumo, 2026-11-26).
func (r *Relay) titleFor(ch, said string, person bool, list []deliver.Agent, me channel.Member) bool {
	if at := r.named(said, person, list); len(at) > 0 && at[0] != me.Session {
		return false
	}
	o := r.st.Overlay(ch)
	if o.Name != "" {
		return false
	}
	t := r.host.Title(ch)
	return t == "" || t == ch
}

// WhoOf is the name a message's author is given by (docs/inputs.md): an agent's, its name in the
// channel (unique in it); a command's, its name; a person's, their name; "" none (an event by no
// one).
func WhoOf(m channel.Message, by map[string]channel.Member) string {
	if _, id, ok := ident.Session(m.Author); ok {
		if a, ok := by[id]; ok {
			return a.Shown()
		}
		return "agent"
	}
	if name, ok := strings.CutPrefix(m.Author, "script:"); ok {
		return cmp.Or(m.D.Script, name)
	}
	return cmp.Or(m.Name, m.Author)
}

// Reaction is an emoji put on message Seq (its words Text) by Who: what an agent that receives
// Who is given (docs/channels.md "表情").
type Reaction struct {
	Seq int64
	// Who: the reacting one's name; By: its member ID.
	Who, By, Emoji string
	Text           string
}

// Delivery is a message of a channel given to an agent: message Seq of Channel (Said: its words
// as the agent gets them) to the agent of session To, with what the channel said since the agent
// last read it. Input: the id of the input it was sent as ("" none); From: who it is from, as
// sessions.Sessions.SendAs takes it; Link: where the turn it begins stands in the channel's run;
// React: what is given is a reaction to message Seq, not the message, with what was said since
// the agent last read the channel, all of it, before or after Seq (docs/channels.md "表情");
// Origin: whose the turn it begins is (nil no one's).
type Delivery struct {
	Channel, To string
	Seq         int64
	Said, Input string
	From        string
	Images      []agent.Image
	Link        Link
	React       *Reaction
	Origin      *gate.Identity
	// Greet: the agent was just added to the channel (Seq: its join), by By (the inviter's
	// name; "" none): asked in its <iridium> to greet those there (assemble.Greet), no message
	// calling it; a greeting is no work to title the channel by (kumo, 2026-12-07: Iridium
	// writes no message in a channel).
	Greet bool
	By    string
	// Own: Said is Iridium's own words (a subscription's wake, a time's): given in its <iridium>
	// as an event's line, the channel's words up to Seq with no message calling it.
	Own bool
}

// Deliver gives d to its agent (docs/inputs.md, timing 2): Iridium's words of its session where
// there are any, then the channel's words, each only what its ledger lacks; whether it waits in
// its queue.
func (r *Relay) Deliver(ctx context.Context, d Delivery) (bool, error) {
	ch, to, seq := d.Channel, d.To, d.Seq
	// One at a time for an agent: each is given what it has not seen, once.
	defer r.Chain.lock(to)()
	list, by := r.Agents(ch)
	me, ok := by[to]
	if !ok {
		return false, channel.ErrNoMember
	}
	// Its folder gone (docs/channels.md "路径不存在"): not woken; said in the channel as its error,
	// not to whoever called it.
	if cwd, gone, far := r.host.FarGone(to); far {
		if gone {
			r.folderGone(ch, to, cwd, d.Link.Origin)
			return false, nil
		}
	} else if st, err := r.ss.State(to); err == nil && st.Gone {
		r.folderGone(ch, to, st.Cwd, d.Link.Origin)
		return false, nil
	}
	// The message that calls it: by whom, the words as it gets them, what it answers.
	t := r.tableOfCh(ch)
	call := assemble.Msg{Seq: seq}
	person := true
	var callFiles []api.FileRef
	if m, ok := r.log.Get(ch, seq); ok {
		call.Author, call.From, person = WhoOf(m, by), m.Author, isPerson(m.Author)
		if d.React == nil {
			call.Quote, call.Choice, call.ChoiceBy, callFiles = m.D.Quote, m.D.Choice, r.choiceAuthor(ch, m.D.Choice, by), m.D.Files
		}
	}
	said := satori.ForwardWords(d.Said)
	call.Body = agentWords(said, person, t)
	before := seq
	if d.React != nil {
		// A reaction: by whom, on which message, the emoji; all it has not seen before it.
		call = assemble.Msg{Author: cmp.Or(t.byID[d.React.By].Name, d.React.Who), From: d.React.By, Quote: d.React.Seq, Body: assemble.Escape(d.React.Emoji)}
		before = 0
	}
	// Its author's words right before it, no one else's between, are part of the call: their
	// files given whole, their images with its own (kumo, 2026-12-08).
	var runFiles []api.FileRef
	o := wordsOf{Before: before, Calling: &call, Files: &runFiles}
	if d.React == nil {
		o.Run = call.From
	}
	// Iridium's own words: in its <iridium>; the channel's up to Seq (a join, a time's line) with
	// no message calling it.
	var evs []string
	switch {
	case d.Greet:
		o, evs = wordsOf{Before: seq + 1}, []string{assemble.Greet(d.By)}
	case d.Own:
		o, evs = wordsOf{Before: seq + 1}, []string{d.Said}
	}
	if d.React == nil && !d.Greet && !d.Own {
		o.Title = r.titleFor(ch, d.Said, person, list, me)
	}
	cw, cl, upTo, _, _, err := r.channelWords(ch, me, by, list, o)
	if err != nil {
		return false, err
	}
	bodies := make([]*string, len(cw.Msgs))
	for i := range cw.Msgs {
		bodies[i] = &cw.Msgs[i].Body
	}
	r.GiveFiles(ctx, to, slices.Concat(callFiles, runFiles), bodies...)
	// At work for another channel: it joins that turn, whose words stay there (route.Of); the
	// line before this channel's words says so, and how to answer here. A turn another Iridium
	// called it joins not (Joins): this one begins the next.
	steer := r.Joins(to, "")
	work := workAt{Channel: ch, New: true}
	if now := r.workNow(to); now != "" && steer {
		work = workAt{Channel: now}
		if now != ch && r.host.HasIR(to) {
			evs = append(evs, assemble.JoinedFrom(r.channelName(ch), ch, r.channelName(now)))
		}
		if d.Origin != nil {
			if line := r.host.TurnPermLine(to, *d.Origin); line != "" {
				evs = append(evs, line)
			}
		}
	}
	// The computers of the person the turn acts as (ir sh): joining one going on, its own
	// person's, whoever's this input is.
	if d.Origin != nil {
		o := r.host.JoinedOrigin(to, *d.Origin)
		work.For = &o
	}
	// Managed processes handed to this agent via [name](ir:proc/<id>): attach a live snapshot
	// in <iridium> so the agent can inspect or take over immediately without extra lookups.
	if r.host.HasIR(to) {
		if pf, ok := r.facts.(ProcFacts); ok {
			seen := map[string]bool{}
			for _, m := range cw.Msgs {
				for _, pid := range assemble.ProcRefIDs(m.Body) {
					if seen[pid] || len(seen) >= 5 {
						continue
					}
					seen[pid] = true
					if ref, ok := pf.ProcRef(to, pid, work.For); ok {
						evs = append(evs, assemble.ProcTakeover(ref))
					}
				}
			}
		}
	}
	h := r.home(to)
	iw, keep := h.words(to, true, work, evs)
	sc := session.Call{Channel: ch, Seq: seq, From: d.From}
	in, text := h.give(iw, session.CallWords, &sc, r.compose.Channel(cw))
	id := session.NewInputID()
	var givenAt int64
	r.log.Given(func(at int64) { givenAt = at })
	addedInj := false
	if rec, err := json.Marshal(in.Record()); err == nil {
		if err := r.st.AddInjection(store.Injection{Session: to, Channel: ch, Input: id, Seq: seq, At: givenAt, Record: string(rec)}); err != nil {
			r.logf("relay: channel %s: keeping what %s was given: %v", ch, to, err)
		} else {
			addedInj = true
		}
	}
	// Whose it is, noted before it is given: the turn it begins or joins is (at most) theirs. None:
	// no one's (a subscription's event, a script's words), as a turn the agent begins itself.
	createdOrigin := false
	if d.Origin != nil {
		createdOrigin = r.host.NoteInput(to, id, *d.Origin)
	}
	// At work: it joins the turn, whatever channel it is at work for (kumo, 2026-12-07: each
	// message says its channel; it was queued till that turn's end, 2026-12-05), but one another
	// Iridium called (steer). Its words stay in the channel that began the turn (route.Of); this
	// channel it answers with message.create. The turn stays whose it was (server beginOrigin):
	// a guest's call joining is heard, and changes nothing of whose it is.
	line := r.endOf(to) // where its record is as it is given this
	// The call made before it is given: the turn that takes it is told as it is (route.Watch).
	c, createdCall, err := r.route.AddOrKeep(route.Call{Session: to, Input: id, Channel: ch, Seq: seq, Line: line, React: d.React != nil})
	if err != nil {
		r.logf("relay: channel %s: keeping the call of %s: %v", ch, to, err)
	}
	undoCall := c
	if !createdCall {
		undoCall = route.Call{}
	}
	// Iridium's own words: counted to the newest person's message it is given, else (payerOf)
	// the one it says it is for, its opener, else Iridium's own (system).
	payer := d.Origin
	if iridiums(d.From) && d.React == nil {
		person := d.Origin
		if p, ok := r.newestPerson(ch, me.Seen, seq); ok {
			person = &p
		}
		p := r.payerOf(to, person)
		payer = &p
	}
	sc = r.host.CallBy(sc, payer)
	// The computer list follows the same turn origin as ownWords, even
	// when the latest speaker pays for a greeting started by someone else.
	if p := work.For; p != nil && p.ID() != sc.Who {
		sc.ComputersFor = &session.CallPerson{ID: p.ID(), Name: p.Name}
	}
	_, queued, err := r.ss.SendAs(ctx, to, id, text.String(), sc, steer, imagesOf(runFiles, d.Images)...)
	if err != nil {
		if errors.Is(err, sessions.ErrUnanswered) {
			r.noteUnanswered(unansweredSend{session: to, input: id, channel: ch, seq: seq, origin: d.Link.Origin, err: err})
			return false, err
		}
		r.UndoSend(Sent{Session: to, Input: id, Call: undoCall, Origin: createdOrigin, Injection: addedInj}, err)
		if gone := (*session.FolderGoneError)(nil); errors.As(err, &gone) {
			r.folderGone(ch, to, gone.Path, d.Link.Origin)
			return false, nil
		}
		if ql := (*session.QuotaLimitError)(nil); errors.As(err, &ql) {
			r.quotaLimited(ch, to, seq, sc.Who, sc.Ir, ql, d.Link.Origin)
			return false, nil
		}
		if fault.Of(err).Is(fault.QuotaLimit) {
			msg := strings.TrimSpace(err.Error())
			r.logf("relay: channel %s: %s held by remote quota limit: %s", ch, to, msg)
			r.out.Failed([]string{ch}, to, msg, d.Link.Origin)
			return false, nil
		}
		return false, err
	}
	keep()
	if err := r.ledger.PutChannelLedger(to, ch, cl); err != nil {
		r.logf("relay: channel %s: keeping the ledger of %s: %v", ch, to, err)
	}
	if d.React != nil {
		r.seen(ch, to, upTo)
	} else {
		r.seen(ch, to, seq)
	}
	r.Chain.pass(ch, to, d.Link)
	return queued, nil
}

// GiveFiles makes the files of fs named in texts by their paths here (the lines of files given
// whole) those the agent of session to reads where it runs (home): here, as they are; at another
// Iridium, put there (putFiles).
func (r *Relay) GiveFiles(ctx context.Context, to string, fs []api.FileRef, texts ...*string) {
	r.home(to).files(ctx, to, fs, texts)
}

// putFiles is GiveFiles for an agent another Iridium runs (docs/link.md "会话接口"/"附件";
// farHome): each file put into its uploads there (sessions.PutFile, as a file uploaded on its
// page there), its line naming its path there. One that does not go there is named with why: a
// path here never goes to an agent there.
func (r *Relay) putFiles(ctx context.Context, to string, fs []api.FileRef, texts []*string) {
	done := map[string]bool{}
	for _, f := range fs {
		if f.Path == "" || done[f.Path] {
			continue
		}
		done[f.Path] = true
		line := assemble.Attachment(f.Path)
		if !slices.ContainsFunc(texts, func(t *string) bool { return strings.Contains(*t, line) }) {
			continue
		}
		name := files.CleanName(cmp.Or(f.Name, filepath.Base(f.Path)))
		there, err := r.putFar(ctx, to, name, f.Path)
		as := assemble.Attachment(there)
		if err != nil {
			r.logf("relay: %s: file %s not put there: %v", to, name, err)
			as = assemble.AttachmentNot(name, farWhy(err))
		}
		for _, t := range texts {
			*t = strings.ReplaceAll(*t, line, as)
		}
	}
}

// putFar puts file p here, as name, into the uploads of session to where it runs, in pieces
// (sessions.PutFile): its path there.
func (r *Relay) putFar(ctx context.Context, to, name, p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", files.ErrNotFile
	}
	// Its own time, past a call's: each piece's is its own (sessions' callTimeout).
	ctx = context.WithoutCancel(ctx)
	got, err := sessions.PutFile(ctx, r.ss, to, name, f, st.Size())
	if err != nil {
		return "", err
	}
	if got.Path == "" {
		return "", errors.New("no path there")
	}
	return got.Path, nil
}

// farWhy is why a file did not go to an agent another Iridium runs, as it is told: never an
// error's words here, which may name the path here.
func farWhy(err error) string {
	switch {
	case errors.Is(err, files.ErrTooLarge):
		return "文件过大"
	case fault.Of(err).Is(fault.PeerOld):
		return "本机 Iridium 版本过旧"
	case fault.Of(err).Is(fault.NodeSessionsDown):
		return "本机 Iridium 会话通道已断开"
	case errors.Is(err, sessions.ErrOffline):
		return "本机 Iridium 未连接"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, files.ErrNotFile):
		return "文件已不在"
	}
	return "上传失败"
}

// fileLine is a line that names a file by its path ("[附件] `path`", an agent's "[文件] `path`").
var fileLine = regexp.MustCompile("^\\[(?:附件|文件|file|attachment)\\] `([^`]+)`$")

// fileNames is text, said earlier as message seq, as an agent is given it among what it has not
// read (kumo, 2026-11-16): its files by their names alone, not their paths, so that one it was
// not called by does not go and read them; each name says its message, where message.get has
// it whole (kumo, 2026-12-08). The message that calls an agent keeps them (Deliver's said), and
// so do its author's right before it (wordsOf.Run, filesWhole).
func fileNames(text string, files []api.FileRef, seq int64) string {
	var names []string
	var kept []string
	for _, l := range strings.Split(text, "\n") {
		if m := fileLine.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			names = append(names, filepath.Base(m[1]))
			continue
		}
		kept = append(kept, l)
	}
	for _, f := range files {
		if n := cmp.Or(f.Name, filepath.Base(f.Path)); n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	out := strings.TrimSpace(strings.Join(kept, "\n"))
	if len(names) == 0 {
		return out
	}
	at := fmt.Sprintf("，#%d", seq)
	for i := range names {
		names[i] += at
	}
	return strings.TrimSpace(out + "\n（附件：" + strings.Join(names, "、") + "）")
}

// filesWhole is text as the message that calls an agent gives it: each of its files' path on a
// line of its own after the words (files.Service.Message), those it names already left as they
// are.
func filesWhole(text string, files []api.FileRef) string {
	var lines []string
	for _, f := range files {
		if f.Path == "" || strings.Contains(text, "`"+f.Path+"`") {
			continue
		}
		lines = append(lines, assemble.Attachment(f.Path))
	}
	if len(lines) == 0 {
		return text
	}
	att := strings.Join(lines, "\n")
	if strings.TrimSpace(text) == "" {
		return att
	}
	return text + "\n\n" + att
}

// imagesOf puts earlier attachments before the calling message's own images,
// within the size limit for one message.
func imagesOf(fs []api.FileRef, have []agent.Image) []agent.Image {
	total := 0
	for _, img := range have {
		total += len(img.Data)
	}
	var out []agent.Image
	for _, f := range fs {
		if f.Kind != api.FileKindImage || f.Path == "" {
			continue
		}
		if img, ok := files.ForAgent(f.Path); ok && total+len(img.Data) <= files.MaxImageBytes {
			out = append(out, img)
			total += len(img.Data)
		}
	}
	return append(out, have...)
}

// Counts: session's agent, a member of a channel, is one it gives messages to: unless its
// session is in the archive (it is passed over until it is shown again) or gone. One archived
// for its folder gone counts: woken, the channel says why it is not (Deliver).
func (r *Relay) Counts(session string) bool {
	if counts, far := r.host.FarCounts(session); far {
		return counts
	}
	st, err := r.ss.State(session)
	return err == nil && (!st.Archived || st.Gone)
}

// seen: session's agent was given channel ch up to message seq; the pages are told.
func (r *Relay) seen(ch, session string, seq int64) {
	r.log.Seen(ch, session, seq)
	r.host.ReadsChanged(ch)
}

// ScriptTriggers are what script x is set off by.
func ScriptTriggers(x store.Script) []api.Trigger {
	var on []api.Trigger
	_ = json.Unmarshal([]byte(x.Triggers), &on)
	if on == nil {
		on = []api.Trigger{}
	}
	return on
}

// folderGone says in channel ch that agent to's folder is gone, as its error line.
func (r *Relay) folderGone(ch, to, path, origin string) {
	r.logf("relay: channel %s: %s not woken: its folder %s is gone", ch, to, path)
	r.out.Failed([]string{ch}, to, (&session.FolderGoneError{Path: path}).Error(), origin)
}

// quotaLimited reports a Master quota-limit refusal in channel ch and schedules automatic
// continuation on recovery using the same ledger.Back mechanism as provider quota limits.
func (r *Relay) quotaLimited(ch, to string, seq int64, payerWho, payerVia string, ql *session.QuotaLimitError, origin string) {
	r.logf("relay: channel %s: %s held by quota limit: %s", ch, to, ql.Error())
	r.out.Failed([]string{ch}, to, ql.Error(), origin)
	if ql.UnlockAt > 0 {
		if _, far := r.host.Far(to); !far && r.log.In(ch, to) {
			r.saveQuotaLimitBack(to, ch, seq, ql.UnlockAt, payerWho, payerVia)
		}
	}
}

// Sent names the delivery state recorded before SendAs that rolls back only when delivery
// definitely did not leave this node.
type Sent struct {
	Session   string
	Input     string
	Call      route.Call
	Origin    bool
	Injection bool
	Channel   string
	Seq       int64
	Marked    []string
}

// UndoSend rolls back s when err is a definite failure before the peer received the request. When
// err wraps sessions.ErrUnanswered, the peer may still accept and run the input, so the call,
// input origin, injection and channel message stay intact for late notices.
func (r *Relay) UndoSend(s Sent, err error) bool {
	if err == nil || errors.Is(err, sessions.ErrUnanswered) {
		return false
	}
	if s.Call.ID != 0 && r.route != nil {
		r.route.Drop(s.Call)
	}
	if s.Origin && s.Input != "" && r.host != nil {
		r.host.UnnoteInput(s.Input)
	}
	if s.Injection && s.Input != "" && r.st != nil {
		if derr := r.st.RemoveInjection(s.Session, s.Input); derr != nil {
			r.logf("relay: forgetting what %s was not given (%s): %v", s.Session, s.Input, derr)
		}
	}
	if s.Seq != 0 && s.Channel != "" {
		if r.log != nil {
			r.log.Unsay(s.Channel, s.Seq)
		}
		if r.host != nil {
			r.host.Unnames(s.Channel, s.Seq, s.Marked)
		}
	}
	return true
}

type unansweredSend struct {
	session  string
	input    string
	channel  string
	seq      int64
	origin   string
	err      error
	checking bool
}

// NoteUnansweredInput records an input whose delivery over Link returned sessions.ErrUnanswered so
// ObserveState can clean up its origin if the peer later reports idle without that input.
func (r *Relay) NoteUnansweredInput(session, input string, err error) {
	r.noteUnanswered(unansweredSend{session: session, input: input, err: err})
}

func (r *Relay) noteUnanswered(u unansweredSend) {
	if u.session == "" || u.input == "" {
		return
	}
	r.unansweredMu.Lock()
	defer r.unansweredMu.Unlock()
	if r.unanswered == nil {
		r.unanswered = map[string][]unansweredSend{}
	}
	for i := range r.unanswered[u.session] {
		if r.unanswered[u.session][i].input == u.input {
			r.unanswered[u.session][i] = u
			return
		}
	}
	r.unanswered[u.session] = append(r.unanswered[u.session], u)
}

func (r *Relay) clearUnanswered(session, input string) {
	if session == "" || input == "" {
		return
	}
	r.unansweredMu.Lock()
	defer r.unansweredMu.Unlock()
	if len(r.unanswered[session]) == 0 {
		return
	}
	next := slices.DeleteFunc(r.unanswered[session], func(u unansweredSend) bool { return u.input == input })
	if len(next) == 0 {
		delete(r.unanswered, session)
	} else {
		r.unanswered[session] = next
	}
}

// reconcileUnanswered verifies inputs whose SendAs returned sessions.ErrUnanswered by asking the
// peer for each specific input's state (off the reader goroutine, via r.answers) instead of
// treating a single idle SessionState snapshot as proof of non-delivery (#116).
func (r *Relay) reconcileUnanswered(st api.SessionState) {
	checker, ok := r.host.(interface {
		InputState(ctx context.Context, session, input string) (string, error)
	})
	if !ok {
		return
	}
	r.unansweredMu.Lock()
	list := r.unanswered[st.ID]
	if len(list) == 0 {
		r.unansweredMu.Unlock()
		return
	}
	var toCheck []unansweredSend
	var toDrop []string
	for i := range list {
		u := &list[i]
		if slices.ContainsFunc(st.Queue, func(q api.Queued) bool { return q.ID == u.input }) {
			continue
		}
		if r.inputBound(st.ID, u.input) {
			toDrop = append(toDrop, u.input)
			continue
		}
		if u.checking {
			continue
		}
		u.checking = true
		toCheck = append(toCheck, *u)
	}
	r.unansweredMu.Unlock()
	for _, in := range toDrop {
		r.clearUnanswered(st.ID, in)
	}
	if len(toCheck) == 0 {
		return
	}
	sid := st.ID
	r.answers.add(sid, func() {
		for _, u := range toCheck {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			state, err := checker.InputState(ctx, sid, u.input)
			cancel()
			r.finishUnansweredCheck(u, state, err)
		}
	})
}

func (r *Relay) inputBound(sid, input string) bool {
	if r.route != nil {
		if c, ok := r.route.OpenInput(sid, input); ok && c.Turn != "" {
			return true
		}
	}
	if r.st != nil {
		if saved, ok := r.st.InputCall(sid, input); ok && saved.Turn != "" {
			return true
		}
	}
	return false
}

func (r *Relay) finishUnansweredCheck(u unansweredSend, state string, err error) {
	r.unansweredMu.Lock()
	list := r.unanswered[u.session]
	idx := slices.IndexFunc(list, func(x unansweredSend) bool { return x.input == u.input })
	if idx < 0 {
		r.unansweredMu.Unlock()
		return
	}
	cur := list[idx]
	cur.checking = false
	if r.inputBound(u.session, u.input) || (err == nil && state == "accepted") {
		list = slices.Delete(list, idx, idx+1)
		if len(list) == 0 {
			delete(r.unanswered, u.session)
		} else {
			r.unanswered[u.session] = list
		}
		r.unansweredMu.Unlock()
		return
	}
	if err != nil || state != "absent" {
		list[idx] = cur
		r.unansweredMu.Unlock()
		return
	}
	list = slices.Delete(list, idx, idx+1)
	if len(list) == 0 {
		delete(r.unanswered, u.session)
	} else {
		r.unanswered[u.session] = list
	}
	r.unansweredMu.Unlock()

	var openCall route.Call
	hasOpen := false
	if r.route != nil {
		openCall, hasOpen = r.route.OpenInput(u.session, u.input)
		if hasOpen {
			if openCall.Turn != "" {
				return
			}
			r.route.Drop(openCall)
		}
	}
	// Keep the per-UUID input origin (pruned after 24h by pruneInputOrigins) so a late notice
	// never loses the sender's identity.
	if r.st != nil {
		if derr := r.st.RemoveInjection(u.session, u.input); derr != nil {
			r.logf("relay: forgetting unanswered input %s of %s: %v", u.input, u.session, derr)
		}
	}
	ch, seq := u.channel, u.seq
	if hasOpen {
		ch = cmp.Or(ch, openCall.Channel)
		if seq == 0 {
			seq = openCall.Seq
		}
	}
	if ch != "" && seq > 0 && r.log != nil && r.log.In(ch, u.session) {
		why := u.err
		if why == nil {
			why = sessions.ErrUnanswered
		}
		r.undelivered(ch, seq, r.log.ShownIn(ch, u.session), why, u.origin)
	}
}
