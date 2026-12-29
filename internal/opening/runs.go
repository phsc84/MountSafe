//go:build windows

package opening

import (
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// Set is one backed-up folder of a run.
type Set struct {
	Entry naming.BackupEntry
	Size  int64
	// Err says why the set can't be opened, nil if it can.
	Err error
}

// Run is what one backup run wrote.
type Run struct {
	Created time.Time
	Sets    []Set
	// Incomplete is set for the sets that belong to no run because their
	// header can't be read; Created is then their date.
	Incomplete bool
}

// Size is the size of the run's files.
func (r Run) Size() (total int64) {
	for _, s := range r.Sets {
		total += s.Size
	}
	return total
}

// Usable reports whether at least one set can be opened.
func (r Run) Usable() bool {
	for _, s := range r.Sets {
		if s.Err == nil {
			return true
		}
	}
	return false
}

// List reads the backup runs in dir, the newest first, without a password.
func List(dir string) ([]Run, error) {
	infos, err := catalog.Inventory(dir)
	if err != nil {
		return nil, err
	}
	byEntry := map[naming.BackupEntry]*catalog.SetInfo{}
	for i := range infos {
		byEntry[infos[i].Entry] = &infos[i]
	}
	var runs []Run
	for _, summary := range catalog.BackupRunSummaries(infos) {
		run := Run{Created: summary.Created}
		for _, e := range summary.Entries {
			s := Set{Entry: e, Size: byEntry[e].SizeBytes}
			if e.IsDiff() {
				if _, err := catalog.BaseOf(infos, e); err != nil {
					s.Err = problem.New("The full backup it needs is missing or can't be used.").WithRemedy("Put the files of the full backup back into the backup directory.")
				}
			}
			run.Sets = append(run.Sets, s)
		}
		runs = append(runs, run)
	}
	return insertIncomplete(runs, infos), nil
}

// insertIncomplete adds the sets that can't be read, by day, in the order of
// time.
func insertIncomplete(runs []Run, infos []catalog.SetInfo) []Run {
	byDay := map[string]*Run{}
	var days []string // newest first, as infos
	for _, info := range infos {
		if info.Complete() {
			continue
		}
		day := info.Entry.Date
		if byDay[day] == nil {
			at, _ := time.ParseInLocation(time.DateOnly, day, time.Local) //nolint:errcheck // the name was parsed: it is a date
			byDay[day] = &Run{Created: at, Incomplete: true}
			days = append(days, day)
		}
		byDay[day].Sets = append(byDay[day].Sets, Set{Entry: info.Entry, Size: info.SizeBytes, Err: forMountSafe(info.Err)})
	}
	for _, day := range days {
		r, i := *byDay[day], 0
		for i < len(runs) && !runs[i].Created.Before(r.Created) {
			i++
		}
		runs = append(runs[:i], append([]Run{r}, runs[i:]...)...)
	}
	return runs
}

// otherVersion is in the remedy of every error with which the copied code asks
// for another RestoreSafe; TestNewerTexts compares it.
const otherVersion = "RestoreSafe version that created this backup"

// forMountSafe rewords those errors: here, MountSafe is what has to be newer
// (spec 8.3).
func forMountSafe(err error) error {
	if err == nil {
		return nil
	}
	if _, remedy := problem.Split(err); strings.Contains(remedy, otherVersion) {
		return problem.New("The backup was made with a newer version of RestoreSafe than MountSafe knows.").WithRemedy("Use a newer MountSafe, or restore the backup with RestoreSafe.").WithCause(err)
	}
	return err
}
