package interact

import (
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
)

// BackupPlan is what a backup run will do. The workflow shows it before it
// asks whether to start, and again after the user chose another plan.
type BackupPlan struct {
	Folders   []FolderPlan
	BackupDir string
	// NeededBytes is the space the run likely needs; AllBytes the space if
	// every differential stored all its files again. They are equal when
	// no differential is planned.
	NeededBytes, AllBytes int64
	// FreeBytes is the free space in the backup directory, -1 when unknown.
	FreeBytes int64
	Keys      KeyPlan
	// VerifyAfter is set when each new backup is verified right after it is
	// written.
	VerifyAfter bool
	// Removes are the backup sets retention removes if the run succeeds.
	Removes []catalog.SetInfo
	// Issues block the start (StatusError) or deserve attention.
	Issues []Issue
	// Details is the complete preflight as text.
	Details Report
}

// HasErrors reports whether an issue blocks the backup.
func (p BackupPlan) HasErrors() bool { return hasErrors(p.Issues) }

// FolderPlan is what the run does with one source folder.
type FolderPlan struct {
	// Name is the folder's name in the backup file names.
	Name string
	Path string
	// Differential is set for a differential backup of the full backup of
	// BaseCreated; otherwise the folder gets a full backup.
	Differential bool
	DiffNumber   int
	BaseCreated  time.Time
	// Reason explains why the folder gets this type.
	Reason string
	// EstimatedBytes is what the run likely stores for the folder, AllBytes
	// the size of all its files.
	EstimatedBytes, AllBytes int64
	// LeftOut counts the links the backup doesn't record, Other the sockets,
	// pipes and devices; Online the cloud files that reading downloads, OnlineBytes their size
	// (core spec 6.4.1). BadNames counts the files and folders whose names
	// Windows can't restore, which the backup leaves out too (5.2.1).
	LeftOut     int
	Other       int
	BadNames    int
	Online      int
	OnlineBytes int64
	// Skipped is set for an identical duplicate of another folder, which is
	// not backed up again.
	Skipped bool
	Warning string
	// Note says how the folder overlaps another one (core spec 6.4.2).
	Note string
	// Problem is set when the folder cannot be backed up; Remedy says what
	// the user does about it.
	Problem string
	Remedy  string
}

// KeyPlan says which keys lock the new backups and what the user is asked
// for to unlock or create them.
type KeyPlan struct {
	// WeakMemory is the memory in bytes the reused keys need when that is
	// less than new keys would use; 0 otherwise.
	WeakMemory uint64
	// Kept are the settings stored in the reused keys, when argon2 in
	// config.yaml has others: those count only for new keys. nil otherwise.
	Kept *config.Argon2
	// New is set when the run creates new keys; NewKeysReason says why.
	New           bool
	NewKeysReason string
	// Password is set when a password is asked (twice for new keys).
	Password bool
	// YubiKey is set when the YubiKey is touched (existing keys) or
	// registered (new keys).
	YubiKey bool
	// RecoveryCode is set when new keys come with a recovery code to write
	// down.
	RecoveryCode bool
}

// UnlockPlan describes how the keys of the chosen backups are unlocked.
type UnlockPlan struct {
	// Password and YubiKey are the prompts of the regular way: a password,
	// a YubiKey touch, or both.
	Password, YubiKey bool
	// RecoveryCode is set when the recovery code opens the keys too.
	RecoveryCode bool
}

// SetPlan is one chosen backup set of a restore or verify.
type SetPlan struct {
	Set naming.BackupEntry
	// Base is the full backup read together with a differential; zero for a
	// full backup.
	Base naming.BackupEntry
	// Bytes is the size read (the set and its base).
	Bytes int64
	// Problem is set when the set cannot be used; Remedy says what the user
	// does about it.
	Problem string
	Remedy  string
}

// RestoreSetPlan is one chosen backup set of a restore and the folder it is
// restored into.
type RestoreSetPlan struct {
	SetPlan
	OutputDir string
	// OutputProblem is set when the folder cannot be created (e.g. it
	// exists); OutputRemedy says what the user does about it.
	OutputProblem string
	OutputRemedy  string
	// OutputCode classifies OutputProblem: RESTORE_TARGET_EXISTS or
	// RESTORE_TARGET_INVALID.
	OutputCode Code
	// ExistingDir is the folder that exists with RESTORE_TARGET_EXISTS:
	// OutputDir, or the "(incomplete)" folder of an earlier restore (core
	// spec 7.2.1).
	ExistingDir string
}

// RestorePlan is what a restore will do, shown before the start is
// confirmed.
type RestorePlan struct {
	Sets        []RestoreSetPlan
	Destination string
	// NeededBytes estimates the space the restored folders take; FreeBytes
	// is the free space at the destination, -1 when unknown.
	NeededBytes, FreeBytes int64
	Unlock                 UnlockPlan
	Issues                 []Issue
	Details                Report
}

// HasErrors reports whether an issue blocks the restore.
func (p RestorePlan) HasErrors() bool { return hasErrors(p.Issues) }

// VerifyPlan is what a verification will check, shown before the start is
// confirmed.
type VerifyPlan struct {
	Sets []SetPlan
	// Bytes is the size read.
	Bytes   int64
	Unlock  UnlockPlan
	Issues  []Issue
	Details Report
}

// HasErrors reports whether an issue blocks the verification.
func (p VerifyPlan) HasErrors() bool { return hasErrors(p.Issues) }
