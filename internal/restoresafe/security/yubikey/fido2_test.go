//go:build windows

package yubikey

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// ── CheckYubiKey* tests ───────────────────────────────────────────────────────

func TestCheckConnectedSuccess(t *testing.T) {
	prev := fido2RuntimeReady
	t.Cleanup(func() { fido2RuntimeReady = prev })
	fido2RuntimeReady = func() error { return nil }

	if err := CheckConnected(); err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
}

func TestCheckConnectedNotFound(t *testing.T) {
	prev := fido2RuntimeReady
	t.Cleanup(func() { fido2RuntimeReady = prev })
	fido2RuntimeReady = func() error { return ErrNotConnected }

	err := CheckConnected()
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("expected ErrNotConnected, got: %v", err)
	}
}

func TestCheckConnectedPropagatesError(t *testing.T) {
	prev := fido2RuntimeReady
	t.Cleanup(func() { fido2RuntimeReady = prev })
	fido2RuntimeReady = func() error { return errors.New("webauthn error") }

	err := CheckConnected()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
}

// ── Validate tests ───────────────────────────────────────────────

func validChallenge() ChallengeData {
	return ChallengeData{
		Version: 1,
		CredID:  base64.StdEncoding.EncodeToString(make([]byte, 64)),
		Salt:    base64.StdEncoding.EncodeToString(make([]byte, fido2SaltSize)),
	}
}

func TestValidateChallengeAcceptsValid(t *testing.T) {
	t.Parallel()
	if err := validChallenge().Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestValidateChallengeRejectsMissingCredID(t *testing.T) {
	t.Parallel()
	cd := ChallengeData{
		Version: 1,
		CredID:  "",
		Salt:    base64.StdEncoding.EncodeToString(make([]byte, fido2SaltSize)),
	}
	if err := cd.Validate(); err == nil {
		t.Fatal("expected error for missing cred_id")
	}
}

func TestValidateChallengeRejectsOversizedCredID(t *testing.T) {
	t.Parallel()
	cd := ChallengeData{
		Version: 1,
		CredID:  base64.StdEncoding.EncodeToString(make([]byte, fido2CredIDMax+1)),
		Salt:    base64.StdEncoding.EncodeToString(make([]byte, fido2SaltSize)),
	}
	if err := cd.Validate(); err == nil {
		t.Fatal("expected error for oversized cred_id")
	}
}

func TestValidateChallengeRejectsWrongSaltLength(t *testing.T) {
	t.Parallel()
	cd := ChallengeData{
		Version: 1,
		CredID:  base64.StdEncoding.EncodeToString(make([]byte, 64)),
		Salt:    base64.StdEncoding.EncodeToString(make([]byte, 16)), // wrong size
	}
	if err := cd.Validate(); err == nil {
		t.Fatal("expected error for wrong salt length")
	}
}

func TestValidateChallengeAcceptsMatchingChecksum(t *testing.T) {
	t.Parallel()
	cd := ChallengeData{
		Version: 1,
		CredID:  base64.StdEncoding.EncodeToString(make([]byte, 64)),
		Salt:    base64.StdEncoding.EncodeToString(make([]byte, fido2SaltSize)),
	}
	cd.Sum = challengeChecksum(cd)
	if err := cd.Validate(); err != nil {
		t.Fatalf("expected valid challenge with matching checksum, got: %v", err)
	}
}

func TestValidateChallengeRejectsCorruptedChecksum(t *testing.T) {
	t.Parallel()
	salt := make([]byte, fido2SaltSize)
	cd := ChallengeData{
		Version: 1,
		CredID:  base64.StdEncoding.EncodeToString(make([]byte, 64)),
		Salt:    base64.StdEncoding.EncodeToString(salt),
	}
	cd.Sum = challengeChecksum(cd)
	// Corrupt the salt after the checksum was computed, keeping a valid length.
	salt[0] = 0xFF
	cd.Salt = base64.StdEncoding.EncodeToString(salt)
	err := cd.Validate()
	if err == nil {
		t.Fatal("expected error for corrupted challenge checksum")
	}
	if !strings.Contains(err.Error(), "YubiKey challenge is damaged") {
		t.Fatalf("expected a damaged challenge, got: %v", err)
	}
}

func TestCombineWithPasswordWritesChecksum(t *testing.T) {
	prevMake := fido2MakeCredFn
	prevGet := fido2GetHmacFn
	t.Cleanup(func() { fido2MakeCredFn = prevMake; fido2GetHmacFn = prevGet })

	fido2MakeCredFn = func() ([]byte, error) { return []byte("cred"), nil }
	fido2GetHmacFn = func(_, _ []byte) ([]byte, error) { return make([]byte, fido2SaltSize), nil }

	_, cd, err := CombineWithPassword([]byte("pw"), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cd.Sum == "" {
		t.Fatal("expected non-empty integrity checksum in the challenge")
	}
	if cd.Sum != challengeChecksum(cd) {
		t.Fatal("written checksum does not match recomputed checksum")
	}
}

// ── CombineWithPassword* tests ────────────────────────────────────────────────

func TestCombineWithPasswordSucceeds(t *testing.T) {
	prevMake := fido2MakeCredFn
	prevGet := fido2GetHmacFn
	t.Cleanup(func() { fido2MakeCredFn = prevMake; fido2GetHmacFn = prevGet })

	wantCredID := []byte("fake-cred-id")
	wantSecret := make([]byte, fido2SaltSize)
	wantSecret[0] = 0xAB

	fido2MakeCredFn = func() ([]byte, error) { return wantCredID, nil }
	fido2GetHmacFn = func(credID, _ []byte) ([]byte, error) {
		if !bytes.Equal(credID, wantCredID) {
			t.Errorf("unexpected credential passed to GetHmac: %x", credID)
		}
		return wantSecret, nil
	}

	password := []byte("backup-pw")
	combined, cd, err := CombineWithPassword(password, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(combined) != len(password)+len(wantSecret) {
		t.Fatalf("combined length: got %d, want %d", len(combined), len(password)+len(wantSecret))
	}
	if err := cd.Validate(); err != nil {
		t.Fatalf("returned challenge is invalid: %v", err)
	}
}

func TestCombineWithPasswordRejectsWrongSecretLength(t *testing.T) {
	prevMake := fido2MakeCredFn
	prevGet := fido2GetHmacFn
	t.Cleanup(func() { fido2MakeCredFn = prevMake; fido2GetHmacFn = prevGet })

	fido2MakeCredFn = func() ([]byte, error) { return []byte("cred"), nil }
	fido2GetHmacFn = func(_, _ []byte) ([]byte, error) { return make([]byte, fido2SaltSize-1), nil }

	_, _, err := CombineWithPassword([]byte("pw"), false)
	if err == nil {
		t.Fatal("expected error for wrong hmac-secret length")
	}
}

func TestCombineWithPasswordSetsNoPWFlag(t *testing.T) {
	prevMake := fido2MakeCredFn
	prevGet := fido2GetHmacFn
	t.Cleanup(func() { fido2MakeCredFn = prevMake; fido2GetHmacFn = prevGet })

	fido2MakeCredFn = func() ([]byte, error) { return []byte("cred"), nil }
	fido2GetHmacFn = func(_, _ []byte) ([]byte, error) { return make([]byte, fido2SaltSize), nil }

	_, cd, err := CombineWithPassword([]byte{}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cd.NoPassword {
		t.Fatal("expected NoPassword=true in YubiKey-only mode")
	}
}

func TestDeriveFIDO2SecretRejectsWrongSecretLength(t *testing.T) {
	prevGet := fido2GetHmacFn
	t.Cleanup(func() { fido2GetHmacFn = prevGet })
	fido2GetHmacFn = func(_, _ []byte) ([]byte, error) { return make([]byte, fido2SaltSize+1), nil }

	_, err := deriveSecret(t)
	if err == nil {
		t.Fatal("expected error for wrong hmac-secret length")
	}
}

func TestDeriveFIDO2SecretReturnsGetHmacError(t *testing.T) {
	prevGet := fido2GetHmacFn
	t.Cleanup(func() { fido2GetHmacFn = prevGet })
	fido2GetHmacFn = func(_, _ []byte) ([]byte, error) { return nil, errors.New("device error") }

	_, err := deriveSecret(t)
	if err == nil {
		t.Fatal("expected error from fido2GetHmacFn, got nil")
	}
}

func TestCombinePasswordWithSecret(t *testing.T) {
	t.Parallel()
	password := []byte("pw")
	secret := []byte("0123456789")
	got := CombinePasswordWithSecret(password, secret)
	want := append(append([]byte{}, password...), secret...)
	if !bytes.Equal(got, want) {
		t.Fatalf("CombinePasswordWithSecret = %q, want %q", got, want)
	}
}

func TestDeriveFIDO2SecretReturnsSecret(t *testing.T) {
	prevGet := fido2GetHmacFn
	t.Cleanup(func() { fido2GetHmacFn = prevGet })

	want := make([]byte, fido2SaltSize)
	want[0] = 0xCD
	fido2GetHmacFn = func(_, _ []byte) ([]byte, error) {
		s := make([]byte, fido2SaltSize)
		s[0] = 0xCD
		return s, nil
	}

	secret, err := deriveSecret(t)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !bytes.Equal(secret, want) {
		t.Fatalf("DeriveFIDO2Secret = %x, want %x", secret, want)
	}
}

// ── Pure helper tests ─────────────────────────────────────────────────────────

func TestWebauthnErrorString(t *testing.T) {
	t.Parallel()
	if got := webauthnErrorString(0x80090029); got != "HRESULT 0x80090029" {
		t.Fatalf("unexpected webauthnErrorString output: %q", got)
	}
	if got := webauthnErrorString(0); got != "HRESULT 0x00000000" {
		t.Fatalf("expected zero-padded HRESULT, got: %q", got)
	}
}

func TestBuildClientData(t *testing.T) {
	t.Parallel()

	const opType = "webauthn.get"
	data, err := buildClientData(opType)
	if err != nil {
		t.Fatalf("buildClientData returned error: %v", err)
	}

	var parsed struct {
		Type        string `json:"type"`
		Challenge   string `json:"challenge"`
		Origin      string `json:"origin"`
		CrossOrigin bool   `json:"crossOrigin"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("buildClientData produced invalid JSON %q: %v", data, err)
	}
	if parsed.Type != opType {
		t.Fatalf("expected type %q, got %q", opType, parsed.Type)
	}
	if parsed.Origin != fido2Origin {
		t.Fatalf("expected origin %q, got %q", fido2Origin, parsed.Origin)
	}
	if parsed.CrossOrigin {
		t.Fatal("expected crossOrigin to be false")
	}
	// The challenge is a 16-byte random value, base64url (raw) encoded.
	challenge, err := base64.RawURLEncoding.DecodeString(parsed.Challenge)
	if err != nil {
		t.Fatalf("challenge is not valid raw base64url: %v", err)
	}
	if len(challenge) != 16 {
		t.Fatalf("expected 16-byte challenge, got %d bytes", len(challenge))
	}

	// Each call must use a fresh random challenge.
	other, err := buildClientData(opType)
	if err != nil {
		t.Fatalf("second buildClientData returned error: %v", err)
	}
	if bytes.Equal(data, other) {
		t.Fatal("expected a fresh random challenge on each call")
	}
}

func TestSetParentWindowSetsTheDialogParent(t *testing.T) {
	t.Cleanup(func() { SetParentWindow(0) })
	SetParentWindow(0x1234)
	if got := dialogParent(); got != 0x1234 {
		t.Fatalf("dialogParent() = %#x, want the window set by SetParentWindow", got)
	}
	SetParentWindow(0)
	if got := dialogParent(); got != 0 {
		t.Fatalf("SetParentWindow(0): dialogParent() = %#x, want no owner window", got)
	}
}

// deriveSecret asks for the secret of one valid challenge.
func deriveSecret(t *testing.T) ([]byte, error) {
	t.Helper()
	return DeriveFIDO2Secret(validChallenge())
}
