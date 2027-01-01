package executor

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// What it turned down (Denial.What).
const (
	DeniedShell  = "shell"  // a command line, command lines being off here
	DeniedCU     = "cu"     // Computer Use, screen control being off here
	DeniedPath   = "path"   // a file or folder outside its roots
	DeniedSecret = "secret" // a path it never serves (keys and logins)
)

// Denial is something it turned down, as its terminal is told (Options.Denied): What, the path
// (DeniedPath, DeniedSecret), who asked (the Iridium's event says; "" not known).
type Denial struct {
	What, Path, By string
}

// tellEvery: the same denial is told once in it.
const tellEvery = time.Minute

// deny tells the terminal of d, unless it was told of it within tellEvery.
func (e *Executor) deny(d Denial) {
	if e.o.Denied == nil {
		return
	}
	now := time.Now()
	e.mu.Lock()
	last, seen := e.told[d]
	if !seen || now.Sub(last) >= tellEvery {
		e.told[d] = now
	}
	for k, at := range e.told {
		if now.Sub(at) >= tellEvery {
			delete(e.told, k)
		}
	}
	e.mu.Unlock()
	if !seen || now.Sub(last) >= tellEvery {
		e.o.Denied(d)
	}
}

func (e *Executor) shellOn() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.shell
}

// Roots are the folders it serves files under now (none: all but those never served).
func (e *Executor) Roots() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.roots)
}

// writtenBusy: a hold written to counts at work this long, whatever its Iridium said: a message
// given an idle agent may reach it before the Iridium's word that it is no longer idle.
const writtenBusy = 5 * time.Second

// Busy is how many of the processes it started are at work: what a restart now would cut short
// (the command lines — both plain runs and active command terminals — and the agents but those
// idle between turns). Which agents idle, its Iridium says (holds.idle); one that never says
// (older), or before it has said on this connection, every agent still running counts (kumo,
// 2026-12-03: agents stay running between turns, and an executor with a few never restarted into
// its update).
func (e *Executor) Busy() int {
	e.mu.Lock()
	hs := make([]*holder, 0, len(e.holds))
	for _, h := range e.holds {
		hs = append(hs, h)
	}
	ts := make([]*terminal, 0, len(e.terms))
	for _, t := range e.terms {
		ts = append(ts, t)
	}
	n := len(e.runs)
	idle := e.idle
	e.mu.Unlock()
	quiet := cmp.Or(e.o.WrittenBusy, writtenBusy)
	for _, h := range hs {
		h.mu.Lock()
		live, written := h.exit == nil, h.written
		h.mu.Unlock()
		if live && (!idle[h.id] || time.Since(written) < quiet) {
			n++
		}
	}
	for _, t := range ts {
		t.mu.Lock()
		running := t.exit == nil && t.open.Line != ""
		t.mu.Unlock()
		if running {
			n++
		}
	}
	return n
}

// idleSaid takes holds.idle: the holds idle now, all of them.
func (e *Executor) idleSaid(p wire.IdleEvent) {
	idle := make(map[string]bool, len(p.Holds))
	for _, h := range p.Holds {
		idle[h] = true
	}
	e.mu.Lock()
	e.idle = idle
	e.mu.Unlock()
}

// Shell: command lines run here now.
func (e *Executor) Shell() bool { return e.shellOn() }

// event is an event from the Iridium.
func (e *Executor) event(name string, params json.RawMessage) {
	if name == wire.EventIdle {
		var p wire.IdleEvent
		if json.Unmarshal(params, &p) == nil {
			e.idleSaid(p)
		}
		return
	}
	if name == wire.EventCUStreamAck {
		e.onCUStreamAck(params)
		return
	}
	if name != wire.EventDenied {
		return
	}
	var d wire.DeniedEvent
	if json.Unmarshal(params, &d) == nil && (d.What == DeniedShell || d.What == DeniedCU) {
		e.deny(Denial{What: d.What, By: d.By})
	}
}

// askFor is how long a grant waits for the person at its terminal: less than the Iridium waits.
var askFor = 80 * time.Second

// IsNoFSRoots reports whether roots is the empty no-fs sentinel directory used when file sharing
// is disabled on a keepalive/standby connection.
func IsNoFSRoots(roots []string) bool {
	return len(roots) == 1 && filepath.Base(roots[0]) == "no-fs"
}

// grant widens or narrows what it has as p asks: wider only if the person at its terminal says so.
// p.Only: p.Roots are all its folders after (none: all of them); else they are added.
func (e *Executor) grant(ctx context.Context, p wire.GrantParams) (any, error) {
	e.mu.Lock()
	shell, cu, shellModOff, cuModOff, roots := e.shell, e.cu, e.shellModOff, e.cuModOff, slices.Clone(e.roots)
	e.mu.Unlock()

	dropFiles := p.Files != nil && !*p.Files
	dropShell := p.Shell != nil && !*p.Shell
	filesOff := IsNoFSRoots(roots)
	reopenFiles := p.Files != nil && *p.Files && filesOff

	if dropFiles || dropShell {
		cuAfter := cu
		if p.CU != nil && !*p.CU {
			cuAfter = false
		}
		if cuAfter || (e.o.HoldFiles != nil && e.o.HoldFiles()) {
			return nil, &wire.Error{Code: wire.CodeDenied, Message: "Computer Use or Link requires shell and files"}
		}
	}
	if dropFiles && e.o.State == "" {
		return nil, bad("cannot disable files without state dir")
	}

	if filesOff && !dropFiles && !reopenFiles && p.Only {
		return nil, &wire.Error{Code: wire.CodeDenied, Message: "终端与文件已关闭，请先开启"}
	}

	// When re-opening files from no-fs via Files: true without explicit Roots, read the live saved
	// folder restriction and shell preference from the owner's config (SavedScope).
	if reopenFiles && len(p.Roots) == 0 && !p.Only {
		if e.o.SavedScope == nil {
			return nil, &wire.Error{Code: wire.CodeDenied, Message: "saved scope unavailable"}
		}
		savedRoots, savedShell, ok := e.o.SavedScope()
		if !ok {
			return nil, &wire.Error{Code: wire.CodeDenied, Message: "saved scope unavailable"}
		}
		p.Only = true
		p.Roots = slices.Clone(savedRoots)
		if p.Shell == nil {
			p.Shell = &savedShell
		}
	}

	wantShell := !dropFiles && p.Shell != nil && *p.Shell && !shell
	wantCU := p.CU != nil && *p.CU && !cu
	// want: its folders after, as asked; more: those of them wider than it has, asked there
	// (all of them: ItemAll).
	noFSPath := ""
	if e.o.State != "" {
		noFSPath = filepath.Clean(filepath.Join(e.o.State, "no-fs"))
	}
	var want, more []string
	for _, r := range p.Roots {
		if r == "" || !filepath.IsAbs(r) {
			return nil, bad("not absolute: %s", r)
		}
		r = filepath.Clean(r)
		if (noFSPath != "" && r == noFSPath) || filepath.Base(r) == "no-fs" {
			return nil, bad("reserved placeholder path: %s", r)
		}
		if !slices.Contains(want, r) {
			want = append(want, r)
		}
		if len(roots) > 0 && !covered(roots, r) && !slices.Contains(more, r) {
			more = append(more, r)
		}
	}
	all := !dropFiles && p.Only && len(want) == 0 && len(roots) > 0
	if !p.Only {
		if filesOff {
			if len(more) > 0 {
				want = slices.Clone(more)
			} else {
				want = roots
			}
		} else {
			want = append(roots, more...)
		}
	}
	if shellModOff && !dropFiles && (reopenFiles || wantShell || len(more) > 0 || all) {
		return nil, &wire.Error{Code: wire.CodeDenied, Message: "终端与文件模块在桌面端已关闭"}
	}
	if cuModOff && wantCU {
		return nil, &wire.Error{Code: wire.CodeDenied, Message: "Computer Use 模块在桌面端已关闭"}
	}
	if wantShell || wantCU || len(more) > 0 || all {
		var items []Item
		if wantShell {
			items = append(items, Item{Kind: ItemShell})
		}
		if wantCU {
			items = append(items, Item{Kind: ItemCU})
		}
		if all {
			items = append(items, Item{Kind: ItemAll})
		}
		for _, r := range more {
			items = append(items, Item{Kind: ItemFolder, Value: r})
		}
		yes := e.askEach(ctx, p.By, items)
		if !slices.Contains(yes, true) {
			return nil, &wire.Error{Code: wire.CodeDenied, Message: "declined at that computer"}
		}
		// What was allowed of it, item by item: a folder declined is not served.
		wantShell, wantCU, all = false, false, false
		for i, it := range items {
			switch {
			case it.Kind == ItemShell:
				wantShell = yes[i]
			case it.Kind == ItemCU:
				wantCU = yes[i]
			case it.Kind == ItemAll:
				all = yes[i]
			case !yes[i]:
				want = slices.DeleteFunc(want, func(r string) bool { return r == it.Value })
			}
		}
		if p.Only && len(p.Roots) == 0 && !all {
			want = roots // all of them declined: its folders stay
		}
		if p.Only && len(p.Roots) > 0 && len(want) == 0 {
			want = roots // none of them allowed: none is not all of them
		}
		if !p.Only && filesOff && len(want) == 0 {
			want = roots // declined folder while files closed must not widen to all folders
		}
	}
	e.mu.Lock()
	if wantShell {
		e.shell = true
	}
	if p.Shell != nil && !*p.Shell {
		e.shell = false
	}
	if wantCU {
		e.cu = true
	}
	if p.CU != nil && !*p.CU {
		e.cu = false
	}
	if p.Only && all {
		want = nil
	}
	if dropFiles {
		e.shell = false
		noFS := filepath.Join(e.o.State, "no-fs")
		_ = os.MkdirAll(noFS, 0o700)
		want = []string{noFS}
	}
	changed := e.shell != shell || e.cu != cu || !slices.Equal(want, roots)
	cuOff := cu && !e.cu
	shellOff := shell && !e.shell
	e.roots = want
	out := wire.Grant{Shell: e.shell, CU: e.cu, Roots: slices.Clone(e.roots)}
	e.mu.Unlock()
	if shellOff {
		e.endTerms()
	}
	if cuOff {
		e.dropCUStreams(nil)
	}
	if changed {
		e.o.Logf("executor: granted: shell %v, cu %v, roots %s", out.Shell, out.CU, strings.Join(out.Roots, ", "))
		e.widened()
	}
	return out, nil
}

// What a request asks for, one thing at a time (Item.Kind).
const (
	ItemShell  = "shell"  // command lines
	ItemCU     = "cu"     // Computer Use
	ItemFolder = "folder" // a folder more (Value)
	ItemAll    = "all"    // all its folders, where it served some
)

// Item is one thing a request from the Iridium asks for.
type Item struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
}

// String is the item as a question says it (zh).
func (it Item) String() string {
	switch it.Kind {
	case ItemShell:
		return "开启命令行"
	case ItemCU:
		return "开启 Computer Use"
	case ItemFolder:
		return "访问 " + it.Value
	case ItemAll:
		return "访问全部文件夹"
	}
	return it.Kind
}

// askEach asks the person here about items, one answer each: AskEach, else all of them in one
// question (Ask); no one there, or no answer in askFor, is no to all.
func (e *Executor) askEach(ctx context.Context, by string, items []Item) []bool {
	no := make([]bool, len(items))
	if e.o.AskEach == nil {
		var s []string
		for _, it := range items {
			s = append(s, it.String())
		}
		q := strings.Join(s, "，")
		if by != "" {
			q = by + " 请求" + q
		}
		if e.ask(ctx, q) {
			for i := range no {
				no[i] = true
			}
		}
		return no
	}
	e.asked.Lock()
	defer e.asked.Unlock()
	if ctx.Err() != nil {
		return no
	}
	ctx, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	yes := e.o.AskEach(ctx, by, items)
	if len(yes) != len(items) || ctx.Err() != nil {
		return no
	}
	return yes
}

// widened tells its owner what it allows now (Options.Widened), after a grant changed it.
func (e *Executor) widened() {
	e.mu.Lock()
	shell, cu, roots := e.shell, e.cu, slices.Clone(e.roots)
	e.mu.Unlock()
	if e.o.WidenedCU != nil {
		e.o.WidenedCU(shell, cu, roots)
		return
	}
	if e.o.Widened != nil {
		e.o.Widened(shell, roots)
	}
}

// ask asks the person at its terminal q, one question at a time: no one there (Options.Ask nil),
// or no answer in askFor, is no.
func (e *Executor) ask(ctx context.Context, q string) bool {
	if e.o.Ask == nil {
		return false
	}
	e.asked.Lock()
	defer e.asked.Unlock()
	if ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	return e.o.Ask(ctx, q) && ctx.Err() == nil
}

// covered: path is under one of roots (as given and with their links resolved).
func covered(roots []string, path string) bool {
	real := path
	if r, err := filepath.EvalSymlinks(path); err == nil {
		real = r
	}
	for _, r := range roots {
		if pathsafe.Within(path, r) {
			return true
		}
		if rr, err := filepath.EvalSymlinks(r); err == nil && pathsafe.Within(real, rr) {
			return true
		}
	}
	return false
}

// String is d as its terminal says it (zh).
func (d Denial) String() string {
	by := ""
	if d.By != "" {
		by = "（" + d.By + "）"
	}
	switch d.What {
	case DeniedShell:
		return "已拒绝执行命令" + by + "：命令行未开"
	case DeniedCU:
		return "已拒绝屏幕操控" + by + "：Computer Use 未开"
	case DeniedSecret:
		return fmt.Sprintf("已拒绝访问 %s%s：密钥和登录信息不提供", d.Path, by)
	}
	return fmt.Sprintf("已拒绝访问 %s%s：不在可访问的文件夹内", d.Path, by)
}
