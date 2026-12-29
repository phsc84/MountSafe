package backup

import (
	"context"
	"sync/atomic"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/restorepoint"
)

// verifyKeptRemedy is appended to each post-backup verification failure so the
// reason and the "files kept / try a manual restore" guidance live on one line.
const verifyKeptRemedy = "The backup files were kept; verify the backup on Restore backup."

// ownDataSizes returns the size of each set's own data, which the
// verification reads, for the progress of the whole step; nil when a set
// can't be opened, which the verification then reports.
func ownDataSizes(backupDir string, entries []naming.BackupEntry) []int64 {
	sizes := make([]int64, len(entries))
	for i, entry := range entries {
		set, err := catalog.OpenSet(backupDir, entry)
		if err != nil {
			return nil
		}
		sizes[i] = restorepoint.SectionSize(set, nil)
		set.Close() //nolint:errcheck
	}
	return sizes
}

// verifyBackupAfterWrite re-reads the sets just written, decrypts them, and
// checks every file against its manifest hash. It reuses the unlocked master
// key, so it needs no additional password prompt or YubiKey touch. Failures
// are logged as warnings and the backup files are left in place; the number of
// sets that failed is returned so the caller can flag the run and skip
// retention. When ctx is cancelled, it stops with the context's error.
func verifyBackupAfterWrite(ctx context.Context, rep interact.ProgressReporter, backupDir string, entries []naming.BackupEntry, master []byte, log *logging.Logger) (int, error) {
	log.Info("Verifying backup integrity")

	failures := 0
	var sizes []int64
	if rep != nil {
		sizes = ownDataSizes(backupDir, entries)
	}
	for i, entry := range entries {
		set, err := catalog.OpenSet(backupDir, entry)
		if err != nil {
			log.Error("  The verification of the new backup of [%s] failed: %v. %s", entry.DirectoryName, err, verifyKeptRemedy)
			failures++
			log.Fact(logging.Fact{Kind: logging.FactVerify, Result: logging.ResultFailed, Set: entry.String(), Error: err.Error()})
			continue
		}
		nonce := set.Header.FactNonce()
		// A differential's own data is checked; its full backup was
		// verified when it was written.
		var done atomic.Int64
		stop := job.TrackProgress(job.Stamp(rep, interact.PhaseVerifying, i+1, len(entries), sizes), interact.Progress{Item: entry.DirectoryName, Total: restorepoint.SectionSize(set, nil)}, &done)
		m, err := restorepoint.VerifyOwnData(ctx, set, master, restorepoint.Output{Log: log, Done: &done})
		stop()
		parts := len(set.Paths)
		set.Close() //nolint:errcheck
		if ctxErr := ctx.Err(); ctxErr != nil {
			return failures, ctxErr
		}
		if err != nil {
			log.Error("  The verification of the new backup of [%s] failed: %v. %s", entry.DirectoryName, err, verifyKeptRemedy)
			failures++
			log.Fact(logging.Fact{Kind: logging.FactVerify, Result: logging.ResultFailed, Set: entry.String(), Nonce: nonce, Error: err.Error()})
			continue
		}
		log.Info("  Verified: %d part file(s), %d file(s) - [%s] verified", parts, m.Footer.Files, entry.DirectoryName)
		log.Fact(logging.Fact{Kind: logging.FactVerify, Result: logging.ResultOK, Set: entry.String(), Nonce: nonce})
	}

	if failures == 0 {
		log.Info("  The new backup is verified")
	}
	return failures, nil
}

// readBack opens the sets just written and checks their structure without
// reading their data (core spec 9, condition 2), for a run without
// verify_after_backup. It logs every set that fails and returns their count.
func (o *operation) readBack(written []naming.BackupEntry) int {
	failures := 0
	for _, entry := range written {
		set, err := catalog.OpenSet(o.backupDir, entry)
		if err == nil {
			set.Close() //nolint:errcheck
			continue
		}
		failures++
		o.log.Error("  The new backup of [%s] can't be read back: %v", entry.DirectoryName, err)
		o.log.Fact(logging.Fact{Kind: logging.FactVerify, Result: logging.ResultFailed, Set: entry.String(), Error: err.Error()})
	}
	return failures
}
