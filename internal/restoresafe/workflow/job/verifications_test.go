package job

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
)

func verifiedSet(chain, nonce string) catalog.SetInfo {
	return catalog.SetInfo{
		Entry:  naming.BackupEntry{DirectoryName: "Docs", ChainID: naming.BackupID(chain), Date: "2026-09-01"},
		Header: &container.Header{SetNonce: []byte(strings.Repeat(nonce, 16))},
	}
}

// The newest result decides, whichever log it is in, and only one about the
// set that is there now.
func TestVerificationsMarkTheSetsWhoseNewestResultFailed(t *testing.T) {
	t.Parallel()
	infos := []catalog.SetInfo{verifiedSet("AAA001", "aa"), verifiedSet("BBB002", "bb"), verifiedSet("CCC003", "cc"), verifiedSet("DDD004", "dd")}
	infos[3].VerifyFailed = true // from before
	at := time.Date(2026, 9, 2, 12, 0, 0, 0, time.Local)
	fact := func(i int, result string, hours int) logging.Fact {
		return logging.Fact{Result: result, Set: infos[i].Entry.String(), Nonce: infos[i].Header.FactNonce(), Time: at.Add(time.Duration(hours) * time.Hour)}
	}
	other := fact(2, logging.ResultFailed, 9)
	other.Nonce = "0123456789abcdef"
	facts := func(list ...logging.Fact) logging.RunFacts {
		f := logging.RunFacts{Verify: make(map[string]logging.Fact)}
		for _, fact := range list {
			f.Verify[fact.Set] = fact
		}
		return f
	}
	v := NewVerifications(infos)
	v.Add("RUN001", facts(fact(0, logging.ResultOK, 1), fact(1, logging.ResultFailed, 1)))
	v.Add("RUN002", facts(fact(0, logging.ResultFailed, 2), fact(1, logging.ResultOK, 2), other))
	v.Add("RUN003", facts(fact(0, logging.ResultOK, 0)))
	runs := v.Mark(infos)
	if !infos[0].VerifyFailed || infos[1].VerifyFailed || infos[2].VerifyFailed || infos[3].VerifyFailed || !slices.Equal(runs, []naming.BackupID{"RUN002"}) {
		t.Errorf("marked %v, runs %v", infos, runs)
	}
}

// Every log of the directory counts, also one of a run without sets; what
// only looks like a log doesn't.
func TestReadVerificationsReadsEveryLog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	infos := []catalog.SetInfo{verifiedSet("AAA001", "aa"), verifiedSet("BBB002", "bb"), verifiedSet("CCC003", "cc")}
	write := func(path string, info catalog.SetInfo, nonce string) {
		t.Helper()
		log, err := logging.NewLogger(path, "info")
		if err != nil {
			t.Fatal(err)
		}
		log.Fact(logging.Fact{Kind: logging.FactVerify, Result: logging.ResultFailed, Set: info.Entry.String(), Nonce: nonce})
		log.Close()
	}
	write(naming.LogFileName(dir, "2026-09-01", "AAA001"), infos[0], infos[0].Header.FactNonce())
	write(naming.LogFileName(dir, "2026-09-02", "GONE22"), infos[1], "") // as up to 2.2
	write(filepath.Join(dir, "other.log"), infos[2], "")
	if err := os.Mkdir(naming.LogFileName(dir, "2026-09-03", "DIR333"), 0o750); err != nil {
		t.Fatal(err)
	}
	runs := readVerifications(t, dir, infos).Mark(infos)
	if !infos[0].VerifyFailed || !infos[1].VerifyFailed || infos[2].VerifyFailed || !slices.Equal(runs, []naming.BackupID{"AAA001", "GONE22"}) {
		t.Errorf("marked %v, runs %v", infos, runs)
	}
}

func readVerifications(t *testing.T, dir string, infos []catalog.SetInfo) *Verifications {
	t.Helper()
	v, err := ReadVerifications(dir, infos)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Results that can't be read must not pass for none (SF-117).
func TestReadVerificationsWithoutADirectory(t *testing.T) {
	t.Parallel()
	if v, err := ReadVerifications(filepath.Join(t.TempDir(), "gone"), nil); err == nil {
		t.Errorf("got %v", v)
	}
}

// Only damage is recorded as such: a file in use says nothing about the set.
func TestRecordDamage(t *testing.T) {
	t.Parallel()
	info := verifiedSet("AAA001", "aa")
	log, out := testutil.NewLog(t, "info")
	(*Verifications)(nil).RecordDamage(log, info.Entry, info.Header, errors.New("in use"))
	if got := out(); strings.Contains(got, `"kind":"verify"`) {
		t.Errorf("recorded: %s", got)
	}

	for _, cause := range []error{cryptox.ErrCorrupted, cryptox.ErrMalformed, errors.Join(container.ErrDrive, windows.ERROR_CRC)} {
		log, out := testutil.NewLog(t, "info")
		(*Verifications)(nil).RecordDamage(log, info.Entry, info.Header, problem.Errorf("The full backup can't be used: %w.", cause))
		if got := out(); !strings.Contains(got, `"kind":"verify","result":"failed","set":"`+info.Entry.String()+`","nonce":"`+info.Header.FactNonce()+`"`) {
			t.Errorf("got %s", got)
		}
	}
}

// A set that Windows couldn't read isn't damaged, and the page must not call
// it that; a drive that can't read its own data back is damaged.
func TestAFailureToReadIsNoDamage(t *testing.T) {
	t.Parallel()
	info := verifiedSet("AAA001", "aa")
	for name, tc := range map[string]struct {
		err     error
		damaged bool
	}{
		"network gone":  {&os.PathError{Op: "read", Path: "x", Err: windows.ERROR_NETNAME_DELETED}, false},
		"in use":        {problem.Errorf("The backup file can't be opened: %w.", windows.ERROR_SHARING_VIOLATION), false},
		"gone":          {&os.PathError{Op: "open", Path: "x", Err: windows.ERROR_PATH_NOT_FOUND}, false},
		"bad sector":    {errors.Join(container.ErrDrive, windows.ERROR_CRC), true},
		"checksum":      {cryptox.ErrCorrupted, true},
		"wrong content": {problem.New("The content doesn't match its checksum."), true},
	} {
		path := naming.LogFileName(t.TempDir(), "2026-09-01", "AAA001")
		log, err := logging.NewLogger(path, "info")
		if err != nil {
			t.Fatal(err)
		}
		(*Verifications)(nil).RecordFailed(log, info.Entry, info.Header, tc.err)
		log.Close()
		infos := []catalog.SetInfo{info}
		v := readVerifications(t, filepath.Dir(path), infos)
		v.Mark(infos)
		if _, known := v.Newest[info.Entry.String()]; infos[0].VerifyFailed != tc.damaged || known != tc.damaged {
			t.Errorf("%s: marked as damaged %v, want %v", name, infos[0].VerifyFailed, tc.damaged)
		}
	}
}

// A result counts as newer than those known before it, also when the clock
// was ahead at that time: otherwise an old good result would hide the damage
// found now, and the next backup would be a differential of it (SF-111).
func TestANewResultIsNewerThanTheKnownOnes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	full := verifiedSet("AAA001", "aa")
	diff := verifiedSet("AAA001", "dd")
	diff.Entry.DiffNumber = 1
	infos := []catalog.SetInfo{diff, full}
	inLog := func(run string, write func(v *Verifications, log *logging.Logger)) {
		t.Helper()
		v := readVerifications(t, dir, infos)
		log, err := logging.NewLogger(naming.LogFileName(dir, "2026-09-01", naming.BackupID(run)), "info")
		if err != nil {
			t.Fatal(err)
		}
		write(v, log)
		log.Close()
	}
	newest := func(info catalog.SetInfo) logging.Fact {
		return readVerifications(t, dir, infos).Newest[info.Entry.String()]
	}
	ahead := time.Now().Add(48 * time.Hour).UTC()
	inLog("RUN001", func(_ *Verifications, log *logging.Logger) {
		log.Fact(logging.Fact{Kind: logging.FactVerify, Result: logging.ResultOK, Set: full.Entry.String(), Nonce: full.Header.FactNonce(), At: ahead})
	})
	inLog("RUN002", func(v *Verifications, log *logging.Logger) {
		v.RecordFailed(log, full.Entry, full.Header, cryptox.ErrCorrupted)
	})
	failed := newest(full)
	if failed.Result != logging.ResultFailed || !failed.Time.After(ahead) {
		t.Fatalf("the damage found last is hidden: %+v", failed)
	}
	// A whole verification of the differential is newer than the damage of
	// its full backup, too.
	inLog("RUN003", func(v *Verifications, log *logging.Logger) { v.RecordOK(log, diff.Entry, diff.Header, &full.Entry) })
	if got := newest(diff); got.Result != logging.ResultOK || !got.Whole || got.OwnData || !got.Time.After(failed.Time) {
		t.Errorf("after both were read: %+v", got)
	}
	// Two results of one run keep their order, and one that says nothing
	// about the set isn't remembered.
	inLog("RUN004", func(v *Verifications, log *logging.Logger) {
		v.RecordOK(log, full.Entry, full.Header, nil)
		v.RecordFailed(log, full.Entry, full.Header, windows.ERROR_SHARING_VIOLATION)
		if got := v.Newest[full.Entry.String()]; got.Result != logging.ResultOK || !got.Time.After(failed.Time) {
			t.Errorf("remembered: %+v", got)
		}
	})
	if got := newest(full); got.Result != logging.ResultOK || got.Whole {
		t.Errorf("after a good verification: %+v", got)
	}
}

// Without an earlier result, the time is that of the clock.
func TestAResultHasTheTimeOfTheClock(t *testing.T) {
	t.Parallel()
	info := verifiedSet("AAA001", "aa")
	for _, v := range []*Verifications{nil, NewVerifications([]catalog.SetInfo{info})} {
		before := time.Now()
		if at := v.stamp(info.Entry); at.Before(before) || at.After(time.Now()) || at.Location() != time.UTC {
			t.Errorf("stamp %v", at)
		}
	}
}

// A log that can't be read may hold the only result about another set, so
// its run can't be deleted; the other runs can (SF-115).
func TestKeepResultsNeedsTheLogOfTheRun(t *testing.T) {
	v := NewVerifications(nil)
	v.Unread = []string{"2026-09-01_AAA001.log"}
	if err := v.KeepResults(t.TempDir(), nil, "AAA001"); err == nil {
		t.Error("the results of a log that can't be read count as kept")
	}
	if err := v.KeepResults(t.TempDir(), nil, "BBB002"); err != nil {
		t.Errorf("another run: %v", err)
	}
}
