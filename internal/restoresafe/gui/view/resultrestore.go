package view

import (
	"fmt"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// restoreFinished words a restore that ended without error (RW-8).
func restoreFinished(c *ResultCard, r *flow.Run) {
	bytes, dest := int64(0), ""
	explained := logExplained(r)
	var unread []string
	if p := r.Restore; p != nil {
		bytes, dest = p.NeededBytes, Path(p.Destination)
		for _, s := range p.Sets {
			f, folder := r.Facts.Restored[s.Set.String()], s.Set.DirectoryName
			switch {
			case f.Skipped == 1:
				unread = append(unread, fmt.Sprintf(restoreSkippedOne, folder))
			case f.Skipped > 1:
				unread = append(unread, fmt.Sprintf(restoreSkipped, folder, Count(f.Skipped)))
			}
			full := baseDay(s.Base, r.Ended)
			switch {
			case f.Stale == 1:
				unread = append(unread, fmt.Sprintf(restoreStaleOne, folder, full))
			case f.Stale > 1:
				unread = append(unread, fmt.Sprintf(restoreStale, folder, Count(f.Stale), full))
			}
			switch {
			case f.BadNames == 1:
				unread = append(unread, fmt.Sprintf(restoreBadNameOne, folder))
			case f.BadNames > 1:
				unread = append(unread, fmt.Sprintf(restoreBadNames, folder, Count(f.BadNames)))
			}
			switch {
			case f.NoMetadata == 1:
				unread = append(unread, fmt.Sprintf(restoreNoMetaOne, folder))
			case f.NoMetadata > 1:
				unread = append(unread, fmt.Sprintf(restoreNoMeta, folder, Count(f.NoMetadata)))
			}
			if f.Kept != "" {
				unread = append(unread, fmt.Sprintf(restoreNotRenamed, folder, Path(f.Kept), folder))
			}
		}
		if len(unread) > 0 {
			explained++ // the workflow counts unread files as one warning
		}
	}
	line := fmt.Sprintf(restoredLine, Size(bytes), dest, Duration(r.Ended.Sub(r.Started))) + " " + restoreEveryFile
	c.Lines = append([]string{line}, unread...)
	if rest := r.Result.Warnings - explained; rest > 0 {
		c.Lines = append(c.Lines, plural(rest, resultOtherWarningOne, resultOtherWarnings))
	}
}

// baseDay is the day of the full backup base, from its name ("1 Sep"); the
// name's date as is when it does not parse.
func baseDay(base naming.BackupEntry, now time.Time) string {
	t, err := time.ParseInLocation("2006-01-02", base.Date, time.Local)
	if err != nil {
		return base.Date
	}
	return ShortDay(t, now)
}

// restoreKeptLines says what a cancelled or failed restore left: the
// folders restored, the one that is incomplete, the ones not restored.
func restoreKeptLines(r *flow.Run) []string {
	done := map[string]bool{}
	var kept []string
	for _, f := range r.Finished {
		done[f.Name] = true
		kept = append(kept, f.Name)
	}
	current := ""
	if p := r.Progress; p.Phase == interact.PhaseRestoring && !done[p.Item] {
		current = p.Item
	}
	var lines, missing []string
	if len(kept) == 1 {
		lines = append(lines, fmt.Sprintf(restoreKept, kept[0]))
	} else if len(kept) > 1 {
		lines = append(lines, fmt.Sprintf(restoreKeptN, joinAnd(kept)))
	}
	if r.Restore != nil {
		for _, s := range r.Restore.Sets {
			name := s.Set.DirectoryName
			switch {
			case name == current:
				lines = append(lines, fmt.Sprintf(restoreIncompleteDir, Path(naming.IncompleteRestoreDir(s.OutputDir))))
			case !done[name]:
				missing = append(missing, name)
			}
		}
	}
	if len(missing) == 1 {
		lines = append(lines, fmt.Sprintf(restoreNotRestored, missing[0]))
	} else if len(missing) > 1 {
		lines = append(lines, fmt.Sprintf(restoreNotRestoredN, joinAnd(missing)))
	}
	return lines
}
