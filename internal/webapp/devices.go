package webapp

// A login's devices (设备登录, docs/web.md "设备"), its authenticator (身份验证器) and its passkeys
// bound from its own page: what the server's routes (package server, routes_devices.go) manage,
// who may being theirs to say.

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// Errors.
var (
	ErrNoDevice  = errors.New("webapp: no such device")
	ErrNoPending = errors.New("webapp: no authenticator being bound; begin again")
	ErrBadCode   = errors.New("webapp: wrong code")
	ErrNoSealer  = errors.New("webapp: this store keeps no authenticator")
	ErrNoFlow    = errors.New("webapp: the passkey's ceremony is over; begin again")
	ErrTaken     = errors.New("webapp: that passkey is bound already")
)

// DeviceInfo is a device's login as listed: no cookie, no key.
type DeviceInfo struct {
	ID       string
	Platform string // its browser, or the desktop app's computer
	Device   string // computer, phone… (its passkey's, else as its browser said)
	Via      string // ViaIssue…; "" from before
	App      bool
	Place    string
	Bound    bool // it holds a key of its own
	Legacy   bool // from before device keys, not bound yet
	Current  bool // the one asking
	Expired  bool // its 180 days are over (kept for 续期)
	// RenewLockedUntil: wrong codes stopped its renewal till then (zero: not).
	RenewLockedUntil time.Time
	CreatedAt        time.Time
	LastSeenAt       time.Time
	ExpiresAt        time.Time
}

// Devices are login's devices, newest first; current is the asking one's ID.
func (w *Web) Devices(login, current string) []DeviceInfo {
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []DeviceInfo{}
	for _, s := range w.st.sessions {
		if s.Login != login || sessionGone(s, now) {
			continue
		}
		d := DeviceInfo{ID: s.ID, Platform: s.Platform, Device: w.sessionDeviceLocked(s), Via: s.Via, App: s.App, Place: s.Place,
			Bound: len(s.PubKey) > 0, Legacy: s.legacy(), Current: s.ID == current, Expired: sessionExpired(s, now),
			CreatedAt: s.CreatedAt, LastSeenAt: s.LastSeenAt, ExpiresAt: s.ExpiresAt}
		if d.Device == "" {
			d.Device = cmpOr(s.Device, deviceOfPlatform(s.Platform))
		}
		if now.Before(s.RenewLockedUntil) {
			d.RenewLockedUntil = s.RenewLockedUntil
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b DeviceInfo) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// LockDevice (删除 on the page) ends device id of login: its row goes (no more cookies, no renewal), its cookie
// is refused at once and the requests it has open (streams, WebSockets) end now.
func (w *Web) LockDevice(login, id string) error {
	w.mu.Lock()
	s, ok := w.st.sessions[id]
	if !ok || s.Login != login {
		w.mu.Unlock()
		return ErrNoDevice
	}
	for h, p := range w.prevCookies {
		if p.id == id {
			delete(w.prevCookies, h)
		}
	}
	err := w.commitLocked(Change{DeleteSessions: []string{id}})
	w.mu.Unlock()
	if err != nil {
		return err
	}
	w.cancel(func(f *inFlight) bool { return f.session == id })
	w.log.Info("webapp: device locked", "endpoint", login, "device", id)
	return nil
}

// UnlockRenewal lets device id of login renew again now, before its hour is over.
func (w *Web) UnlockRenewal(login, id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, ok := w.st.sessions[id]
	if !ok || s.Login != login {
		return ErrNoDevice
	}
	s.Fails, s.RenewLockedUntil = 0, time.Time{}
	w.log.Info("webapp: device renewal unlocked", "endpoint", login, "device", id)
	return w.commitLocked(Change{Sessions: []Session{s}})
}

// ---- 签发 for a login there ----

// IssueLink issues (签发) a one-time link (valid InviteTTL) for login: opened, it logs in that one
// device as login. For one whose devices are lost, or expired with nothing bound.
func (w *Web) IssueLink(login string) (InviteLink, error) { return w.issue(login, "") }

// MaxOwnLinks is how many links a login issued for itself may wait unused at once.
const MaxOwnLinks = 5

var (
	// ErrAddedDevice: a device that came in by another's allowing (添加设备) lets no more in.
	ErrAddedDevice = errors.New("webapp: a device added by another's allowing lets no device in")
	// ErrTooManyLinks: MaxOwnLinks links issued for itself wait unused already.
	ErrTooManyLinks = errors.New("webapp: too many issued links wait unused")
)

// IssueOwnLink is 签发 by login for itself, from its device (its device's login's ID): as
// IssueLink, but not from a device that came in by 添加设备 or the terminal (as it allows none,
// approves), and at most MaxOwnLinks unused at once.
func (w *Web) IssueOwnLink(login, device string) (InviteLink, error) {
	if device == "" {
		return InviteLink{}, ErrNoDevice
	}
	return w.issue(login, device)
}

func (w *Web) issue(login, device string) (InviteLink, error) {
	if !w.public {
		return InviteLink{}, ErrNotPublic
	}
	if info, ok := w.core.Endpoint(login); !ok || info.Kind != gate.KindPanel {
		return InviteLink{}, ErrNotFound
	}
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if device != "" {
		s, ok := w.st.sessions[device]
		if !ok || s.Login != login {
			return InviteLink{}, ErrNoDevice
		}
		if !s.approves() {
			return InviteLink{}, ErrAddedDevice
		}
		n := 0
		for _, inv := range w.st.invites {
			if inv.Login == login && now.Before(inv.ExpiresAt) {
				n++
			}
		}
		if n >= MaxOwnLinks {
			return InviteLink{}, ErrTooManyLinks
		}
	}
	token := gate.NewSecret()
	id := gate.NewID(5)
	for w.st.invites[id].ID != "" {
		id = gate.NewID(5)
	}
	inv := Invite{ID: id, Hash: gate.HashSecret(token), Login: login, CreatedAt: now, ExpiresAt: now.Add(InviteTTL)}
	if err := w.commitLocked(Change{Invites: []Invite{inv}}); err != nil {
		return InviteLink{}, err
	}
	w.log.Info("webapp: link issued for a login", "invite", inv.ID, "endpoint", login, "own", device != "")
	return InviteLink{ID: inv.ID, URL: w.joinURL(token), ExpiresAt: inv.ExpiresAt}, nil
}

// IssuedLinks are login's issued links not used yet.
func (w *Web) IssuedLinks(login string) []InviteInfo {
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []InviteInfo{}
	for _, inv := range w.st.state().Invites {
		if inv.Login == login && now.Before(inv.ExpiresAt) {
			out = append(out, InviteInfo{ID: inv.ID, CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt})
		}
	}
	return out
}

// ---- the authenticator ----

// totpAAD binds a login's sealed authenticator secret to it.
func totpAAD(login string) string { return "ir_web totp:" + login }

const totpPendingTTL = 10 * time.Minute

type pendingTOTP struct {
	secret  []byte
	expires time.Time
}

// pendingTOTPs: secrets shown to be bound, by login, till a code confirms one (memory only;
// guarded by Web.mu).
type pendingTOTPs struct {
	m map[string]pendingTOTP
}

// Authenticator says whether login has an authenticator, and since when.
func (w *Web) Authenticator(login string) (bool, time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := w.st.creds[login]
	return len(c.TOTP) > 0, c.TOTPAt
}

// BeginTOTP makes a new authenticator secret for login, to be shown once (its base32 text and
// otpauth:// URI) and bound as a code from it confirms it (ConfirmTOTP). Not stored till then.
func (w *Web) BeginTOTP(login string) (secret, uri string, err error) {
	if _, ok := w.store.(Sealer); !ok {
		return "", "", ErrNoSealer
	}
	info, ok := w.core.Endpoint(login)
	if !ok || info.Kind != gate.KindPanel {
		return "", "", ErrNotFound
	}
	b := gate.RandomBytes(totpBytes)
	w.mu.Lock()
	w.totps.m[login] = pendingTOTP{secret: b, expires: w.now().Add(totpPendingTTL)}
	w.mu.Unlock()
	return totpEncoding.EncodeToString(b), totpURI(b, info.Name, hostOnly(w.host)), nil
}

// ConfirmTOTP binds the secret BeginTOTP made for login once code is one of its: sealed by the
// store, in place of one before.
func (w *Web) ConfirmTOTP(login, code string) error {
	sealer, ok := w.store.(Sealer)
	if !ok {
		return ErrNoSealer
	}
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.totps.m[login]
	if !ok || !now.Before(p.expires) {
		delete(w.totps.m, login)
		return ErrNoPending
	}
	step, good := totpCheck(p.secret, code, now, 0)
	if !good {
		return ErrBadCode
	}
	sealed, err := sealer.Seal(totpAAD(login), p.secret)
	if err != nil {
		return err
	}
	c := w.st.creds[login]
	c.Login, c.TOTP, c.TOTPAt, c.TOTPStep = login, sealed, now, step
	if err := w.commitLocked(Change{Creds: []Cred{c}}); err != nil {
		return err
	}
	delete(w.totps.m, login)
	w.log.Info("webapp: authenticator bound", "endpoint", login)
	return nil
}

// RemoveTOTP takes login's authenticator away: its expired devices renew no more by it.
func (w *Web) RemoveTOTP(login string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.totps.m, login)
	c, ok := w.st.creds[login]
	if !ok || len(c.TOTP) == 0 {
		return nil
	}
	c.TOTP, c.TOTPAt, c.TOTPStep = nil, time.Time{}, 0
	w.log.Info("webapp: authenticator removed", "endpoint", login)
	return w.commitLocked(Change{Creds: []Cred{c}})
}

// openTOTPLocked is c's authenticator secret, in the clear for a moment.
func (w *Web) openTOTPLocked(c Cred) ([]byte, error) {
	sealer, ok := w.store.(Sealer)
	if !ok {
		return nil, ErrNoSealer
	}
	return sealer.Open(totpAAD(c.Login), c.TOTP)
}

// ---- a passkey bound from the login's own page ----

// BindPasskeyOptions begins binding a passkey to login on the device asking: the creation
// options for navigator.credentials.create and the ceremony's ID.
func (w *Web) BindPasskeyOptions(login string) (flowID string, options any, err error) {
	return w.bindOptions(login, flowBind)
}

// PasskeyLink opens only a passkey ceremony. It issues no browser session or device login.
func (w *Web) PasskeyLink(login string) (string, error) {
	if !w.CanBindPasskey() {
		return "", ErrNotPublic
	}
	id := w.flows.put(&flow{kind: flowBindLink, login: login}, w.now())
	return w.origin + "/_ir/bind?bind_passkey=1#" + id, nil
}

func (w *Web) bindOptions(login string, kind flowKind) (flowID string, options any, err error) {
	if !w.CanBindPasskey() {
		return "", nil, ErrNotPublic
	}
	info, ok := w.core.Endpoint(login)
	if !ok || info.Kind != gate.KindPanel {
		return "", nil, ErrNotFound
	}
	// Each its own random user handle and no excludeCredentials: a synced provider shared by two
	// devices may know a passkey it cannot use on this one (see the passkeys' docs).
	handle := gate.RandomBytes(32)
	creation, session, err := w.wa.BeginRegistration(waUser{name: info.Name, cred: Cred{UserHandle: handle}},
		webauthn.WithCredentialParameters(webauthn.CredentialParametersRecommendedL3()))
	if err != nil {
		return "", nil, err
	}
	id := w.flows.put(&flow{kind: kind, session: session, login: login, name: info.Name, handle: handle}, w.now())
	return id, creation.Response, nil
}

// BindPasskey ends the ceremony flowID for login with the browser's response: the passkey is
// login's.
func (w *Web) BindPasskey(login, flowID string, response json.RawMessage, r *http.Request) error {
	f := w.flows.take(flowID, flowBind, w.now())
	if f == nil || f.login != login {
		return ErrNoFlow
	}
	return w.finishPasskey(f, response, r)
}

func (w *Web) finishPasskey(f *flow, response json.RawMessage, r *http.Request) error {
	login, now := f.login, w.now()
	if info, ok := w.core.Endpoint(login); !ok || info.Kind != gate.KindPanel {
		return ErrNotFound
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	var cred *webauthn.Credential
	if err == nil {
		cred, err = w.wa.CreateCredential(waUser{name: f.name, cred: Cred{UserHandle: f.handle}}, *f.session, parsed)
	}
	if err != nil {
		var pe *protocol.Error
		if errors.As(err, &pe) {
			return errors.New("webapp: the passkey does not verify: " + pe.Details)
		}
		return errors.New("webapp: the passkey does not verify")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.st.creds {
		for _, pk := range c.Passkeys {
			if bytes.Equal(pk.Credential.ID, cred.ID) {
				return ErrTaken
			}
		}
	}
	c := w.st.creds[login]
	c.Login = login
	if len(c.UserHandle) == 0 {
		c.UserHandle = f.handle
	}
	c.Passkeys = append(slices.Clone(c.Passkeys), Passkey{Credential: *cred, CreatedAt: now, LastUsedAt: now, UserHandle: f.handle, Platform: platformOf(r.UserAgent())})
	if err := w.commitLocked(Change{Creds: []Cred{c}}); err != nil {
		return err
	}
	w.log.Info("webapp: passkey bound", "endpoint", login, "passkeys", len(c.Passkeys))
	return nil
}

// RenewLocked: wrong codes stopped some device of login from renewing, now.
func (w *Web) RenewLocked(login string) bool {
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range w.st.sessions {
		if s.Login == login && now.Before(s.RenewLockedUntil) {
			return true
		}
	}
	return false
}

// AppOn is the login the desktop app on computer machine (machineid.Hash) is logged in as: its
// newest device's login not past its days, "" for none. The computer that app joins as is that
// login's (kumo, 2026-12-02: computers belong to a person).
func (w *Web) AppOn(machine string) string {
	if machine == "" {
		return ""
	}
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	login, at := "", time.Time{}
	for _, s := range w.st.sessions {
		if !s.App || s.Machine != machine || sessionExpired(s, now) || s.CreatedAt.Before(at) {
			continue
		}
		if info, ok := w.core.Endpoint(s.Login); !ok || info.Kind != gate.KindPanel {
			continue
		}
		login, at = s.Login, s.CreatedAt
	}
	return login
}
