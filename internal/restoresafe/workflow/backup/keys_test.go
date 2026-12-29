package backup

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/password"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/recovery"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/unlock"
)

type enrollStub struct {
	passwords [][2]string // password and its confirmation, per new password prompt
	yubiKey   []byte      // the hmac-secret of the connected YubiKey
	code      string      // display form of the recovery code
	secret    []byte      // its key material
	ui        *interacttest.Script
}

// stubEnrollment scripts the user's answers and replaces the YubiKey and
// recovery code sources. Not safe for parallel use.
func stubEnrollment(t *testing.T, s *enrollStub) {
	t.Helper()
	prevCheck, prevCombine, prevGen := checkYubiKeyConnectedFn, combineWithPasswordFn, generateRecoveryCodeFn
	t.Cleanup(func() {
		checkYubiKeyConnectedFn, combineWithPasswordFn, generateRecoveryCodeFn = prevCheck, prevCombine, prevGen
	})
	s.yubiKey = bytes.Repeat([]byte{1}, 32)
	var passwords []string
	for _, p := range s.passwords {
		passwords = append(passwords, p[0], p[1])
	}
	s.ui = &interacttest.Script{Secrets: passwords}
	checkYubiKeyConnectedFn = func() error { return nil }
	combineWithPasswordFn = func(pw []byte, noPassword bool) ([]byte, yubikey.ChallengeData, error) {
		challenge := yubikey.ChallengeData{Version: 1, NoPassword: noPassword, CredID: "Y3JlZC1h", Salt: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="}
		return yubikey.CombinePasswordWithSecret(pw, s.yubiKey), challenge, nil
	}
	code, _ := recovery.Generate()
	s.code, s.secret = string(code.Display()), code.Secret()
	// A new Code on every call: the workflow zeroes the one it gets.
	generateRecoveryCodeFn = func() (recovery.Code, error) { return recovery.Parse([]byte(s.code)) }
}

// enroll creates keys with the scripted answers. Besides the keys, it
// returns what the user was shown, one per line: why a new password was
// refused, and the recovery codes.
func enroll(t *testing.T, s *enrollStub, cfg *config.Config) (*container.KeySet, []byte, string, error) {
	t.Helper()
	ks, master, err := enrollKeySet(s.ui, cfg, nil)
	var shown []string
	for _, q := range s.ui.Questions {
		if q, ok := q.(interact.NewPasswordQuestion); ok && q.Failure != nil {
			shown = append(shown, q.Failure.Error())
		}
	}
	return ks, master, strings.Join(append(shown, s.ui.RecoveryCodes...), "\n"), err
}

func TestEnrollKeySetPasswordModeEnforcesMinimumAndRetries(t *testing.T) {
	s := &enrollStub{passwords: [][2]string{{"short", "short"}, {"P@ssw0rd2026!", "P@ssw0rd2026!"}, {"739104628157", "739104628157"}, {"", ""}, {"plum kite vexes jolt", "typo"}, {"plum kite vexes jolt", "plum kite vexes jolt"}}}
	stubEnrollment(t, s)
	cfg := &config.Config{AuthenticationMode: config.AuthModePassword, PasswordMinLength: 12, Argon2: testutil.FastArgon2Config}

	ks, master, out, err := enroll(t, s, cfg)
	if err != nil {
		t.Fatalf("enrollKeySet: %v", err)
	}
	if !strings.Contains(out, "at least 12 are required") || !strings.Contains(out, "Passwords do not match") ||
		!strings.Contains(out, password.ErrGuessable.Error()) || !strings.Contains(out, password.ErrDigitsOnly.Error()) {
		t.Fatalf("expected every refusal, got %q", out)
	}
	if got, err := ks.Unlock(0, []byte("plum kite vexes jolt")); err != nil || !bytes.Equal(got, master) {
		t.Fatalf("password does not unlock the new keys: %v", err)
	}
}

// SPEC-password 3.3: a password made of the user name is refused.
func TestReadNewPasswordRefusesTheUserName(t *testing.T) {
	t.Setenv("USERNAME", "xqvjwpkz")
	t.Setenv("COMPUTERNAME", "")
	s := &enrollStub{passwords: [][2]string{{"xqvjwpkz-2026", "xqvjwpkz-2026"}, {"kT9vQ2mXw7Lp", "kT9vQ2mXw7Lp"}}}
	stubEnrollment(t, s)
	pw, err := readNewPassword(s.ui, 12)
	if err != nil || string(pw) != "kT9vQ2mXw7Lp" || len(s.ui.Questions) != 2 {
		t.Fatalf("got %q, %v after %d questions", pw, err, len(s.ui.Questions))
	}
}

// SPEC-password 5: the log lies next to the backups in plaintext, so it says
// nothing about refused passwords.
func TestEnrollKeySetLogsNothingAboutRefusedPasswords(t *testing.T) {
	log := func(passwords ...[2]string) string {
		s := &enrollStub{passwords: passwords}
		stubEnrollment(t, s)
		logger, lines := testutil.NewLog(t, "debug")
		cfg := &config.Config{AuthenticationMode: config.AuthModePassword, PasswordMinLength: 12, Argon2: testutil.FastArgon2Config}
		if _, _, err := enrollKeySet(s.ui, cfg, logger); err != nil {
			t.Fatal(err)
		}
		return lines()
	}
	good := [2]string{"kT9vQ2mXw7Lp", "kT9vQ2mXw7Lp"}
	plain := log(good)
	refused := log([2]string{"short", "short"}, [2]string{"P@ssw0rd2026!", "P@ssw0rd2026!"}, [2]string{"739104628157", "739104628157"}, good)
	if strings.Count(plain, "New keys created") != 1 || strings.Count(refused, "\n") != strings.Count(plain, "\n") || strings.Contains(strings.ToLower(refused), "guess") {
		t.Fatalf("the log tells of the refused passwords:\n%s\nwithout them:\n%s", refused, plain)
	}
}

func TestEnrollKeySetCountsCharactersNotBytes(t *testing.T) {
	// 8 characters, 16 bytes in UTF-8.
	s := &enrollStub{passwords: [][2]string{{"äöüßéèàç", "äöüßéèàç"}}}
	stubEnrollment(t, s)
	cfg := &config.Config{AuthenticationMode: config.AuthModePassword, PasswordMinLength: 8, Argon2: testutil.FastArgon2Config}
	if _, _, _, err := enroll(t, s, cfg); err != nil {
		t.Fatalf("8-character password must be accepted: %v", err)
	}
}

// With a YubiKey, new keys always get a recovery code, even with
// recovery_code: false.
func TestEnrollKeySetWithYubiKeyAddsTheRecoveryCode(t *testing.T) {
	for _, mode := range []config.AuthMode{config.AuthModePasswordYubiKey, config.AuthModeYubiKey} {
		s := &enrollStub{passwords: [][2]string{{"plum kite vexes jolt", "plum kite vexes jolt"}}}
		stubEnrollment(t, s)
		cfg := &config.Config{AuthenticationMode: mode, PasswordMinLength: 12, Argon2: testutil.FastArgon2Config}

		ks, master, out, err := enroll(t, s, cfg)
		if err != nil {
			t.Fatalf("mode %d: enrollKeySet: %v\n%s", mode, err, out)
		}
		if !strings.Contains(out, s.code) {
			t.Fatalf("mode %d: the recovery code wasn't shown: %q", mode, out)
		}
		if len(ks.Slots) != 2 || ks.Slots[0].Label != "YubiKey" || !ks.HasSlotType(container.SlotRecovery) {
			t.Fatalf("mode %d: unexpected slots %+v", mode, ks.Slots)
		}
		if err := ks.Validate(); err != nil {
			t.Fatalf("mode %d: key set invalid: %v", mode, err)
		}
		secret := s.yubiKey
		if mode == config.AuthModePasswordYubiKey {
			secret = yubikey.CombinePasswordWithSecret([]byte("plum kite vexes jolt"), secret)
		}
		if got, err := ks.Unlock(0, secret); err != nil || !bytes.Equal(got, master) {
			t.Fatalf("mode %d: the YubiKey does not unlock: %v", mode, err)
		}
		if got, err := ks.Unlock(1, s.secret); err != nil || !bytes.Equal(got, master) {
			t.Fatalf("mode %d: recovery code does not unlock: %v", mode, err)
		}
	}
}

func TestEnrollKeySetRequiresConnectedYubiKey(t *testing.T) {
	s := &enrollStub{passwords: [][2]string{{"plum kite vexes jolt", "plum kite vexes jolt"}}}
	stubEnrollment(t, s)
	checkYubiKeyConnectedFn = func() error { return errors.New("not connected") }
	cfg := &config.Config{AuthenticationMode: config.AuthModePasswordYubiKey, PasswordMinLength: 12, Argon2: testutil.FastArgon2Config}
	if _, _, _, err := enroll(t, s, cfg); !errors.Is(err, yubikey.ErrRequired) {
		t.Fatalf("expected yubikey.ErrRequired, got %v", err)
	}
}

func TestObtainKeysReusesExistingKeySet(t *testing.T) {
	env := newRetentionEnv(t)
	source := env.writeFull(t, "Docs", "AAA001", "2026-09-01")
	ks, master := env.ks, env.master
	prev := unlockKeySetFn
	t.Cleanup(func() { unlockKeySetFn = prev })
	unlockKeySetFn = func(_ interact.UI, got *container.KeySet, opts unlock.Options, _ *logging.Logger) ([]byte, error) {
		if got.ID != ks.ID || opts.AllowRecovery {
			t.Fatalf("unexpected unlock request (recovery must not be offered for backups)")
		}
		return append([]byte(nil), master...), nil
	}

	gotKS, gotMaster, err := obtainKeys(&interacttest.Script{}, &config.Config{}, env.dir, plan.Keys{Existing: ks, Source: source}, nil)
	if err != nil || gotKS.ID != ks.ID || !bytes.Equal(gotMaster, master) {
		t.Fatalf("existing keys not reused: %v", err)
	}
}

// Core spec 6.3 step 4: the recovery slot is proved with the code read from
// the text the user saw, so a fault between the code and its display stops
// the enrollment before any backup is written (SF-3).
func TestEnrollKeySetProvesTheRecoveryCodeAsShown(t *testing.T) {
	other, _ := recovery.Generate()
	for name, display := range map[string]func(recovery.Code) []byte{
		"one character differs": func(c recovery.Code) []byte {
			d := c.Display()
			if d[0] == 'A' {
				d[0] = 'B'
			} else {
				d[0] = 'A'
			}
			return d
		},
		"another valid code": func(recovery.Code) []byte { return other.Display() },
	} {
		t.Run(name, func(t *testing.T) {
			s := &enrollStub{passwords: [][2]string{{"plum kite vexes jolt", "plum kite vexes jolt"}}}
			stubEnrollment(t, s)
			prev := displayRecoveryCodeFn
			t.Cleanup(func() { displayRecoveryCodeFn = prev })
			displayRecoveryCodeFn = display
			cfg := &config.Config{AuthenticationMode: config.AuthModePassword, RecoveryCode: true, PasswordMinLength: 12, Argon2: testutil.FastArgon2Config}

			ks, master, out, err := enroll(t, s, cfg)
			if !errors.Is(err, errShownCodeDoesntUnlock) || ks != nil || master != nil {
				t.Fatalf("expected the enrollment to stop, got %v\n%s", err, out)
			}
			testutil.CheckMessage(t, err)
			if len(s.ui.RecoveryCodes) != 1 || s.ui.RecoveryCodes[0] == s.code {
				t.Fatalf("the faulty display wasn't shown: %q", s.ui.RecoveryCodes)
			}
		})
	}
}

func TestEnrollKeySetAcceptsTheRecoveryCodeAsShown(t *testing.T) {
	s := &enrollStub{passwords: [][2]string{{"plum kite vexes jolt", "plum kite vexes jolt"}}}
	stubEnrollment(t, s)
	cfg := &config.Config{AuthenticationMode: config.AuthModePassword, RecoveryCode: true, PasswordMinLength: 12, Argon2: testutil.FastArgon2Config}

	ks, master, out, err := enroll(t, s, cfg)
	if err != nil {
		t.Fatalf("enrollKeySet: %v\n%s", err, out)
	}
	code, err := recovery.Parse([]byte(s.ui.RecoveryCodes[0]))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ks.Unlock(1, code.Secret()); err != nil || !bytes.Equal(got, master) {
		t.Fatalf("the code as shown doesn't unlock: %v", err)
	}
}
