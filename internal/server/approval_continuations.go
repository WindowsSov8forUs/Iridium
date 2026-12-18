package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/secrets"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

const approvalWakePrefix = "approval-wake:"

// A card ID can be a one-use credential confirmation. Keep only an
// independent receipt ID, the source call and a typed outcome.
type savedApproval struct {
	ID         string       `json:"id"`
	Kind       api.NeedKind `json:"kind"`
	Session    string       `json:"session"`
	Turn       string       `json:"turn"`
	Input      string       `json:"input"`
	Outcome    string       `json:"outcome,omitempty"`
	Credential string       `json:"credential,omitempty"`
}

func canTrackApproval(kind api.NeedKind) bool {
	switch kind {
	case api.NeedSecretSet, api.NeedSecretUse, api.NeedAppMake, api.NeedAppToken, api.NeedComputerJoin:
		return true
	}
	return false
}

func (s *Server) bindApproval(n api.Need) api.Need {
	if n.Session == "" || n.ResumeID != "" || n.CommandTerm != "" || !canTrackApproval(n.Kind) {
		return n
	}
	if call, ok := s.route.WorkChannel(n.Session); ok {
		return s.bindApprovalTo(n, call)
	}
	return n
}

func (s *Server) bindApprovalTo(n api.Need, call route.Call) api.Need {
	if call.Turn == "" || call.Seq <= 0 {
		return n
	}
	calls, err := s.st.TurnCalls(n.Session, call.Turn)
	if err != nil || len(calls) == 0 || calls[0].Input == "" || calls[0].Ir != call.Ir || calls[0].Channel != call.Channel {
		return n
	}
	n.GrantTurn, n.GrantInput, n.ResumeID = call.Turn, calls[0].Input, session.NewInputID()
	if n.Kind == api.NeedSecretSet {
		if o, ok := (relayHost{s}).OriginOfInput(n.Session, n.GrantInput, n.GrantTurn); ok && s.isRealInitiator(o) {
			n.Origin = o.ID()
		}
	}
	return n
}

func (s *Server) askToStoreSecret(n api.Need) api.Need {
	n = s.bindApproval(n)
	if n.GrantInput == "" {
		return s.asks.addNeed(n)
	}
	out, _ := s.asks.addUnless(func(old api.Need) bool {
		return old.Kind == api.NeedSecretSet && old.Name == n.Name && old.Session == n.Session && old.GrantInput == n.GrantInput
	}, n)
	return out
}

func (s *Server) requestSecretForCall(id, turn, ch, name, note string) {
	if !secrets.ValidName(name) || utf8.RuneCountInString(note) > maxNote || !s.ch.In(ch, id) {
		return
	}
	call, ok := s.route.Of(id, turn)
	if !ok || call.Turn != turn || call.Ir != "" || call.Channel != ch {
		return
	}
	old, err := s.st.Secret(name)
	if err != nil && !errors.Is(err, store.ErrNoSecret) {
		s.logf("server: opening credential approval: %v", err)
		return
	}
	n := s.bindApprovalTo(api.Need{
		Kind: api.NeedSecretSet, Name: name, Note: cmp.Or(strings.TrimSpace(note), old.Note), Replace: err == nil,
		Session: id, Asker: s.agentShown(id),
	}, call)
	if n.GrantInput != "" {
		s.askToStoreSecret(n)
	}
}

func (cs *needs) keepApproval(n api.Need, outcome string) {
	if cs.grants == nil || n.ResumeID == "" || n.GrantTurn == "" {
		return
	}
	a := savedApproval{ID: n.ResumeID, Kind: n.Kind, Session: n.Session, Turn: n.GrantTurn, Input: n.GrantInput, Outcome: outcome}
	if a.Kind == api.NeedSecretSet && outcome == "allowed" && secrets.ValidName(n.Name) {
		a.Credential = n.Name
	}
	b, err := json.Marshal(a)
	if err == nil {
		err = cs.grants.Keep(approvalWakePrefix+n.ResumeID, string(b))
	}
	if err != nil {
		cs.logf("server: saving approval continuation: %v", err)
	}
}

func (cs *needs) forgetApproval(id string) {
	if cs.grants == nil || id == "" {
		return
	}
	if err := cs.grants.ForgetKept(approvalWakePrefix + id); err != nil {
		cs.logf("server: retiring approval continuation: %v", err)
	}
}

func (cs *needs) restoreApprovals(send func(api.Need, string) bool) {
	rows, err := cs.grants.KeptUnder(approvalWakePrefix)
	if err != nil {
		cs.logf("server: restoring approval continuations: %v", err)
		return
	}
	for key, b := range rows {
		var a savedApproval
		if json.Unmarshal([]byte(b), &a) != nil || key != approvalWakePrefix+a.ID || !canTrackApproval(a.Kind) ||
			a.ID == "" || a.Session == "" || a.Turn == "" || a.Input == "" {
			_ = cs.grants.ForgetKept(key)
			continue
		}
		// These cards and their one-use grants belong to the old process.
		if a.Outcome == "" || a.Kind == api.NeedSecretUse && a.Outcome == "allowed" {
			a.Outcome = "expired"
		}
		n := api.Need{Kind: a.Kind, Session: a.Session, GrantTurn: a.Turn, GrantInput: a.Input, ResumeID: a.ID, Name: a.Credential}
		if send(n, a.Outcome) {
			cs.forgetApproval(a.ID)
		}
	}
}

func (cs *needs) finishApproval(n api.Need, outcome string) {
	if n.ResumeID != "" && cs.onApprovalResolved != nil && cs.onApprovalResolved(n, outcome) {
		cs.forgetApproval(n.ResumeID)
	}
}
