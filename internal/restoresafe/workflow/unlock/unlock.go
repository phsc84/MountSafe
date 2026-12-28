// Package unlock unlocks the master keys of the key sets a run needs, by
// password, YubiKey or recovery code.
package unlock

import (
	"errors"
	"fmt"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/recovery"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

const maxPasswordAttempts = 3

// Injectable for tests.
var (
	checkYubiKeyConnectedFn = yubikey.CheckConnected
	deriveYubiKeySecretFn   = yubikey.DeriveFIDO2Secret
)

// Options configures KeySet.
type Options struct {
	// AllowRecovery offers the recovery code as an alternative when the key
	// set has one (restore and verify).
	AllowRecovery bool
	// Keys is set when the operation unlocked another key set before.
	Keys *interact.OtherKeys
}

// KeySet asks for the credential the key set requires (password,
// YubiKey, or both; optionally the recovery code) and returns the key set's
// master key. A wrong password can be retried; the YubiKey is touched only
// once. The caller must zero the returned key.
func KeySet(u interact.UI, ks *container.KeySet, opts Options, log *logging.Logger) ([]byte, error) {
	if opts.AllowRecovery && ks.HasSlotType(container.SlotRecovery) {
		useRecovery, err := u.ChooseUnlockMethod(interact.UnlockChoice{Mode: ks.AuthMode, Keys: opts.Keys})
		if err != nil {
			return nil, err
		}
		if useRecovery {
			return unlockWithRecoveryCode(u, ks, opts, log)
		}
	}

	memory := NewMemory(u)
	slotType := container.RegularSlotType(ks.AuthMode)
	indexes := ks.SlotIndexes(slotType)
	if len(indexes) == 0 {
		return nil, problem.Errorf("The backup can't be unlocked the way its header says (authentication mode %d).", ks.AuthMode).WithRemedy("Use an unmodified backup created by RestoreSafe.")
	}

	var yubiSecret []byte
	slotIndex := indexes[0]
	if slotType != container.SlotPassword {
		secret, err := deriveYubiKeySecret(ks.Slots[slotIndex])
		if err != nil {
			return nil, err
		}
		yubiSecret = secret
		defer cryptox.ZeroBytes(yubiSecret)
	}

	if slotType == container.SlotYubiKey {
		master, err := memory.unlock(ks, slotIndex, yubiSecret)
		if err != nil {
			if errors.Is(err, cryptox.ErrWrongPassword) {
				return nil, &YubiKeyError{Err: problem.New("This YubiKey doesn't unlock the backup.").WithRemedy("Use a YubiKey that was registered for this backup.")}
			}
			return nil, err
		}
		log.Info("Unlocked with the YubiKey (%s).", ks.Slots[slotIndex].Label)
		return master, nil
	}

	var failure error
	for attempt := 1; attempt <= maxPasswordAttempts; attempt++ {
		password, err := u.Password(interact.SecretQuestion{Kind: interact.SecretPassword, Keys: opts.Keys, Attempt: attemptOf(attempt, failure)})
		if err != nil {
			return nil, err
		}
		secret := password
		if yubiSecret != nil {
			secret = yubikey.CombinePasswordWithSecret(password, yubiSecret)
			cryptox.ZeroBytes(password)
		}
		master, err := memory.unlock(ks, slotIndex, secret)
		cryptox.ZeroBytes(secret)
		if err == nil {
			if yubiSecret != nil {
				log.Info("Unlocked with password and YubiKey (%s).", ks.Slots[slotIndex].Label)
			}
			return master, nil
		}
		if !errors.Is(err, cryptox.ErrWrongPassword) {
			return nil, err
		}
		failure = errors.New(wrongPassword(yubiSecret != nil))
		if attempt < maxPasswordAttempts {
			log.Warn("Wrong password or YubiKey; attempt %d/%d", attempt, maxPasswordAttempts)
		}
	}
	if yubiSecret != nil {
		return nil, problem.New("Too many failed attempts to unlock the backup.")
	}
	return nil, problem.New("Too many wrong passwords.")
}

// unlock opens slot index of ks with secret once the memory for it is there.
func (m *Memory) unlock(ks *container.KeySet, index int, secret []byte) ([]byte, error) {
	if err := m.Ensure(ks.Slots[index].KDF.MemoryKiB); err != nil {
		return nil, err
	}
	return ks.Unlock(index, secret)
}

// attemptOf describes try n of a credential question, after failure.
func attemptOf(n int, failure error) interact.Attempt {
	return interact.Attempt{N: n, Left: maxPasswordAttempts - n + 1, Failure: failure}
}

func unlockWithRecoveryCode(u interact.UI, ks *container.KeySet, opts Options, log *logging.Logger) ([]byte, error) {
	index := ks.SlotIndexes(container.SlotRecovery)[0]
	memory := NewMemory(u)
	var failure error
	for attempt := 1; attempt <= maxPasswordAttempts; attempt++ {
		input, err := u.Password(interact.SecretQuestion{Kind: interact.SecretRecoveryCode, Keys: opts.Keys, Attempt: attemptOf(attempt, failure)})
		if err != nil {
			return nil, err
		}
		code, err := recovery.Parse(input)
		cryptox.ZeroBytes(input)
		if err == nil && code.Check() != ks.Slots[index].Check {
			code.Zero()
			err = problem.New("This recovery code belongs to different keys.").WithRemedy("Use the recovery code created together with these backups.")
		}
		if err == nil {
			secret := code.Secret()
			code.Zero()
			master, unlockErr := memory.unlock(ks, index, secret)
			cryptox.ZeroBytes(secret)
			if unlockErr == nil {
				log.Info("Unlocked with the recovery code.")
				return master, nil
			}
			if !errors.Is(unlockErr, cryptox.ErrWrongPassword) {
				return nil, unlockErr
			}
			err = fmt.Errorf("Wrong recovery code.")
		}
		failure = err
		if attempt < maxPasswordAttempts {
			log.Warn("Recovery code rejected; attempt %d/%d", attempt, maxPasswordAttempts)
		}
	}
	return nil, problem.New("Too many wrong recovery codes.")
}

// YubiKeyError is a YubiKey that didn't unlock a key set: Windows refused
// it, or the secret it derived isn't the key set's. Windows reports a
// YubiKey that doesn't know the credential (reset, or another one), a wrong
// or blocked PIN and a cancelled prompt with the same HRESULT, so they can't
// be told apart.
type YubiKeyError struct{ Err error }

func (e *YubiKeyError) Error() string { return e.Err.Error() }
func (e *YubiKeyError) Unwrap() error { return e.Err }

// MasterKeys maps key set IDs to unlocked master keys.
type MasterKeys map[string][]byte

// Zero overwrites every master key.
func (m MasterKeys) Zero() {
	for _, k := range m {
		cryptox.ZeroBytes(k)
	}
}

// KeySets unlocks every distinct key set used by sets. Usually all
// selected backups share one key set, so the user authenticates once; backups
// made with older keys need their own credentials, which the question names.
func KeySets(u interact.UI, sets []catalog.SetInfo, log *logging.Logger) (MasterKeys, error) {
	keys := make(MasterKeys)
	for _, info := range sets {
		ks := info.Header.KeySet
		if _, done := keys[ks.ID]; done {
			continue
		}
		opts := Options{AllowRecovery: true}
		if len(keys) > 0 {
			opts.Keys = &interact.OtherKeys{Set: info.Entry, Created: ks.Created()}
		}
		master, err := KeySet(u, &ks, opts, log)
		if err != nil {
			keys.Zero()
			return nil, err
		}
		keys[ks.ID] = master
	}
	return keys, nil
}

// deriveYubiKeySecret asks the connected YubiKey for the hmac-secret of the
// key set's YubiKey slot.
func deriveYubiKeySecret(slot container.Slot) ([]byte, error) {
	if err := checkYubiKeyConnectedFn(); err != nil {
		return nil, yubikey.ErrRequired
	}
	secret, err := deriveYubiKeySecretFn(*slot.Challenge)
	if err != nil {
		return nil, &YubiKeyError{Err: problem.Errorf("The YubiKey didn't unlock the backup: %w.", err)}
	}
	return secret, nil
}

// wrongPassword is the error text of a password that doesn't open the keys.
func wrongPassword(withYubiKey bool) string {
	if withYubiKey {
		return "Wrong password or YubiKey."
	}
	return "Wrong password."
}
