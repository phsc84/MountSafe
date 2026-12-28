package interact

import (
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
)

// The questions a workflow asks while it unlocks or creates keys
// (refactoring 2.0 RF-26). Each carries what a frontend needs to word it:
// the workflow writes no prompt and no message for it.

// SecretKind is the secret a SecretQuestion asks for.
type SecretKind int

const (
	// SecretPassword is the password; with password + YubiKey keys, the
	// YubiKey was touched before.
	SecretPassword SecretKind = iota
	// SecretRecoveryCode is the recovery code.
	SecretRecoveryCode
)

// OtherKeys names a key set that is not the first one an operation unlocks:
// a backup made with older keys needs their credentials (GUI spec CR-1).
type OtherKeys struct {
	// Set is the backup that needs these keys.
	Set naming.BackupEntry
	// Created is when the keys were created.
	Created time.Time
}

// Attempt says which try a question is and why the previous one failed.
type Attempt struct {
	// N counts the tries, from 1.
	N int
	// Left is the number of tries left, this one included; 0 for a new
	// password, which can be tried again without a limit.
	Left int
	// Failure is why the previous try failed; nil on the first.
	Failure error
}

// Retry reports whether the question is asked again after a failure.
func (a Attempt) Retry() bool { return a.N > 1 }

// SecretQuestion asks for the secret that unlocks a key set.
type SecretQuestion struct {
	Kind SecretKind
	// Keys is set when the operation unlocked another key set before.
	Keys *OtherKeys
	Attempt
}

// UnlockChoice asks whether to unlock with the regular credentials of Mode
// or with the recovery code.
type UnlockChoice struct {
	Mode config.AuthMode
	// Keys is set when the operation unlocked another key set before.
	Keys *OtherKeys
}

// YubiKeyRefusal asks what to do when the YubiKey didn't unlock the keys a
// backup reuses. Windows reports a YubiKey that was reset or is another one
// like a cancelled prompt, so the question covers both.
type YubiKeyRefusal struct {
	// RecoveryCode is set when the keys have a recovery code: it keeps
	// opening the backups made with them.
	RecoveryCode bool
	// Refusals counts the refusals in a row, this one included: 1 the first
	// time. From the second on, the question warns that wrong PINs lock the
	// YubiKey (GUI spec CR-5).
	Refusals int
}

// YubiKeyRefusalAnswer is the answer to a YubiKeyRefusal.
type YubiKeyRefusalAnswer int

const (
	// RefusalCancel ends the backup.
	RefusalCancel YubiKeyRefusalAnswer = iota
	// RefusalRetry asks the YubiKey again.
	RefusalRetry
	// RefusalNewKeys shows the plan with new keys, where every directory
	// gets a full backup, and asks again whether to start.
	RefusalNewKeys
)

// NewPasswordQuestion asks for the password of new keys and its
// confirmation.
type NewPasswordQuestion struct {
	// MinLength is the number of characters the password needs at least.
	MinLength int
	Attempt
}

// MemoryQuestion says that this PC is short of memory for the keys
// (KDF spec 4.4) and asks what to do.
type MemoryQuestion struct {
	// Need is the memory the keys need; Total what this PC has in all, and
	// Commit what Windows can provide now, in bytes.
	Need, Total, Commit uint64
	// CanContinue is set when the keys can be opened, but it can take very
	// long. Otherwise RestoreSafe would end in the attempt, so only trying
	// again is offered.
	CanContinue bool
}

// MemoryAnswer is the answer to a MemoryQuestion.
type MemoryAnswer int

const (
	// MemoryCancel ends the operation; nothing was written.
	MemoryCancel MemoryAnswer = iota
	// MemoryRetry checks the memory again, after the user closed programs.
	MemoryRetry
	// MemoryContinue goes on (only with CanContinue).
	MemoryContinue
)
