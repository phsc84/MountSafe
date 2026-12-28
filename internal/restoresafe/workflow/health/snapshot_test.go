package health

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/scenario"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

func snapshotOf(t *testing.T, s scenario.Scenario) Snapshot {
	t.Helper()
	return TakeSnapshot(Params{Config: s.Config, ConfigPath: s.ConfigPath, Now: s.Now})
}

func codes(problems []Problem) []interact.Code {
	out := make([]interact.Code, 0, len(problems))
	for _, p := range problems {
		out = append(out, p.Code)
	}
	return out
}

// TestSnapshotOfEveryScenario covers GUI spec 3.5, 11.1 and 11.9.
func TestSnapshotOfEveryScenario(t *testing.T) {
	t.Parallel()
	cases := []struct {
		condition scenario.Condition
		state     State
		problem   interact.Code // the first problem, "" for none
		folder    string        // its folder
		note      interact.Code // a note, "" for none
	}{
		{scenario.Protected, StateProtected, "", "", ""},
		{scenario.Empty, StateEmpty, "", "", ""},
		{scenario.Overdue, StateWarning, interact.CodeOverdue, "", ""},
		{scenario.SkippedFiles, StateWarning, interact.CodeSkippedFiles, "Docs", ""},
		{scenario.BaseMissing, StateError, interact.CodeBaseMissing, "Docs", ""},
		{scenario.SourceMissing, StateError, interact.CodeSourceMissing, "Pics", ""},
		{scenario.BackupDirUnreachable, StateError, interact.CodeBackupDirUnreachable, "", ""},
		{scenario.IncompleteNewest, StateWarning, interact.CodeIncompleteNewest, "Docs", ""},
		{scenario.VerifyFailed, StateError, interact.CodeVerifyFailed, "Docs", ""},
		{scenario.Argon2NotAdvised, StateWarning, interact.CodeArgon2NotAdvised, "", ""},
		{scenario.Argon2OutOfRange, StateWarning, interact.CodeArgon2OutOfRange, "", ""},
		{scenario.ConfigAdjusted, StateWarning, interact.CodeConfigAdjusted, "", ""},
		{scenario.NewKeysNeeded, StateProtected, "", "", interact.CodeNewKeysNeeded},
		{scenario.Legacy1x, StateProtected, "", "", interact.CodeLegacyBackups},
		{scenario.LeftoverTmp, StateProtected, "", "", interact.CodeLeftoverTempFiles},
		{scenario.FolderNotBackedUp, StateWarning, interact.CodeFolderNotBackedUp, "Music", ""},
	}
	if len(cases) != len(scenario.All) {
		t.Fatalf("%d cases for %d scenarios: every scenario needs a case", len(cases), len(scenario.All))
	}
	for _, tc := range cases {
		t.Run(string(tc.condition), func(t *testing.T) {
			t.Parallel()
			s := snapshotOf(t, scenario.Build(t, tc.condition))
			if s.State != tc.state {
				t.Fatalf("state %d, want %d; problems %v", s.State, tc.state, codes(s.Problems))
			}
			if tc.problem == "" && len(s.Problems) > 0 {
				t.Fatalf("expected no problems, got %v", codes(s.Problems))
			}
			if tc.problem != "" && (len(s.Problems) != 1 || s.Problems[0].Code != tc.problem || s.Problems[0].Folder != tc.folder) {
				t.Fatalf("expected only %s for %q, got %+v", tc.problem, tc.folder, s.Problems)
			}
			if tc.note != "" && (len(s.Notes) != 1 || s.Notes[0].Code != tc.note) {
				t.Fatalf("expected the note %s, got %v", tc.note, codes(s.Notes))
			}
			if tc.note == "" && len(s.Notes) != 0 {
				t.Fatalf("expected no notes, got %v", codes(s.Notes))
			}
			for _, p := range append(s.Problems, s.Notes...) {
				if p.Status != interact.StatusError && p.Status != interact.StatusWarn && p.Status != interact.StatusInfo {
					t.Fatalf("problem without a status: %+v", p)
				}
			}
		})
	}
}

func TestSnapshotDescribesTheBackups(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	s := snapshotOf(t, sc)

	if len(s.Folders) != 2 || len(s.Runs) != 1 || len(s.Sets) != 2 {
		t.Fatalf("expected 2 folders, 1 run, 2 sets: %d, %d, %d", len(s.Folders), len(s.Runs), len(s.Sets))
	}
	for _, f := range s.Folders {
		if f.Newest == nil || f.Next == nil || !f.Next.IsDiff() || f.Next.Base.Entry != f.Newest.Entry {
			t.Fatalf("%s: expected its full backup and a differential next: %+v", f.BackupName, f)
		}
	}
	run := s.Facts[s.Runs[0].RunID]
	if run.Backup == nil || run.Backup.Seconds != 3 || len(s.SetFacts) != 2 {
		t.Fatalf("expected the run's facts: %+v, %+v", run, s.SetFacts)
	}
	st := s.Storage
	if !st.Known || st.BackupBytes != s.Sets[0].SizeBytes+s.Sets[1].SizeBytes || st.FullEstimate != st.BackupBytes || st.FreeBytes <= 0 || st.TotalBytes < st.FreeBytes {
		t.Fatalf("unexpected storage: %+v", st)
	}
	k := s.Keys
	if !k.Exists || k.Methods == "" || k.Created.IsZero() || k.RecoveryCode || k.YubiKeyConnected != nil || k.NewKeysReason != "" {
		t.Fatalf("unexpected keys: %+v", k)
	}
	if len(s.Retention) != 0 || s.BlocksBackup || !s.Checked.Equal(sc.Now) {
		t.Fatalf("unexpected snapshot: %+v", s)
	}

	// With retention, the next backups would remove nothing yet: each
	// folder has one chain, and a differential starts none.
	sc.Config.RetentionKeep = 1
	if s := snapshotOf(t, sc); len(s.Retention) != 0 {
		t.Fatalf("a differential next removes nothing: %+v", s.Retention)
	}
}

func TestKeysSummaryFindsYubiKeysAlsoInOlderBackups(t *testing.T) {
	t.Parallel()
	set := func(mode config.AuthMode, complete bool) catalog.SetInfo {
		info := catalog.SetInfo{Header: &container.Header{KeySet: container.KeySet{AuthMode: mode, CreatedUTC: "2026-09-01T10:00:00Z"}}}
		if !complete {
			info.Err = errors.New("incomplete")
		}
		return info
	}
	damaged := catalog.SetInfo{Err: errors.New("damaged")}
	for _, tc := range []struct {
		name                      string
		infos                     []catalog.SetInfo // newest first
		exists, yubiKey, inBackup bool
	}{
		{"YubiKey keys", []catalog.SetInfo{set(config.AuthModePasswordYubiKey, true)}, true, true, true},
		{"password now, YubiKey before", []catalog.SetInfo{set(config.AuthModePassword, true), set(config.AuthModeYubiKey, true)}, true, false, true},
		{"password only", []catalog.SetInfo{set(config.AuthModePassword, true), damaged}, true, false, false},
		{"only an incomplete YubiKey set", []catalog.SetInfo{set(config.AuthModeYubiKey, false)}, false, false, true},
		{"no backups", nil, false, false, false},
	} {
		k := keysSummary(&config.Config{}, tc.infos, plan.Keys{}, nil, time.Now())
		if k.Exists != tc.exists || k.YubiKey != tc.yubiKey || k.YubiKeyInBackups != tc.inBackup {
			t.Errorf("%s: %+v", tc.name, k)
		}
	}
}

func TestSnapshotKeysAfterAConfigurationChange(t *testing.T) {
	t.Parallel()
	s := snapshotOf(t, scenario.Build(t, scenario.NewKeysNeeded))
	if s.Keys.NewKeysReason == "" || s.Notes[0].Detail == "" {
		t.Fatalf("expected the reason for new keys: %+v", s.Keys)
	}
	for _, f := range s.Folders {
		if f.Next == nil || f.Next.IsDiff() {
			t.Fatalf("new keys mean full backups: %+v", f.Next)
		}
	}
}

// The tests below replace package variables, so they do not run in
// parallel; parallel tests start only after them.

func TestSnapshotWarnsWhenAFullBackupDoesNotFit(t *testing.T) {
	sc := scenario.Build(t, scenario.Protected)
	defer func(f func(string) (uint64, uint64, error)) { queryDiskSpace = f }(queryDiskSpace)
	queryDiskSpace = func(string) (uint64, uint64, error) { return 1000, 1 << 40, nil }

	s := snapshotOf(t, sc)
	if s.State != StateWarning || len(s.Problems) != 1 || s.Problems[0].Code != interact.CodeSpaceLow || s.Problems[0].Bytes != s.Storage.FullEstimate {
		t.Fatalf("expected SPACE_LOW, got %+v", s.Problems)
	}
}

func TestSnapshotNotesADisconnectedYubiKey(t *testing.T) {
	sc := scenario.Build(t, scenario.Protected)
	defer func(f func() error) { checkYubiKeyConnected = f }(checkYubiKeyConnected)
	checkYubiKeyConnected = func() error { return errors.New("no YubiKey") }

	sc.Config.AuthenticationMode = 2
	s := snapshotOf(t, sc)
	// A YubiKey on the key ring is no warning; the keys also need new keys
	// now, which is a note too.
	if hasStatus(s.Problems, interact.StatusWarn) || s.Keys.YubiKeyConnected == nil || *s.Keys.YubiKeyConnected {
		t.Fatalf("a disconnected YubiKey is a note, not a warning: %+v", s.Problems)
	}
	found := false
	for _, n := range s.Notes {
		found = found || n.Code == interact.CodeYubiKeyNotConnected
	}
	if !found {
		t.Fatalf("expected the YubiKey note, got %v", codes(s.Notes))
	}
}

// Two YubiKeys block a backup, whose new keys would register the one the
// user touches, but not a restore or verification.
func TestSnapshotBlocksBackupsWithTwoYubiKeys(t *testing.T) {
	sc := scenario.Build(t, scenario.Protected)
	defer func(f func() error, g func() (int, error)) { checkYubiKeyConnected, countYubiKeys = f, g }(checkYubiKeyConnected, countYubiKeys)
	checkYubiKeyConnected = func() error { return nil }
	countYubiKeys = func() (int, error) { return 2, nil }

	sc.Config.AuthenticationMode = 2
	s := snapshotOf(t, sc)
	if len(s.Problems) == 0 || s.Problems[0].Code != interact.CodeYubiKeysConnected || s.Problems[0].Status != interact.StatusError || !strings.Contains(s.Problems[0].Detail, "2 YubiKeys are connected") {
		t.Fatalf("expected YUBIKEYS_CONNECTED first, got %+v", s.Problems)
	}
	if !s.BlocksBackup {
		t.Fatal("two YubiKeys must block a backup")
	}

	// One YubiKey, or none in a password mode: no problem.
	countYubiKeys = func() (int, error) { return 1, nil }
	if s := snapshotOf(t, sc); s.BlocksBackup {
		t.Fatalf("one YubiKey: %+v", s.Problems)
	}
	sc.Config.AuthenticationMode = 1
	countYubiKeys = func() (int, error) { return 2, nil }
	if s := snapshotOf(t, sc); s.BlocksBackup {
		t.Fatalf("two YubiKeys without a YubiKey mode: %+v", s.Problems)
	}
}

func TestEveryFindingHasACode(t *testing.T) {
	for _, c := range scenario.All {
		t.Run(string(c), func(t *testing.T) {
			t.Parallel()
			sc := scenario.Build(t, c)
			for _, item := range inspect(sc.Config, "", sc.ConfigPath, time.Now()).items {
				if item.Code == "" || item.Detail == "" {
					t.Fatalf("a finding without a code or its detail: %+v", item)
				}
			}
		})
	}
}

func TestCheckerWaitsOnlyUntilTheDeadline(t *testing.T) {
	sc := scenario.Build(t, scenario.Protected)
	params := Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now}
	release := make(chan struct{})
	var started atomic.Int32
	c := &Checker{take: func(p Params) Snapshot {
		started.Add(1)
		<-release
		return TakeSnapshot(p)
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	s := c.Snapshot(ctx, params)
	if s.State != StateError || len(s.Problems) != 1 || s.Problems[0].Code != interact.CodeBackupDirUnreachable || !s.BlocksBackup {
		t.Fatalf("a check past its deadline reports the backup directory unreachable: %+v", s)
	}

	// While the first check hangs, another caller waits for it instead of
	// starting a second one.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()
	c.Snapshot(ctx2, params)
	if n := started.Load(); n != 1 {
		t.Fatalf("expected one running check, got %d", n)
	}

	close(release)
	if s := c.Snapshot(context.Background(), params); s.State != StateProtected {
		t.Fatalf("after the check finished: state %d, problems %v", s.State, codes(s.Problems))
	}
}

func TestSnapshotListsTheLogOfAFailedRun(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	path := filepath.Join(sc.BackupDir, "2026-09-30_FAIL01.log")
	log, err := logging.NewLogger(path, "info")
	if err != nil {
		t.Fatal(err)
	}
	log.Fact(logging.Fact{Kind: logging.FactBackup, Result: logging.ResultFailed, Error: "disk full"})
	log.Close()

	s := snapshotOf(t, sc)
	l := s.LogOf("FAIL01")
	if l == nil || l.Path != path {
		t.Fatalf("log of the failed run: %+v (logs %+v)", l, s.Logs)
	}
	if b := s.Facts["FAIL01"].Backup; b == nil || b.Result != logging.ResultFailed {
		t.Fatalf("facts of the failed run: %+v", s.Facts["FAIL01"])
	}
	if len(s.Logs) < 2 || s.Logs[0].RunID != "FAIL01" {
		t.Fatalf("the newest log comes first: %+v", s.Logs)
	}
}

// TestBaseMissingSaysWhyTheFullCantBeUsed: a full backup that is there but
// can't be used is reported once, by the BASE_MISSING problem of its
// differentials, with the reason; a broken set without differentials gets
// its own SET_INCOMPLETE problem.
func TestBaseMissingSaysWhyTheFullCantBeUsed(t *testing.T) {
	t.Parallel()
	full := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-10-05"}
	diff := full
	diff.DiffNumber = 1
	other := naming.BackupEntry{DirectoryName: "Pics", ChainID: "XYZ789", Date: "2026-10-05"}
	infos := []catalog.SetInfo{
		{Entry: diff, Header: &container.Header{}},
		{Entry: full, Err: &catalog.ErrMissingParts{Parts: []int{1, 2, 3}}},
		{Entry: other, Err: &catalog.ErrMissingParts{Parts: []int{2}}},
	}
	bases := baseMissing(infos)
	if len(bases) != 1 || bases[0].Set != full || bases[0].Fault != catalog.FaultMissingParts || len(bases[0].Parts) != 3 {
		t.Fatalf("base problems %+v", bases)
	}
	invalid := invalidSets(infos, bases)
	if len(invalid) != 1 || invalid[0].Set != other || invalid[0].Fault != catalog.FaultMissingParts {
		t.Fatalf("invalid sets %+v, want only Pics", invalid)
	}

	// Without the full backup, the problem names no set.
	if bases := baseMissing(infos[:1]); len(bases) != 1 || bases[0].Set != (naming.BackupEntry{}) {
		t.Fatalf("base problems %+v", bases)
	}
}

// TestBaseMissingNextBackupIsFull: when the full backup of a chain is gone,
// the next backup of the folder writes a new full backup instead of a
// differential that no restore could use.
func TestBaseMissingNextBackupIsFull(t *testing.T) {
	t.Parallel()
	s := snapshotOf(t, scenario.Build(t, scenario.BaseMissing))
	for _, f := range s.Folders {
		if f.BackupName == "Docs" {
			if f.Next == nil || f.Next.IsDiff() {
				t.Fatalf("the next backup of Docs must be a full backup: %+v", f.Next)
			}
			return
		}
	}
	t.Fatalf("no folder Docs in %+v", s.Folders)
}

// Core spec 6.1.1 (SF-2): backups dated more than a day after the clock are
// reported, give no keys and no base; 23 hours count as usual.
func TestSnapshotReportsBackupsDatedInTheFuture(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)

	sc.Now = time.Now().Add(-48 * time.Hour)
	s := snapshotOf(t, sc)
	var future []Problem
	for _, p := range s.Problems {
		if p.Code == interact.CodeSetFutureDate {
			future = append(future, p)
		}
	}
	if len(future) != 2 || future[0].Status != interact.StatusWarn || future[0].Set == (naming.BackupEntry{}) || !strings.Contains(future[0].Detail, "in the future") {
		t.Fatalf("expected SET_FUTURE_DATE for both sets, got %+v", s.Problems)
	}
	if s.Keys.Exists {
		t.Fatalf("a set in the future gives no keys: %+v", s.Keys)
	}
	for _, f := range s.Folders {
		if f.Next == nil || f.Next.IsDiff() {
			t.Fatalf("%s: a full in the future is no base: %+v", f.BackupName, f.Next)
		}
	}

	sc.Now = time.Now().Add(-23 * time.Hour)
	s = snapshotOf(t, sc)
	if slices.Contains(codes(s.Problems), interact.CodeSetFutureDate) || !s.Keys.Exists {
		t.Fatalf("23 hours ahead counts as usual: %v, %+v", codes(s.Problems), s.Keys)
	}
}

// GUI spec 11.4 (SF-6): a verify fact with a nonce belongs to the set with
// that nonce only; one without (logs of 2.0 to 2.2) by the set's name.
func TestVerifiedFactsBelongToTheSetOfTheirNonce(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	s := snapshotOf(t, sc)
	set := s.Sets[0]
	name := set.Entry.String()

	writeFact := func(runID string, fact logging.Fact) {
		t.Helper()
		log, err := logging.NewLogger(naming.LogFileName(sc.BackupDir, set.Entry.Date, naming.BackupID(runID)), "info")
		if err != nil {
			t.Fatal(err)
		}
		log.Fact(fact)
		log.Close()
	}
	// A set that was deleted by hand verified fine under this name.
	writeFact("OLD001", logging.Fact{Kind: logging.FactVerify, Result: logging.ResultOK, Set: name, Nonce: "0123456789abcdef"})
	if _, ok := snapshotOf(t, sc).Verified[name]; ok {
		t.Fatal("a fact of another set with the same name must not count")
	}
	writeFact("OWN002", logging.Fact{Kind: logging.FactVerify, Result: logging.ResultOK, Set: name, Nonce: set.Header.FactNonce()})
	if f, ok := snapshotOf(t, sc).Verified[name]; !ok || f.Nonce != set.Header.FactNonce() {
		t.Fatalf("the set's own fact must count, got %+v", f)
	}

	other := s.Sets[1]
	writeFact("LEG003", logging.Fact{Kind: logging.FactVerify, Result: logging.ResultOK, Set: other.Entry.String()})
	if _, ok := snapshotOf(t, sc).Verified[other.Entry.String()]; !ok {
		t.Fatal("a fact without a nonce counts by name, as in 2.2")
	}
}
