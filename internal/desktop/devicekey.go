package desktop

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
)

// Native device keys for the desktop app (docs/app.md, docs/web.md "设备的钥匙"): instead of keeping
// ECDSA P-256 CryptoKey objects in WKWebView's IndexedDB (which creates a macOS Keychain master key
// tied to the ad-hoc binary signature and prompts on every update), the desktop process holds per-origin
// P-256 private keys in a 0600 file in its config directory and signs webapp device-proof challenges
// through the IRApp bridge. The origin is always derived on the Go side from the calling page's URL.

const (
	deviceKeyProofPrefix = "iridium-device-proof\n"
	deviceKeysFileName   = "device-keys.json"
	maxDeviceIDLen       = 64
	maxNonceLen          = 256
)

var (
	errUntrustedOrigin = errors.New("untrusted origin")
	errNoDeviceKey     = errors.New("no device key")
	errBadDeviceArg    = errors.New("bad device key argument")
)

type deviceKeyEntry struct {
	Device     string `json:"device,omitempty"`
	Key        string `json:"key,omitempty"`
	PendingKey string `json:"pendingKey,omitempty"`
}

type deviceKeyStore struct {
	mu     sync.Mutex
	pathFn func() (string, error)
}

var defaultDeviceKeys = &deviceKeyStore{}

func deviceKeysPath() (string, error) {
	p, err := configPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), deviceKeysFileName), nil
}

func (s *deviceKeyStore) path() (string, error) {
	if s.pathFn != nil {
		return s.pathFn()
	}
	return deviceKeysPath()
}

func validDeviceKeyOrigin(origin string) error {
	if origin == "" || ownPage(origin) || originOf(origin) != origin {
		return errUntrustedOrigin
	}
	return nil
}

func (s *deviceKeyStore) loadLocked() (map[string]deviceKeyEntry, string, error) {
	p, err := s.path()
	if err != nil {
		return nil, "", err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]deviceKeyEntry{}, p, nil
	}
	if err != nil {
		return nil, "", err
	}
	m := map[string]deviceKeyEntry{}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, "", err
		}
	}
	return m, p, nil
}

func saveDeviceKeysFile(p string, m map[string]deviceKeyEntry) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".device-keys-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	ok = true
	return nil
}

// New generates an ECDSA P-256 key pair for origin, stores it as pending without overwriting an
// active key yet, and returns the SPKI public key in raw base64url encoding.
func (s *deviceKeyStore) New(origin string) (string, error) {
	if err := validDeviceKeyOrigin(origin); err != nil {
		return "", err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", err
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	m, p, err := s.loadLocked()
	if err != nil {
		return "", err
	}
	e := m[origin]
	e.PendingKey = base64.StdEncoding.EncodeToString(pkcs8)
	m[origin] = e
	if err := saveDeviceKeysFile(p, m); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(spki), nil
}

// Save promotes origin's pending key to its active key under device ID.
func (s *deviceKeyStore) Save(origin, device string) error {
	if err := validDeviceKeyOrigin(origin); err != nil {
		return err
	}
	if device == "" || len(device) > maxDeviceIDLen {
		return errBadDeviceArg
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, p, err := s.loadLocked()
	if err != nil {
		return err
	}
	e := m[origin]
	if e.PendingKey == "" {
		return errNoDeviceKey
	}
	e.Device = device
	e.Key = e.PendingKey
	e.PendingKey = ""
	m[origin] = e
	return saveDeviceKeysFile(p, m)
}

// Get returns origin's active device ID, or "" if none is stored.
func (s *deviceKeyStore) Get(origin string) (string, error) {
	if err := validDeviceKeyOrigin(origin); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, _, err := s.loadLocked()
	if err != nil {
		return "", err
	}
	e := m[origin]
	if e.Device == "" || e.Key == "" {
		return "", nil
	}
	return e.Device, nil
}

// Sign signs the webapp device proof for (origin, device, nonce) using origin's active P-256 key,
// returning the 64-byte IEEE P1363 (r||s) signature in raw base64url encoding.
func (s *deviceKeyStore) Sign(origin, device, nonce string) (string, error) {
	if err := validDeviceKeyOrigin(origin); err != nil {
		return "", err
	}
	if device == "" || len(device) > maxDeviceIDLen || nonce == "" || len(nonce) > maxNonceLen {
		return "", errBadDeviceArg
	}
	s.mu.Lock()
	m, _, err := s.loadLocked()
	e := m[origin]
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	if e.Device == "" || e.Key == "" || e.Device != device {
		return "", errNoDeviceKey
	}
	der, err := base64.StdEncoding.DecodeString(e.Key)
	if err != nil {
		return "", errNoDeviceKey
	}
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return "", errNoDeviceKey
	}
	priv, ok := k.(*ecdsa.PrivateKey)
	if !ok || priv.Curve != elliptic.P256() {
		return "", errNoDeviceKey
	}
	h := sha256.Sum256([]byte(deviceKeyProofPrefix + origin + "\n" + e.Device + "\n" + nonce))
	r, sv, err := ecdsa.Sign(rand.Reader, priv, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return base64.RawURLEncoding.EncodeToString(sig), nil
}

// Forget removes any active or pending key stored for origin.
func (s *deviceKeyStore) Forget(origin string) error {
	if err := validDeviceKeyOrigin(origin); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, p, err := s.loadLocked()
	if err != nil {
		return err
	}
	if _, ok := m[origin]; !ok {
		return nil
	}
	delete(m, origin)
	return saveDeviceKeysFile(p, m)
}

func (b *bridge) keyStore() *deviceKeyStore {
	if b.keys != nil {
		return b.keys
	}
	return defaultDeviceKeys
}

func (b *bridge) callerOrigin(ctx context.Context) (string, error) {
	var raw string
	if b.originFn != nil {
		raw = b.originFn(ctx)
	} else if p := mygo.CallerPage(ctx); p != nil {
		raw = p.URL()
	}
	o := originOf(raw)
	if err := validDeviceKeyOrigin(o); err != nil {
		return "", err
	}
	return o, nil
}

// DeviceKeyNew generates a pending P-256 device key for the calling page's origin and returns its
// SPKI public key (raw base64url).
func (b *bridge) DeviceKeyNew(ctx context.Context) (string, error) {
	o, err := b.callerOrigin(ctx)
	if err != nil {
		return "", err
	}
	return b.keyStore().New(o)
}

// DeviceKeySave binds the calling page's pending device key to device ID.
func (b *bridge) DeviceKeySave(ctx context.Context, device string) error {
	o, err := b.callerOrigin(ctx)
	if err != nil {
		return err
	}
	if err := b.keyStore().Save(o, device); err != nil {
		return err
	}
	if b.u != nil {
		b.u.sideRestart(o)
	}
	return nil
}

// DeviceKeyGet returns the active device ID stored for the calling page's origin ("" if none).
func (b *bridge) DeviceKeyGet(ctx context.Context) (string, error) {
	o, err := b.callerOrigin(ctx)
	if err != nil {
		return "", err
	}
	return b.keyStore().Get(o)
}

// DeviceKeySign signs a device-proof challenge for the calling page's origin and returns the 64-byte
// IEEE P1363 signature (raw base64url).
func (b *bridge) DeviceKeySign(ctx context.Context, device, nonce string) (string, error) {
	o, err := b.callerOrigin(ctx)
	if err != nil {
		return "", err
	}
	return b.keyStore().Sign(o, device, nonce)
}

// DeviceKeyForget deletes any stored device key for the calling page's origin.
func (b *bridge) DeviceKeyForget(ctx context.Context) error {
	o, err := b.callerOrigin(ctx)
	if err != nil {
		return err
	}
	if err := b.keyStore().Forget(o); err != nil {
		return err
	}
	if b.u != nil {
		b.u.sideRestart(o)
	}
	return nil
}
