package backup

import (
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// cleanUp applies retention after the run wrote the sets written, and returns
// the number of warnings. A full backup that can't be read doesn't count as
// one to keep (core spec 9, SF-105).
func (o *operation) cleanUp(sources []plan.Source, hold map[string]bool, written []naming.BackupEntry) (warnings int) {
	usable := func(full catalog.SetInfo) bool {
		if hold[full.Entry.DirectoryName] || full.Header.KeySet.ID != o.keySet.ID {
			return true // nothing is deleted there; or the run lacks its keys, so it can't tell
		}
		_, err := loadBase(o.backupDir, &full, o.keySet, o.master)
		if err == nil {
			return true
		}
		o.log.Warn("The full backup %s can't be read (%v). It doesn't count as one of the backups to keep, so an older one stays.", full.Entry.String(), err)
		o.verifications.RecordDamage(o.log, full.Entry, full.Header, err)
		warnings++
		return false
	}
	known := knownSets{before: o.before, usable: usable}
	if err := applyRetentionPolicy(o.backupDir, known, o.cfg.RetentionKeep, o.cfg.Differential.RetentionKeepDifferentials, sources, hold, o.log, written...); err != nil {
		o.log.Warn("  Old backups weren't cleaned up: %v", err)
		warnings++
	}
	return warnings
}
