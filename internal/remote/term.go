package remote

import (
	"context"
	"encoding/json"

	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// Terminals at a machine (wire.CapTerm, docs/term.md): opened there, they outlive the
// connection; this side hears of each through a sink, again from where it left once the machine
// is back (TermAttach).

// TermSink hears of one terminal at a machine. Called in order, on the connection's reading
// goroutine: it must not wait on the machine.
type TermSink interface {
	// Out: Data the terminal's program wrote, at place at in all it wrote.
	Out(at int64, data []byte)
	// Exit: its end.
	Exit(e wire.TermExit)
}

// TermOpen opens terminal p at the machine, heard by sink.
func (m *Machine) TermOpen(ctx context.Context, p wire.TermOpen, sink TermSink) error {
	m.mu.Lock()
	m.terms[p.Term] = sink
	m.mu.Unlock()
	if err := m.Call(ctx, "term.open", p, nil); err != nil {
		m.TermForget(p.Term)
		return err
	}
	return nil
}

// TermAttach has sink hear of terminal id again: what it wrote from place from, then what comes.
func (m *Machine) TermAttach(ctx context.Context, id string, from int64, sink TermSink) error {
	m.mu.Lock()
	m.terms[id] = sink
	m.mu.Unlock()
	return m.Call(ctx, "term.attach", wire.TermAttach{Term: id, From: from}, nil)
}

// TermForget: nothing here hears of terminal id any more.
func (m *Machine) TermForget(id string) {
	m.mu.Lock()
	delete(m.terms, id)
	m.mu.Unlock()
}

// TermIn types data into terminal id.
func (m *Machine) TermIn(ctx context.Context, id string, data []byte) error {
	return m.Call(ctx, "term.in", wire.TermIn{Term: id, Data: data}, nil)
}

// TermResize tells terminal id its size.
func (m *Machine) TermResize(ctx context.Context, id string, cols, rows int) error {
	return m.Call(ctx, "term.resize", wire.TermSize{Term: id, Cols: cols, Rows: rows}, nil)
}

// TermClose ends terminal id.
func (m *Machine) TermClose(ctx context.Context, id string) error {
	return m.Call(ctx, "term.close", wire.TermRef{Term: id}, nil)
}

// TermList is the terminals at the machine.
func (m *Machine) TermList(ctx context.Context) ([]wire.TermState, error) {
	var out wire.TermList
	if err := m.Call(ctx, "term.list", struct{}{}, &out); err != nil {
		return nil, err
	}
	return out.Terms, nil
}

// termEvent is a term.out or term.exit from the executor.
func (m *Machine) termEvent(name string, params json.RawMessage) {
	var p struct {
		Term string `json:"term"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	m.mu.Lock()
	sink := m.terms[p.Term]
	m.mu.Unlock()
	if sink == nil {
		return
	}
	switch name {
	case "term.out":
		var e wire.TermOut
		if json.Unmarshal(params, &e) == nil && len(e.Data) > 0 {
			sink.Out(e.At, e.Data)
		}
	case "term.exit":
		var e wire.TermExit
		if json.Unmarshal(params, &e) == nil {
			sink.Exit(e)
		}
	}
}
