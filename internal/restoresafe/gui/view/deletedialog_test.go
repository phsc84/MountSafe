package view

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/scenario"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// deleteSet is a complete set of run, sized size.
func deleteSet(folder, chain, date string, diff int, run string, size int64) catalog.SetInfo {
	return catalog.SetInfo{
		Entry:     naming.BackupEntry{DirectoryName: folder, ChainID: naming.BackupID(chain), Date: date, DiffNumber: diff},
		Header:    &container.Header{RunID: run, Date: date},
		SizeBytes: size,
	}
}

// deleteSnapshot: the run RUN001 wrote full backups of Docs and Pics;
// RUN002 and RUN003 differentials of Docs.
func deleteSnapshot() *health.Snapshot {
	return &health.Snapshot{Sets: []catalog.SetInfo{
		deleteSet("Docs", "RUN001", "2026-09-03", 2, "RUN003", 300<<20),
		deleteSet("Docs", "RUN001", "2026-09-02", 1, "RUN002", 200<<20),
		deleteSet("Pics", "RUN001", "2026-09-01", 0, "RUN001", 2<<30),
		deleteSet("Docs", "RUN001", "2026-09-01", 0, "RUN001", 38<<30),
	}}
}

// TestDeleteDialogNamesWhatGoes: a full backup's differentials of later
// runs are listed and marked, the differentials first; the word is the
// chain ID of the first line (GUI spec BK-10, figure 7.4).
func TestDeleteDialogNamesWhatGoes(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 30, 9, 0, 0, 0, time.Local)
	bar := ActionBar{DeleteRun: "RUN001", What: "1 Sep, 09:12"}
	d, ok := DeleteDialogOf(deleteSnapshot(), bar, now)
	if !ok {
		t.Fatal("expected a Delete window")
	}
	if d.Heading != "Delete the backup of 1 Sep, 09:12?" {
		t.Fatalf("heading %q", d.Heading)
	}
	var got []string
	for _, f := range d.Folders {
		for _, r := range f.Rows {
			got = append(got, strings.Join([]string{f.Name, r.Badge.Text, r.Extra}, " "))
		}
	}
	want := []string{"Docs DIFF 2 needs the full backup", "Docs DIFF 1 needs the full backup", "Docs FULL ", "Pics FULL "}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows\n got %q\nwant %q", got, want)
	}
	if len(d.Folders) != 2 || d.Why != "The 2 differentials marked below are from later backups. They can't be restored without their full backup, so they go too." {
		t.Fatalf("why %q", d.Why)
	}
	if !strings.HasPrefix(d.Total, "4 backups · ") || d.Hidden != "" {
		t.Fatalf("total %q, hidden %q", d.Total, d.Hidden)
	}
	if d.Word != "RUN001" || d.Label != "Type RUN001 to delete:" || !strings.Contains(d.Note, "recycle bin") || !strings.Contains(d.Note, "No password") {
		t.Fatalf("word %q, label %q, note %q", d.Word, d.Label, d.Note)
	}
	if len(d.Sets) != 2 || len(d.List) != 4 || d.Bytes != 38<<30+2<<30+500<<20 || d.Alone {
		t.Fatalf("sets %v, list %d, bytes %d", d.Sets, len(d.List), d.Bytes)
	}
	for typed, match := range map[string]bool{"RUN001": true, " run001 ": true, "RUN00": false, "": false, "RUN0011": false} {
		if d.Matches(typed) != match {
			t.Errorf("Matches(%q) = %v, want %v", typed, !match, match)
		}
	}
	checkWriting(t, d)

	// A run of a differential alone takes nothing else.
	d, _ = DeleteDialogOf(deleteSnapshot(), ActionBar{DeleteRun: "RUN002", What: "2 Sep"}, now)
	if len(d.List) != 1 || d.Why != "" || d.Folders[0].Rows[0].Extra != "" || d.Total != "1 backup · 200 MB" {
		t.Fatalf("a differential alone: %+v", d)
	}
}

func TestDeleteDialogOfAnIncompleteSet(t *testing.T) {
	t.Parallel()
	s := deleteSnapshot()
	broken := catalog.SetInfo{Entry: naming.BackupEntry{DirectoryName: "Docs", ChainID: "RUN001", Date: "2026-09-04", DiffNumber: 3}, Err: &container.ErrIncomplete{Reason: "x"}}
	s.Sets = append(s.Sets, broken)
	d, ok := DeleteDialogOf(s, ActionBar{DeleteSet: broken.Entry.String()}, time.Now())
	if !ok || !d.Alone || len(d.List) != 1 || d.Heading != "Delete the incomplete backup "+broken.Entry.String()+"?" {
		t.Fatalf("incomplete set: %+v", d)
	}
	if _, ok := DeleteDialogOf(nil, ActionBar{DeleteRun: "RUN001"}, time.Now()); ok {
		t.Fatal("no snapshot, no window")
	}
	if _, ok := DeleteDialogOf(s, ActionBar{}, time.Now()); ok {
		t.Fatal("no selection, no window")
	}
}

// TestDeleteDialogOfOneFolder: with the folder filter on one folder, only
// that folder's set of the run goes, a full backup with its differentials;
// the window names the folder and says that the others stay (SF-86).
func TestDeleteDialogOfOneFolder(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 30, 9, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		folder string
		hidden int
		list   []string
		note   string
	}{
		{"Pics", 1, []string{"Pics_RUN001_2026-09-01_FULL"}, "The folder filter on Restore backup hides 1 other folder of this backup, which stays. Choose All folders to delete it too."},
		{"Docs", 2, []string{"Docs_RUN001_2026-09-03_DIFF002", "Docs_RUN001_2026-09-02_DIFF001", "Docs_RUN001_2026-09-01_FULL"}, "The folder filter on Restore backup hides 2 other folders of this backup, which stay. Choose All folders to delete them too."},
	} {
		d, ok := DeleteDialogOf(deleteSnapshot(), ActionBar{DeleteRun: "RUN001", DeleteFolder: tc.folder, What: "1 Sep, 09:12", Hidden: tc.hidden}, now)
		if !ok {
			t.Fatalf("%s: expected a Delete window", tc.folder)
		}
		var got []string
		for _, info := range d.List {
			got = append(got, info.Entry.String())
		}
		if !slices.Equal(got, tc.list) || len(d.Sets) != 1 || len(d.Folders) != 1 {
			t.Errorf("%s: list %v, sets %v, want %v", tc.folder, got, d.Sets, tc.list)
		}
		if d.What != tc.folder+" of 1 Sep, 09:12" || d.Heading != "Delete the backup of "+d.What+"?" || d.Hidden != tc.note {
			t.Errorf("%s: what %q, heading %q, hidden %q", tc.folder, d.What, d.Heading, d.Hidden)
		}
		checkWriting(t, d)
	}
}

// TestRestorePageOffersDelete: Delete… for a run and for an incomplete set,
// not without a selection.
func TestRestorePageOffersDelete(t *testing.T) {
	t.Parallel()
	p, _, _ := restorePageOf(t, scenario.Protected)
	g := p.Groups[0]
	if bar := SelectionOf(p, g.RunID, ""); !bar.Delete.Enabled || bar.DeleteRun != g.RunID || bar.DeleteSet != "" || bar.DeleteFolder != "" {
		t.Fatalf("run selection %+v", bar)
	}
	if bar := SelectionOf(p, "", ""); bar.Delete.Enabled {
		t.Fatalf("no selection %+v", bar)
	}
	inc, _, _ := restorePageOf(t, scenario.IncompleteNewest)
	for _, gr := range inc.Groups {
		if gr.RunID != "" {
			continue
		}
		set := gr.Rows[0].Set
		if len(gr.Rows) != 1 || !strings.HasPrefix(gr.Header, "Unfinished backup of Docs from 20") {
			t.Fatalf("an incomplete set is a group of its own: %+v", gr)
		}
		if bar := SelectionOf(inc, "", set); !bar.Delete.Enabled || bar.DeleteSet != set || bar.DeleteRun != "" || bar.Restore.Enabled {
			t.Fatalf("incomplete set %+v", bar)
		}
	}
}

// TestRestorePageKeepsTheLogOfADeletedRun: the run whose sets were deleted
// stays in the list with its log (core spec 9.1).
func TestRestorePageKeepsTheLogOfADeletedRun(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	var lines string
	for _, f := range []logging.Fact{
		{Kind: logging.FactBackup, Result: logging.ResultOK},
		{Kind: logging.FactDelete, Result: logging.ResultOK, Removed: 2, Bytes: 1 << 30},
	} {
		fact, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		lines += logging.FormatLine(time.Now().Add(-48*time.Hour), logging.SeverityFact, string(fact))
	}
	if err := os.WriteFile(filepath.Join(sc.BackupDir, "2026-09-28_DEL001.log"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	p := RestorePageOf(&s, sc.Config, nil, AllFolders, sc.Now)
	var g *RunGroup
	for i := range p.Groups {
		if p.Groups[i].RunID == "DEL001" {
			g = &p.Groups[i]
		}
	}
	if g == nil || !g.Deleted || g.LogPath == "" || !strings.Contains(g.Header, "Deleted on ") || g.Placeholder != "Its backups were deleted. The log says which." {
		t.Fatalf("the deleted run with its log: %+v", g)
	}
	bar := SelectionOf(p, "DEL001", "")
	if !bar.Delete.Enabled || bar.DeleteLog != "DEL001" || bar.DeleteRun != "" || bar.Restore.Enabled || !strings.Contains(bar.Text, "its backups were deleted") {
		t.Fatalf("selection of a deleted run %+v", bar)
	}
	c := DeleteLogConfirm(bar)
	if !strings.HasPrefix(c.Instruction, "Delete the log of the deleted backup of ") || !strings.Contains(c.Content, "which backups were deleted") {
		t.Fatalf("deleting its log: %+v", c)
	}
	checkWriting(t, c)
}

// runningDeletion is a deletion of 4 sets, started.
func runningDeletion() *flow.Machine {
	m := &flow.Machine{}
	m.Start(flow.OpDelete)
	m.Confirmed(planNow)
	r := m.Current()
	r.What, r.Delete = "1 Sep, 09:12", &flow.DeletePlan{Sets: 4, Bytes: 40 << 30}
	return m
}

func TestProgressCardOfADeletion(t *testing.T) {
	t.Parallel()
	m := runningDeletion()
	m.Current().LockWait = "The backup directory is locked, probably by this PC."
	c := ProgressCardOf(m.Current(), planNow)
	if c.Title != "Deleting" || c.Line != m.Current().LockWait || c.Fraction != -1 || trail(c) != "*Delete" {
		t.Fatalf("waiting for the lock: %+v", c)
	}
	diff := naming.BackupEntry{DirectoryName: "Docs", ChainID: "RUN001", Date: "2026-09-03", DiffNumber: 2}
	m.Progressed(interact.Progress{Phase: interact.PhaseDeleting, Item: "Docs", Set: diff, Index: 1, Count: 4, Done: 0, Total: 40 << 30}, planNow)
	c = ProgressCardOf(m.Current(), planNow)
	if !strings.HasPrefix(c.Line, "Docs, differential 2 of ") || c.Fraction != 0 || trail(c) != "*Delete 1 of 4" || c.Bytes == "" {
		t.Fatalf("deleting: %+v (trail %s)", c, trail(c))
	}
	if cc := CancelConfirm(flow.OpDelete, false); cc.Instruction != "Stop deleting?" || !strings.Contains(cc.Content, "still has its full backup") {
		t.Fatalf("cancel %+v", cc)
	}
}

func TestResultCardOfADeletion(t *testing.T) {
	t.Parallel()
	end := func(res *interact.Result, err error, facts logging.RunFacts) *ResultCard {
		m := runningDeletion()
		m.Done(flow.End{Result: res, Err: err, Facts: facts, LogPath: "x.log"}, planNow.Add(time.Minute))
		return ResultCardOf(m.Current())
	}

	c := end(&interact.Result{}, nil, logging.RunFacts{})
	if c.Tone != ToneSuccess || c.Title != "The backup of 1 Sep, 09:12 is deleted" || len(c.Lines) != 1 || c.Lines[0] != "4 backups · 40 GB freed." || c.Open != nil {
		t.Fatalf("deleted: %+v", c)
	}
	checkWriting(t, c)

	c = end(nil, interact.ErrDeletionChanged, logging.RunFacts{})
	if c.Tone != ToneError || c.Title != "Deletion didn't start" || c.Lines[0] != "The backups changed since this page showed them. Look at the list, then delete again." {
		t.Fatalf("changed: %+v", c)
	}

	stopped := logging.RunFacts{Delete: &logging.Fact{Kind: logging.FactDelete, Result: logging.ResultFailed, Removed: 2}}
	c = end(nil, errors.New("The backup Docs_RUN001_2026-09-01_FULL can't be deleted: access denied."), stopped)
	if c.Tone != ToneError || c.Title != "Deletion failed" || len(c.Lines) != 2 || c.Lines[1] != "2 of 4 backups were deleted. Every differential that's left still has its full backup." {
		t.Fatalf("failed: %+v", c)
	}

	c = end(nil, context.Canceled, logging.RunFacts{Delete: &logging.Fact{Kind: logging.FactDelete, Result: logging.ResultCancelled, Removed: 1}})
	if c.Tone != ToneNeutral || c.Title != "Deletion cancelled" || c.Lines[0] != "1 of 4 backups were deleted. Every differential that's left still has its full backup." {
		t.Fatalf("cancelled: %+v", c)
	}
}

// A deletion of a log alone counts no backups (BK-10, SF-101).
func TestResultCardOfADeletedLog(t *testing.T) {
	t.Parallel()
	end := func(res *interact.Result, err error) *ResultCard {
		m := runningDeletion()
		r := m.Current()
		r.What, r.Delete = "cancelled backup of 1 Sep, 09:12", &flow.DeletePlan{LogOnly: true}
		m.Done(flow.End{Result: res, Err: err}, planNow.Add(time.Second))
		return ResultCardOf(m.Current())
	}
	c := end(&interact.Result{}, nil)
	if c.Tone != ToneSuccess || c.Title != "The cancelled backup of 1 Sep, 09:12 is deleted" || len(c.Lines) != 0 || c.Log != nil {
		t.Fatalf("deleted: %+v", c)
	}
	checkWriting(t, c)
	c = end(nil, errors.New("The log x.log can't be deleted: Windows denies access."))
	if c.Tone != ToneError || c.Title != "Deletion failed" || len(c.Lines) != 1 {
		t.Fatalf("failed: %+v", c)
	}
	if c = end(nil, context.Canceled); c.Title != "Deletion cancelled" || len(c.Lines) != 0 {
		t.Fatalf("cancelled: %+v", c)
	}
}
