package view

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// runningBackup is a backup of samplePlan's folders, confirmed at planNow.
func runningBackup() (*flow.Machine, *interact.BackupPlan) {
	m := &flow.Machine{}
	p := samplePlan()
	m.Start(flow.OpBackup)
	m.PlanShown(p)
	m.Confirmed(planNow)
	return m, m.Current().Plan
}

func trail(c ProgressCard) string {
	var parts []string
	for _, s := range c.Steps {
		mark := map[StepState]string{StepWaiting: "", StepCurrent: "*", StepDone: "+"}[s.State]
		parts = append(parts, mark+s.Text)
	}
	return strings.Join(parts, " > ")
}

func TestProgressCardFollowsTheSteps(t *testing.T) {
	t.Parallel()
	m, _ := runningBackup()
	r := m.Current()

	c := ProgressCardOf(r, planNow)
	if c.Title != "Backing up" || trail(c) != "*Unlock keys > Back up > Verify > Clean up" {
		t.Fatalf("unlocking: %q %q", c.Title, trail(c))
	}
	if c.Fraction != -1 || c.Line != "Unlocking keys… Follow the Windows Security prompt." {
		t.Fatalf("unlocking with a YubiKey: %+v", c)
	}

	step := interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 2, Item: "Documents", Total: 1000 << 20}
	for i := range 12 {
		step.Done = int64(i) * 50 << 20
		m.Progressed(step, planNow.Add(time.Duration(i)*time.Second))
	}
	c = ProgressCardOf(r, planNow.Add(11*time.Second))
	if trail(c) != "+Unlock keys > *Back up 1 of 2 > Verify > Clean up" || c.Line != "Documents · differential 4" {
		t.Fatalf("backing up: %q %q", trail(c), c.Line)
	}
	if c.Bytes != "550 MB of 1000 MB" || c.Speed != "50 MB/s" {
		t.Fatalf("bytes %q, speed %q", c.Bytes, c.Speed)
	}

	m.Progressed(interact.Progress{Phase: interact.PhaseVerifying, Index: 1, Count: 2, Item: "Documents", Total: 10}, planNow.Add(20*time.Second))
	c = ProgressCardOf(r, planNow.Add(20*time.Second))
	if trail(c) != "+Unlock keys > +Back up > *Verify 1 of 2 > Clean up" || c.Line != "Verifying Documents" {
		t.Fatalf("verifying: %q %q", trail(c), c.Line)
	}

	m.Cancelling()
	c = ProgressCardOf(r, planNow.Add(21*time.Second))
	if c.Cancel.Enabled || c.Cancel.Text != "Cancelling…" || c.Fraction != -1 {
		t.Fatalf("cancelling: %+v", c)
	}
	checkWriting(t, c)
}

// TestProgressCardShowsTheWholeStep: the bar and the bytes cover all
// folders of the step; the Status column keeps the folder's own percentage
// (GUI spec BR-1, BR-4).
func TestProgressCardShowsTheWholeStep(t *testing.T) {
	t.Parallel()
	m, _ := runningBackup()
	r := m.Current()
	m.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 2, Item: "Documents", Done: 600, Total: 1000, StepDone: 600, StepTotal: 4000}, planNow)
	c := ProgressCardOf(r, planNow)
	if c.Fraction != 0.15 || c.Bytes != "600 B of 3.9 KB" {
		t.Fatalf("fraction %v, bytes %q", c.Fraction, c.Bytes)
	}
	if got := RunFolders(r)["Documents"].Text; got != "Backing up, 60%" {
		t.Fatalf("status %q", got)
	}
}

// TestProgressCardOfADifferential: the bytes are those of the changed
// files, an estimate; until the first one is read, the card says what
// happens (GUI spec BR-3).
func TestProgressCardOfADifferential(t *testing.T) {
	t.Parallel()
	m, _ := runningBackup()
	r := m.Current()
	p := interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 2, Item: "Documents", Total: 1000, Estimated: true, StepTotal: 4000, StepEstimated: true}
	m.Progressed(p, planNow)
	if c := ProgressCardOf(r, planNow); c.Fraction != -1 || c.Bytes != "Checking for changes…" || c.Speed != "" {
		t.Fatalf("comparing: %+v", c)
	}
	p.Done, p.StepDone = 600, 600
	m.Progressed(p, planNow)
	if c := ProgressCardOf(r, planNow); c.Fraction != 0.15 || c.Bytes != "600 B of about 3.9 KB" {
		t.Fatalf("reading: %+v", c)
	}
	p.StepDone, p.StepTotal = 0, 0
	m.Progressed(p, planNow)
	if c := ProgressCardOf(r, planNow); c.Bytes != "600 B of about 1000 B" {
		t.Fatalf("without a step total: %+v", c)
	}
}

func TestProgressCardOfNewKeysAndVerify(t *testing.T) {
	t.Parallel()
	m := &flow.Machine{}
	p := samplePlan()
	p.Keys = interact.KeyPlan{New: true, Password: true}
	p.VerifyAfter = false
	m.Start(flow.OpBackup)
	m.PlanShown(p)
	m.Confirmed(planNow)
	if c := ProgressCardOf(m.Current(), planNow); trail(c) != "*Create keys > Back up > Clean up" || c.Line != "Creating your keys…" {
		t.Fatalf("new keys: %q %q", trail(c), c.Line)
	}

	v := &flow.Machine{}
	v.Start(flow.OpVerify)
	v.Confirmed(planNow)
	v.Progressed(interact.Progress{Phase: interact.PhaseVerifying, Index: 2, Count: 3, Item: "Docs"}, planNow)
	if c := ProgressCardOf(v.Current(), planNow); c.Title != "Verifying" || trail(c) != "+Unlock keys > *Verify 2 of 3" {
		t.Fatalf("verify: %q %q", c.Title, trail(c))
	}
}

func TestRunFoldersMirrorTheBackup(t *testing.T) {
	t.Parallel()
	m, _ := runningBackup()
	m.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 2, Item: "Documents", Done: 5, Total: 200 << 20}, planNow)
	// The last report of a folder carries the size of the set written: a
	// differential is much smaller than the folder read (BR-4).
	m.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 2, Item: "Documents", Done: 200 << 20, Total: 200 << 20, Written: 3 << 20}, planNow)
	m.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 2, Count: 2, Item: "Pictures", Done: 62, Total: 100}, planNow)
	f := RunFolders(m.Current())
	if f["Documents"].Text != "Done, 3.0 MB" || f["Documents"].Glyph != GlyphCheck {
		t.Fatalf("done folder %+v", f["Documents"])
	}
	if f["Pictures"].Text != "Backing up, 62%" {
		t.Fatalf("current folder %+v", f["Pictures"])
	}
	if _, ok := f["Old"]; ok {
		t.Fatal("a folder that is not backed up has no run state")
	}

	m.Done(flow.End{Err: errors.New("disk full")}, planNow)
	if f := RunFolders(m.Current()); f["Pictures"].Text != "Failed" || f["Pictures"].Tone != ToneError {
		t.Fatalf("failed folder %+v", f["Pictures"])
	}

	w, _ := runningBackup()
	if f := RunFolders(w.Current()); f["Documents"].Text != "Waiting" || f["Pictures"].Text != "Waiting" {
		t.Fatalf("before the first folder: %+v", f)
	}
}

func TestCancelConfirm(t *testing.T) {
	t.Parallel()
	c := CancelConfirm(flow.OpBackup, false)
	if c.Instruction != "Cancel this backup?" || c.Yes != "Cancel backup" || c.No != "Keep running" {
		t.Fatalf("cancel %+v", c)
	}
	c = CancelConfirm(flow.OpRestore, true)
	if c.Instruction != "Close RestoreSafe?" || c.Yes != "Cancel and close" || !strings.Contains(c.Content, "restored") {
		t.Fatalf("close during restore %+v", c)
	}
}

func TestProgressCardWhilePlanning(t *testing.T) {
	t.Parallel()
	m := &flow.Machine{}
	m.Start(flow.OpBackup)
	c := ProgressCardOf(m.Current(), planNow)
	if c.Line != "Check the plan, then start the backup." || c.Fraction != 0 || !c.Cancel.Enabled || strings.Contains(trail(c), "*") {
		t.Fatalf("before the plan: %+v, trail %q", c, trail(c))
	}
	m.PlanShown(samplePlan())
	if with := ProgressCardOf(m.Current(), planNow); with.Line != c.Line || with.Fraction != c.Fraction {
		t.Fatalf("the plan changes the card behind it: %+v, then %+v", c, with)
	}
	if f := RunFolders(m.Current()); f["Documents"].Badge.Text != "DIFF 4" || f["Pictures"].Badge.Text != "FULL" {
		t.Fatalf("planned types %+v", f)
	}
}

// A differential whose full backup can't be used when the backup reaches
// it (deleted after the plan was shown) becomes a full backup: the folder's
// row says so while it runs and when it is done, as the log does.
func TestRunFoldersShowTheTypeTheBackupWrote(t *testing.T) {
	t.Parallel()
	m := &flow.Machine{}
	m.Start(flow.OpBackup)
	m.PlanShown(samplePlan())
	m.Confirmed(planNow)
	full := naming.BackupEntry{DirectoryName: "Documents", ChainID: "NEW123", Date: "2026-09-30"}
	m.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 2, Item: "Documents", Set: full, Done: 1, Total: 2}, planNow)
	if f := RunFolders(m.Current()); f["Documents"].Badge.Text != "FULL" {
		t.Fatalf("while it runs: %+v", f["Documents"])
	}
	m.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 2, Count: 2, Item: "Pictures", Done: 1, Total: 2}, planNow)
	if f := RunFolders(m.Current()); f["Documents"].Badge.Text != "FULL" || f["Documents"].Glyph != GlyphCheck || f["Pictures"].Badge.Text != "FULL" {
		t.Fatalf("once it is done: %+v", f)
	}
}
