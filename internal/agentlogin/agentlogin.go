// Package agentlogin tells whether an agent's login or settings changed: a mark of each kind,
// the same while the account it is logged in to and its settings stay (otae-c, 2026-12-05: a
// Codex logged in to Plus offered the Free account's lone model, which the sessions from before
// kept saying). The models an agent said under another mark are not its models now.
//
// The account is read from the files the agent keeps it in, by the fields that name it (who, which
// organisation, which plan, API key or login), not by when they were written: an access token is
// written anew every hour or so (agy's, Claude's, pi's) with the account the same. Claude's
// settings.json, written at each /model, by what in it picks the login or the endpoint; other
// settings files and dsh's, which change by hand alone, by when they were written.
//
// What is read stays in this package: a mark is an HMAC of it under a key of this Iridium's, so
// neither an API key nor an address can be had from one; nothing read is kept, logged or said.
package agentlogin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/agent/codex"
	"github.com/kumoSleeping/iridium/internal/api"
)

// Where is where an agent keeps its files: the user's home and the agents' environment (the
// homes they are pointed at: CLAUDE_CONFIG_DIR, CODEX_HOME, DSH_HOME, PI_CODING_AGENT_DIR).
type Where struct {
	Home string
	Env  []string
}

func (w Where) env(k string) string {
	for i := len(w.Env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(w.Env[i], k+"="); ok {
			return v
		}
	}
	return ""
}

func (w Where) dir(envKey string, def ...string) string {
	if v := w.env(envKey); v != "" {
		return v
	}
	return filepath.Join(append([]string{w.Home}, def...)...)
}

// source is what a kind's mark is made of: files read for their fields (account: each read for
// what names the account, or the endpoint, in it), files and folders by when they were written
// (stamped), and environment variables that point the agent elsewhere (env).
type source struct {
	account []field
	stamped []string
	env     []string
}

// field is a file read for its fields: read says what in it counts.
type field struct {
	path string
	read func(path string) []string
}

func sourceOf(kind api.Agent, w Where) (source, bool) {
	switch kind {
	case api.AgentClaude:
		dir := w.env("CLAUDE_CONFIG_DIR")
		state := filepath.Join(w.Home, ".claude.json")
		if dir != "" {
			state = filepath.Join(dir, ".claude.json")
		} else {
			dir = filepath.Join(w.Home, ".claude")
		}
		// The account is in .claude.json's oauthAccount on every system (macOS keeps the login
		// itself in the keychain); the file is written all the time, its account seldom.
		// settings.json is written at each /model, effort, theme: what in it picks the login,
		// the endpoint or the models alone.
		return source{account: []field{{state, claudeAccount}, {filepath.Join(dir, "settings.json"), claudeSettings}},
			env: []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"}}, true
	case api.AgentCodex:
		dir := w.dir("CODEX_HOME", ".codex")
		return source{account: []field{{filepath.Join(dir, "auth.json"), codexAccount}}, stamped: []string{filepath.Join(dir, "config.toml"), codex.ManagedPath(dir)},
			env: []string{"OPENAI_API_KEY", "OPENAI_BASE_URL"}}, true
	case api.AgentAgy:
		dir := filepath.Join(w.Home, ".gemini", "antigravity-cli")
		return source{account: []field{{filepath.Join(dir, "antigravity-oauth-token"), agyAccount}}, stamped: []string{filepath.Join(dir, "settings.json")}}, true
	case api.AgentPi:
		// auth.json is written anew at each OAuth token refresh, settings.json at each model or
		// level picked: the logins by their fields; models.json (the providers it has, by hand)
		// by when it was written.
		dir := w.dir("PI_CODING_AGENT_DIR", ".pi", "agent")
		return source{account: []field{{filepath.Join(dir, "auth.json"), piAccount}}, stamped: []string{filepath.Join(dir, "models.json")}}, true
	case api.AgentDsh:
		dir := w.dir("DSH_HOME", ".dsh")
		return source{stamped: []string{filepath.Join(dir, ".credentials.yaml"), filepath.Join(dir, "cordis.patch.yml"), filepath.Join(dir, "profiles")}}, true
	}
	return source{}, false
}

// claudeAccount: who, which organisation, which plan (oauthAccount); none for an API key's.
func claudeAccount(path string) []string {
	var f struct {
		OAuthAccount struct {
			AccountUUID      string `json:"accountUuid"`
			OrganizationUUID string `json:"organizationUuid"`
			Plan             string `json:"planDisplayName"`
			Billing          string `json:"billingType"`
			OrgTier          string `json:"organizationRateLimitTier"`
			UserTier         string `json:"userRateLimitTier"`
		} `json:"oauthAccount"`
	}
	if !readJSON(path, &f) {
		return nil
	}
	a := f.OAuthAccount
	return []string{a.AccountUUID, a.OrganizationUUID, a.Plan, a.Billing, a.OrgTier, a.UserTier}
}

// claudeSettingsKeys are the settings of Claude's settings.json that pick its login, its endpoint
// or its models; its env's, those named by claudeSettingsEnv.
var claudeSettingsKeys = []string{"apiKeyHelper", "forceLoginMethod", "forceLoginOrgUUID", "availableModels", "modelOverrides", "awsAuthRefresh", "awsCredentialExport", "gcpAuthRefresh"}

// claudeSettingsEnv: an env variable of Claude's settings that points it elsewhere (a key, a
// base URL, Bedrock or Vertex and their accounts, the models it maps to).
func claudeSettingsEnv(k string) bool {
	for _, p := range []string{"ANTHROPIC_", "CLAUDE_CODE_USE_", "AWS_", "CLOUD_ML_", "VERTEX_"} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// claudeSettings: of Claude's settings.json, what picks the login, the endpoint, the models
// (claudeSettingsKeys, claudeSettingsEnv); not the model picked, the effort, the theme.
func claudeSettings(path string) []string {
	var f map[string]any
	if !readJSON(path, &f) {
		return nil
	}
	var out []string
	for _, k := range claudeSettingsKeys {
		if v, ok := f[k]; ok {
			b, _ := json.Marshal(v)
			out = append(out, k, string(b))
		}
	}
	env, _ := f["env"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(env)) {
		if claudeSettingsEnv(k) {
			b, _ := json.Marshal(env[k])
			out = append(out, k, string(b))
		}
	}
	return out
}

// codexAccount: API key or ChatGPT login, the account, its plan (the id token's claims, read
// unverified: they only tell a change).
func codexAccount(path string) []string {
	var f struct {
		Mode   string `json:"auth_mode"`
		APIKey string `json:"OPENAI_API_KEY"`
		Tokens struct {
			Account string `json:"account_id"`
			IDToken string `json:"id_token"`
		} `json:"tokens"`
	}
	if !readJSON(path, &f) {
		return nil
	}
	var claims struct {
		Auth struct {
			Plan string `json:"chatgpt_plan_type"`
			User string `json:"chatgpt_user_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if parts := strings.Split(f.Tokens.IDToken, "."); len(parts) == 3 {
		if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "=")); err == nil {
			_ = json.Unmarshal(b, &claims)
		}
	}
	return []string{f.Mode, f.APIKey, f.Tokens.Account, claims.Auth.User, claims.Auth.Plan}
}

// agyAccount: how it logged in, and as whom.
func agyAccount(path string) []string {
	var f struct {
		Method string `json:"auth_method"`
		Email  string `json:"id_token_email"`
	}
	if !readJSON(path, &f) {
		return nil
	}
	return []string{f.Method, f.Email}
}

// piAccount: each provider logged in to, how (API key or OAuth) and, an OAuth login's, all but
// its tokens and their expiry (which a refresh writes anew): the account, the enterprise, the
// project it names.
func piAccount(path string) []string {
	var f map[string]map[string]any
	if !readJSON(path, &f) {
		return nil
	}
	var out []string
	for _, provider := range slices.Sorted(maps.Keys(f)) {
		out = append(out, provider)
		c := f[provider]
		for _, k := range slices.Sorted(maps.Keys(c)) {
			if c["type"] == "oauth" && (k == "access" || k == "refresh" || k == "expires") {
				continue
			}
			b, _ := json.Marshal(c[k]) // its keys sorted, however it was written
			out = append(out, k, string(b))
		}
	}
	return out
}

func readJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, v) == nil
}

// stamp is when path was written and its size; a folder's, each entry's in it too. "-": none.
func stamp(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	s := strconv.FormatInt(fi.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(fi.Size(), 10)
	if !fi.IsDir() {
		return s
	}
	es, _ := os.ReadDir(path)
	for _, e := range es {
		if i, err := e.Info(); err == nil {
			s += "," + e.Name() + ":" + strconv.FormatInt(i.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(i.Size(), 10)
		}
	}
	return s
}

// Marker makes the marks. Its key is this Iridium's (kept by its caller); a kind's account files
// are read again only when one of them was written since.
type Marker struct {
	key []byte
	w   Where

	mu    sync.Mutex
	known map[api.Agent]marked
}

type marked struct {
	stamps []string // the account files' stamps it was read at
	fields string   // HMAC of the fields read then
}

func NewMarker(key []byte, w Where) *Marker { return &Marker{key: key, w: w} }

// Mark is kind's mark now; "" for a kind whose login is not known here (any change goes
// unseen).
func (m *Marker) Mark(kind api.Agent) string {
	src, ok := sourceOf(kind, m.w)
	if !ok {
		return ""
	}
	mac := hmac.New(sha256.New, m.key)
	put := func(s string) { mac.Write([]byte(s)); mac.Write([]byte{0}) }
	put(string(kind))
	put(m.fields(kind, src))
	for _, p := range src.stamped {
		put(stamp(p))
	}
	for _, k := range src.env {
		put(m.w.env(k))
	}
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// Account is kind's account mark now: what its account files name and the variables that point
// it elsewhere, not its other settings (Mark's stamped files), so the same account under other
// settings has the same mark. "" for a kind whose account is not read here (dsh) or none of whose
// account files is there (agy's login in a keyring).
func (m *Marker) Account(kind api.Agent) string {
	src, ok := sourceOf(kind, m.w)
	if !ok || !slices.ContainsFunc(src.account, func(a field) bool { return stamp(a.path) != "-" }) {
		return ""
	}
	mac := hmac.New(sha256.New, m.key)
	put := func(s string) { mac.Write([]byte(s)); mac.Write([]byte{0}) }
	put("account")
	put(string(kind))
	put(m.fields(kind, src))
	for _, k := range src.env {
		put(m.w.env(k))
	}
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// fields is the HMAC of what kind's account files name, read again only if one was written since.
func (m *Marker) fields(kind api.Agent, src source) string {
	if len(src.account) == 0 {
		return ""
	}
	stamps := make([]string, len(src.account))
	for i, a := range src.account {
		stamps[i] = stamp(a.path)
	}
	m.mu.Lock()
	k, ok := m.known[kind]
	m.mu.Unlock()
	if ok && slices.Equal(k.stamps, stamps) {
		return k.fields
	}
	mac := hmac.New(sha256.New, m.key)
	for _, a := range src.account {
		for _, f := range a.read(a.path) {
			mac.Write([]byte(f))
			mac.Write([]byte{0})
		}
		mac.Write([]byte{1})
	}
	k = marked{stamps: stamps, fields: hex.EncodeToString(mac.Sum(nil))}
	m.mu.Lock()
	if m.known == nil {
		m.known = map[api.Agent]marked{}
	}
	m.known[kind] = k
	m.mu.Unlock()
	return k.fields
}
