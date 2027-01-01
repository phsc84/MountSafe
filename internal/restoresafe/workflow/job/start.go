package job

import (
	"context"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/unlock"
)

// Selection is how a restore and a verification start: the backup directory
// locked for reading, its inventory, the chosen sets, and the run's log,
// which is the log of the first set's run.
type Selection struct {
	// Inventory is the backup directory's, where the full backup of a
	// differential is found; Selected are the chosen sets, in order.
	Inventory, Selected []catalog.SetInfo
	// Verifications are the results known of the sets in Inventory.
	Verifications *Verifications
	LogPath       string
	Log           *logging.Logger
	// Warnings counts the warnings so far: a log without its file, and the
	// lock issue once AddLockIssue has added it.
	Warnings int

	lock      *fsx.BackupLock
	lockIssue *interact.Issue
	u         interact.UI
}

// OpenSelection locks backupDir for reading (waiting for a lock left
// behind, as LockForReading does), reads its inventory, selects sets and
// opens the log. The caller defers Close.
func OpenSelection(ctx context.Context, u interact.UI, cfg *config.Config, backupDir string, sets []naming.BackupEntry) (*Selection, error) {
	lock, lockIssue, err := LockForReading(ctx, u, backupDir)
	if err != nil {
		return nil, err
	}
	infos, err := catalog.Inventory(backupDir)
	if err != nil {
		lock.Release()
		return nil, err
	}
	selected, err := SelectSets(infos, sets)
	if err != nil {
		lock.Release()
		return nil, err
	}

	verifications, err := ReadVerifications(backupDir, infos)
	if err != nil {
		lock.Release()
		return nil, err
	}

	first := selected[0].Header
	logPath := naming.LogFileName(backupDir, first.Date, naming.BackupID(first.RunID))
	s := &Selection{Inventory: infos, Selected: selected, Verifications: verifications, LogPath: logPath, lock: lock, lockIssue: lockIssue, u: u}
	s.Log = OpenLogger(cfg, logPath, u)
	if s.Log.HasFile() {
		u.LogStarted(logPath, s.Log.LivePath())
	} else {
		s.Warnings++
	}
	return s, nil
}

// First is the header of the first chosen set, whose keys the plan names.
func (s *Selection) First() *catalog.SetInfo { return &s.Selected[0] }

// AddLockIssue adds the issue of a lock another process holds to the plan's
// report r, logs it and counts it as a warning; nothing without one.
func (s *Selection) AddLockIssue(r *interact.Report) {
	if s.lockIssue == nil {
		return
	}
	r.Issues = append(r.Issues, *s.lockIssue)
	s.Log.Warn("%s", s.lockIssue.Full())
	s.Warnings++
}

// Close closes the log, then releases the lock.
func (s *Selection) Close() {
	CloseLog(s.u, s.Log)
	s.lock.Release()
}

// ConfirmAndUnlock asks u to start the operation name ("Restore",
// "Verification") and unlocks the keys of the chosen sets. ok is false when
// the user declined the start, which is logged as "<name> cancelled by user
// before start" and is no error. The caller zeroes the keys.
func ConfirmAndUnlock(u interact.UI, s *Selection, name string) (masters unlock.MasterKeys, ok bool, err error) {
	confirmed, err := u.ConfirmStart()
	if err != nil {
		return nil, false, err
	}
	if !confirmed {
		s.Log.Info("%s cancelled by user before start", name)
		return nil, false, nil
	}
	ReportPhase(u, interact.PhaseUnlocking)
	masters, err = unlock.KeySets(u, s.Selected, s.Log)
	if err != nil {
		return nil, false, err
	}
	return masters, true, nil
}
