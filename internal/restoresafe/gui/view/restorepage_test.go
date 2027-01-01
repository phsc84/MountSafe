package view

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/scenario"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

func restorePageOf(t *testing.T, c scenario.Condition) (RestorePage, *health.Snapshot, scenario.Scenario) {
	t.Helper()
	sc := scenario.Build(t, c)
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	return RestorePageOf(&s, sc.Config, nil, AllFolders, sc.Now), &s, sc
}

// rowsByFolder returns the rows of all groups by folder.
func rowsByFolder(p RestorePage) map[string]BackupRow {
	rows := map[string]BackupRow{}
	for _, g := range p.Groups {
		for _, r := range g.Rows {
			rows[r.Folder] = r
		}
	}
	return rows
}

func TestRestorePageOfAProtectedDirectory(t *testing.T) {
	t.Parallel()
	p, _, _ := restorePageOf(t, scenario.Protected)
	if len(p.Groups) != 1 || !p.Groups[0].Expanded {
		t.Fatalf("one expanded run: %+v", p.Groups)
	}
	g := p.Groups[0]
	if !strings.Contains(g.Header, "2 folders") || !strings.Contains(g.Header, "new keys") || g.LogPath == "" {
		t.Fatalf("run header %q, log %q", g.Header, g.LogPath)
	}
	rows := rowsByFolder(p)
	docs := rows["Docs"]
	if docs.Badge.Text != "FULL" || docs.BasedOn != "-" || docs.Chain == "" || docs.Status.Text != "Complete" || !docs.Usable {
		t.Fatalf("Docs row %+v", docs)
	}
	if p.Retention != nil {
		t.Fatalf("the rule alone is not shown (it is on Settings): %+v", p.Retention)
	}
	// What the next backup removes is shown.
	removed := []catalog.SetInfo{{Entry: naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-07-06"}, SizeBytes: 41 << 30}}
	if l := retentionLine(&health.Snapshot{Retention: removed}, time.Date(2026, 9, 30, 9, 0, 0, 0, time.Local)); l == nil || !strings.HasPrefix(l.Text, "If your next backup succeeds, it removes ") || l.Button != nil {
		t.Fatalf("retention %+v", l)
	}
	if len(p.Filters) != 3 || p.Filters[0].Text != "All folders" || p.Filter != 0 {
		t.Fatalf("filters %+v", p.Filters)
	}
	checkWriting(t, p)
}

func TestRestorePageShowTheProblems(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		condition scenario.Condition
		folder    string
		status    string
		tone      Tone
		usable    bool
		line      string // a part of a problem or information line, "" for none
	}{
		{scenario.BaseMissing, "Docs", "Full backup missing", ToneError, false, "can't be restored"},
		{scenario.SkippedFiles, "Docs", "2 skipped files", ToneWarning, true, ""},
		{scenario.VerifyFailed, "Docs", "Damaged", ToneError, true, "is damaged"},
		{scenario.IncompleteNewest, "Docs", "Incomplete", ToneError, false, "unfinished backup of Docs"},
		{scenario.Legacy1x, "Docs", "Complete", ToneSuccess, true, "RestoreSafe 1.x"},
		{scenario.LeftoverTmp, "Docs", "Complete", ToneSuccess, true, "Leftovers of an interrupted backup"},
	} {
		t.Run(string(tc.condition), func(t *testing.T) {
			t.Parallel()
			p, _, _ := restorePageOf(t, tc.condition)
			row := rowsByFolder(p)[tc.folder]
			if row.Status.Text != tc.status || row.Status.Tone != tc.tone || row.Usable != tc.usable {
				t.Fatalf("row %+v, want %q", row, tc.status)
			}
			found := tc.line == ""
			for _, l := range p.Lines {
				found = found || strings.Contains(l.Text, tc.line)
			}
			if !found {
				t.Fatalf("no line with %q in %+v", tc.line, p.Lines)
			}
			checkWriting(t, p)
		})
	}
}

func TestRestorePageEmptyAndFilter(t *testing.T) {
	t.Parallel()
	p, _, _ := restorePageOf(t, scenario.Empty)
	// Without backups the page shows the empty list, not a separate page.
	if len(p.Groups) != 0 || len(p.Columns) == 0 {
		t.Fatalf("empty page %+v", p)
	}
	sc := scenario.Build(t, scenario.Protected)
	sc.Config.SourceDirectories = sc.Config.SourceDirectories[:1] // Pics is no longer configured
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	all := RestorePageOf(&s, sc.Config, nil, AllFolders, sc.Now)
	last := all.Filters[len(all.Filters)-1]
	if last.Text != "Old: Pics" || last.Folder != "Pics" {
		t.Fatalf("filters %+v", all.Filters)
	}
	only := RestorePageOf(&s, sc.Config, nil, "Pics", sc.Now)
	rows := rowsByFolder(only)
	if len(rows) != 1 || rows["Pics"].Folder != "Pics" || only.Filters[only.Filter].Folder != "Pics" {
		t.Fatalf("filtered rows %+v", rows)
	}
}

func TestRestorePageListAFailedRunByItsLog(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	// The failed run comes a minute after the scenario's runs.
	fact, err := json.Marshal(logging.Fact{Kind: logging.FactBackup, Result: logging.ResultFailed, Error: "disk full"})
	if err != nil {
		t.Fatal(err)
	}
	line := logging.FormatLine(time.Now().Add(time.Minute), logging.SeverityFact, string(fact))
	if err := os.WriteFile(filepath.Join(sc.BackupDir, "2026-09-30_FAIL01.log"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	p := RestorePageOf(&s, sc.Config, nil, AllFolders, sc.Now)
	if len(p.Groups) != 2 || p.Groups[0].RunID != "FAIL01" || !strings.HasSuffix(p.Groups[0].Header, "Backup failed") {
		t.Fatalf("the failed run comes first: %+v", p.Groups)
	}
	bar := SelectionOf(p, "FAIL01", "")
	if bar.Restore.Enabled || !strings.Contains(bar.Text, "The log says why") {
		t.Fatalf("selection of a failed run %+v", bar)
	}
	// Its log is all there is to delete (BK-10, SF-101).
	c := DeleteLogConfirm(bar)
	if !bar.Delete.Enabled || bar.DeleteLog != "FAIL01" || bar.DeleteRun != "" || bar.DeleteSet != "" || !strings.HasPrefix(c.Instruction, "Delete the failed backup of ") || !strings.Contains(c.Content, "only its log is deleted") {
		t.Fatalf("deleting a failed run: %+v, %+v", bar, c)
	}
	checkWriting(t, c)
	o := CreatePageOf(&s, sc.Config, sc.Now)
	if !strings.Contains(o.Folders.Note, "failed") || o.Folders.NoteTone != ToneError {
		t.Fatalf("the Folders card tells of the failed run: %+v", o.Folders)
	}
}

func TestSetWordsNamesTheDayWithoutATime(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		row  BackupRow
		want string
	}{
		{BackupRow{Folder: "Documents", DiffNumber: 3, Day: "today"}, "Documents, differential 3 of today"},
		{BackupRow{Folder: "Documents", DiffNumber: 3, Day: "Sun 27 Sep"}, "Documents, differential 3 of Sun 27 Sep"},
		{BackupRow{Folder: "Pics, 2026", Day: "yesterday"}, "Pics, 2026, full backup of yesterday"},
	} {
		if got := setWords(tc.row, tc.row.Day); got != tc.want {
			t.Errorf("setWords(%+v) = %q, want %q", tc.row, got, tc.want)
		}
	}
}

func TestRestorePageSelection(t *testing.T) {
	t.Parallel()
	p, _, _ := restorePageOf(t, scenario.Protected)
	if bar := SelectionOf(p, "", ""); bar.Text != "Select a backup to restore or verify it." || bar.Restore.Enabled {
		t.Fatalf("no selection %+v", bar)
	}
	g := p.Groups[0]
	bar := SelectionOf(p, g.RunID, "")
	if !bar.Restore.Enabled || !bar.Verify.Enabled || len(bar.Sets) != 2 || !bar.Whole || !strings.HasPrefix(bar.Text, "Backup of ") {
		t.Fatalf("run selection %+v", bar)
	}
	set := g.Rows[0].Set
	bar = SelectionOf(p, g.RunID, set)
	if len(bar.Sets) != 1 || bar.Sets[0] != set || !strings.Contains(bar.Text, ", full backup of ") {
		t.Fatalf("set selection %+v", bar)
	}
	// The folder filter narrows the run to its folder: Restore checks only
	// that folder, Verify does not claim the whole backup, and Delete
	// deletes only that folder's backup.
	sc := scenario.Build(t, scenario.Protected)
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	pics := RestorePageOf(&s, sc.Config, nil, "Pics", sc.Now)
	g = pics.Groups[0]
	bar = SelectionOf(pics, g.RunID, "")
	if g.Hidden != 1 || bar.Hidden != 1 || len(bar.Sets) != 1 || bar.Whole || !bar.Verify.Enabled || bar.DeleteFolder != "Pics" {
		t.Fatalf("filtered run selection %+v", bar)
	}
	choices := RestoreFoldersOf(&s, g.RunID)
	var sets []naming.BackupEntry
	for _, c := range choices {
		if c.Set.String() == bar.Sets[0] {
			sets = append(sets, c.Set)
		}
	}
	checked := Preselected(choices, sets)
	if got := Chosen(choices, checked); len(choices) != 2 || len(got) != 1 || got[0].DirectoryName != "Pics" {
		t.Fatalf("preselected %v of %+v", got, choices)
	}
	if p.Groups[0].Hidden != 0 {
		t.Fatal("All folders filters nothing")
	}

	bm, _, _ := restorePageOf(t, scenario.BaseMissing)
	var docs BackupRow
	var run naming.BackupID
	for _, gr := range bm.Groups {
		for _, r := range gr.Rows {
			if r.Folder == "Docs" {
				docs, run = r, gr.RunID
			}
		}
	}
	bar = SelectionOf(bm, run, docs.Set)
	if bar.Restore.Enabled || bar.Restore.Reason != "Its full backup is missing." {
		t.Fatalf("a set without its full backup %+v", bar)
	}
	// Its run is not whole: a verification of it would not read Docs.
	if bar = SelectionOf(bm, run, ""); bar.Whole {
		t.Fatalf("a run with a folder that can't be verified %+v", bar)
	}
}

// A differential verified right after its backup, without its full backup,
// isn't called verified unless the full backup is (SF-108).
func TestStatusOfADifferentialWhoseOwnDataWasVerified(t *testing.T) {
	t.Parallel()
	_, s, sc := restorePageOf(t, scenario.Protected)
	full := s.Sets[0].Entry
	diff := full
	diff.DiffNumber = 1
	own := logging.Fact{Result: logging.ResultOK, Time: sc.Now, OwnData: true}
	for result, want := range map[string]string{"": "Complete", logging.ResultOK: "Verified " + When(sc.Now, sc.Now), logging.ResultFailed: "Damaged"} {
		s.Verified = map[string]logging.Fact{diff.String(): own, full.String(): {Result: result, Time: sc.Now.Add(-time.Hour)}}
		if got := contentStatus(s, diff, nil, sc.Now).Text; got != want {
			t.Errorf("full backup %q: %q, want %q", result, got, want)
		}
	}
}

// BK-8: while a verification runs, the list tells the verified sets, the one
// being read and the open ones apart, and a verified set stays so afterwards.
func TestRestorePageShowsTheRunningVerification(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	sets := map[string]naming.BackupEntry{}
	for _, info := range s.Sets {
		sets[info.Entry.DirectoryName] = info.Entry
	}
	docs, pics := sets["Docs"], sets["Pics"]
	m := &flow.Machine{}
	check := func(when, wantDocs, wantPics string) {
		t.Helper()
		rows := rowsByFolder(RestorePageOf(&s, sc.Config, m.Current(), AllFolders, sc.Now))
		if d, p := rows["Docs"].Status.Text, rows["Pics"].Status.Text; d != wantDocs || p != wantPics {
			t.Fatalf("%s: Docs %q, Pics %q, want %q, %q", when, d, p, wantDocs, wantPics)
		}
	}
	start := func() {
		m = &flow.Machine{}
		m.Start(flow.OpVerify)
		m.VerifyPlanShown(interact.VerifyPlan{Sets: []interact.SetPlan{{Set: docs}, {Set: pics}}})
	}
	read := func(n int) {
		m.Progressed(interact.Progress{Phase: interact.PhaseVerifying, Index: n, Count: 2, Done: 1, Total: 4}, sc.Now)
	}

	start()
	check("planning", "Complete", "Complete")
	m.Confirmed(sc.Now)
	m.Progressed(interact.Progress{Phase: interact.PhaseUnlocking}, sc.Now)
	check("unlocking", "Waiting", "Waiting")
	read(1)
	check("first set", "Verifying, 25%", "Waiting")
	read(2)
	check("second set", "Verified", "Verifying, 25%")

	// An older result, even a bad one, no longer counts for a verified set.
	s.Verified = map[string]logging.Fact{docs.String(): {Result: logging.ResultFailed, Time: sc.Now.Add(-time.Hour)}}
	check("damaged before", "Verified", "Verifying, 25%")
	// What the backup itself left out stays named.
	s.SetFacts = map[string]logging.Fact{docs.String(): {Skipped: 2}}
	check("skipped files", "2 skipped files", "Verifying, 25%")
	s.Verified, s.SetFacts = nil, nil

	m.Cancelling()
	check("cancelling", "Verified", "Complete")
	m.Done(flow.End{Err: context.Canceled}, sc.Now)
	check("cancelled", "Verified", "Complete")

	start()
	m.Confirmed(sc.Now)
	read(2)
	m.Done(flow.End{Err: errors.New("damaged")}, sc.Now)
	check("failed at the second set", "Verified", "Complete")

	start()
	m.Confirmed(sc.Now)
	m.Done(flow.End{}, sc.Now)
	check("password dialog closed", "Complete", "Complete")

	start()
	m.Confirmed(sc.Now)
	read(2)
	m.Done(flow.End{Result: &interact.Result{}}, sc.Now)
	check("finished", "Verified", "Verified")
	// Once the page has read the log, its time shows.
	s.Verified = map[string]logging.Fact{docs.String(): {Result: logging.ResultOK, Time: sc.Now}}
	check("read from the log", "Verified "+When(sc.Now, sc.Now), "Verified")
}

func TestVerifyPlan(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 30, 9, 0, 0, 0, time.Local)
	full := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-09-01"}
	p := interact.VerifyPlan{
		Sets: []interact.SetPlan{
			{Set: naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-09-30", DiffNumber: 3}, Base: full, Bytes: 38 << 30},
			{Set: naming.BackupEntry{DirectoryName: "Pics", ChainID: "DEF456", Date: "2026-09-30"}, Bytes: 59 << 30},
		},
		Bytes:  97 << 30,
		Unlock: interact.UnlockPlan{Password: true, YubiKey: true},
	}
	v := VerifyPlanOf(p, "today, 09:12", 0, now)
	if v.Heading != "Verify 2 folders from the backup of today, 09:12" || v.Start == nil || v.Start.Text != "&Start" || v.Cancel.Text != "Cancel" {
		t.Fatalf("plan %+v", v)
	}
	checkTable(t, v.Folders, "Folder", "Type", "About")
	if r := v.Folders.Rows; len(r) != 2 || r[0].Cells[1].Badge == nil || r[0].Cells[1].Badge.Text != "DIFF 3" || r[1].Cells[2].Text != "59 GB" {
		t.Fatalf("folders %+v", r)
	}
	if v.Read.Label != "Read" || v.Read.Text != "About 97 GB to read · nothing is written" || v.Unlock.Text != "One YubiKey touch, then your password" {
		t.Fatalf("lines %+v %+v", v.Read, v.Unlock)
	}
	if v.Note != "Every file is decrypted and checked against its checksum. Differentials are read with their full backup of 1 Sep." {
		t.Fatalf("note %q", v.Note)
	}
	if v.Hidden != "" {
		t.Fatalf("no folder filtered out: %q", v.Hidden)
	}
	if got := VerifyPlanOf(p, "today, 09:12", 1, now).Hidden; got != "The folder filter on Restore backup hides 1 other folder of this backup. Choose All folders to verify it too." {
		t.Fatalf("one folder filtered out: %q", got)
	}
	if got := VerifyPlanOf(p, "today, 09:12", 2, now).Hidden; got != "The folder filter on Restore backup hides 2 other folders of this backup. Choose All folders to verify them too." {
		t.Fatalf("two folders filtered out: %q", got)
	}
	two := p
	two.Sets = append([]interact.SetPlan{{Set: naming.BackupEntry{DirectoryName: "Music", ChainID: "GHI789", Date: "2026-09-30", DiffNumber: 1}, Base: naming.BackupEntry{DirectoryName: "Music", ChainID: "GHI789", Date: "2026-09-01"}}}, p.Sets...)
	if got := VerifyPlanOf(two, "today", 0, now).Note; got != "Every file is decrypted and checked against its checksum. Differentials are read with their full backups of 1 Sep." {
		t.Fatalf("two full backups of one day: %q", got)
	}
	p.Sets[0].Problem, p.Sets[0].Remedy = "Full backup missing.", "Restore it from your copy."
	p.Issues = []interact.Issue{{Status: interact.StatusError, Text: "Full backup missing.", Remedy: "Restore it from your copy."}}
	v = VerifyPlanOf(p, "today, 09:12", 0, now)
	if v.Start != nil || len(v.Issues) != 1 || v.Issues[0].Tone != ToneError || v.Folders.Rows[0].Cells[0].Tone != ToneError {
		t.Fatalf("a blocked plan %+v", v)
	}
	checkWriting(t, v)
}

func TestLogLines(t *testing.T) {
	t.Parallel()
	text := "[2026-09-30 09:12:03] INFO  - Backup started\r\n" +
		"[2026-09-30 09:13:27] WARN  - Skipped Docs/a.pst\n" +
		"  because it is in use\n" +
		"[2026-09-30 09:13:28] FACT  - {\"kind\":\"set\"}\n" +
		"[2026-09-30 09:16:02] ERROR - Verification failed\n" +
		"[2026-09-30 09:16:03] INFO  - Done\n"
	all := LogLinesOf(text, LogAll)
	if len(all) != 5 || all[1].Tone != ToneWarning || all[2].Tone != ToneWarning || all[3].Tone != ToneError || all[4].Tone != ToneNeutral {
		t.Fatalf("all lines %+v", all)
	}
	warn := LogLinesOf(text, LogWarnings)
	if len(warn) != 3 || !strings.Contains(warn[1].Text, "because it is in use") {
		t.Fatalf("warnings %+v", warn)
	}
	none := LogLinesOf("[2026-09-30 09:12:03] INFO  - Backup started\n", LogWarnings)
	if len(none) != 1 || none[0].Text != "No warnings or errors in this log." || none[0].Tone != ToneSecondary {
		t.Fatalf("a log without warnings says so: %+v", none)
	}
	if len(LogLinesOf("", LogWarnings)) != 0 {
		t.Fatal("a log not loaded yet shows nothing")
	}
	if LogWindowTitle("today, 09:12", "2026-09-30_QRS321.log") != "Log of today, 09:12 (2026-09-30_QRS321.log)" {
		t.Fatal("log title")
	}
}

// The run card sits on Restore backup above the list, the log window has
// its own buttons, and the list has its menu: every button that can show
// at once needs an access key of its own (GUI spec 15).
func TestRestoreBackupAccessKeysAreUnique(t *testing.T) {
	lp := LogViewerOf()
	m := RestoreMenu()
	for _, set := range [][]string{
		{buttonRestore, buttonVerify, buttonDelete, buttonCancelRun},                                 // progress
		{buttonRestore, buttonVerify, buttonDelete, buttonDone, buttonShowRunLog, buttonOpenFolder2}, // result
		{lp.OnlyWarnings, lp.Open}, // log window
		{m.Restore, m.Verify, m.Delete, m.ShowLog, m.CopyName, m.OpenFolder}, // menu
	} {
		keys := map[rune]string{}
		for _, text := range set {
			i := strings.IndexRune(text, '&')
			if i < 0 {
				t.Fatalf("%q has no access key", text)
			}
			k := []rune(strings.ToUpper(text[i+1:]))[0]
			if other, ok := keys[k]; ok {
				t.Errorf("%q and %q share Alt+%c", text, other, k)
			}
			keys[k] = text
		}
	}
}
