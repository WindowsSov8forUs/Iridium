package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// GitHub (docs/api.md "GitHub", kumo 2026-11-27): a person binds their own GitHub account to their
// login from a panel; an agent's git and gh (the helper and the shim Iridium puts in its
// environment, ir github) then act as the person whose message its turn runs for. The token goes
// only to the agent's ir, never out of the API otherwise, and is masked as the secrets are.

// githubAPI is where a token is checked (a test's server in tests).
var githubAPI = "https://api.github.com"

var (
	errGitHubPanel = errors.New("a person binds their own GitHub account, from a panel or the host")
	errGitHubAgent = errors.New("only an agent's git and gh (ir github) take a token")
)

func (s *Server) githubRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/github", s.listGitHub)
	mux.HandleFunc("PUT /v1/internal/github", s.bindGitHub)
	mux.HandleFunc("DELETE /v1/internal/github", s.unbindGitHub)
	mux.HandleFunc("DELETE /v1/internal/github/{member...}", s.unbindGitHub)
	mux.HandleFunc("GET /v1/internal/github/token", s.githubToken)
	mux.HandleFunc("POST /v1/internal/github/device", s.beginGitHubDevice)
	mux.HandleFunc("POST /v1/internal/github/device/{id}", s.pollGitHubDevice)
	mux.HandleFunc("GET /v1/internal/github/pull/{owner}/{repo}/{number}", s.githubPull)
}

// githubMember is the binding a caller's own is kept under: its login's ID; "" for this machine's
// own way in as no one (docs/node.md "本机"), which keeps none.
func githubMember(c caller) string {
	if c.App == gate.HostID {
		return ""
	}
	return c.ID()
}

// turnMember is whose GitHub session id's turn now runs as: the person its turn is for (a person
// of this node, by ID; a turn of an app's login, the host's, no one's: none). No session (ir at this
// machine): the person c is logged in as, else no one ("": git and gh go on as the machine's
// own, as before 0.2.116).
func (s *Server) turnMember(c caller, session string) string {
	if session == "" {
		return githubMember(c)
	}
	o, ok := s.originOf(session)
	if !ok || !o.Web() {
		return ""
	}
	return o.ID()
}

func (s *Server) listGitHub(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	all, err := s.st.GitHubs()
	if err != nil {
		s.error(w, err)
		return
	}
	out := api.GitHubList{Bindings: []api.GitHubBinding{}}
	if !c.byAgent() {
		out.Mine = githubMember(c)
	}
	turn := ""
	if c.session != "" {
		turn = s.turnMember(c, c.session)
	}
	nonGuest := s.nonGuest(c)
	for _, g := range all {
		if !nonGuest && g.Member != githubMember(c) && g.Member != turn {
			continue // a guest: its own alone (guest.go)
		}
		out.Bindings = append(out.Bindings, api.GitHubBinding{Member: g.Member, Name: s.terminalName(g.Member), Login: g.Login, ID: g.ID, Avatar: g.Avatar, At: g.At})
		if g.Member == turn {
			out.Turn = g.Member
		}
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) bindGitHub(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		forbid(w, errGitHubPanel)
		return
	}
	if githubMember(c) == "" {
		s.error(w, errLoginNeeded)
		return
	}
	var req api.SetGitHub
	if !readJSON(w, r, &req) {
		return
	}
	tok := strings.TrimSpace(req.Token)
	if tok == "" || len(tok) > 4096 {
		refuse(w, http.StatusUnprocessableEntity, "bad_token", "no token")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	b, err := s.keepGitHub(ctx, githubMember(c), tok)
	if err != nil {
		refuse(w, http.StatusUnprocessableEntity, "bad_token", err.Error())
		return
	}
	reply(w, http.StatusOK, b)
}

// unbindGitHub: one's own, in person; another's, one not a guest (docs/api.md "身份").
func (s *Server) unbindGitHub(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		forbid(w, errGitHubPanel)
		return
	}
	member := r.PathValue("member")
	if member == "" {
		if strings.HasSuffix(r.URL.Path, "/") { // an empty {member...} is not the self route
			http.NotFound(w, r)
			return
		}
		if member = githubMember(c); member == "" {
			s.error(w, errLoginNeeded)
			return
		}
	}
	if member != githubMember(c) && !s.bashUser(c) {
		forbid(w, errors.New("only one not a guest unbinds another's GitHub"))
		return
	}
	if err := s.st.DeleteGitHub(member); err != nil {
		s.error(w, err)
		return
	}
	s.reloadSecrets()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// githubToken: the token an agent's git or gh is to use now: user's when it names one (its
// member ID, name or GitHub login; another's only in a non-guest's turn), else the person's its
// turn runs for; none: 204 (git and gh go on as the machine's own).
func (s *Server) githubToken(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.session == "" && !c.machine() {
		forbid(w, errGitHubAgent)
		return
	}
	own := s.turnMember(c, c.session)
	member := own
	if u := strings.TrimSpace(r.URL.Query().Get("user")); u != "" {
		all, err := s.st.GitHubs()
		if err != nil {
			s.error(w, err)
			return
		}
		member = ""
		var names []string
		for _, g := range all {
			name := s.terminalName(g.Member)
			if strings.EqualFold(u, g.Member) || strings.EqualFold(u, name) || strings.EqualFold(strings.TrimPrefix(u, "@"), g.Login) {
				member = g.Member
				break
			}
			names = append(names, fmt.Sprintf("%s (@%s)", name, g.Login))
		}
		if member == "" {
			refuse(w, http.StatusUnprocessableEntity, "no_github", fmt.Sprintf("no GitHub bound for %q; bound: %s", u, strings.Join(names, ", ")))
			return
		}
		// Another's only for a turn of a non-guest's (docs/api.md "身份").
		if member != own && !s.nonGuest(c) {
			forbid(w, errors.New("only a turn of a login not a guest uses another's GitHub"))
			return
		}
	}
	g, tok, ok, err := s.st.GitHubToken(member)
	if err != nil {
		s.error(w, err)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	reply(w, http.StatusOK, api.GitHubToken{Member: g.Member, Login: g.Login, Token: tok})
}

type githubWho struct {
	Login  string `json:"login"`
	ID     int64  `json:"id"`
	Avatar string `json:"avatar_url"`
}

// githubUser is the account tok is of, as GitHub says.
func githubUser(ctx context.Context, tok string) (githubWho, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", githubAPI+"/user", nil)
	if err != nil {
		return githubWho{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return githubWho{}, fmt.Errorf("GitHub not reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return githubWho{}, errors.New("GitHub refused the token")
	}
	if resp.StatusCode != http.StatusOK {
		return githubWho{}, fmt.Errorf("GitHub: %s", resp.Status)
	}
	var who githubWho
	if err := json.NewDecoder(resp.Body).Decode(&who); err != nil || who.Login == "" {
		return githubWho{}, errors.New("GitHub gave no account")
	}
	return who, nil
}

// githubOwner is what a user's or an organisation's name may be on GitHub: letters, digits and
// hyphens, not first; githubRepo, a repository's: letters, digits, ".", "_", "-" (pullName says
// which of those GitHub does not take). Both go into a GitHub path sent with the viewer's token.
var (
	githubOwner = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	githubRepo  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
)

// pullName: owner/repo names a repository GitHub may have: not "." or ".." (a path's own, which
// would climb out of /repos/), not ending ".git" (GitHub takes it off).
func pullName(owner, repo string) bool {
	return githubOwner.MatchString(owner) && githubRepo.MatchString(repo) && repo != "." && repo != ".." && !strings.HasSuffix(strings.ToLower(repo), ".git")
}

// githubPull: a pull request named in a channel (owner/repo#n, its address), for its card on the
// page (kumo, 2026-12-01), read with the caller's own bound account, never another's; none bound:
// 204 (the page shows the number and the link out).
func (s *Server) githubPull(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() {
		forbid(w, errGitHubPanel)
		return
	}
	owner, repo := r.PathValue("owner"), r.PathValue("repo")
	n, err := strconv.Atoi(r.PathValue("number"))
	if !pullName(owner, repo) || err != nil || n < 1 {
		refuse(w, http.StatusUnprocessableEntity, "bad_pull", "owner/repo#number")
		return
	}
	_, tok, ok, err := s.st.GitHubToken(githubMember(c))
	if err != nil {
		s.error(w, err)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	p, status, err := readPull(ctx, tok, owner, repo, n)
	if err != nil {
		refuse(w, status, "github", err.Error())
		return
	}
	reply(w, http.StatusOK, p)
}

// readPull is pull request n of owner/repo as GitHub gives it to tok; the status to answer with
// when it does not (404 not there or not seen by that account, 502 GitHub not reached).
func readPull(ctx context.Context, tok, owner, repo string, n int) (api.GitHubPull, int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/repos/%s/%s/pulls/%d", githubAPI, owner, repo, n), nil)
	if err != nil {
		return api.GitHubPull{}, http.StatusInternalServerError, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return api.GitHubPull{}, http.StatusBadGateway, fmt.Errorf("GitHub not reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return api.GitHubPull{}, http.StatusNotFound, errors.New("no such pull request for this GitHub account")
	}
	if resp.StatusCode != http.StatusOK {
		return api.GitHubPull{}, http.StatusBadGateway, fmt.Errorf("GitHub: %s", resp.Status)
	}
	var g struct {
		Title    string               `json:"title"`
		State    string               `json:"state"`
		Draft    bool                 `json:"draft"`
		Merged   bool                 `json:"merged"`
		HTMLURL  string               `json:"html_url"`
		User     githubWho            `json:"user"`
		Head     struct{ Ref string } `json:"head"`
		Base     struct{ Ref string } `json:"base"`
		Add      int                  `json:"additions"`
		Del      int                  `json:"deletions"`
		Files    int                  `json:"changed_files"`
		Comments int                  `json:"comments"`
		Reviews  int                  `json:"review_comments"`
		Created  time.Time            `json:"created_at"`
		Updated  time.Time            `json:"updated_at"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&g); err != nil {
		return api.GitHubPull{}, http.StatusBadGateway, errors.New("GitHub gave no pull request")
	}
	state := g.State
	switch {
	case g.Merged:
		state = "merged"
	case g.State == "open" && g.Draft:
		state = "draft"
	}
	return api.GitHubPull{Owner: owner, Repo: repo, Number: n, Title: g.Title, State: state, Author: g.User.Login, Avatar: g.User.Avatar, Head: g.Head.Ref, Base: g.Base.Ref,
		Additions: g.Add, Deletions: g.Del, Files: g.Files, Comments: g.Comments + g.Reviews, Created: g.Created.UnixMilli(), Updated: g.Updated.UnixMilli(), URL: g.HTMLURL}, 0, nil
}

// UpdateGitHubTokens returns the bound GitHub tokens of this node's approved non-guest logins,
// earliest bound first, for the updater's GitHub API calls. Guest logins are never included.
func (s *Server) UpdateGitHubTokens() []string {
	if s.st == nil {
		return nil
	}
	all, err := s.st.GitHubs()
	if err != nil {
		return nil
	}
	var out []string
	for _, g := range all {
		app, login, ok := s.appLoginOf(g.Member)
		if !ok || app != s.self || login == "" || s.guestLogin(login) {
			continue
		}
		if gt := s.gate(); gt != nil {
			info, ok := gt.Endpoint(login)
			if !ok || info.Kind != gate.KindPanel {
				continue
			}
		}
		if _, tok, ok, err := s.st.GitHubToken(g.Member); ok && err == nil && tok != "" {
			out = append(out, tok)
		}
	}
	return out
}
