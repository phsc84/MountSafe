package view

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/password"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

func TestUnlockDialog(t *testing.T) {
	t.Parallel()
	d := UnlockDialogOf(interact.SecretQuestion{Attempt: interact.Attempt{N: 1, Left: 3}})
	if d.Title != "Unlock your backups" || d.Intro != "Enter the password of your backups." || d.Error != "" {
		t.Fatalf("first question %+v", d)
	}
	if len(d.Fields) != 1 || !d.Fields[0].Masked || d.OK != "Unlock" || d.Cancel == "" {
		t.Fatalf("fields %+v", d)
	}

	wrong := errors.New("Wrong password.")
	d = UnlockDialogOf(interact.SecretQuestion{Attempt: interact.Attempt{N: 2, Left: 2, Failure: wrong}})
	if d.Error != "Wrong password. 2 attempts left." {
		t.Fatalf("retry %q", d.Error)
	}
	d = UnlockDialogOf(interact.SecretQuestion{Attempt: interact.Attempt{N: 3, Left: 1, Failure: wrong}})
	if d.Error != "Wrong password. 1 attempt left." {
		t.Fatalf("last retry %q", d.Error)
	}

	d = UnlockDialogOf(interact.SecretQuestion{Kind: interact.SecretRecoveryCode, Attempt: interact.Attempt{N: 1, Left: 3}})
	if len(d.Fields) != 1 || d.Fields[0].Masked || d.Fields[0].Label != "Recovery code" {
		t.Fatalf("the recovery code is typed unmasked: %+v", d)
	}
	checkWriting(t, d)

	// A lone surrogate (core 6.6) asks again with the same fields and its
	// own error, which replaces the one of the attempt.
	d = UnlockDialogOf(interact.SecretQuestion{Attempt: interact.Attempt{N: 2, Left: 2, Failure: wrong}})
	again := d.WithInvalidText()
	if !strings.Contains(again.Error, "incomplete character") || again.Title != d.Title || len(again.Fields) != 1 || !again.Fields[0].Masked {
		t.Fatalf("asked again after a lone surrogate: %+v", again)
	}
	checkWriting(t, again)
}

func TestNewKeysDialogsCountTheSteps(t *testing.T) {
	t.Parallel()
	all := interact.KeyPlan{New: true, Password: true, YubiKey: true, RecoveryCode: true}
	q := interact.NewPasswordQuestion{MinLength: 12, Attempt: interact.Attempt{N: 1, Left: 3}}
	d := NewPasswordDialogOf(q, all)
	if d.Title != "Create your keys" || !strings.HasPrefix(d.Hint, "At least 12 characters.") || len(d.Fields) != 2 {
		t.Fatalf("password step %+v", d)
	}
	if d.Note != "Steps: password › register your YubiKey › recovery code" {
		t.Fatalf("steps %q", d.Note)
	}
	r := RecoveryCodeDialogOf([]byte("K7QF-9M2D-XW4P-HT6N-3JBV-R8LC"), all)
	if r.Title != "Your recovery code" || r.Cancel != "" || string(r.Code) != "K7QF-9M2D-XW4P-HT6N-3JBV-R8LC" || len(r.Fields) != 0 {
		t.Fatalf("recovery code %+v", r)
	}
	if r.Check != "I have stored my recovery code" || r.OK != "Continue" {
		t.Fatalf("recovery code checkbox %q, button %q", r.Check, r.OK)
	}
	// GUI spec 13.3: the note says that Continue takes the copy away.
	if !strings.HasSuffix(r.Note, "The copied code is removed from the clipboard when you continue.") {
		t.Fatalf("recovery code note %q", r.Note)
	}
	// SF-19: after Copy, a line says until when the code is on the clipboard.
	if r.Copied != "The code is on the clipboard until you click Continue. Paste it into your password manager first." {
		t.Fatalf("recovery code copied line %q", r.Copied)
	}
	checkWriting(t, r)

	only := interact.KeyPlan{New: true, Password: true}
	mismatch := q
	mismatch.Attempt = interact.Attempt{N: 2, Left: 2, Failure: interact.ErrPasswordMismatch}
	if d := NewPasswordDialogOf(mismatch, only); d.Title != "Create your keys" || d.Note != "" || d.Error != "Passwords do not match." {
		t.Fatalf("password only %+v", d)
	}
	checkWriting(t, NewPasswordDialogOf(mismatch, all))
}

// GUI spec 13.3: when the code stays on the clipboard, the user learns it and
// what to do.
func TestCodeLeftNotice(t *testing.T) {
	t.Parallel()
	n := CodeLeftNotice()
	if n.Instruction != "Your recovery code is still on the clipboard" || !strings.Contains(n.Content, "Copy something else") || n.Yes != "OK" || n.No != "" {
		t.Errorf("notice %+v", n)
	}
	checkWriting(t, n)
}

// SPEC-password 4: the hint, and why a password was refused.
func TestNewPasswordDialogWordsTheStrengthRules(t *testing.T) {
	t.Parallel()
	const choices = "one your password manager creates, or six random words."
	keys := interact.KeyPlan{New: true, Password: true}
	for failure, want := range map[error]string{
		nil:                    "",
		password.ErrDigitsOnly: "A password of digits only needs at least 20 of them. Use " + choices,
		password.ErrGuessable:  "This password is too easy to guess: it is mostly common words, names, years, repetitions or rows of keys. Use " + choices,
	} {
		d := NewPasswordDialogOf(interact.NewPasswordQuestion{MinLength: 12, Attempt: interact.Attempt{N: 5, Failure: failure}}, keys)
		if d.Error != want || !strings.HasPrefix(d.Hint, "At least 12 characters. Safe choices: "+choices) {
			t.Errorf("%v: error %q, hint %q", failure, d.Error, d.Hint)
		}
		checkWriting(t, d)
	}
}

func TestUnlockChoiceByKeyType(t *testing.T) {
	t.Parallel()
	older := &interact.OtherKeys{
		Set:     naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-09-01"},
		Created: time.Date(2026, 9, 1, 12, 0, 0, 0, time.Local),
	}
	d := UnlockChoiceOf(interact.UnlockChoice{Mode: config.AuthModePassword, Keys: older})
	if len(d.Fields) != 1 || !d.Fields[0].Masked || d.Link != "Use your recovery code instead" || !strings.Contains(d.Hint, "created 2026-09-01") {
		t.Fatalf("password keys %+v", d)
	}
	if d := UnlockChoiceOf(interact.UnlockChoice{Mode: config.AuthModePasswordYubiKey}); len(d.Fields) != 0 || !strings.Contains(d.Intro, "YubiKey first") || d.Hint != "" {
		t.Fatalf("password + YubiKey %+v", d)
	}
	if d := UnlockChoiceOf(interact.UnlockChoice{Mode: config.AuthModeYubiKey}); len(d.Fields) != 0 || !strings.Contains(d.Intro, "touch it") {
		t.Fatalf("YubiKey only %+v", d)
	}
	checkWriting(t, d)

	// The password dialog of other keys names them too, until a retry.
	if d := UnlockDialogOf(interact.SecretQuestion{Keys: older, Attempt: interact.Attempt{N: 1, Left: 3}}); !strings.Contains(d.Hint, "Docs_ABC123_2026-09-01") {
		t.Fatalf("other keys %+v", d)
	}
	retry := interact.SecretQuestion{Keys: older, Attempt: interact.Attempt{N: 2, Left: 2, Failure: errors.New("Wrong password.")}}
	if d := UnlockDialogOf(retry); d.Hint != "" {
		t.Fatalf("a retry shows the error instead: %+v", d)
	}
}

func TestYubiKeyRefusalDialog(t *testing.T) {
	t.Parallel()
	d := YubiKeyRefusalDialogOf(interact.YubiKeyRefusal{})
	if d.OK != "Try again" || d.Link == "" || d.Cancel == "" || len(d.Fields) != 0 {
		t.Fatalf("answers %+v", d)
	}
	if !strings.Contains(d.Note, "no recovery code") {
		t.Fatalf("without a recovery code: %q", d.Note)
	}
	checkWriting(t, d)

	d = YubiKeyRefusalDialogOf(interact.YubiKeyRefusal{RecoveryCode: true})
	if !strings.Contains(d.Note, "keep opening with your recovery code") {
		t.Fatalf("with a recovery code: %q", d.Note)
	}
	checkWriting(t, d)
}

// GUI spec CR-5 (SF-11): from the second refusal in a row on, the dialog
// warns that wrong PINs lock the YubiKey.
func TestYubiKeyRefusalDialogWarnsAboutWrongPINs(t *testing.T) {
	t.Parallel()
	const warning = "Each wrong PIN counts. After 8 the YubiKey locks its PIN, and only a reset unlocks it, which makes these keys unusable."
	if d := YubiKeyRefusalDialogOf(interact.YubiKeyRefusal{Refusals: 1}); d.Error != "" {
		t.Fatalf("the first refusal: %q", d.Error)
	}
	for _, n := range []int{2, 3} {
		if d := YubiKeyRefusalDialogOf(interact.YubiKeyRefusal{Refusals: n}); d.Error != warning {
			t.Fatalf("refusal %d: %q", n, d.Error)
		}
	}
}

// Core spec 6.6 (SF-12): the new password dialog has a hint for characters
// that not every keyboard has; it names none, as the password is never shown
// (GUI spec 13.1).
func TestNewPasswordDialogHasTheKeyboardHint(t *testing.T) {
	t.Parallel()
	d := NewPasswordDialogOf(interact.NewPasswordQuestion{MinLength: 12, Attempt: interact.Attempt{N: 1, Left: 3}}, interact.KeyPlan{New: true, Password: true})
	if d.NonASCII != "Your password has a character that not every keyboard has. Make sure you can type it on the PC you'll restore on." {
		t.Fatalf("hint %q", d.NonASCII)
	}
	checkWriting(t, d)
	if u := UnlockDialogOf(interact.SecretQuestion{}); u.NonASCII != "" {
		t.Fatalf("the unlock dialog has no such hint: %q", u.NonASCII)
	}
}
