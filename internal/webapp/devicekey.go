package webapp

// A device's key (内置验证器, docs/web.md "设备的钥匙"): each device's login is bound to a key pair
// its page made with WebCrypto (ECDSA P-256, the private half not extractable, kept in the
// browser's IndexedDB), the public half registered with its row as it logs in. Its cookie is
// short-lived (CookieTTL); the next one is had by signing a challenge with the key:
//
//  1. POST /_ir/api/device/challenge {device} → {nonce}: random, for that device, one use, a minute.
//  2. POST /_ir/api/device/renew {device, nonce, signature[, code]}: the signature (IEEE P1363, as
//     WebCrypto gives it) of proofMessage(origin, device, nonce). The device's login live: the next
//     cookie. Expired (its 180 days over) but kept: 续期 with the login's authenticator's code, on
//     this device alone; wrong codes lock that for an hour (maxRenewFails).
//
// A cookie copied out of the browser works till its end and is not renewed: no key. A page that
// cannot keep a key (no WebCrypto or IndexedDB, a private window that drops it) logs in without
// one: 未绑定, for the browser's session, UnboundTTL at most. One from before device keys binds a
// key as it is next used (POST /_ir/api/device/bind {key}, with its cookie).

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"math/big"
	"net/http"
	"time"

	"github.com/kumoSleeping/iridium/internal/gate"
)

const (
	challengeTTL  = time.Minute
	maxChallenges = 2000
	// maxRenewFails wrong codes in a row as a device renews lock its renewal for renewLock (an
	// hour; kumo, 2026-12-02), or till one not a guest unlocks it.
	maxRenewFails = 10
	renewLock     = time.Hour
)

type challenge struct {
	device  string
	expires time.Time
}

// proofMessage is what a device signs: this Iridium's origin, the device's ID and the server's
// nonce, so that a signature is good for nothing else.
func proofMessage(origin, device, nonce string) []byte {
	return []byte("iridium-device-proof\n" + origin + "\n" + device + "\n" + nonce)
}

// parseDeviceKey reads a device's public key (PKIX, base64url): ECDSA P-256 only. "" is none.
func parseDeviceKey(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	der, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(der) > 512 {
		return nil, errors.New("not a key")
	}
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	if ec, ok := k.(*ecdsa.PublicKey); !ok || ec.Curve != elliptic.P256() {
		return nil, errors.New("not a P-256 key")
	}
	return der, nil
}

// verifyProof checks sig (r‖s, 64 bytes) of msg by the device's key der.
func verifyProof(der, msg, sig []byte) bool {
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return false
	}
	pub, ok := k.(*ecdsa.PublicKey)
	if !ok || len(sig) != 64 {
		return false
	}
	h := sha256.Sum256(msg)
	return ecdsa.Verify(pub, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
}

type challengeRequest struct {
	Device string `json:"device"`
}

// apiChallenge gives a nonce for a device to sign; for any device named (whether there is one is
// told by renew alone).
func (w *Web) apiChallenge(rw http.ResponseWriter, r *http.Request) {
	var req challengeRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	if req.Device == "" || len(req.Device) > 64 {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_request"})
		return
	}
	now := w.now()
	nonce := gate.NewSecret()
	w.mu.Lock()
	if len(w.challenges) >= maxChallenges {
		for n, c := range w.challenges {
			if !now.Before(c.expires) {
				delete(w.challenges, n)
			}
		}
	}
	if len(w.challenges) >= maxChallenges {
		w.mu.Unlock()
		writeJSON(rw, http.StatusTooManyRequests, apiError{"too_many"})
		return
	}
	w.challenges[nonce] = challenge{device: req.Device, expires: now.Add(challengeTTL)}
	w.mu.Unlock()
	writeJSON(rw, http.StatusOK, map[string]string{"nonce": nonce})
}

type renewRequest struct {
	Device    string `json:"device"`
	Nonce     string `json:"nonce"`
	Signature string `json:"signature"` // base64url
	Code      string `json:"code,omitempty"`
}

// renewReply: the device's login renewed (ok, its cookie set), or why not: expired (its 180 days
// are over: Renew says the authenticator may renew it here, Locked that wrong codes stopped that
// for now), and the login's name.
type renewReply struct {
	OK     bool   `json:"ok,omitempty"`
	Code   string `json:"code,omitempty"`
	Device string `json:"device,omitempty"`
	Until  int64  `json:"until,omitempty"` // the new cookie's end (ms)
	Name   string `json:"name,omitempty"`
	Renew  bool   `json:"renew,omitempty"`
	Locked bool   `json:"locked,omitempty"`
}

// apiRenew: the device proves it holds its key: the next cookie; or, its login expired, 续期 with
// the authenticator's code.
func (w *Web) apiRenew(rw http.ResponseWriter, r *http.Request, key string) {
	var req renewRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	sig, err := base64.RawURLEncoding.DecodeString(req.Signature)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_request"})
		return
	}
	now := w.now()
	w.mu.Lock()
	c, ok := w.challenges[req.Nonce]
	delete(w.challenges, req.Nonce) // one use, whatever comes of it
	s, found := w.st.sessions[req.Device]
	if !ok || c.device != req.Device || !now.Before(c.expires) || !found || len(s.PubKey) == 0 ||
		!verifyProof(s.PubKey, proofMessage(w.origin, req.Device, req.Nonce), sig) {
		w.mu.Unlock()
		w.failed(rw, key, "device proof", http.StatusForbidden, "bad_proof", nil)
		return
	}
	info, live := w.core.Endpoint(s.Login)
	if !live || info.Kind != gate.KindPanel || sessionGone(s, now) {
		w.commitLocked(Change{DeleteSessions: []string{s.ID}})
		w.mu.Unlock()
		w.failed(rw, key, "device proof", http.StatusForbidden, "bad_proof", errors.New("its login is gone"))
		return
	}
	if !sessionExpired(s, now) {
		token := w.nextCookieLocked(&s, now)
		s.LastSeenAt = now
		err := w.commitLocked(Change{Sessions: []Session{s}})
		w.mu.Unlock()
		if err != nil {
			writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
			return
		}
		w.setCookie(rw, token, s, now)
		writeJSON(rw, http.StatusOK, renewReply{OK: true, Device: s.ID, Until: s.CookieUntil.UnixMilli(), Name: info.Name})
		return
	}
	// Expired: 续期, on this device (its key proved), with the authenticator alone.
	cred := w.st.creds[s.Login]
	locked := now.Before(s.RenewLockedUntil)
	// A terminal's login (ViaCLI) is not renewed: it logs in again (ir login).
	reply := renewReply{Code: "expired", Name: info.Name, Renew: len(cred.TOTP) > 0 && !locked && s.Via != ViaCLI, Locked: locked && len(cred.TOTP) > 0}
	if req.Code == "" || !reply.Renew {
		w.mu.Unlock()
		writeJSON(rw, http.StatusForbidden, reply)
		return
	}
	secret, err := w.openTOTPLocked(cred)
	if err != nil {
		w.mu.Unlock()
		w.log.Error("webapp: the authenticator's secret", "endpoint", s.Login, "err", err)
		writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		return
	}
	step, good := totpCheck(secret, req.Code, now, cred.TOTPStep)
	if !good {
		s.Fails++
		reply.Code = "bad_code"
		if s.Fails >= maxRenewFails {
			s.Fails, s.RenewLockedUntil = 0, now.Add(renewLock)
			reply.Renew, reply.Locked, reply.Code = false, true, "renew_locked"
			w.log.Warn("webapp: a device's renewal locked: wrong codes", "endpoint", s.Login, "name", info.Name, "device", s.ID, "until", s.RenewLockedUntil, "client", key)
		}
		w.commitLocked(Change{Sessions: []Session{s}})
		w.mu.Unlock()
		if reply.Locked && w.cfg.OnPasskey != nil {
			w.cfg.OnPasskey(s.Login)
		}
		w.tries.fail(key, now)
		w.log.Info("webapp: renewal failed", "client", key, "device", s.ID)
		writeJSON(rw, http.StatusForbidden, reply)
		return
	}
	cred.TOTPStep = step
	s.Fails, s.RenewLockedUntil = 0, time.Time{}
	s.Via, s.CreatedAt, s.LastSeenAt, s.ExpiresAt = ViaRenew, now, now, now.Add(SessionTTL)
	token := w.nextCookieLocked(&s, now)
	err = w.commitLocked(Change{Creds: []Cred{cred}, Sessions: []Session{s}})
	w.mu.Unlock()
	if err != nil {
		writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		return
	}
	w.core.Seen(s.Login)
	w.log.Info("webapp: device renewed", "endpoint", s.Login, "name", info.Name, "device", s.ID, "client", key)
	if w.cfg.OnPasskey != nil {
		w.cfg.OnPasskey(s.Login)
	}
	w.setCookie(rw, token, s, now)
	writeJSON(rw, http.StatusOK, renewReply{OK: true, Device: s.ID, Until: s.CookieUntil.UnixMilli(), Name: info.Name})
}

type bindKeyRequest struct {
	Key string `json:"key"`
}

// apiBindKey: a device logged in from before device keys binds one, with its cookie, and moves to
// short cookies: its 180 days from now; the old long cookie is good no more.
func (w *Web) apiBindKey(rw http.ResponseWriter, r *http.Request, key string) {
	s, ok := w.identify(r, w.now())
	if !ok {
		writeJSON(rw, http.StatusUnauthorized, apiError{"unauthenticated"})
		return
	}
	var req bindKeyRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	pub, err := parseDeviceKey(req.Key)
	if err != nil || pub == nil {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_key"})
		return
	}
	now := w.now()
	w.mu.Lock()
	s, found := w.st.sessions[s.ID]
	if !found || !s.legacy() {
		w.mu.Unlock()
		writeJSON(rw, http.StatusConflict, apiError{"bound"})
		return
	}
	s.PubKey, s.ExpiresAt = pub, now.Add(SessionTTL)
	s.Hash = "" // the long cookie is not kept as the one before
	token := w.nextCookieLocked(&s, now)
	err = w.commitLocked(Change{Sessions: []Session{s}})
	w.mu.Unlock()
	if err != nil {
		writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		return
	}
	w.cancel(func(f *inFlight) bool { return f.session == s.ID && f.until.After(s.CookieUntil) })
	w.log.Info("webapp: device bound its key", "endpoint", s.Login, "device", s.ID, "client", key)
	w.setCookie(rw, token, s, now)
	writeJSON(rw, http.StatusOK, renewReply{OK: true, Device: s.ID, Until: s.CookieUntil.UnixMilli()})
}
