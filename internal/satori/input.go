package satori

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
)

// IDs is a Backend that reads the ids a call names (docs/node.md "身份"): ParseID gives id
// written whole, a wildcard as it is; one written short, an error that is ident.ErrShort naming
// the whole form.
type IDs interface {
	ParseID(id string) (string, error)
}

// idUsers are the calls whose user_id is read as an ID.
var idUsers = []string{"guild.member.get", "reaction.delete"}

// inputIDs is body, c's call of method, with the ids it names (its words' <at id/>, user_id)
// read by the backend (IDs): a bot's own logins, which it sees bare, "<node>/<app>/<login>"; one
// written short refuses the whole call, 422 bad_id naming the whole form. user.get takes an
// agent's kind and an app too: only an id written short in a form the others are (agent:,
// script:, ir_web/) is refused there.
func (s *Service) inputIDs(c Caller, method string, body []byte) ([]byte, error) {
	p, ok := s.b.(IDs)
	if !ok {
		return body, nil
	}
	words := method == "message.create" || method == "message.update"
	user := slices.Contains(idUsers, method) || method == "user.get"
	if !words && !user {
		return body, nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil || m == nil {
		return body, nil
	}
	read := func(id string) (string, error) {
		id = s.botOwn(c, id)
		out, err := p.ParseID(id)
		if err != nil && errors.Is(err, ident.ErrShort) {
			return "", refuse(http.StatusUnprocessableEntity, "bad_id", err.Error())
		}
		return out, err
	}
	changed := false
	var content string
	if words && json.Unmarshal(m["content"], &content) == nil && strings.Contains(content, "<at ") {
		var bad error
		out := MapAts(content, func(e Element) string {
			for i := range e.Attrs {
				if e.Attrs[i].Key != "id" || e.Attrs[i].Value == "" {
					continue
				}
				id, err := read(e.Attrs[i].Value)
				if err != nil {
					bad = cmpErr(bad, err)
					continue
				}
				e.Attrs[i].Value = id
			}
			return String([]Element{e})
		})
		if bad != nil {
			return nil, bad
		}
		if out != content {
			m["content"], _ = json.Marshal(out)
			changed = true
		}
	}
	var id string
	if user && json.Unmarshal(m["user_id"], &id) == nil && id != "" {
		if method == "user.get" && !shortForm(id) {
			return body, nil
		}
		whole, err := read(id)
		if err != nil {
			return nil, err
		}
		if whole != id {
			m["user_id"], _ = json.Marshal(whole)
			changed = true
		}
	}
	if !changed {
		return body, nil
	}
	return json.Marshal(m)
}

// botOwn is id as a bot (c, an app no node) names a login of its own, which it sees bare (forApp,
// ownUser): "<node>/<app>/<login>"; any other id as it is.
func (s *Service) botOwn(c Caller, id string) string {
	if c.App == "" || c.App == api.HostID || s.nodeApp(c.App) || strings.Contains(id, "/") || strings.Contains(id, ":") || id == ident.Everyone {
		return id
	}
	for _, l := range s.b.Logins(c.App) {
		if l.ID == id {
			return ident.BotOf(s.node(), c.App, id)
		}
	}
	return id
}

// shortForm: id is written in a short form of an agent's, a command's, or a person's of the pages
// before 0.2.126.
func shortForm(id string) bool {
	return strings.HasPrefix(id, ident.AgentPrefix) && id != ident.AnyAgent || strings.HasPrefix(id, ident.ScriptPrefix) || strings.HasPrefix(id, "ir_web/")
}

// cmpErr is the first of a and b that is not nil.
func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}
