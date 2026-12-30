package view

import (
	"errors"
	"fmt"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/password"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// Field is an edit field of a credential dialog. Every field holds a secret
// (a password or a typed recovery code): Masked only decides whether it
// shows dots.
type Field struct {
	Label  string
	Masked bool
}

// CredentialDialog is one of the dialogs that unlock or create the keys
// (GUI spec 9).
type CredentialDialog struct {
	Title string
	Intro string
	// Hint follows the intro in secondary text.
	Hint   string
	Fields []Field
	// Error is under the fields: what was wrong with the last answer.
	Error string
	// Code is a recovery code to store, shown on one line with a Copy
	// button; nil for none. It is a secret: bytes, so that the caller can
	// zero it after the dialog closed.
	Code []byte
	// NonASCII is shown as information under the fields while one of them
	// holds a character outside printable ASCII (core spec 6.6); "" for none.
	NonASCII string
	// Copied is shown as information above the buttons once Copy put Code
	// on the clipboard (GUI spec 13.3).
	Copied string
	Note   string
	OK     string
	// Cancel is "" when the dialog cannot be cancelled.
	Cancel string
	// Link is an alternative answer, e.g. "Use your recovery code instead";
	// "" for none.
	Link string
	// Check is a checkbox the user ticks before OK is enabled; "" for none.
	Check string
}

// WithInvalidText is d asked again after one of its fields held text that
// isn't valid UTF-16, a lone surrogate (core spec 6.6): the fields are empty
// again and the error says why, in place of d's own.
func (d CredentialDialog) WithInvalidText() CredentialDialog {
	d.Error = fieldInvalidText
	return d
}

// UnlockDialogOf words the question for the password or the recovery code
// (figure 9.1); with keys other than the operation's first, it names them by
// their backup and date (CR-1).
func UnlockDialogOf(q interact.SecretQuestion) CredentialDialog {
	d := CredentialDialog{Title: unlockTitle, OK: buttonUnlock, Cancel: buttonCancel, Error: unlockError(q.Attempt)}
	if q.Kind == interact.SecretRecoveryCode {
		d.Intro = unlockRecoveryIntro
		d.Fields = []Field{{Label: fieldRecoveryCode}}
		return d
	}
	d.Intro = unlockIntro
	d.Hint = otherKeysNotice(q.Keys, q.Attempt)
	d.Fields = []Field{{Label: fieldPassword, Masked: true}}
	return d
}

// UnlockChoiceOf words the unlock dialog of keys with a recovery code (CR-1):
// the regular way of the keys' mode, with the password field for
// password-only keys, and the link to the recovery code.
func UnlockChoiceOf(q interact.UnlockChoice) CredentialDialog {
	d := CredentialDialog{Title: unlockTitle, OK: buttonUnlock, Cancel: buttonCancel, Link: linkUseRecovery, Hint: otherKeysNotice(q.Keys, interact.Attempt{})}
	switch q.Mode {
	case config.AuthModeYubiKey:
		d.Intro = unlockWithYubiKey
	case config.AuthModePasswordYubiKey:
		d.Intro = unlockWithBoth
	default:
		d.Intro = unlockIntro
		d.Fields = []Field{{Label: fieldPassword, Masked: true}}
	}
	return d
}

// YubiKeyRefusalDialogOf words the question after the YubiKey didn't unlock
// the keys of a backup (figure 9.4): Try again, the link to new keys, or
// Cancel. The note says what the older backups need from now on.
func YubiKeyRefusalDialogOf(q interact.YubiKeyRefusal) CredentialDialog {
	d := CredentialDialog{
		Title:  unlockTitle,
		Intro:  refusedIntro,
		Hint:   refusedHint,
		Note:   refusedNoRecovery,
		OK:     buttonTryAgain,
		Cancel: buttonCancel,
		Link:   linkNewKeys,
	}
	if q.RecoveryCode {
		d.Note = refusedRecovery
	}
	// RestoreSafe can't tell a wrong PIN from a cancel (YK-7): it warns from
	// the second refusal in a row on, instead of counting PINs (CR-5).
	if q.Refusals >= 2 {
		d.Error = refusedPINs
	}
	return d
}

// otherKeysNotice names the backup that needs keys other than the
// operation's first (CR-1); "" for the first keys and on a retry, which
// unlockError words.
func otherKeysNotice(k *interact.OtherKeys, a interact.Attempt) string {
	if k == nil || a.Retry() {
		return ""
	}
	return fmt.Sprintf(unlockOtherKeys, k.Set.String(), k.Created.Local().Format("2006-01-02"))
}

// NewPasswordDialogOf words the first step of creating keys (figure 9.2).
func NewPasswordDialogOf(q interact.NewPasswordQuestion, keys interact.KeyPlan) CredentialDialog {
	d := CredentialDialog{
		Title:    createKeysTitle,
		Intro:    newPasswordIntro,
		Hint:     newPasswordHint,
		Fields:   []Field{{Label: fieldPassword, Masked: true}, {Label: fieldConfirmPassword, Masked: true}},
		Error:    newPasswordError(q.Attempt),
		NonASCII: newPasswordNonASCII,
		Note:     stepsLine(keys),
		OK:       buttonNext,
		Cancel:   buttonCancel,
	}
	if q.MinLength > 0 {
		d.Hint = fmt.Sprintf(newPasswordHintN, q.MinLength)
	}
	return d
}

// RecoveryCodeDialogOf shows the new recovery code once (figure 9.3), with a
// button that copies it, e.g. into a password manager. It has no Cancel
// button, but closing it cancels. It is not a numbered step: it asks
// nothing. Continue is enabled only once "I have stored my recovery code" is
// ticked, so a habitual click on the blue button does not lose the code.
func RecoveryCodeDialogOf(code []byte, _ interact.KeyPlan) CredentialDialog {
	return CredentialDialog{
		Title:  recoveryTitle,
		Intro:  recoveryIntro,
		Code:   code,
		Copied: recoveryCopied,
		Note:   recoveryNote,
		Check:  recoveryStored,
		OK:     buttonContinue,
	}
}

// CodeLeftNotice says that the copied recovery code couldn't be taken off the
// clipboard, and what the user does about it (GUI spec 13.3); Yes closes it.
func CodeLeftNotice() Confirm {
	return Confirm{Instruction: codeLeftTitle, Content: codeLeft, Yes: buttonOK}
}

// The steps of creating keys (GUI spec CR-2).
const (
	keyStepPassword = iota
	keyStepYubiKey
	keyStepRecovery
)

// keySteps lists the steps the keys need, in order.
func keySteps(k interact.KeyPlan) []int {
	var steps []int
	if k.Password {
		steps = append(steps, keyStepPassword)
	}
	if k.YubiKey {
		steps = append(steps, keyStepYubiKey)
	}
	if k.RecoveryCode {
		steps = append(steps, keyStepRecovery)
	}
	return steps
}

// stepsLine lists the steps: "Steps: password › register your YubiKey ›
// recovery code"; "" for a single step.
func stepsLine(k interact.KeyPlan) string {
	steps := keySteps(k)
	if len(steps) < 2 {
		return ""
	}
	var names []string
	for _, s := range steps {
		switch s {
		case keyStepPassword:
			names = append(names, stepNamePassword)
		case keyStepYubiKey:
			names = append(names, stepNameYubiKey)
		case keyStepRecovery:
			names = append(names, stepNameRecovery)
		}
	}
	return stepsPrefix + strings.Join(names, " › ")
}

// retryError is why the last answer failed, e.g. "Passwords do not match.";
// "" for the first question.
func retryError(a interact.Attempt) string {
	if !a.Retry() || a.Failure == nil {
		return ""
	}
	return errorText(a.Failure)
}

// newPasswordError is why the last new password was refused, in the words of
// SPEC-password 4. It never says which part was recognised: others may see
// the dialog.
func newPasswordError(a interact.Attempt) string {
	switch {
	case errors.Is(a.Failure, password.ErrDigitsOnly):
		return newPasswordDigits
	case errors.Is(a.Failure, password.ErrGuessable):
		return newPasswordGuessable
	}
	return retryError(a)
}

// unlockError is why the last unlock failed with the attempts left, e.g.
// "Wrong password. 2 attempts left."; "" for the first question.
func unlockError(a interact.Attempt) string {
	msg := retryError(a)
	if msg == "" {
		return ""
	}
	return msg + " " + plural(a.Left, attemptLeftOne, attemptsLeft)
}

// MemoryDialog is the question when this PC is short of memory for the keys
// (KDF spec 4.4). Continue is "" when only trying again helps.
type MemoryDialog struct {
	Instruction, Content    string
	Retry, Continue, Cancel string
}

// MemoryDialogOf words q.
func MemoryDialogOf(q interact.MemoryQuestion) MemoryDialog {
	need := fsx.FormatMemory(q.Need)
	if q.CanContinue {
		return MemoryDialog{
			Instruction: memorySlowTitle, Content: fmt.Sprintf(memorySlow, need, fsx.FormatMemory(q.Total)),
			Retry: buttonTryAgain, Continue: buttonContinue, Cancel: buttonCancel,
		}
	}
	return MemoryDialog{
		Instruction: memoryShortTitle, Content: fmt.Sprintf(memoryShort, need, fsx.FormatMemory(q.Commit)),
		Retry: buttonTryAgain, Cancel: buttonCancel,
	}
}
