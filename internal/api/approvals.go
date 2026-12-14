package api

// Approval is one thing waiting on a person's yes or no (GET /v1/internal/approvals; kumo,
// 2026-12-01): what the desktop app pops up, one at a time, in the corner where the system's
// notifications are, and a page lists. Kind says what it is and how it is answered:
//
//   - "step": a session's agent asks to run a step (Ask, kind permission: in manual mode, or the
//     one step of POST internal/sessions/<id>/confirm, its reason in Ask.Description). Answered
//     as the session's ask is, by its card (POST internal/button {id: Ask.Card.id, option}).
//
// Later kinds (an agent asking to use another person's computer, or credential) are what a
// person is asked in GET internal/needs; they come in here as kinds of their own with Need set,
// answered as a need is (POST internal/needs/{id}). ID is the kind's own: "step:<session>:<ask>".
type Approval struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Session string `json:"session,omitempty"`
	// Name, Agent, Cwd: the session's, as its row and its card show them.
	Name  string `json:"name,omitempty"`
	Agent Agent  `json:"agent,omitempty"`
	Cwd   string `json:"cwd,omitempty"`
	// Channel, ChannelName: the channel the agent works in, for jumping straight to it.
	Channel     string `json:"channel,omitempty"`
	ChannelName string `json:"channelName,omitempty"`
	// Summary: one-line reason or action summary for the notification header.
	Summary string `json:"summary,omitempty"`
	Ask   *Ask   `json:"ask,omitempty"`
	Need  *Need  `json:"need,omitempty"`
}

// Approvals is GET /v1/internal/approvals: what waits on the caller, a person, the oldest first:
// of the turns the caller began alone (another's is its own asker's, though the caller may
// answer it by its card in the session).
type Approvals struct {
	Pending []Approval `json:"pending"`
}
