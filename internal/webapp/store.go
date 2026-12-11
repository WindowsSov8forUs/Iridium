package webapp

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// Passkey is a WebAuthn credential of a login of this node, one device of it (or the devices a
// provider syncs it to). Credential holds only public data.
type Passkey struct {
	Credential webauthn.Credential `json:"credential"`
	CreatedAt  time.Time           `json:"createdAt"`
	LastUsedAt time.Time           `json:"lastUsedAt"`
	// UserHandle: its own, random as it was made; empty for one made before a login had several,
	// whose handle is its login's (Cred.UserHandle).
	UserHandle []byte `json:"userHandle,omitempty"`
	// Device: what it is on (api.Device), as set by hand; "" by the browser it is used in.
	Device string `json:"device,omitempty"`
	// Platform: the browser it was made in, "Mac · Chrome" (platformOf).
	Platform string `json:"platform,omitempty"`
}

// handle is the user handle pk was made with.
func (pk Passkey) handle(c Cred) []byte {
	if len(pk.UserHandle) > 0 {
		return pk.UserHandle
	}
	return c.UserHandle
}

// Cred is what the web layer keeps to know a login by: its passkeys, each with its own WebAuthn user
// handle (random per registration; UserHandle is the first's, from before). The login itself
// (name, avatar) is the core's (package gate).
type Cred struct {
	Login      string    `json:"login"`
	UserHandle []byte    `json:"userHandle,omitempty"`
	Passkeys   []Passkey `json:"passkeys,omitempty"`
	// TOTP: its authenticator's secret (devices.go), sealed by the store (Sealer.Seal with
	// totpAAD(Login)), never in the clear; nil for none. TOTPAt: when it was bound; TOTPStep: the
	// last step a code was accepted for (a code is accepted once).
	TOTP     []byte    `json:"totp,omitempty"`
	TOTPAt   time.Time `json:"totpAt,omitzero"`
	TOTPStep int64     `json:"totpStep,omitempty"`
}

// Invite is a slot for a new login of this node, approved beforehand: a one-time registration link.
type Invite struct {
	ID    string `json:"id"`             // short ID for listing and revoking
	Hash  string `json:"hash"`           // SHA-256 (hex) of the token; the token itself is never stored
	Name  string `json:"name,omitempty"` // optional name chosen by the inviter; the joiner may change it
	Setup bool   `json:"setup,omitempty"`
	// Perms: what the login that joins may do (the server's JSON; the web layer does not read it).
	Perms []byte `json:"perms,omitempty"`
	// Login: a link issued for this login (签发 again: one more device of it), not a new login.
	Login     string    `json:"login,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"` // zero for the first-run setup token
}

// Session is a device's login (设备登录): a logged-in browser or desktop app, by ID. It holds
// SessionTTL from when it was made, used or not, if the device holds a key of its own (PubKey,
// devicekey.go); UnboundTTL if not. Expired, it is kept KeepExpired more, so that the device can
// renew it (续期) with the login's authenticator.
//
// Its cookie is short-lived (CookieTTL): Hash is the SHA-256 (hex) of the current one's value,
// CookieUntil its end; the device gets the next by signing a challenge with its key. One from
// before device keys (no PubKey, no Via) has its old long cookie till it binds a key.
type Session struct {
	ID          string    `json:"id"` // how it is named outside (listed, locked); never a cookie's hash
	Hash        string    `json:"hash"`
	CookieUntil time.Time `json:"cookieUntil,omitzero"`
	// PubKey: the device's key's public half (PKIX, P-256), nil for none (未绑定).
	PubKey []byte `json:"pubKey,omitempty"`
	Login  string `json:"login"`
	// Via: how it came: ViaIssue, ViaDevice, ViaPasskey, ViaRenew; "" from before (a passkey's,
	// or the desktop app's by another device if App).
	Via string `json:"via,omitempty"`
	// Platform: its browser ("Mac · Chrome"), or the desktop app's computer as it named itself;
	// Place: the country its address was in as it came (Cloudflare's CF-IPCountry), "" unknown.
	Platform string `json:"platform,omitempty"`
	Place    string `json:"place,omitempty"`
	// Fails: wrong authenticator codes in a row as it renews; at maxRenewFails renewing it is
	// refused till RenewLockedUntil (an hour), or till one not a guest unlocks it.
	Fails            int       `json:"fails,omitempty"`
	RenewLockedUntil time.Time `json:"renewLockedUntil,omitzero"`
	// Passkey: the credential ID it logged in with (nil for one from before); Device, what its
	// browser said it is (deviceOfBrowser), for a passkey set to none by hand.
	Passkey    []byte    `json:"passkey,omitempty"`
	Device     string    `json:"device,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	ExpiresAt  time.Time `json:"expiresAt"`     // the device's login's end
	App        bool      `json:"app,omitempty"` // the desktop app's (applogin.go): its cookie is Lax
	// Machine: the desktop app's computer (appStartRequest.Machine), "" for any other: the
	// computer it joins as is this login's (AppOn).
	Machine string `json:"machine,omitempty"`
}

// legacy: s is from before device keys (its cookie the old long one), till it binds a key.
func (s Session) legacy() bool { return len(s.PubKey) == 0 && s.Via == "" }

// State is everything the web layer persists.
type State struct {
	Creds    []Cred    `json:"creds"`
	Invites  []Invite  `json:"invites"`
	Sessions []Session `json:"sessions"`
}

// Change is one atomic update: the deletions, then the upserts (by login, or ID).
type Change struct {
	DeleteInvites  []string
	DeleteSessions []string // sessions' IDs
	Creds          []Cred
	Invites        []Invite
	Sessions       []Session
}

func (c Change) empty() bool {
	return len(c.DeleteInvites)+len(c.DeleteSessions)+len(c.Creds)+len(c.Invites)+len(c.Sessions) == 0
}

// Store persists the web layer's state. It is small: Load is called once, from New, and every change
// goes through Apply, which must be atomic.
//
// The SQLite store (package store) keeps a login's credentials in its row of logins (user_handle,
// passkeys; the row is the core's and goes with the login), invites in invites and sessions in
// web_sessions.
type Store interface {
	Load() (State, error)
	Apply(Change) error
}

// Sealer is a Store that seals what must not be kept in the clear (an authenticator's secret):
// the SQLite store under the credentials' key (secrets.key), AES-256-GCM; aad binds a sealed value
// to its place. A Store without it binds no authenticator.
type Sealer interface {
	Seal(aad string, plain []byte) ([]byte, error)
	Open(aad string, sealed []byte) ([]byte, error)
}

type memState struct {
	creds    map[string]Cred
	invites  map[string]Invite
	sessions map[string]Session // by ID
	byHash   map[string]string  // a session's current cookie's hash → its ID
}

func newMemState(s State) *memState {
	m := &memState{creds: map[string]Cred{}, invites: map[string]Invite{}, sessions: map[string]Session{}, byHash: map[string]string{}}
	m.apply(Change{Creds: s.Creds, Invites: s.Invites, Sessions: s.Sessions})
	return m
}

func (m *memState) apply(c Change) {
	for _, id := range c.DeleteInvites {
		delete(m.invites, id)
	}
	for _, id := range c.DeleteSessions {
		if s, ok := m.sessions[id]; ok {
			delete(m.byHash, s.Hash)
			delete(m.sessions, id)
		}
	}
	for _, x := range c.Creds {
		m.creds[x.Login] = x
	}
	for _, i := range c.Invites {
		m.invites[i.ID] = i
	}
	for _, s := range c.Sessions {
		if old, ok := m.sessions[s.ID]; ok {
			delete(m.byHash, old.Hash)
		}
		m.sessions[s.ID] = s
		if s.Hash != "" {
			m.byHash[s.Hash] = s.ID
		}
	}
}

func (m *memState) state() State {
	return State{
		Creds:    gate.SortedValues(m.creds, func(c Cred) (time.Time, string) { return time.Time{}, c.Login }),
		Invites:  gate.SortedValues(m.invites, func(i Invite) (time.Time, string) { return i.CreatedAt, i.ID }),
		Sessions: gate.SortedValues(m.sessions, func(s Session) (time.Time, string) { return s.CreatedAt, s.ID }),
	}
}

// JSONStore is a Store in one JSON file, written atomically with mode 0600 (for tests).
type JSONStore struct {
	path string
	mu   sync.Mutex
	cur  *memState
	key  []byte // Seal's, read or made as first needed
}

type jsonFile struct {
	Version int `json:"version"`
	State
}

// OpenJSONStore opens (or prepares) the file at path.
func OpenJSONStore(path string) (*JSONStore, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	s := &JSONStore{path: path, cur: newMemState(State{})}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f jsonFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("web store %s: %w", path, err)
	}
	s.cur = newMemState(f.State)
	return s, nil
}

// Load returns the stored state.
func (s *JSONStore) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur.state(), nil
}

// Apply writes the state with c applied.
func (s *JSONStore) Apply(c Change) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := newMemState(s.cur.state())
	next.apply(c)
	data, err := json.MarshalIndent(jsonFile{Version: 1, State: next.state()}, "", "  ")
	if err != nil {
		return err
	}
	if err := gate.WriteFileAtomic(s.path, append(data, '\n')); err != nil {
		return err
	}
	s.cur = next
	return nil
}

// Seal seals plain under a key in the file beside the store's (path + ".key", 0600, made the first
// time), AES-256-GCM, the nonce first: as the SQLite store does with its credentials' key.
func (s *JSONStore) Seal(aad string, plain []byte) ([]byte, error) {
	g, err := s.aead()
	if err != nil {
		return nil, err
	}
	nonce := gate.RandomBytes(g.NonceSize())
	return g.Seal(nonce, nonce, plain, []byte(aad)), nil
}

// Open opens what Seal sealed with the same aad.
func (s *JSONStore) Open(aad string, sealed []byte) ([]byte, error) {
	g, err := s.aead()
	if err != nil {
		return nil, err
	}
	if len(sealed) < g.NonceSize() {
		return nil, errors.New("web store: sealed value too short")
	}
	return g.Open(nil, sealed[:g.NonceSize()], sealed[g.NonceSize():], []byte(aad))
}

func (s *JSONStore) aead() (cipher.AEAD, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil {
		k, err := os.ReadFile(s.path + ".key")
		if errors.Is(err, os.ErrNotExist) {
			k = gate.RandomBytes(32)
			err = gate.WriteFileAtomic(s.path+".key", k)
		}
		if err != nil {
			return nil, err
		}
		if len(k) != 32 {
			return nil, errors.New("web store: not a 32-byte key")
		}
		s.key = k
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
