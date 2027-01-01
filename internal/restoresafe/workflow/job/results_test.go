package job

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
)

// keptSet is a set with the run that wrote it, whose log can take a result.
func keptSet(chain, nonce string) catalog.SetInfo {
	info := verifiedSet(chain, nonce)
	info.Header.RunID, info.Header.Date = chain, info.Entry.Date
	return info
}

// failedIn writes a failed verification of info into the log of run in dir
// and returns the path of that log.
func failedIn(t *testing.T, dir string, run naming.BackupID, info catalog.SetInfo) string {
	t.Helper()
	path := naming.LogFileName(dir, "2026-09-05", run)
	log, err := logging.NewLogger(path, "info")
	if err != nil {
		t.Fatal(err)
	}
	NewVerifications([]catalog.SetInfo{info}).RecordFailed(log, info.Entry, info.Header, cryptox.ErrCorrupted)
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// What only the log of a deleted run says of another set moves to the log of
// that set's own run, with its time; what other logs say stays there (SF-113).
func TestKeepResultsMovesThemToTheLogOfTheSet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	moved, other := keptSet("AAA001", "aa"), keptSet("BBB002", "bb")
	infos := []catalog.SetInfo{moved, other}
	gone := failedIn(t, dir, "GONE01", moved)
	failedIn(t, dir, "STAYS2", other)
	before := readVerifications(t, dir, infos)
	if err := before.KeepResults(dir, infos, "GONE01"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	after := readVerifications(t, dir, infos)
	if runs := after.Mark(infos); !slices.Equal(runs, []naming.BackupID{"AAA001", "STAYS2"}) {
		t.Errorf("the results are in the logs of %v", runs)
	}
	name := moved.Entry.String()
	if was, is := before.Newest[name], after.Newest[name]; !is.Time.Equal(was.Time) || is.Error != was.Error || is.Nonce != was.Nonce {
		t.Errorf("kept %+v, want %+v", is, was)
	}
}

// The log stays while its result has no place to go: the log of the set can't
// be written, or the damaged set is incomplete for a while (SF-117). A good
// result of an incomplete set may go.
func TestKeepResultsFailsWhenAResultWouldBeLost(t *testing.T) {
	temp := t.TempDir() // takes the copy of the log that can't be written
	t.Setenv("TMP", temp)
	t.Setenv("TEMP", temp)
	dir := t.TempDir()
	info := keptSet("AAA001", "aa")
	failedIn(t, dir, "GONE01", info)
	infos := []catalog.SetInfo{info}

	own := naming.LogFileName(dir, info.Entry.Date, "AAA001")
	if err := os.Mkdir(own, 0o750); err != nil { // no log can be opened there
		t.Fatal(err)
	}
	if err := readVerifications(t, dir, infos).KeepResults(dir, infos, "GONE01"); err == nil {
		t.Error("the result counts as kept, although the log of its set can't be written")
	}

	incomplete := []catalog.SetInfo{{Entry: info.Entry, Err: os.ErrNotExist}}
	v := readVerifications(t, dir, incomplete)
	if err := v.KeepResults(dir, incomplete, "GONE01"); err == nil || !strings.Contains(err.Error(), info.Entry.String()+" as damaged, which is incomplete now") {
		t.Errorf("a damaged set that is incomplete: %v", err)
	}
	good := v.Newest[info.Entry.String()]
	good.Result = logging.ResultOK
	v.Newest[info.Entry.String()] = good
	if err := v.KeepResults(dir, incomplete, "GONE01"); err != nil {
		t.Errorf("a good result of an incomplete set: %v", err)
	}
}

// A log that another program has locked is named, the others are read (SF-115).
func TestReadVerificationsNamesTheLogItCantRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	locked, free := keptSet("AAA001", "aa"), keptSet("BBB002", "bb")
	infos := []catalog.SetInfo{locked, free}
	path := failedIn(t, dir, "LOCKED", locked)
	failedIn(t, dir, "FREE01", free)
	release := filelock.Hold(t, path)
	v := readVerifications(t, dir, infos)
	release()
	if runs := v.Mark(infos); !slices.Equal(v.Unread, []string{filepath.Base(path)}) || !slices.Equal(runs, []naming.BackupID{"FREE01"}) {
		t.Errorf("unread %v, runs %v", v.Unread, runs)
	}
	if v = readVerifications(t, dir, infos); len(v.Unread) != 0 {
		t.Errorf("unread once it is free: %v", v.Unread)
	}
}
