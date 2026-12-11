package desktop

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func verifyP1363Proof(t *testing.T, pubB64u, origin, device, nonce, sigB64u string) bool {
	t.Helper()
	pubDER, err := base64.RawURLEncoding.DecodeString(pubB64u)
	if err != nil {
		t.Fatalf("decode pubkey: %v", err)
	}
	k, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		t.Fatalf("parse PKIX pubkey: %v", err)
	}
	pub, ok := k.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		t.Fatalf("expected P-256 public key, got %T", k)
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64u)
	if err != nil || len(sig) != 64 {
		t.Fatalf("expected 64-byte P1363 signature, got len=%d err=%v", len(sig), err)
	}
	h := sha256.Sum256([]byte("iridium-device-proof\n" + origin + "\n" + device + "\n" + nonce))
	return ecdsa.Verify(pub, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
}

func TestDeviceKeyStoreLifecycleAndPersistence(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "app.json")
	t.Setenv("IR_APP_CONFIG", cfgFile)

	const origin = "https://ir.example.com:8443"
	s := &deviceKeyStore{}

	// Empty before any key is saved.
	if got, err := s.Get(origin); err != nil || got != "" {
		t.Fatalf("initial Get: got=%q err=%v", got, err)
	}

	// New writes pending key in 0600 file and returns SPKI P-256 public key.
	pub1, err := s.New(origin)
	if err != nil || pub1 == "" {
		t.Fatalf("New: pub=%q err=%v", pub1, err)
	}
	keysPath := filepath.Join(dir, deviceKeysFileName)
	fi, err := os.Stat(keysPath)
	if err != nil {
		t.Fatalf("stat device-keys.json: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("device-keys.json mode = %o, want 0600", fi.Mode().Perm())
	}
	// Pending key is not active yet.
	if got, err := s.Get(origin); err != nil || got != "" {
		t.Fatalf("Get while pending: got=%q err=%v", got, err)
	}

	// Save activates the pending key under dev-1.
	if err := s.Save(origin, "dev-1"); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got, err := s.Get(origin); err != nil || got != "dev-1" {
		t.Fatalf("Get after Save: got=%q err=%v", got, err)
	}

	// Calling New again keeps dev-1 active until Save is called (failed re-login does not wipe key).
	pub2, err := s.New(origin)
	if err != nil || pub2 == "" || pub2 == pub1 {
		t.Fatalf("second New: pub2=%q err=%v", pub2, err)
	}
	sig1, err := s.Sign(origin, "dev-1", "nonce-abc")
	if err != nil {
		t.Fatalf("Sign with existing key while another is pending: %v", err)
	}
	if !verifyP1363Proof(t, pub1, origin, "dev-1", "nonce-abc", sig1) {
		t.Fatal("signature failed webapp P1363 verification")
	}
	if verifyP1363Proof(t, pub1, "https://other.example.com", "dev-1", "nonce-abc", sig1) {
		t.Fatal("signature unexpectedly verified for a different origin")
	}
	if verifyP1363Proof(t, pub1, origin, "dev-1", "wrong-nonce", sig1) {
		t.Fatal("signature unexpectedly verified for a wrong nonce")
	}
	if _, err := s.Sign(origin, "wrong-device", "nonce-abc"); !errors.Is(err, errNoDeviceKey) {
		t.Errorf("Sign with mismatched device: err=%v, want errNoDeviceKey", err)
	}

	// Fresh store instance reloads persisted key from disk.
	fresh := &deviceKeyStore{}
	if got, err := fresh.Get(origin); err != nil || got != "dev-1" {
		t.Fatalf("fresh Get: got=%q err=%v", got, err)
	}
	// Promoting pub2 replaces dev-1.
	if err := fresh.Save(origin, "dev-2"); err != nil {
		t.Fatalf("fresh Save dev-2: %v", err)
	}
	sig2, err := fresh.Sign(origin, "dev-2", "nonce-xyz")
	if err != nil {
		t.Fatalf("Sign dev-2: %v", err)
	}
	if !verifyP1363Proof(t, pub2, origin, "dev-2", "nonce-xyz", sig2) {
		t.Fatal("dev-2 signature failed verification against pub2")
	}

	// Forget removes the origin's key cleanly.
	if err := fresh.Forget(origin); err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if got, err := fresh.Get(origin); err != nil || got != "" {
		t.Fatalf("Get after Forget: got=%q err=%v", got, err)
	}
	if _, err := fresh.Sign(origin, "dev-2", "nonce-xyz"); !errors.Is(err, errNoDeviceKey) {
		t.Errorf("Sign after Forget: err=%v, want errNoDeviceKey", err)
	}
}

func TestBridgeDeviceKeyOriginIsolationAndGuard(t *testing.T) {
	dir := t.TempDir()
	store := &deviceKeyStore{pathFn: func() (string, error) {
		return filepath.Join(dir, deviceKeysFileName), nil
	}}

	var callerURL string
	b := &bridge{
		keys:     store,
		originFn: func(context.Context) string { return callerURL },
	}
	ctx := context.Background()

	// Untrusted origins (empty, invalid, app's own pages) must be rejected on every RPC method.
	for _, bad := range []string{"", "not-a-url", "mygo://localhost/index.html", "http://mygo.localhost/settings"} {
		callerURL = bad
		if _, err := b.DeviceKeyNew(ctx); !errors.Is(err, errUntrustedOrigin) {
			t.Errorf("DeviceKeyNew(%q): err=%v, want errUntrustedOrigin", bad, err)
		}
		if err := b.DeviceKeySave(ctx, "d1"); !errors.Is(err, errUntrustedOrigin) {
			t.Errorf("DeviceKeySave(%q): err=%v, want errUntrustedOrigin", bad, err)
		}
		if _, err := b.DeviceKeyGet(ctx); !errors.Is(err, errUntrustedOrigin) {
			t.Errorf("DeviceKeyGet(%q): err=%v, want errUntrustedOrigin", bad, err)
		}
		if _, err := b.DeviceKeySign(ctx, "d1", "n1"); !errors.Is(err, errUntrustedOrigin) {
			t.Errorf("DeviceKeySign(%q): err=%v, want errUntrustedOrigin", bad, err)
		}
		if err := b.DeviceKeyForget(ctx); !errors.Is(err, errUntrustedOrigin) {
			t.Errorf("DeviceKeyForget(%q): err=%v, want errUntrustedOrigin", bad, err)
		}
	}

	// Origin A creates and saves its key via page URL with path/query.
	callerURL = "https://alpha.example.com/_ir/app/finish?ticket=secret"
	pubA, err := b.DeviceKeyNew(ctx)
	if err != nil {
		t.Fatalf("origin A New: %v", err)
	}
	if err := b.DeviceKeySave(ctx, "dev-alpha"); err != nil {
		t.Fatalf("origin A Save: %v", err)
	}

	// Origin B cannot read, sign, or forget Origin A's key.
	callerURL = "https://beta.example.com/chat"
	if got, err := b.DeviceKeyGet(ctx); err != nil || got != "" {
		t.Fatalf("origin B Get saw %q (err=%v), want empty", got, err)
	}
	if _, err := b.DeviceKeySign(ctx, "dev-alpha", "n1"); !errors.Is(err, errNoDeviceKey) {
		t.Fatalf("origin B Sign: err=%v, want errNoDeviceKey", err)
	}
	if err := b.DeviceKeyForget(ctx); err != nil {
		t.Fatalf("origin B Forget: %v", err)
	}

	// Origin A's key is still intact and signs bound to Origin A's normalized origin.
	callerURL = "https://alpha.example.com/channels/1"
	if got, err := b.DeviceKeyGet(ctx); err != nil || got != "dev-alpha" {
		t.Fatalf("origin A Get after B Forget: got=%q err=%v", got, err)
	}
	sig, err := b.DeviceKeySign(ctx, "dev-alpha", "nonce-42")
	if err != nil {
		t.Fatalf("origin A Sign: %v", err)
	}
	if !verifyP1363Proof(t, pubA, "https://alpha.example.com", "dev-alpha", "nonce-42", sig) {
		t.Fatal("origin A signature failed verification")
	}
}
