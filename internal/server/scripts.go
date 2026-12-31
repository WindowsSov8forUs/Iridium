package server

// The channels' scripts (docs/channels.md "脚本"): each channel's IR (Iridium itself) keeps
// scripts, command lines it runs at the host, in the channel's folder, when one of their
// triggers fires: a message, a command, a time, a line of the channel's own. What a script
// prints is said in the channel under its name; with ir (IRIDIUM_SCRIPT) it says what it likes
// as itself. Its words wake only the agents they name, and go on the run that set it off: they
// go no further than it may (deliver.MaxIdle).

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/cmdline"
	"github.com/kumoSleeping/iridium/internal/cron"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// HeaderScript: the script of a channel the local ir runs in ("<channel>/<name>"), as Iridium
// set IRIDIUM_SCRIPT for it.
const HeaderScript = "X-Iridium-Script"

// Limits of a script.
const (
	ScriptTimeout = 60 * time.Second
	scriptOutMax  = 16 << 10
	scriptErrMax  = 4 << 10
	scriptSayMax  = 4000
	scriptRunMax  = 4000
)

func (s *Server) scriptRoutes(mux *http.ServeMux) {
	// A guest of the channel reads its commands and their runs; it adds, changes and runs none
	// (they run on the host).
	mux.HandleFunc("GET /v1/internal/actors", s.nonGuestOr(func(c caller, _ *http.Request) bool { return s.canAdmin(c) }, s.actorsGet))
	mux.HandleFunc("GET /v1/internal/channels/{id}/scripts", s.nonGuestOr(s.guestHere, s.scriptsGet))
	mux.HandleFunc("POST /v1/internal/channels/{id}/scripts", s.nonGuestOnly(s.scriptAdd))
	mux.HandleFunc("PATCH /v1/internal/channels/{id}/scripts/{name}", s.nonGuestOnly(s.scriptPatch))
	mux.HandleFunc("DELETE /v1/internal/channels/{id}/scripts/{name}", s.nonGuestOnly(s.scriptRemove))
	mux.HandleFunc("GET /v1/internal/channels/{id}/scripts/{name}/runs", s.nonGuestOr(s.guestHere, s.scriptRunsGet))
	mux.HandleFunc("POST /v1/internal/channels/{id}/scripts/{name}/run", s.nonGuestOnly(s.scriptTry))
}

// ---- the API ----

// scriptChannel is the channel of a request on its scripts: one c sees and is in (a person of
// it, or an agent of it).
func (s *Server) scriptChannel(w http.ResponseWriter, r *http.Request) (caller, string, bool) {
	c := callerOf(r)
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return c, "", false
	}
	if err := s.inChannel(c, ch); err != nil {
		s.error(w, r, err)
		return c, "", false
	}
	return c, ch, true
}

func (s *Server) scriptsGet(w http.ResponseWriter, r *http.Request) {
	if s.nodeChannel(w, r, "scripts") {
		return
	}
	_, ch, ok := s.scriptChannel(w, r)
	if !ok {
		return
	}
	xs, err := s.st.Scripts(ch)
	if err != nil {
		s.error(w, r, err)
		return
	}
	out := []api.Script{}
	for _, x := range xs {
		o := s.scriptOut(x)
		o.Run = s.MaskText(o.Run) // a secret written in it shown to none
		if o.Last != nil {
			o.Last.Out, o.Last.Err = s.MaskText(o.Last.Out), s.MaskText(o.Last.Err)
		}
		out = append(out, o)
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) scriptRunsGet(w http.ResponseWriter, r *http.Request) {
	if s.nodeChannel(w, r, "scripts/"+url.PathEscape(r.PathValue("name"))+"/runs") {
		return
	}
	_, ch, ok := s.scriptChannel(w, r)
	if !ok {
		return
	}
	x, ok := s.scriptFound(w, r, ch, r.PathValue("name"))
	if !ok {
		return
	}
	runs, err := s.st.ScriptRuns(ch, x.Name, store.ScriptRunsKept)
	if err != nil {
		s.error(w, r, err)
		return
	}
	out := []api.ScriptRun{}
	for _, run := range runs {
		o := runOut(run)
		o.Out, o.Err = s.MaskText(o.Out), s.MaskText(o.Err)
		out = append(out, o)
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) scriptFound(w http.ResponseWriter, r *http.Request, ch, name string) (store.Script, bool) {
	x, ok, err := s.st.Script(ch, name)
	if err != nil {
		s.error(w, r, err)
		return x, false
	}
	if !ok {
		refuse(w, fault.NoSuchScript, "no script "+name+" in the channel")
		return x, false
	}
	return x, true
}

func (s *Server) scriptAdd(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel: asked there, its to allow (nodeChannel).
	if s.nodeChannel(w, r, "scripts") {
		return
	}
	c, ch, ok := s.scriptChannel(w, r)
	if !ok {
		return
	}
	var req api.NewScript
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.scriptHere(ch); err != nil {
		refuse(w, fault.BadRequest, err.Error())
		return
	}
	if !req.Color.Normalize() {
		s.error(w, r, errColor)
		return
	}
	x := store.Script{Channel: ch, Color: string(req.Color), Name: strings.TrimSpace(req.Name), Run: strings.TrimSpace(req.Run), Enabled: req.Enabled == nil || *req.Enabled}
	on, err := s.cleanTriggers(req.On, x.Name)
	if err == nil {
		err = checkScript(x)
	}
	if err != nil {
		scriptOnFault(w, err)
		return
	}
	x.Triggers = encodeTriggers(on)
	by := s.scriptBy(c)
	x.Made, x.Changed = by, by
	if err := s.st.AddScript(x); errors.Is(err, store.ErrScriptTaken) {
		refuse(w, fault.NameTaken, err.Error())
		return
	} else if err != nil {
		s.error(w, r, err)
		return
	}
	s.tellMembers(c, ch, fmt.Sprintf("添加了命令「%s」", x.Name), channel.Event{Type: "script", Name: x.Name, What: []string{"add"}})
	s.scriptsChanged(ch)
	x, _, _ = s.st.Script(ch, x.Name)
	out := s.scriptOut(x)
	out.Warn = s.loops(ch, s.scriptMember(x.Name))
	reply(w, http.StatusOK, out)
}

func (s *Server) scriptPatch(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel: asked there, its to allow (nodeChannel).
	if s.nodeChannel(w, r, "scripts/"+url.PathEscape(r.PathValue("name"))) {
		return
	}
	c, ch, ok := s.scriptChannel(w, r)
	if !ok {
		return
	}
	x, ok := s.scriptFound(w, r, ch, r.PathValue("name"))
	if !ok {
		return
	}
	var p api.ScriptPatch
	if !readJSON(w, r, &p) {
		return
	}
	was := x
	var what []string
	set := func(field string, dst *string, v *string) {
		if v != nil && strings.TrimSpace(*v) != *dst {
			*dst = strings.TrimSpace(*v)
			what = append(what, field)
		}
	}
	set("name", &x.Name, p.Name)
	set("run", &x.Run, p.Run)
	if p.On != nil {
		on, err := s.cleanTriggers(*p.On, x.Name)
		if err != nil {
			scriptOnFault(w, err)
			return
		}
		if t := encodeTriggers(on); t != x.Triggers {
			x.Triggers = t
			what = append(what, "on")
		}
	}
	if p.Enabled != nil && *p.Enabled != x.Enabled {
		x.Enabled = *p.Enabled
		what = append(what, cond(x.Enabled, "enabled", "disabled"))
	}
	// Its colour alone is no change of
	// what it does: no line in the channel, who changed it last as it was.
	if p.Color != nil {
		if !p.Color.Normalize() {
			s.error(w, r, errColor)
			return
		}
		if string(*p.Color) != x.Color {
			x.Color = string(*p.Color)
			if len(what) == 0 {
				if err := s.st.PutScript(was.Name, x); err != nil {
					s.error(w, r, err)
					return
				}
				s.scriptsChanged(ch)
				reply(w, http.StatusOK, s.scriptOut(x))
				return
			}
		}
	}
	if len(what) == 0 {
		reply(w, http.StatusOK, s.scriptOut(x))
		return
	}
	if err := checkScript(x); err != nil {
		refuse(w, fault.BadRequest, err.Error())
		return
	}
	x.Changed, x.ChangedAt = s.scriptBy(c), time.Now().UnixMilli()
	if err := s.st.PutScript(was.Name, x); errors.Is(err, store.ErrScriptTaken) {
		refuse(w, fault.NameTaken, err.Error())
		return
	} else if err != nil {
		s.error(w, r, err)
		return
	}
	text := fmt.Sprintf("修改了命令「%s」", x.Name)
	switch {
	case slices.Equal(what, []string{"enabled"}):
		text = fmt.Sprintf("启用了命令「%s」", x.Name)
	case slices.Equal(what, []string{"disabled"}):
		text = fmt.Sprintf("停用了命令「%s」", x.Name)
	case slices.Contains(what, "name"):
		text = fmt.Sprintf("把命令「%s」改名为「%s」", was.Name, x.Name)
	}
	s.tellMembers(c, ch, text, channel.Event{Type: "script", Name: x.Name, From: cond(was.Name != x.Name, was.Name, ""), What: what})
	s.scriptsChanged(ch)
	x, _, _ = s.st.Script(ch, x.Name)
	out := s.scriptOut(x)
	out.Warn = s.loops(ch, s.scriptMember(x.Name))
	reply(w, http.StatusOK, out)
}

func cond[T any](ok bool, a, b T) T {
	if ok {
		return a
	}
	return b
}

func (s *Server) removeScript(ch, name string) error {
	if _, err := s.st.RemoveScript(ch, name); err != nil {
		return err
	}
	s.dropActorAccess(s.scriptAccessID(ch, name))
	k := scriptKey(ch, name)
	s.scripts.mu.Lock()
	defer s.scripts.mu.Unlock()
	delete(s.scripts.next, k)
	for _, stop := range s.scripts.active[k] {
		stop()
	}
	return nil
}

func (s *Server) scriptRemove(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel: asked there, its to allow (nodeChannel).
	if s.nodeChannel(w, r, "scripts/"+url.PathEscape(r.PathValue("name"))) {
		return
	}
	c, ch, ok := s.scriptChannel(w, r)
	if !ok {
		return
	}
	x, ok := s.scriptFound(w, r, ch, r.PathValue("name"))
	if !ok {
		return
	}
	if err := s.removeScript(ch, x.Name); err != nil {
		s.error(w, r, err)
		return
	}
	s.tellMembers(c, ch, fmt.Sprintf("删除了命令「%s」", x.Name), channel.Event{Type: "script", Name: x.Name, What: []string{"remove"}})
	s.scriptsChanged(ch)
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// scriptTry runs a script now, by hand, and answers with what the run did.
func (s *Server) scriptTry(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel: asked there, its to allow (nodeChannel).
	if s.nodeChannel(w, r, "scripts/"+url.PathEscape(r.PathValue("name"))+"/run") {
		return
	}
	c, ch, ok := s.scriptChannel(w, r)
	if !ok {
		return
	}
	x, ok := s.scriptFound(w, r, ch, r.PathValue("name"))
	if !ok {
		return
	}
	var req api.ScriptTry
	if r.ContentLength > 0 && !readJSON(w, r, &req) {
		return
	}
	who := s.satoriUser(c)
	run := s.runScript(x, scriptJob{trigger: "hand", text: req.Text, member: s.readerOf(c), name: who.Name, lk: s.relay.Chain.Of(ch, ""), caller: &c})
	reply(w, http.StatusOK, runOut(run))
}

// scriptHere: scripts run at the host, in the channel's folder; a channel of another computer
// has none.
func (s *Server) scriptHere(ch string) error {
	st, err := s.ss.State(ch)
	if err != nil {
		return err
	}
	if st.Computer != "" {
		return errScriptAway
	}
	return nil
}

var errScriptAway = fault.New(fault.ScriptAway, "scripts run at the host: this channel's folder is at another computer")

// checkScript: a script's own fields are as they may be.
func checkScript(x store.Script) error {
	switch {
	case !deliver.ValidNick(x.Name):
		return errors.New("name: letters, digits, _ and -, at most 32")
	case x.Run == "":
		return errors.New("run: the command line to run")
	case utf8.RuneCountInString(x.Run) > scriptRunMax:
		return fmt.Errorf("run: at most %d characters", scriptRunMax)
	}
	return nil
}

// cleanTriggers checks a script's subscriptions (channel.CleanOn): at least one.
func (s *Server) cleanTriggers(on []api.Trigger, name string) ([]api.Trigger, error) {
	if len(on) == 0 {
		return nil, fmt.Errorf("%w: at least one; %s", channel.ErrOn, channel.OnKinds(s.scriptMember(name)))
	}
	return s.ch.CleanOn(on, s.scriptMember(name))
}

// scriptOnFault answers with what is wrong with a script's subscriptions or fields.
func scriptOnFault(w http.ResponseWriter, err error) {
	if placeError(w, err) {
		return // an id written short: 422 bad_id
	}
	if errors.Is(err, channel.ErrOn) {
		refuse(w, fault.BadOn, err.Error())
		return
	}
	refuse(w, fault.BadRequest, err.Error())
}

func encodeTriggers(on []api.Trigger) string {
	b, _ := json.Marshal(on)
	return string(b)
}

func triggersOf(x store.Script) []api.Trigger {
	var on []api.Trigger
	_ = json.Unmarshal([]byte(x.Triggers), &on)
	if on == nil {
		on = []api.Trigger{}
	}
	return on
}

// scriptBy is who c is, as a script keeps who made or changed it: an agent with its session,
// model.
func (s *Server) scriptBy(c caller) string {
	by := api.ScriptBy{Who: s.opener(c), Limited: c.Limited, Member: s.readerOf(c), Name: s.satoriUser(c).Name, At: time.Now().UnixMilli()}
	if c.session != "" {
		by.Member, by.Session, by.Nick = ident.AgentOf(s.self, c.session), c.session, s.ch.Shown(c.session)
		by.Name = by.Nick
		if st, err := s.ss.State(c.session); err == nil {
			by.Model = cmp.Or(st.Model, st.Pick)
		}
	}
	b, _ := json.Marshal(by)
	return string(b)
}

func byOf(raw string) api.ScriptBy {
	var by api.ScriptBy
	_ = json.Unmarshal([]byte(raw), &by)
	return by
}

func (s *Server) scriptOut(x store.Script) api.Script {
	out := api.Script{Channel: x.Channel, Name: x.Name, Run: x.Run, On: triggersOf(x), Enabled: x.Enabled, Color: api.Color(x.Color), Made: byOf(x.Made), Changed: byOf(x.Changed)}
	if out.Made.At == 0 {
		out.Made.At = x.CreatedAt
	}
	if out.Changed.At == 0 {
		out.Changed.At = x.ChangedAt
	}
	if runs, err := s.st.ScriptRuns(x.Channel, x.Name, 1); err == nil && len(runs) > 0 {
		r := runOut(runs[0])
		out.Last = &r
	}
	return out
}

func runOut(r store.ScriptRun) api.ScriptRun {
	return api.ScriptRun{ID: r.ID, At: r.At, Ms: r.Ms, Trigger: r.Trigger, Seq: r.Seq, Code: r.Code, Said: r.Said, Out: r.Out, Err: r.Err}
}

// scriptsChanged: channel ch's scripts changed, or ran; the pages that show them read them
// again (the carried state "scripts:<channel>").
func (s *Server) scriptsChanged(string) {
	s.hub.Set("scripts", s.scriptsSeq.Add(1))
}

// ---- what runs them ----

// scriptJob is what a run of a script is given: what fired it (trigger) and the message that
// did (seq, its words text, said by member under name), the arguments of a command, the event
// of a line, and where on the channel's run it goes (lk).
type scriptJob struct {
	trigger  string
	seq      int64
	text     string
	member   string
	name     string
	args     string
	event    *channel.Event
	lk       relay.Link
	caller   *caller
	scriptID string
	pid      int
}

// scriptRuns keeps one run of a script at a time, and at most one waiting behind it: the
// latest (the ones between are dropped). links: the run each script running now goes on.
type scriptRuns struct {
	active  map[string]map[*scriptJob]context.CancelFunc
	mu      sync.Mutex
	busy    map[string]bool
	next    map[string]*scriptJob
	links   map[string]relay.Link
	running map[string]caller    // scriptKey -> active caller whose permissions this run uses
	woken   map[string]string    // woken agent sessionID -> scriptKey
	cron    map[string]time.Time // the minute each script's cron last fired
}

func scriptKey(ch, name string) string { return ch + "\x00" + strings.ToLower(name) }

// fire runs x for j, now or after the run of it going on.
func (s *Server) fire(x store.Script, j scriptJob) {
	k := scriptKey(x.Channel, x.Name)
	r := &s.scripts
	r.mu.Lock()
	if r.busy == nil {
		r.busy, r.next = map[string]bool{}, map[string]*scriptJob{}
	}
	if r.busy[k] {
		r.next[k] = &j
		r.mu.Unlock()
		return
	}
	r.busy[k] = true
	r.mu.Unlock()
	go func() {
		for {
			s.runScript(x, j)
			r.mu.Lock()
			n := r.next[k]
			delete(r.next, k)
			if n == nil {
				delete(r.busy, k)
				r.mu.Unlock()
				return
			}
			r.mu.Unlock()
			j = *n
			cur, ok, err := s.st.Script(x.Channel, x.Name)
			if err != nil || !ok || !cur.Enabled {
				r.mu.Lock()
				delete(r.busy, k)
				r.mu.Unlock()
				return
			}
			x = cur
		}
	}()
}

// runScript runs x for j: in the channel's folder, given j as JSON on its standard input and
// in IR_* variables; what it prints, if it ends well, is said in the channel. What the run did
// is kept.
func (s *Server) runScript(x store.Script, j scriptJob) store.ScriptRun {
	run := store.ScriptRun{Channel: x.Channel, Name: x.Name, At: time.Now().UnixMilli(), Trigger: j.trigger, Seq: j.seq}
	keep := func() store.ScriptRun {
		run.Ms = time.Now().UnixMilli() - run.At
		id, err := s.st.AddScriptRun(run)
		if err != nil {
			s.logf("server: script %s of %s: keeping its run: %v", x.Name, x.Channel, err)
		}
		run.ID = id
		s.scriptsChanged(x.Channel)
		return run
	}
	st, err := s.ss.State(x.Channel)
	if err != nil {
		run.Code, run.Err = -1, err.Error()
		return keep()
	}
	if st.Computer != "" {
		run.Code, run.Err = -1, errScriptAway.Error()
		return keep()
	}
	holder := s.scriptJobCaller(x, j)
	if !s.mayRunHostScript(holder) {
		run.Code, run.Err = -1, "no host shell permission"
		return keep()
	}
	k := scriptKey(x.Channel, x.Name)
	s.scripts.mu.Lock()
	if s.scripts.links == nil {
		s.scripts.links = map[string]relay.Link{}
	}
	if s.scripts.running == nil {
		s.scripts.running = map[string]caller{}
	}
	s.scripts.links[k] = j.lk
	s.scripts.running[k] = holder
	s.scripts.mu.Unlock()
	s.scriptsChanged(x.Channel)
	defer func() {
		s.scripts.mu.Lock()
		delete(s.scripts.links, k)
		delete(s.scripts.running, k)
		s.scripts.mu.Unlock()
		s.scriptsChanged(x.Channel)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), ScriptTimeout)
	j.scriptID = x.Channel + "/" + x.Name
	s.scripts.mu.Lock()
	if s.scripts.active == nil {
		s.scripts.active = map[string]map[*scriptJob]context.CancelFunc{}
	}
	if s.scripts.active[k] == nil {
		s.scripts.active[k] = map[*scriptJob]context.CancelFunc{}
	}
	s.scripts.active[k][&j] = cancel
	s.scripts.mu.Unlock()
	defer func() {
		cancel()
		s.scripts.mu.Lock()
		delete(s.scripts.active[k], &j)
		if len(s.scripts.active[k]) == 0 {
			delete(s.scripts.active, k)
		}
		s.scripts.mu.Unlock()
	}()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", x.Run)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", x.Run)
	}
	cmd.Dir = st.Cwd
	if fi, err := os.Stat(cmd.Dir); err != nil || !fi.IsDir() {
		cmd.Dir, _ = os.UserHomeDir()
	}
	cmd.WaitDelay = 2 * time.Second
	env := agent.CleanEnv(os.Environ())
	if exe, err := os.Executable(); err == nil {
		env = agent.SetEnv(env, "PATH", filepath.Dir(exe)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	for _, kv := range [][2]string{
		{"IRIDIUM_SCRIPT", x.Channel + "/" + x.Name},
		{"IRIDIUM_CHANNEL", x.Channel},
		{"IR_TRIGGER", j.trigger},
		{"IR_SEQ", fmt.Sprint(j.seq)},
		{"IR_TEXT", j.text},
		{"IR_FROM", j.name},
		{"IR_FROM_ID", j.member},
		{"IR_ARGS", j.args},
	} {
		env = agent.SetEnv(env, kv[0], kv[1])
	}
	cmd.Env = env
	in := map[string]any{"trigger": j.trigger, "channel": x.Channel, "script": x.Name}
	if j.seq != 0 || j.text != "" {
		in["message"] = map[string]any{"seq": j.seq, "text": j.text, "from": j.member, "name": j.name}
	}
	if j.trigger == "command" {
		in["args"] = j.args
	}
	if j.event != nil {
		in["event"] = j.event
	}
	stdin, _ := json.Marshal(in)
	cmd.Stdin = bytes.NewReader(stdin)
	out, errs := &cmdline.Output{Max: scriptOutMax}, &cmdline.Output{Max: scriptErrMax}
	cmd.Stdout, cmd.Stderr = out, errs
	err = cmd.Start()
	if err == nil {
		s.scripts.mu.Lock()
		j.pid = cmd.Process.Pid
		s.scripts.mu.Unlock()
		err = cmd.Wait()
	}
	run.Out, run.Err = out.Text(), errs.Text()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		run.Code = -1
		run.Err = strings.TrimSpace(run.Err + fmt.Sprintf("\nstopped after %s", ScriptTimeout))
	case errors.As(err, &exit):
		run.Code = exit.ExitCode()
	case err != nil:
		run.Code, run.Err = -1, strings.TrimSpace(run.Err+"\n"+err.Error())
	}
	if said := strings.TrimSpace(run.Out); run.Code == 0 && said != "" {
		if r := []rune(said); len(r) > scriptSayMax {
			said = string(r[:scriptSayMax]) + "…"
		}
		seq, err := s.scriptSay(x, said, j.lk, 0, &j)
		if err != nil {
			run.Err = strings.TrimSpace(run.Err + "\nnot said: " + err.Error())
		}
		run.Said = seq
	}
	return keep()
}

// scriptCaller is whom script x acts for where a right is asked (an agent it wakes): who changed
// it last, as an agent's ir acts for its session's turn.
func (s *Server) scriptCaller(x store.Script) caller {
	by := byOf(x.Changed)
	if app, login, ok := ident.Login(by.Who); ok {
		id := s.identity(app, login, by.Name)
		id.Limited = by.Limited
		return caller{Identity: id, agent: by.Session != ""}
	}
	if by.Session != "" {
		if o, ok := s.originOf(by.Session); ok {
			return caller{Identity: o, agent: true}
		}
		return caller{Identity: gate.Identity{App: s.self, Self: s.self, Limited: true}, agent: true}
	}
	if ident.IsAgent(by.Member) {
		return caller{Identity: gate.Identity{App: s.self, Self: s.self, Limited: true}, agent: true}
	}
	if app, login, ok := s.appLoginOf(by.Member); ok && app != gate.HostID {
		if login == "*" {
			login = ""
		}
		return caller{Identity: s.identity(app, login, by.Name)}
	}
	return caller{Identity: gate.HostIdentity} // the host before 0.2.115 ("local/*")
}

// scriptSay says text in x's channel as x, on the run at lk, answering quote (0: none), and
// gives it to the agents it names (and that x may wake). cause: the run it is of; an agent the
// message that ran it woke already is not woken again by it (one thing, once).
func (s *Server) scriptSay(x store.Script, text string, lk relay.Link, quote int64, cause *scriptJob) (int64, error) {
	ch := x.Channel
	st, err := s.ss.State(ch)
	if err != nil {
		return 0, err
	}
	// Said as the command ("script:<name>"; kumo, 2026-12-07: Iridium is no member of a channel);
	// which command said it is kept with it (Data.Script) too, and what it wakes is counted as the
	// command's.
	u := satori.User{ID: s.scriptMember(x.Name), Name: x.Name}
	id := session.NewInputID()
	seq, _ := s.sat.Input(st.ID, id, text, u, lk.Origin, channel.Data{Script: x.Name, Quote: quote})
	if seq == 0 {
		return 0, errors.New("the channel did not take the message")
	}
	s.names(ch, seq, text, "")
	list, _ := s.relay.Agents(ch)
	who := deliver.From{Member: s.scriptMember(x.Name), Quiet: true}
	wake, _, _, paused := s.relay.Wakes(text, who, lk, list)
	if paused {
		s.relay.Stopped(ch, seq, lk.Origin)
		return seq, nil
	}
	if cause != nil && cause.seq > 0 && cause.member != "" && (cause.trigger == "message" || cause.trigger == "command") {
		before, _, _, _ := s.relay.Wakes(cause.text, deliver.From{Member: cause.member, Session: s.sessionOfMember(cause.member)}, relay.Link{}, list)
		wake = slices.DeleteFunc(wake, func(t string) bool { return slices.Contains(before, t) })
	}
	c := s.activeScriptCaller(x)
	o := c.Identity
	from := session.From(api.SystemID, x.Name)
	k := scriptKey(x.Channel, x.Name)
	for _, t := range wake {
		if _, err := s.using(c, t); err != nil {
			nick := s.ch.Shown(t)
			s.sat.Happened(ch, satori.User{}, fmt.Sprintf("未送达 #%d → @%s：命令「%s」无权叫起它", seq, nick, x.Name), lk.Origin, &channel.Event{Type: "undelivered", Seq: seq, Nick: nick})
			continue
		}
		s.scripts.mu.Lock()
		if s.scripts.woken == nil {
			s.scripts.woken = map[string]string{}
		}
		s.scripts.woken[t] = k
		s.scripts.mu.Unlock()
		go func(t string) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if _, err := s.relay.Deliver(ctx, relay.Delivery{Channel: ch, To: t, Seq: seq, Said: text, From: from, Link: s.relay.Chain.Reach(who, lk), Origin: &o}); err != nil {
				s.logf("server: script %s of %s: message %d to %s: %v", x.Name, ch, seq, t, err)
			}
		}(t)
	}
	return seq, nil
}

// scriptOfCaller is the script the local ir runs in (HeaderScript), if it is one.
func (s *Server) scriptOfCaller(c caller) (store.Script, bool) {
	if c.script == "" {
		return store.Script{}, false
	}
	ch, name, ok := strings.Cut(c.script, "/")
	if !ok {
		return store.Script{}, false
	}
	x, ok, err := s.st.Script(ch, name)
	return x, ok && err == nil
}

// scriptSend: a script's ir says req in channel ch, as the script, on the run its run goes on.
func (s *Server) scriptSend(c caller, ch string, req api.Send) (api.SendReply, error) {
	x, ok := s.scriptOfCaller(c)
	if !ok {
		return api.SendReply{}, fmt.Errorf("%w: no such script", session.ErrBadRequest)
	}
	if x.Channel != ch {
		return api.SendReply{}, fmt.Errorf("%w: a script speaks in the channel it is of alone", session.ErrBadRequest)
	}
	s.scripts.mu.Lock()
	lk, ok := s.scripts.links[scriptKey(x.Channel, x.Name)]
	s.scripts.mu.Unlock()
	if !ok {
		lk = s.relay.Chain.Of(ch, "")
	}
	seq, err := s.scriptSay(x, req.Text, lk, req.Quote, nil)
	if err != nil {
		return api.SendReply{}, err
	}
	return api.SendReply{Seq: seq, Said: true}, nil
}

// ---- what fires them ----

// heard: a message said in channel ch (number seq, words text) by member (a person, an agent,
// by ID) under name, a person's or an agent's turn's last words, standing at lk on the channel's
// run: the scripts it fires run.
func (s *Server) heard(ch string, seq int64, text, member, name string, lk relay.Link) {
	if ident.KindOf(member) == ident.Script {
		return
	}
	// An agent's words setting a script off are one more on the run, as waking an agent is: its
	// turn of words alone counted idle too (deliver.MaxIdle), else a script and an agent waking
	// each other never came to it.
	if sess := s.sessionOfMember(member); sess != "" {
		lk = s.relay.Chain.Reach(deliver.From{Member: member, Session: sess}, lk)
	}
	xs, err := s.st.Scripts(ch)
	if err != nil || len(xs) == 0 {
		return
	}
	if st, err := s.ss.State(ch); err != nil || st.Archived {
		return
	}
	body := strings.TrimSpace(text)
	_, isCommand := s.scriptCommandOf(ch, body)
	type fired struct {
		x store.Script
		j scriptJob
	}
	var due []fired
	pairs := s.boundPairs()
	for _, x := range xs {
		if !x.Enabled {
			continue
		}
		for _, t := range deliver.PairedOn(triggersOf(x), pairs) {
			j := scriptJob{seq: seq, text: text, member: member, name: name, lk: lk}
			if t.Message != nil && isCommand {
				continue // a command is its script's alone
			}
			args, ok := deliver.Fires(t, member, text)
			if !ok {
				continue
			}
			j.trigger, j.args = cond(t.Command != "", "command", "message"), args
			due = append(due, fired{x, j})
			break
		}
	}
	// Past the limit, an agent's words set no script off: the channel says so.
	if len(due) > 0 && relay.Passes(deliver.From{Member: member, Session: s.sessionOfMember(member)}) && lk.Idle >= deliver.MaxIdle {
		s.relay.Stopped(ch, seq, lk.Origin)
		return
	}
	for _, f := range due {
		s.fire(f.x, f.j)
	}
}

// scriptCommandOf is the script of channel ch whose command body is, if any.
func (s *Server) scriptCommandOf(ch, body string) (store.Script, bool) {
	if !strings.HasPrefix(body, "/") {
		return store.Script{}, false
	}
	xs, err := s.st.Scripts(ch)
	if err != nil {
		return store.Script{}, false
	}
	for _, x := range xs {
		if !x.Enabled {
			continue
		}
		for _, t := range triggersOf(x) {
			if _, ok := deliver.CommandArgs(body, t.Command); ok {
				return x, true
			}
		}
	}
	return store.Script{}, false
}

// eventHeard: event m of its channel was written: the scripts that wait for it run (from its
// doer, none for no one), the agents subscribed to it are woken.
func (s *Server) eventHeard(m channel.Message) {
	ch, seq, ev, text := m.Channel, m.Seq, m.D.Event, m.Text
	kinds := eventKinds(ev)
	if len(kinds) == 0 {
		return
	}
	if st, err := s.ss.State(ch); err != nil || st.Archived {
		return
	}
	s.eventWakes(ch, seq, ev, text, kinds)
	xs, err := s.st.Scripts(ch)
	if err != nil {
		return
	}
	for _, x := range xs {
		if !x.Enabled || ev.Member == s.scriptMember(x.Name) {
			continue
		}
		if _, ok := eventFires(triggersOf(x), kinds); ok {
			s.fire(x, scriptJob{trigger: "event", seq: seq, text: text, member: m.Author, name: s.nameOfAuthor(m), event: ev, lk: s.relay.Chain.Of(ch, "")})
		}
	}
}

// sayCommand: a person sent a script's command in channel ch: said there, given to no agent;
// the script runs on it.
func (s *Server) sayCommand(c caller, from, ch string, req api.Send) (api.SendReply, error) {
	if err := s.inChannel(c, ch); err != nil {
		return api.SendReply{}, err
	}
	st, err := s.ss.State(ch)
	if err != nil {
		return api.SendReply{}, err
	}
	if req.ID == "" {
		req.ID = session.NewInputID()
	}
	u := s.satoriUser(c)
	if tag := s.m.SourceTag(from); tag != "" {
		u.Name = tag
	}
	seq, isNew := s.sat.Input(st.ID, req.ID, req.Text, u, c.ID(), channel.Data{Device: s.deviceOfCaller(c)})
	if seq == 0 {
		return api.SendReply{}, errors.New("the channel did not take the message")
	}
	if !isNew {
		return api.SendReply{Input: req.ID, Seq: seq, Said: true}, nil
	}
	lk := s.relay.Chain.Person(ch, c.ID())
	s.heard(ch, seq, req.Text, s.readerOf(c), u.Name, lk)
	return api.SendReply{Input: req.ID, Seq: seq, Said: true}, nil
}

// cronLoop fires the scripts whose time it is, at the start of each minute, until ctx ends.
func (s *Server) cronLoop(ctx context.Context) {
	for {
		now := time.Now()
		next := now.Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(next.Sub(now)):
		}
		s.cronTick(next)
	}
}

// cronTick fires the scripts whose cron is minute at; each at most once a minute. A channel in
// the archive has none fired; what was missed meanwhile is not made up for. A time fired begins
// a run of the channel, as a person speaking does.
func (s *Server) cronTick(at time.Time) {
	s.cronAgents(at)
	xs, err := s.st.Scripts("")
	if err != nil {
		s.logf("server: scripts: %v", err)
		return
	}
	r := &s.scripts
	for _, x := range xs {
		if !x.Enabled {
			continue
		}
		for _, t := range triggersOf(x) {
			if t.Cron == "" {
				continue
			}
			sp, err := cron.Parse(t.Cron)
			if err != nil || !sp.Match(at) {
				continue
			}
			k := scriptKey(x.Channel, x.Name)
			r.mu.Lock()
			if r.cron == nil {
				r.cron = map[string]time.Time{}
			}
			done := r.cron[k].Equal(at)
			r.cron[k] = at
			r.mu.Unlock()
			if done {
				break
			}
			if st, err := s.ss.State(x.Channel); err != nil || st.Archived {
				break
			}
			s.fire(x, scriptJob{trigger: "cron", lk: s.relay.Chain.Person(x.Channel, api.SystemID)})
			break
		}
	}
}
