package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/relay"
)

// continuationResult accepts receipts only from the authenticated node that
// runs the session. The peer supplies no channel, caller, or prompt text.
func (s *Server) continuationResult(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.ownLinkToken(c) {
		s.forbid(w, r, errLinkToken)
		return
	}
	var result relay.ContinuationResult
	if !readJSON(w, r, &result) {
		return
	}
	if !result.Valid() {
		refuse(w, fault.BadRequest, "invalid continuation result")
		return
	}
	far, ok := s.farOf(result.Session)
	if !ok || far.App != c.App || s.far.Far(result.Session) != c.App {
		s.forbid(w, r, errLinkToken)
		return
	}
	if !s.relay.AcceptContinuation(result, c.App) {
		refuse(w, fault.Unavailable, "could not keep the continuation")
		return
	}
	reply(w, http.StatusOK, struct{}{})
}

// returnContinuation sends to the Link that owned the original call even
// after its turn ended. The receiving node decides if it can still resume.
func (s *Server) returnContinuation(ctx context.Context, ir string, result relay.ContinuationResult) bool {
	l, ok := s.links.Get(ir)
	if !ok || !l.On || !s.peerDrives(linkWhose(l), result.Session) {
		return true
	}
	if s.linkc == nil {
		return false
	}
	body, err := json.Marshal(result)
	if err != nil {
		return true
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/internal/link/continuation", bytes.NewReader(body))
	if err != nil {
		return true
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.linkc.Send(ctx, ir, nil, req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusBadRequest {
		// Older peers can still deliver the original outcome.
		if older, ok := result.Older(); ok {
			return s.returnContinuation(ctx, ir, older)
		}
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return true
	}
	return false
}

// canContinue checks that the recorded caller can still enter the channel.
// The actual operation is always authorized separately by the node serving it.
func (s *Server) canContinue(id string, b ledger.Back) bool {
	if b.Executor != "" && s.far.Far(id) != b.Executor {
		return false
	}
	o, ok := (relayHost{s}).OriginOfInput(id, b.Input, b.Turn)
	if !ok || !s.isRealInitiator(o) {
		return false
	}
	switch {
	case o.Host():
	case o.Web():
		if info, ok := s.gate().Endpoint(o.Login); !ok || info.Kind != gate.KindPanel {
			return false
		}
	default:
		info, ok := s.gate().Endpoint(o.App)
		if !ok {
			return false
		}
		if o.Login != "" && !isNode(info) {
			login, ok, err := s.st.Login(o.App, o.Login)
			if err != nil || !ok || login.ApprovedAt.IsZero() {
				return false
			}
		}
	}
	return s.inChannel(caller{Identity: o}, b.Channel) == nil
}
