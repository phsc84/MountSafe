package health

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// problems returns the errors and warnings of the snapshot, the most urgent
// first (GUI spec 3.5), and the notes. Findings of the health check that have
// their own problem keep its detail text.
func problems(p Params, in inspection, s *Snapshot) (problems, notes []Problem) {
	return append(errorsOf(in, s), warningsOf(p, in, s)...), notesOf(in)
}

// itemProblems returns the findings of the health check that have one of codes,
// in the order of the check.
func (in inspection) itemProblems(status interact.Status, codes ...interact.Code) []Problem {
	var out []Problem
	for _, item := range in.items {
		if slices.Contains(codes, item.Code) {
			out = append(out, Problem{Code: item.Code, Status: status, Detail: item.Detail})
		}
	}
	return out
}

func errorsOf(in inspection, s *Snapshot) []Problem {
	out := in.itemProblems(interact.StatusError, interact.CodeConfigInvalid)
	out = append(out, in.itemProblems(interact.StatusError, interact.CodeYubiKeysConnected)...)
	for _, item := range in.items {
		if item.Severity == healthError && (item.Code == interact.CodeBackupDirUnreachable || item.Code == interact.CodeBackupDirNotWritable) {
			out = append(out, Problem{Code: item.Code, Status: interact.StatusError, Path: in.backupDir, Detail: item.Detail})
		}
	}
	for _, f := range s.Folders {
		if f.Err != nil {
			out = append(out, Problem{Code: job.SourceProblemCode(f.Err), Status: interact.StatusError, Folder: f.BackupName, Path: f.Resolved, Detail: problem.Format("%s → %v", f.Resolved, f.Err)})
		}
	}
	bases := baseMissing(s.Sets)
	out = append(out, bases...)
	out = append(out, invalidSets(s.Sets, bases)...)
	return append(out, verifyFailed(s.Sets, s.Verified)...)
}

func warningsOf(p Params, in inspection, s *Snapshot) []Problem {
	var out []Problem
	if overdue, ok := overdue(p, s); ok {
		out = append(out, overdue)
	}
	out = append(out, folderWarnings(s)...)
	out = append(out, incompleteSets(s.Folders, s.Sets)...)
	for _, info := range plan.FutureDated(s.Sets, p.Now) {
		out = append(out, Problem{Code: interact.CodeSetFutureDate, Status: interact.StatusWarn, Folder: info.Entry.DirectoryName, Set: info.Entry, Detail: problem.Format("%v", plan.FutureDatedError(info))})
	}
	if st := s.Storage; st.Known && st.FullEstimate > st.FreeBytes {
		out = append(out, Problem{Code: interact.CodeSpaceLow, Status: interact.StatusWarn, Path: in.backupDir, Bytes: st.FullEstimate})
	}
	out = append(out, in.itemProblems(interact.StatusWarn, interact.CodeArgon2OutOfRange, interact.CodeArgon2NotAdvised, interact.CodeConfigAdjusted)...)
	for _, item := range in.items {
		if item.Severity == healthWarn && item.Code == interact.CodeBackupDirNotWritable {
			out = append(out, Problem{Code: item.Code, Status: interact.StatusWarn, Path: in.backupDir, Detail: item.Detail})
		}
	}
	return out
}

// folderWarnings returns the folders without a backup, and those whose newest
// backup misses files that couldn't be read.
func folderWarnings(s *Snapshot) []Problem {
	var out []Problem
	if len(s.Runs) > 0 {
		for _, f := range s.Folders {
			if f.Err == nil && !f.Skip && f.Newest == nil {
				out = append(out, Problem{Code: interact.CodeFolderNotBackedUp, Status: interact.StatusWarn, Folder: f.BackupName, Path: f.Resolved})
			}
		}
	}
	for _, f := range s.Folders {
		if f.Newest == nil || f.Skip {
			continue
		}
		if fact := s.SetFacts[f.Newest.Entry.String()]; fact.Unread() > 0 {
			out = append(out, Problem{Code: interact.CodeSkippedFiles, Status: interact.StatusWarn, Folder: f.BackupName, Set: f.Newest.Entry, Count: fact.Unread()})
		}
	}
	return out
}

func notesOf(in inspection) []Problem {
	notes := in.itemProblems(interact.StatusInfo, interact.CodeSourceDuplicate, interact.CodeSourceNested, interact.CodeYubiKeyNotConnected, interact.CodeNewKeysNeeded)
	if n := len(in.inventory.legacy); n > 0 {
		notes = append(notes, Problem{Code: interact.CodeLegacyBackups, Status: interact.StatusInfo, Path: in.backupDir, Count: n, Detail: fmt.Sprintf("RestoreSafe 1.x backups found (%d file(s)). RestoreSafe 2 can't restore them. Keep RestoreSafe 1.0.2 to restore these files; they are never modified or deleted by 2.0.", n)})
	}
	if n := len(in.inventory.temps); n > 0 {
		notes = append(notes, Problem{Code: interact.CodeLeftoverTempFiles, Status: interact.StatusInfo, Path: in.backupDir, Count: n, Detail: fmt.Sprintf("%d leftover file(s) of an interrupted backup found (*.enc.tmp). They are removed at the start of the next backup.", n)})
	}
	return notes
}

// completeFullChains returns the chains (catalog ChainKey) that have a
// complete full backup.
func completeFullChains(infos []catalog.SetInfo) map[string]bool {
	fulls := make(map[string]bool)
	for _, info := range infos {
		if info.Complete() && !info.Entry.IsDiff() {
			fulls[info.Entry.ChainKey()] = true
		}
	}
	return fulls
}

func baseMissingDetail(info catalog.SetInfo) string {
	e := info.Entry
	return fmt.Sprintf("%s can't be restored: the full backup [%s]_%s_*_FULL-*.enc of chain %s is missing or incomplete. Restore the FULL files of %s from your copy, or delete the DIFF files of %s.", e.String(), e.DirectoryName, e.ChainID, e.ChainID, e.ChainID, e.ChainID)
}

// baseMissing returns one problem per chain whose differentials have no
// complete full backup. When the full backup is there but can't be used, Set
// is it and Fault says why.
func baseMissing(infos []catalog.SetInfo) []Problem {
	fulls := completeFullChains(infos)
	var out []Problem
	index := make(map[string]int)
	for _, info := range infos {
		if !info.Complete() || !info.Entry.IsDiff() || fulls[info.Entry.ChainKey()] {
			continue
		}
		key := info.Entry.ChainKey()
		if i, seen := index[key]; seen {
			out[i].Count++
			continue
		}
		index[key] = len(out)
		p := Problem{
			Code: interact.CodeBaseMissing, Status: interact.StatusError,
			Folder: info.Entry.DirectoryName, ChainID: info.Entry.ChainID, Count: 1,
			Detail: baseMissingDetail(info),
		}
		if base := brokenFull(infos, key); base != nil {
			p.Set, p.Fault, p.Parts = base.Entry, catalog.FaultOf(base.Err), catalog.MissingParts(base.Err)
			p.Detail += problem.Format("\n%s → %v", base.Entry.String(), base.Err)
		}
		out = append(out, p)
	}
	return out
}

// brokenFull returns the full backup of the chain key that is there but
// can't be used, nil without one.
func brokenFull(infos []catalog.SetInfo, key string) *catalog.SetInfo {
	for i := range infos {
		if info := &infos[i]; !info.Entry.IsDiff() && info.Entry.ChainKey() == key && info.Err != nil {
			return info
		}
	}
	return nil
}

// invalidSets returns the sets that are broken, not just incomplete (e.g. a
// header that does not match the file name): they can never be used. A full
// backup that a BASE_MISSING problem names is left out: that problem says
// why it can't be used.
func invalidSets(infos []catalog.SetInfo, baseProblems []Problem) []Problem {
	named := make(map[string]bool)
	for _, p := range baseProblems {
		if p.Set != (naming.BackupEntry{}) {
			named[p.Set.String()] = true
		}
	}
	var out []Problem
	for _, info := range infos {
		if info.Err == nil || catalog.IsIncomplete(info.Err) || named[info.Entry.String()] {
			continue
		}
		out = append(out, Problem{
			Code: interact.CodeSetIncomplete, Status: interact.StatusError, Folder: info.Entry.DirectoryName, Set: info.Entry,
			Fault: catalog.FaultOf(info.Err), Parts: catalog.MissingParts(info.Err),
			Detail: problem.Format("%s → %v", info.Entry.String(), info.Err),
		})
	}
	return out
}

// verifyFailed returns the sets whose newest verification failed.
func verifyFailed(infos []catalog.SetInfo, verified map[string]logging.Fact) []Problem {
	var out []Problem
	for _, info := range infos {
		if fact, ok := verified[info.Entry.String()]; ok && fact.Result == logging.ResultFailed {
			out = append(out, Problem{Code: interact.CodeVerifyFailed, Status: interact.StatusError, Folder: info.Entry.DirectoryName, Set: info.Entry, Detail: fact.Error})
		}
	}
	return out
}

// overdue reports when the newest complete backup is older than the
// reminder limit; Count is its age in days. When only the newest one of a
// folder is, Folder and Set name it, the oldest of several: a run that fails
// at a folder leaves the ones before it with a new backup, and the others
// without.
func overdue(p Params, s *Snapshot) (Problem, bool) {
	limit := p.Config.ReminderLimit()
	if limit <= 0 {
		return Problem{}, false
	}
	days := func(created time.Time) int { return int(p.Now.Sub(created).Hours() / 24) }
	out := Problem{Code: interact.CodeOverdue, Status: interact.StatusWarn}
	var newest time.Time
	for _, info := range s.Sets {
		if c := info.Created(); info.Complete() && c.After(newest) {
			newest = c
		}
	}
	if newest.IsZero() {
		return Problem{}, false
	}
	if out.Count = days(newest); out.Count >= limit {
		return out, true
	}
	for _, f := range s.Folders {
		if f.Err != nil || f.Skip || f.Newest == nil {
			continue // has its own problem, or none
		}
		if n := days(f.Newest.Created()); n >= limit && n > out.Count {
			out.Folder, out.Set, out.Count = f.BackupName, f.Newest.Entry, n
		}
	}
	return out, out.Folder != ""
}

// incompleteSets returns the incomplete sets of the folders: those newer than
// the newest complete set of their folder, probably from a crash, and the
// older ones, which may be a backup that is being moved back. Retention
// deletes neither (SF-98). An older full backup that a BASE_MISSING problem
// names is left out: that problem says what to do.
func incompleteSets(folders []FolderStatus, infos []catalog.SetInfo) []Problem {
	named := make(map[naming.BackupEntry]bool)
	for _, p := range baseMissing(infos) {
		named[p.Set] = true
	}
	var out []Problem
	for _, f := range folders {
		var since time.Time
		if f.Newest != nil {
			since = f.Newest.Created()
		}
		for _, info := range infos {
			if info.Entry.DirectoryName != f.BackupName || info.Err == nil || !catalog.IsIncomplete(info.Err) {
				continue
			}
			code := interact.CodeIncompleteNewest
			if !newestModTime(info.Parts).After(since) {
				code = interact.CodeIncompleteOlder
			}
			if code == interact.CodeIncompleteNewest || !named[info.Entry] {
				out = append(out, Problem{Code: code, Status: interact.StatusWarn, Folder: f.BackupName, Set: info.Entry, Detail: problem.Format("%s → %v", info.Entry.String(), info.Err)})
			}
		}
	}
	return out
}

func newestModTime(parts []string) time.Time {
	var newest time.Time
	for _, part := range parts {
		if fi, err := os.Stat(part); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest
}
