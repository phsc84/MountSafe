package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/scenario"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/restore"
)

func TestRestorePointAndFolders(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.BaseMissing)
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	if len(s.Runs) == 0 {
		t.Fatal("no runs")
	}
	if got := RestorePointOf(&s, s.Runs[0].RunID, sc.Now); got != When(s.Runs[0].Created, sc.Now) {
		t.Fatalf("restore point %q", got)
	}
	if got := RestorePointOf(&s, "unknown", sc.Now); got != "" {
		t.Fatalf("unknown run named %q", got)
	}
	var docsDiff, pics *FolderChoice
	for _, run := range s.Runs {
		for _, c := range RestoreFoldersOf(&s, run.RunID) {
			c := c
			switch {
			case c.Folder == "Docs" && c.Set.IsDiff():
				docsDiff = &c
			case c.Folder == "Pics":
				pics = &c
			}
		}
	}
	if docsDiff == nil || docsDiff.Enabled {
		t.Fatalf("a differential without its full backup: %+v", docsDiff)
	}
	if pics == nil || !pics.Enabled || pics.About != Size(pics.Bytes) {
		t.Fatalf("a full backup: %+v", pics)
	}
	if got := UnrestorableNote([]FolderChoice{*pics, *docsDiff}); got != "Docs can't be restored: its full backup is missing." {
		t.Fatalf("note %q", got)
	}
	if got := UnrestorableNote([]FolderChoice{*docsDiff, *docsDiff}); got != "Docs and Docs can't be restored: their full backups are missing." {
		t.Fatalf("note for two %q", got)
	}
	if got := UnrestorableNote([]FolderChoice{*pics}); got != "" {
		t.Fatalf("note without unrestorable folders %q", got)
	}
	if got := Chosen([]FolderChoice{*pics, *docsDiff}, map[naming.BackupEntry]bool{pics.Set: true, docsDiff.Set: true}); len(got) != 1 || got[0] != pics.Set {
		t.Fatalf("chosen %v: a disabled folder does not count", got)
	}
	// The folder that can't be restored is named above the other issues.
	v := RestoreViewOf(RestoreChoices{Folders: []FolderChoice{*pics, *docsDiff}, Checked: map[naming.BackupEntry]bool{pics.Set: true}, When: "today, 09:12"})
	if len(v.Issues) != 1 || v.Issues[0].Tone != ToneWarning || !strings.Contains(v.Issues[0].Text, "Docs can't be restored") {
		t.Fatalf("issues %+v", v.Issues)
	}
	checkWriting(t, []FolderChoice{*pics, *docsDiff})

	// RW-5: its row is grey, its type too, and can't be checked, even when
	// it is among the checked ones.
	v = RestoreViewOf(RestoreChoices{Folders: []FolderChoice{*pics, *docsDiff}, Checked: map[naming.BackupEntry]bool{docsDiff.Set: true}})
	checkTable(t, v.Folders, "Folder", "Type", "About", "Check")
	can, cannot := v.Folders.Rows[0], v.Folders.Rows[1]
	if can.Disabled || can.Checked || can.Cells[0].Tone != ToneNeutral || can.Cells[1].Badge == nil || can.Cells[1].Badge.Text != "FULL" {
		t.Fatalf("a folder that can be restored: %+v", can)
	}
	if !cannot.Disabled || cannot.Checked || cannot.Cells[1].Badge != nil || cannot.Cells[1].Text != docsDiff.Badge.Text || cannot.Cells[3].Text != "-" {
		t.Fatalf("a folder that can't be restored: %+v", cannot)
	}
	for i, c := range cannot.Cells {
		if c.Tone != ToneSecondary {
			t.Fatalf("cell %d of a folder that can't be restored: %+v", i, c)
		}
	}
}

// restoreRowOf returns the row of folder in the Restore backup window's
// table.
func restoreRowOf(t *testing.T, v RestoreView, folder string) TableRow {
	t.Helper()
	for _, r := range v.Folders.Rows {
		if r.Cells[0].Text == folder {
			return r
		}
	}
	t.Fatalf("no row %q in %+v", folder, v.Folders.Rows)
	return TableRow{}
}

func TestRestoreView(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	choices := RestoreFoldersOf(&s, s.Runs[0].RunID)
	checked := map[naming.BackupEntry]bool{}
	for _, c := range choices {
		checked[c.Set] = true
	}
	sets := Chosen(choices, checked)
	dest := t.TempDir()
	plan, err := restore.PlanDestination(sc.Config, s.BackupDir, s.Sets, sets, dest)
	if err != nil {
		t.Fatal(err)
	}
	v := RestoreViewOf(RestoreChoices{Folders: choices, Checked: checked, When: "today, 09:12", Dest: dest, Plan: &plan})
	if v.Heading != "Restore 2 folders from the backup of today, 09:12" || !v.Start.Enabled || v.Start.Text != "&Start" || v.Cancel.Text != "Cancel" || v.Hint != "" || len(v.Issues) != 0 {
		t.Fatalf("free destination %+v", v)
	}
	checkTable(t, v.Folders, "Folder", "Type", "About", "Check")
	if len(v.Folders.Rows) != len(choices) || !v.Folders.Columns[2].Right {
		t.Fatalf("table %+v", v.Folders)
	}
	for _, c := range choices {
		row := restoreRowOf(t, v, c.Folder)
		if cell := row.Cells[3]; !row.Checked || cell.Text != "New folder" || cell.Tone != ToneSuccess || !strings.Contains(row.Tip, filepath.Join(dest, c.Folder)) {
			t.Fatalf("row of %s: %+v", c.Folder, row)
		}
	}
	if v.Space.Label != "Space" || !strings.HasPrefix(v.Space.Text, "About ") || !strings.Contains(v.Space.Text, " · ") || v.Space.Tone != ToneSuccess {
		t.Fatalf("space %+v", v.Space)
	}
	if v.Unlock.Label != "Unlock" || v.Unlock.Text != "Password" {
		t.Fatalf("unlock %+v", v.Unlock)
	}

	// An existing folder blocks Start and is named once, with the remedy.
	if err := os.Mkdir(filepath.Join(dest, "Docs"), 0o750); err != nil {
		t.Fatal(err)
	}
	plan, _ = restore.PlanDestination(sc.Config, s.BackupDir, s.Sets, sets, dest)
	v = RestoreViewOf(RestoreChoices{Folders: choices, Checked: checked, When: "today, 09:12", Dest: dest, Plan: &plan})
	if docs := restoreRowOf(t, v, "Docs"); docs.Cells[3].Text != "Already exists" || docs.Cells[3].Tone != ToneError {
		t.Fatalf("an existing folder: %+v", docs)
	}
	if v.Start.Enabled || len(v.Issues) != 1 || v.Issues[0].Text != "Choose another place, or rename or move the folder that already exists." {
		t.Fatalf("an existing folder blocks Start: %+v", v)
	}

	// So does the "(incomplete)" folder an earlier restore left, which the
	// tooltip names (core spec 7.2.1, RF-128).
	if err := os.Remove(filepath.Join(dest, "Docs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dest, "Docs (incomplete)"), 0o750); err != nil {
		t.Fatal(err)
	}
	plan, _ = restore.PlanDestination(sc.Config, s.BackupDir, s.Sets, sets, dest)
	v = RestoreViewOf(RestoreChoices{Folders: choices, Checked: checked, When: "today, 09:12", Dest: dest, Plan: &plan})
	if docs := restoreRowOf(t, v, "Docs"); v.Start.Enabled || docs.Cells[3].Text != "Already exists" || !strings.Contains(docs.Tip, `Docs (incomplete)`) {
		t.Fatalf("a leftover (incomplete) folder blocks Start and is named: %+v", v)
	}

	// An unchecked folder has no check, the others keep theirs.
	docsOnly := map[naming.BackupEntry]bool{}
	for _, c := range choices {
		docsOnly[c.Set] = c.Folder == "Docs"
	}
	plan, _ = restore.PlanDestination(sc.Config, s.BackupDir, s.Sets, Chosen(choices, docsOnly), dest)
	v = RestoreViewOf(RestoreChoices{Folders: choices, Checked: docsOnly, When: "today, 09:12", Dest: dest, Plan: &plan})
	if docs, pics := restoreRowOf(t, v, "Docs"), restoreRowOf(t, v, "Pics"); docs.Cells[3].Tone != ToneError || pics.Checked || pics.Disabled || pics.Tip != "" || pics.Cells[3] != (TableCell{Text: "-", Tone: ToneSecondary}) {
		t.Fatalf("Docs checked, Pics not: %+v, %+v", docs, pics)
	}

	// Hints while there is nothing to check.
	none := map[naming.BackupEntry]bool{}
	if v := RestoreViewOf(RestoreChoices{Folders: choices, Checked: none, When: "today, 09:12", Dest: dest}); v.Heading != "Restore from the backup of today, 09:12" || v.Hint != "Choose at least one folder." || v.Start.Enabled {
		t.Fatalf("nothing checked %+v", v)
	}
	for _, tc := range []struct{ dest, hint string }{{"", "Enter or browse"}, {`Restore`, "full path"}} {
		if v := RestoreViewOf(RestoreChoices{Folders: choices, Checked: checked, When: "today", Dest: tc.dest}); v.Start.Enabled || !strings.Contains(v.Hint, tc.hint) {
			t.Fatalf("%q: %+v", tc.dest, v)
		}
	}
	if v := RestoreViewOf(RestoreChoices{Folders: choices, Checked: checked, When: "today", Dest: dest, Checking: true}); !v.Checking || v.Start.Enabled || v.Hint != "Checking…" || v.HintTone != ToneSecondary || restoreRowOf(t, v, "Docs").Cells[3] != (TableCell{Text: "-", Tone: ToneSecondary}) {
		t.Fatalf("while checking %+v", v)
	}
	if v := RestoreViewOf(RestoreChoices{Folders: choices, Checked: checked, When: "today", Dest: dest, Err: problem.New("No access.").WithRemedy("Check the path.")}); v.HintTone != ToneError || v.Hint != "No access. Check the path." || v.Start.Enabled {
		t.Fatalf("check failed %+v", v)
	}
	checkWriting(t, v)
}

func TestRestoreSpaceAndUnlock(t *testing.T) {
	t.Parallel()
	p := interact.RestorePlan{NeededBytes: 92 << 30, FreeBytes: 212 << 30}
	if l := restoreSpaceLine(p); l.Text != "About 92 GB needed · 212 GB free" || l.Tone != ToneSuccess {
		t.Fatalf("enough %+v", l)
	}
	p.FreeBytes = 95 << 30
	if l := restoreSpaceLine(p); l.Tone != ToneWarning {
		t.Fatalf("tight %+v", l)
	}
	p.Issues = []interact.Issue{{Status: interact.StatusError, Code: interact.CodeSpaceInsufficient}}
	if l := restoreSpaceLine(p); l.Tone != ToneError {
		t.Fatalf("too little %+v", l)
	}
	p.FreeBytes = -1
	if l := restoreSpaceLine(p); l.Text != "About 92 GB needed · free space unknown" || l.Tone != ToneError {
		t.Fatalf("unknown %+v", l)
	}
	for _, tc := range []struct {
		u    interact.UnlockPlan
		want string
	}{
		{interact.UnlockPlan{Password: true}, "Password"},
		{interact.UnlockPlan{Password: true, YubiKey: true, RecoveryCode: true}, "One YubiKey touch, then your password, or recovery code"},
		{interact.UnlockPlan{YubiKey: true}, "One YubiKey touch"},
	} {
		if got := restoreUnlockText(tc.u); got != tc.want {
			t.Fatalf("unlock %+v: %q, want %q", tc.u, got, tc.want)
		}
	}
}

// restoreRun is a restore of Docs and Pics into D:\Restore, confirmed.
func restoreRun() *flow.Machine {
	m := &flow.Machine{}
	m.Start(flow.OpRestore)
	m.RestorePlanShown(interact.RestorePlan{
		Destination: `D:\Restore`, NeededBytes: 3 << 30,
		Sets: []interact.RestoreSetPlan{
			{SetPlan: interact.SetPlan{Set: naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-09-30", DiffNumber: 2}, Base: naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-09-01"}}, OutputDir: `D:\Restore\Docs`},
			{SetPlan: interact.SetPlan{Set: naming.BackupEntry{DirectoryName: "Pics", ChainID: "DEF456", Date: "2026-09-30"}}, OutputDir: `D:\Restore\Pics`},
		},
	})
	m.Confirmed(planNow)
	return m
}

func TestRestoreProgressAndResults(t *testing.T) {
	t.Parallel()
	m := restoreRun()
	m.Progressed(interact.Progress{Phase: interact.PhaseRestoring, Index: 1, Count: 2, Item: "Docs", Done: 1, Total: 2}, planNow)
	c := ProgressCardOf(m.Current(), planNow)
	if c.Title != "Restoring" || c.Line != "Docs · differential 2, with its full backup of 1 Sep" || trail(c) != "+Unlock keys > *Restore 1 of 2" {
		t.Fatalf("progress %q %q %q", c.Title, c.Line, trail(c))
	}
	m.Progressed(interact.Progress{Phase: interact.PhaseRestoring, Index: 2, Count: 2, Item: "Pics", Done: 5, Total: 5}, planNow)
	facts := m.Current().Facts
	m.Done(flow.End{Result: &interact.Result{Warnings: 1}, Facts: facts, LogPath: "x.log"}, planNow.Add(18*time.Minute))
	r := ResultCardOf(m.Current())
	if r == nil || r.Title != "2 folders restored with 1 warning" || r.Open == nil || !strings.HasPrefix(r.Lines[0], `About 3.0 GB to D:\Restore in 18 min. Every file matched`) {
		t.Fatalf("finished %+v", r)
	}

	f := restoreRun()
	f.Progressed(interact.Progress{Phase: interact.PhaseRestoring, Index: 1, Count: 2, Item: "Docs", Done: 1, Total: 2}, planNow)
	f.Done(flow.End{Err: problem.New(`Docs wasn't restored: the content of a.txt doesn't match its checksum.`).WithRemedy("Verify.")}, planNow)
	r = ResultCardOf(f.Current())
	want := `Docs wasn't restored: the content of a.txt doesn't match its checksum.|D:\Restore\Docs (incomplete) holds only part of the backup; don't use it as a full copy.|Pics wasn't restored.|Verify this backup, or restore from an older one.`
	if r == nil || r.Title != "Restore incomplete" || r.Tone != ToneError || strings.Join(r.Lines, "|") != want {
		t.Fatalf("failed %+v", r)
	}
	checkWriting(t, r)
}

func TestRestoreResultNamesUnreadFiles(t *testing.T) {
	t.Parallel()
	m := restoreRun()
	docs, pics := "Docs_ABC123_2026-09-30_DIFF002", "Pics_DEF456_2026-09-30_FULL"
	facts := logging.RunFacts{Restored: map[string]logging.Fact{
		docs: {Kind: logging.FactRestore, Set: docs, Skipped: 1, Stale: 3},
		pics: {Kind: logging.FactRestore, Set: pics, Skipped: 2},
	}}
	m.Done(flow.End{Result: &interact.Result{Warnings: 1}, Facts: facts, LogPath: "x.log"}, planNow.Add(18*time.Minute))
	r := ResultCardOf(m.Current())
	want := []string{
		"Docs: 1 file isn't in this backup. It couldn't be read when the backup was made; the log names it.",
		"Docs: 3 files are restored in an older version from 1 Sep. They couldn't be read when the backup was made; the log names them.",
		"Pics: 2 files aren't in this backup. They couldn't be read when the backup was made; the log names them.",
	}
	if r == nil || r.Tone != ToneWarning || strings.Join(r.Lines[1:], "|") != strings.Join(want, "|") {
		t.Fatalf("lines %q\nwant  %q", r.Lines, want)
	}
	checkWriting(t, r)
}

// TestRestoreResultNamesAFolderThatCouldntBeRenamed: the restore is
// complete, but another program held a file in its folder, which keeps its
// "(incomplete)" name: a warning with what to rename (core spec 7.2.1,
// RF-128).
func TestRestoreResultNamesAFolderThatCouldntBeRenamed(t *testing.T) {
	t.Parallel()
	m := restoreRun()
	docs := "Docs_ABC123_2026-09-30_DIFF002"
	facts := logging.RunFacts{Restored: map[string]logging.Fact{
		docs: {Kind: logging.FactRestore, Set: docs, Kept: `D:\Restore\Docs (incomplete)`},
	}}
	m.Done(flow.End{Result: &interact.Result{Warnings: 1}, Facts: facts, LogPath: "x.log"}, planNow.Add(18*time.Minute))
	r := ResultCardOf(m.Current())
	want := `Docs is restored and every file matched, but its folder couldn't be renamed; the log says why. Rename D:\Restore\Docs (incomplete) to Docs.`
	if r == nil || r.Tone != ToneWarning || len(r.Lines) != 2 || r.Lines[1] != want {
		t.Fatalf("lines %q\nwant %q", r.Lines, want)
	}
	checkWriting(t, r)
}

// TestRestoreResultNamesNamesWindowsDoesntAllow: a backup made before 2.2
// may hold names Windows can't create; the restore leaves them out and says
// so per folder, as one warning (core spec 5.2.1, RF-121).
func TestRestoreResultNamesNamesWindowsDoesntAllow(t *testing.T) {
	t.Parallel()
	m := restoreRun()
	docs, pics := "Docs_ABC123_2026-09-30_DIFF002", "Pics_DEF456_2026-09-30_FULL"
	facts := logging.RunFacts{Restored: map[string]logging.Fact{
		docs: {Kind: logging.FactRestore, Set: docs, BadNames: 1},
		pics: {Kind: logging.FactRestore, Set: pics, BadNames: 4},
	}}
	m.Done(flow.End{Result: &interact.Result{Warnings: 1}, Facts: facts, LogPath: "x.log"}, planNow.Add(18*time.Minute))
	r := ResultCardOf(m.Current())
	want := []string{
		"Docs: 1 file or folder wasn't restored because Windows doesn't allow its name. Its content in the backup is intact; the log names it.",
		"Pics: 4 files or folders weren't restored because Windows doesn't allow their names. Their content in the backup is intact; the log names them.",
	}
	if r == nil || r.Tone != ToneWarning || strings.Join(r.Lines[1:], "|") != strings.Join(want, "|") {
		t.Fatalf("lines %q\nwant  %q", r.Lines, want)
	}
	checkWriting(t, r)
}

// TestRestoreResultNamesFilesWithoutTimes: a destination that refuses times
// or attributes, as some network shares do, doesn't fail the restore; the
// result says so per folder, as one warning (core spec 7.2, SF-21).
func TestRestoreResultNamesFilesWithoutTimes(t *testing.T) {
	t.Parallel()
	m := restoreRun()
	docs, pics := "Docs_ABC123_2026-09-30_DIFF002", "Pics_DEF456_2026-09-30_FULL"
	facts := logging.RunFacts{Restored: map[string]logging.Fact{
		docs: {Kind: logging.FactRestore, Set: docs, NoMetadata: 1},
		pics: {Kind: logging.FactRestore, Set: pics, NoMetadata: 12},
	}}
	m.Done(flow.End{Result: &interact.Result{Warnings: 1}, Facts: facts, LogPath: "x.log"}, planNow.Add(18*time.Minute))
	r := ResultCardOf(m.Current())
	want := []string{
		"Docs: 1 file or folder is restored and matched its checksum, but without its times or attributes, which the destination didn't take; the log names it.",
		"Pics: 12 files or folders are restored and matched their checksums, but without their times or attributes, which the destination didn't take; the log names them.",
	}
	if r == nil || r.Tone != ToneWarning || strings.Join(r.Lines[1:], "|") != strings.Join(want, "|") {
		t.Fatalf("lines %q\nwant  %q", r.Lines, want)
	}
	checkWriting(t, r)
}
