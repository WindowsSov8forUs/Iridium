package relay

import (
	"regexp"
	"slices"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/secrets"
	"github.com/kumoSleeping/iridium/internal/term"
)

const maxTaskResumes = 8

const TerminalContinuation = "terminal"

var continuationID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

// ContinuationResult is a receipt from the node running a session. The
// receiving node resolves the channel and caller from its own source input.
type ContinuationResult struct {
	Session    string `json:"session"`
	Input      string `json:"input"`
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Outcome    string `json:"outcome"`
	Terminal   string `json:"terminal,omitempty"`
	Credential string `json:"credential,omitempty"`
}

func (c ContinuationResult) Valid() bool {
	if c.Session == "" || c.Input == "" || !continuationID.MatchString(c.ID) {
		return false
	}
	if c.Credential != "" && (c.Kind != string(api.NeedSecretSet) || c.Outcome != "allowed" || !secrets.ValidName(c.Credential)) {
		return false
	}
	if c.Kind == TerminalContinuation {
		return term.IsID(c.Terminal) && (c.Outcome == "exited" || c.Outcome == "timed_out")
	}
	if c.Terminal != "" {
		return false
	}
	switch api.NeedKind(c.Kind) {
	case api.NeedComputerGrant, api.NeedSecretSet, api.NeedSecretUse,
		api.NeedAppMake, api.NeedAppToken, api.NeedComputerJoin:
		switch c.Outcome {
		case "allowed", "denied", "expired", "failed":
			return true
		}
	}
	return false
}

func taskRoot(l ledger.Session, input string) string {
	for root, task := range l.Tasks {
		if slices.Contains(task.Inputs, input) {
			return root
		}
	}
	return input
}

// AcceptContinuation uses only the local call metadata. The server must
// authenticate the session's hosting Link before calling it.
func (r *Relay) AcceptContinuation(c ContinuationResult, executor string) bool {
	if !c.Valid() {
		return true
	}
	r.lmu.Lock()
	defer r.lmu.Unlock()

	call, ok := r.st.InputCall(c.Session, c.Input)
	if !ok || call.Ir != "" || call.Seq <= 0 || call.Turn == "" || !r.log.In(call.Channel, c.Session) {
		return true
	}
	b := &ledger.Back{Channel: call.Channel, Seq: call.Seq, Turn: call.Turn, Input: call.Input,
		ResumeInput: c.ID, Received: true, Executor: executor, GrantOutcome: c.Outcome, Credential: c.Credential}
	if c.Kind == TerminalContinuation {
		b.Terminal = c.Terminal
	} else {
		b.Grant, b.ApprovalKind = c.ID, c.Kind
	}
	l := r.continuationLedger(c.Session)
	return r.saveBack(c.Session, l, b)
}

// WaitingTerminal returns the source of a command that the task is waiting
// to finish. A canceled task no longer lends its identity to that command.
func (r *Relay) WaitingTerminal(id, terminal, turn string) (ledger.Back, bool) {
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, _ := r.ledger.SessionLedger(id)
	for b := l.Back; b != nil; b = b.Next {
		if b.Terminal == terminal && b.Turn == turn && b.Input != "" && !r.stoppedBack(id, l, *b) {
			return *b, true
		}
	}
	return ledger.Back{}, false
}

func (r *Relay) stoppedBack(id string, l ledger.Session, b ledger.Back) bool {
	if l.Tasks[b.Task].Closed {
		return true
	}
	if l.StoppedAt != 0 && b.Input != "" {
		if c, ok := r.st.InputCall(id, b.Input); ok && c.At <= l.StoppedAt {
			return true
		}
	}
	return false
}

// reserveBack records a delivery before sending it. Reusing the same input
// after a transport failure uses the same reservation.
func (r *Relay) reserveBack(id string, b ledger.Back) (send, limitReached bool) {
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, _ := r.ledger.SessionLedger(id)
	if l.Back == nil || l.Back.ResumeInput != b.ResumeInput {
		return false, false
	}
	if b.Task == "" {
		b.Task = taskRoot(l, b.Input)
	}
	if r.stoppedBack(id, l, b) {
		r.advanceBack(id, l)
		return false, false
	}
	if b.Task == "" {
		return true, false
	}
	task := l.Tasks[b.Task]
	if slices.Contains(task.Inputs, b.ResumeInput) {
		return true, false
	}
	if l.Tasks == nil {
		l.Tasks = make(map[string]ledger.ContinuationTask)
	}
	if len(task.Inputs) >= maxTaskResumes {
		task.Closed = true
		l.Tasks[b.Task] = task
		return false, r.advanceBack(id, l)
	}
	task.Inputs = append(task.Inputs, b.ResumeInput)
	l.Tasks[b.Task] = task
	r.pruneTaskLedger(id, l)
	if err := r.ledger.PutSessionLedger(id, l); err != nil {
		r.logf("relay: reserving continuation for %s: %v", id, err)
		r.retryBack(id)
		return false, false
	}
	return true, false
}

// An observed exit remains deliverable after the terminal screen is gone.
func (r *Relay) keepTerminalExit(id, input string) bool {
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, _ := r.ledger.SessionLedger(id)
	if l.Back == nil || l.Back.ResumeInput != input || r.stoppedBack(id, l, *l.Back) {
		return false
	}
	l.Back.GrantOutcome = "exited"
	if err := r.ledger.PutSessionLedger(id, l); err != nil {
		r.logf("relay: recording terminal exit for %s: %v", id, err)
		r.retryBack(id)
		return false
	}
	return true
}

// Once the store has retired every call of a chain, it can receive no more
// receipts. Keep the budget for chains with a remaining call or delivery.
func (r *Relay) pruneTaskLedger(id string, l ledger.Session) {
	if len(l.Tasks) <= 256 {
		return
	}
	queued := make(map[string]bool)
	for b := l.Back; b != nil; b = b.Next {
		queued[b.Task] = true
	}
	retained := func(input string) bool {
		_, ok := r.st.InputCall(id, input)
		return ok
	}
	for root, task := range l.Tasks {
		if !queued[root] && !retained(root) && !slices.ContainsFunc(task.Inputs, retained) {
			delete(l.Tasks, root)
		}
	}
}
