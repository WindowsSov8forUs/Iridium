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

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/deliver"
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
	for _, m := range ms {
		if m.Agent() {
			by[m.Session] = m
			if r.Counts(m.Session) {
				out = append(out, deliver.Agent{Session: m.Session, Member: m.Member, Call: m.Shown(), Platform: r.Platform(m.Member), On: m.On()})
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

// ErrNoMention refuses an agent's ir: its words mention, by <at>, no member of the channel
// (docs/inputs.md "@"); its error lists the members' names.
var ErrNoMention = errors.New("no such member")

// Wakes are the agents of ch a message with words text wakes (deliver.Route), said by from,
// whose turn (an agent's, a script's) stands at l in the channel's run. Whom it names is read from
// its mentions (named: an agent's <at> elements alone, a person's plain "@name" too); a person's
// that names people and no agent wakes none. A person's
// begins a run and wakes whom the rules give it; past MaxHops in a row, or MaxIdle of words
// alone, nobody is woken. limit: someone was to be woken and nobody is, for the limit reached (0:
// none was).
func (r *Relay) Wakes(text string, from deliver.From, l Link, list []deliver.Agent) (wake, named []string, texts map[string][]api.Trigger, limit int) {
	d := deliver.Route(text, r.named(text, from.Session == "", list), from, list)
	// A person's words that name a person and no agent are said to that person: no agent's
	// subscription wakes it (kumo, 2026-12-07: "@麻婆豆腐 …" woke the agent that hears kumo).
	if from.Session == "" && !from.Quiet && len(d.Named) == 0 && len(d.Wake) > 0 && r.host.NamesPerson(text) {
		return nil, nil, nil, 0
	}
	if !Passes(from) || len(d.Wake) == 0 || (l.Hop < deliver.MaxHops && l.Idle < deliver.MaxIdle) {
		return d.Wake, d.Named, d.Texts, 0
	}
	if l.Hop >= deliver.MaxHops {
		return nil, d.Named, nil, deliver.MaxHops
	}
	return nil, d.Named, nil, -deliver.MaxIdle
}

// errTooFar refuses an agent's ir: limit agents in a row passed the message on (a negative
// limit: that many with words alone).
func errTooFar(limit int) error {
	if limit < 0 {
		return fmt.Errorf("%w: agents have woken one another %d times in a row with words alone; paused till a person goes on (继续)", session.ErrBadRequest, -limit)
	}
	return fmt.Errorf("%w: agents have woken one another %d times in a row; paused till a person goes on (继续)", session.ErrBadRequest, limit)
}

// Stopped says in channel ch that message seq was not passed on: limit agents in a row had (a
// negative limit: that many with words alone). A person goes on with 继续 (goOn).
func (r *Relay) Stopped(ch string, seq int64, limit int, origin string) {
	text, ev := fmt.Sprintf("已连续协作 %d 轮，已暂停 #%d", limit, seq), &channel.Event{Type: "stopped", Seq: seq, Count: limit}
	if limit < 0 {
		text, ev.Count, ev.Reason = fmt.Sprintf("已连续 %d 轮只有对话，已暂停 #%d", -limit, seq), -limit, "idle"
	}
	r.out.Happened(ch, satori.User{}, text, origin, ev)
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
	if st, err := r.ss.State(to); err == nil && st.Gone {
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
			call.Quote, callFiles = m.D.Quote, m.D.Files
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
	}
	// The computers of the person the turn acts as (ir sh): joining one going on, the lesser of
	// its and this input's.
	if d.Origin != nil {
		o := r.host.JoinedOrigin(to, *d.Origin)
		work.For = &o
	}
	h := r.home(to)
	iw, keep := h.words(to, true, work, evs)
	sc := session.Call{Channel: ch, Seq: seq, From: d.From}
	in, text := h.give(iw, session.CallWords, &sc, r.compose.Channel(cw))
	id := session.NewInputID()
	var givenAt int64
	r.log.Given(func(at int64) { givenAt = at })
	if rec, err := json.Marshal(in.Record()); err == nil {
		if err := r.st.AddInjection(store.Injection{Session: to, Channel: ch, Input: id, Seq: seq, At: givenAt, Record: string(rec)}); err != nil {
			r.logf("relay: channel %s: keeping what %s was given: %v", ch, to, err)
		}
	}
	// Whose it is, noted before it is given: the turn it begins or joins is (at most) theirs. None:
	// no one's (a subscription's event, a script's words), as a turn the agent begins itself.
	if d.Origin != nil {
		r.host.NoteInput(to, id, *d.Origin)
	}
	// At work: it joins the turn, whatever channel it is at work for (kumo, 2026-12-07: each
	// message says its channel; it was queued till that turn's end, 2026-12-05), but one another
	// Iridium called (steer). Its words stay in the channel that began the turn (route.Of); this
	// channel it answers with message.create. The turn is whose both are (the lesser, server
	// turnOrigin): a guest's call joining makes it a guest's.
	line := r.endOf(to) // where its record is as it is given this
	// The call made before it is given: the turn that takes it is told as it is (route.Watch).
	c, err := r.route.Add(route.Call{Session: to, Input: id, Channel: ch, Seq: seq, Line: line, React: d.React != nil})
	if err != nil {
		r.logf("relay: channel %s: keeping the call of %s: %v", ch, to, err)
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
		r.route.Drop(c)
		r.host.UnnoteInput(id)
		// Not given: not kept as given.
		if err := r.st.RemoveInjection(to, id); err != nil {
			r.logf("relay: channel %s: forgetting what %s was not given: %v", ch, to, err)
		}
		if gone := (*session.FolderGoneError)(nil); errors.As(err, &gone) {
			r.folderGone(ch, to, gone.Path, d.Link.Origin)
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
	case errors.Is(err, sessions.ErrOlder):
		return "本机 Iridium 版本过旧"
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

// imagesOf are the images of files Claude can see, before those it has (the call's own), all of
// them within the bytes one message carries.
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
		if img, ok := files.ForClaude(f.Path); ok && total+len(img.Data) <= files.MaxImageBytes {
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
