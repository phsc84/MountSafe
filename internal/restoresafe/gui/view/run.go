package view

import (
	"fmt"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// StepState is where a step of the trail is.
type StepState int

const (
	StepWaiting StepState = iota
	StepCurrent
	StepDone
)

// Step is one step of the trail (GUI spec BR-2).
type Step struct {
	Text  string
	State StepState
}

// ProgressCard is the running operation (GUI spec 6.2, figure 5.2).
type ProgressCard struct {
	Title string
	Steps []Step
	// Line is the current folder, or what happens while no folder is
	// worked on.
	Line string
	// Fraction is the bar, -1 for a marquee.
	Fraction float64
	// Bytes and Speed are "" while unknown.
	Bytes, Speed string
	Cancel       Button
	Log          Button
}

// ProgressCardOf words the running operation r.
func ProgressCardOf(r *flow.Run, now time.Time) ProgressCard {
	p := r.Progress
	c := ProgressCard{
		Title: runTitle(r.Op),
		Steps: stepsOf(r),
		// The bar is the whole step, all its folders; the Status column has
		// each folder's own percentage (BR-1, BR-4).
		Fraction: p.StepFraction(),
		Cancel:   Button{Text: buttonCancelRun, Action: ActionCancel, Enabled: true},
		Log:      Button{Text: linkShowLog, Action: ActionShowLog, Enabled: true},
	}
	if r.Stage == flow.StagePlanning {
		// The window in front shows the work on the plan; a moving bar behind
		// it would look like a running operation.
		c.Line, c.Fraction = progressPreparing, 0
		if r.Op == flow.OpBackup {
			c.Line = progressCheckPlan
		}
		for i := range c.Steps {
			c.Steps[i].State = StepWaiting
		}
		return c
	}
	if r.Stage == flow.StageCancelling {
		c.Line, c.Fraction = progressCancelling, -1
		c.Cancel = Button{Text: buttonCancelling, Action: ActionCancel}
		return c
	}
	if r.Op == flow.OpDelete {
		return deleting(c, r, now)
	}
	switch p.Phase {
	case interact.PhaseNone, interact.PhaseUnlocking:
		c.Line, c.Fraction = unlockingLine(r), -1
		return c
	case interact.PhaseBackingUp:
		c.Line = p.Item
		if f := planFolder(r, p.Item); f != nil {
			c.Line = fmt.Sprintf(progressFolder, p.Item, folderType(*f))
		}
	case interact.PhaseVerifying:
		c.Line = fmt.Sprintf(progressVerifying, p.Item)
	case interact.PhaseCleaningUp:
		c.Line, c.Fraction = progressCleaningUp, -1
		return c
	case interact.PhaseRestoring:
		c.Line = restoringLine(r, p.Item, now)
	default:
		c.Line = p.Item
	}
	c.Bytes = progressAmount(p)
	if rate := r.Speed.Rate(); rate > 0 {
		c.Speed = fmt.Sprintf(progressSpeed, Size(int64(rate)))
	}
	return c
}

// progressAmount says how much of the step is done, "" when it isn't known.
func progressAmount(p interact.Progress) string {
	switch {
	case p.Comparing():
		return progressComparing
	case p.StepTotal > 0 && p.StepEstimated:
		return fmt.Sprintf(progressBytesAbout, Size(p.StepDone), Size(p.StepTotal))
	case p.StepTotal > 0:
		return fmt.Sprintf(progressBytes, Size(p.StepDone), Size(p.StepTotal))
	case p.Total > 0 && p.Estimated:
		return fmt.Sprintf(progressBytesAbout, Size(p.Done), Size(p.Total))
	case p.Total > 0:
		return fmt.Sprintf(progressBytes, Size(p.Done), Size(p.Total))
	case p.Done > 0:
		return Size(p.Done)
	}
	return ""
}

func runTitle(op flow.Op) string {
	switch op {
	case flow.OpRestore:
		return titleRestoring
	case flow.OpVerify:
		return titleVerifying
	case flow.OpDelete:
		return titleDeleting
	}
	return titleBackingUp
}

// unlockingLine is the line while the keys are unlocked or created: the
// Windows Security prompt comes first in the YubiKey modes (GUI spec CR-4).
func unlockingLine(r *flow.Run) string {
	if r.Progress.MakingRoom {
		if r.Plan != nil && r.Plan.Keys.New {
			return progressCreatingRoom
		}
		return progressMakingRoom
	}
	if r.Plan == nil {
		return progressUnlocking
	}
	k := r.Plan.Keys
	switch {
	case k.New:
		return progressCreatingKeys
	case k.YubiKey:
		return progressSecurityPrompt
	}
	return progressUnlocking
}

// stepsOf is the trail of r: the steps before the current one are done.
func stepsOf(r *flow.Run) []Step {
	type step struct {
		phase interact.Phase
		text  string
	}
	unlock := stepUnlock
	if r.Plan != nil && r.Plan.Keys.New {
		unlock = stepCreateKeys
	}
	steps := []step{{interact.PhaseUnlocking, unlock}}
	if r.Op == flow.OpDelete {
		// A deletion unlocks no keys (core spec 9.1).
		steps = []step{{interact.PhaseDeleting, stepDelete}}
	}
	switch r.Op {
	case flow.OpBackup:
		steps = append(steps, step{interact.PhaseBackingUp, stepBackUp})
		if r.Plan != nil && r.Plan.VerifyAfter {
			steps = append(steps, step{interact.PhaseVerifying, stepVerify})
		}
		steps = append(steps, step{interact.PhaseCleaningUp, stepCleanUp})
	case flow.OpVerify:
		steps = append(steps, step{interact.PhaseVerifying, stepVerify})
	case flow.OpRestore:
		steps = append(steps, step{interact.PhaseRestoring, stepRestore})
	}

	p := r.Progress
	phase := p.Phase
	if phase == interact.PhaseNone {
		phase = interact.PhaseUnlocking
	}
	current := 0
	for i, s := range steps {
		if s.phase == phase {
			current = i
		}
	}
	out := make([]Step, len(steps))
	for i, s := range steps {
		out[i] = Step{Text: s.text}
		switch {
		case i < current:
			out[i].State = StepDone
		case i == current:
			out[i].State = StepCurrent
			if p.Count > 0 && s.phase == phase {
				out[i].Text = fmt.Sprintf(stepCounted, s.text, p.Index, p.Count)
			}
		}
	}
	return out
}

func planFolder(r *flow.Run, name string) *interact.FolderPlan {
	if r.Plan == nil {
		return nil
	}
	for i := range r.Plan.Folders {
		if r.Plan.Folders[i].Name == name {
			return &r.Plan.Folders[i]
		}
	}
	return nil
}

func folderType(f interact.FolderPlan) string {
	if f.Differential {
		return fmt.Sprintf(typeDifferentialN, f.DiffNumber)
	}
	return typeFullBackup
}

// FolderProgress is a folder's state in the running backup (GUI spec BR-4).
type FolderProgress struct {
	Text  string
	Tone  Tone
	Glyph Glyph
	// Badge is the type the run gives the folder.
	Badge Badge
}

// RunFolders returns the state of each folder the backup r backs up, by
// backup name; nil for another operation.
func RunFolders(r *flow.Run) map[string]FolderProgress {
	if r == nil || r.Op != flow.OpBackup || r.Plan == nil {
		return nil
	}
	states := folderStates{}
	for _, f := range r.Plan.Folders {
		if f.Problem == "" && !f.Skipped {
			states[f.Name] = FolderProgress{Text: folderWaiting, Tone: ToneSecondary, Badge: planBadge(f)}
		}
	}
	for _, f := range r.Finished {
		states.set(f.Name, fmt.Sprintf(folderDone, Size(f.Bytes)), ToneSuccess, GlyphCheck)
		states.written(f.Name, f.Set)
	}
	p := r.Progress
	if p.Phase != interact.PhaseBackingUp {
		return states
	}
	states.written(p.Item, p.Set)
	if s, ok := states[p.Item]; !ok || s.Glyph == GlyphCheck {
		return states
	}
	switch {
	case r.Stage == flow.StageRunning:
		text := folderBackingUp
		if f := p.Fraction(); f >= 0 {
			text = fmt.Sprintf(folderBackingUpPct, int(f*100))
		}
		states.set(p.Item, text, ToneNeutral, GlyphNone)
	case r.Stage == flow.StageCancelling || r.Cancelled:
		states.set(p.Item, folderCancelled, ToneSecondary, GlyphNone)
	case r.Stage == flow.StageFinished && r.Err != nil:
		states.set(p.Item, folderFailed, ToneError, GlyphError)
	}
	return states
}

// folderStates are the states of the folders a backup writes; a folder that
// isn't one of them is ignored.
type folderStates map[string]FolderProgress

func (f folderStates) set(name, text string, tone Tone, glyph Glyph) {
	if s, ok := f[name]; ok {
		s.Text, s.Tone, s.Glyph = text, tone, glyph
		f[name] = s
	}
}

// written notes the type the backup wrote, which the plan's can differ from:
// a differential whose full backup can't be used becomes a full backup.
func (f folderStates) written(name string, e naming.BackupEntry) {
	if s, ok := f[name]; ok && e.DirectoryName != "" {
		s.Badge = badgeOf(e)
		f[name] = s
	}
}

// planBadge is the badge of the type the plan gives f.
func planBadge(f interact.FolderPlan) Badge {
	if f.Differential {
		return Badge{Kind: BadgeDiff, Text: fmt.Sprintf(badgeDiff, f.DiffNumber)}
	}
	return Badge{Kind: BadgeFull, Text: typeFull}
}

// CancelConfirm asks before cancelling the running op (figure 6.3); when
// closing, before closing the window (GUI spec 6.4).
func CancelConfirm(op flow.Op, closing bool) Confirm {
	c := Confirm{Instruction: cancelBackup, Content: cancelBackupContent, Yes: buttonCancelBackup, No: buttonKeepRunning}
	switch op {
	case flow.OpRestore:
		c = Confirm{Instruction: cancelRestore, Content: cancelRestoreContent, Yes: buttonCancelRestore, No: buttonKeepRestoring}
	case flow.OpVerify:
		c = Confirm{Instruction: cancelVerify, Content: cancelVerifyContent, Yes: buttonCancelVerify, No: buttonKeepRunning}
	case flow.OpDelete:
		c = Confirm{Instruction: cancelDelete, Content: cancelDeleteContent, Yes: buttonCancelDelete, No: buttonKeepRunning}
	}
	if closing {
		c.Instruction, c.Yes, c.No = closeInstruction, buttonCancelAndClose, buttonKeepRunning
	}
	return c
}

// restoringLine names the folder being restored and what is read for it:
// "Documents · differential 3, with its full backup of 1 Sep".
func restoringLine(r *flow.Run, folder string, now time.Time) string {
	if r.Restore == nil {
		return folder
	}
	for _, s := range r.Restore.Sets {
		if s.Set.DirectoryName != folder {
			continue
		}
		if !s.Set.IsDiff() {
			return fmt.Sprintf(progressRestoring, folder, restoringFull)
		}
		day := s.Base.Date
		if d, err := time.ParseInLocation("2006-01-02", s.Base.Date, time.Local); err == nil {
			day = ShortDay(d, now)
		}
		return fmt.Sprintf(progressRestoring, folder, fmt.Sprintf(restoringDiff, s.Set.DiffNumber, day))
	}
	return folder
}

// PlanWaitingText is the line of a plan window before its plan arrives:
// the workflow's wait for the lock of the backup directory when it waits,
// else "Preparing the backup plan…".
func PlanWaitingText(lockWait string) string {
	if lockWait != "" {
		return lockWait
	}
	return progressPreparing
}

// PlanAgainText is the note in the Create backup window while the backup is
// planned again after a change of config.yaml, or the wait for the lock.
func PlanAgainText(lockWait string) string {
	if lockWait != "" {
		return lockWait
	}
	return planAgain
}

// deleting words a running deletion (BK-10): the wait for the lock, which
// no window shows, then the set being deleted, with the bar by size.
func deleting(c ProgressCard, r *flow.Run, now time.Time) ProgressCard {
	p := r.Progress
	if p.Phase != interact.PhaseDeleting {
		c.Line, c.Fraction = progressPreparing, -1
		if r.LockWait != "" {
			c.Line = r.LockWait
		}
		return c
	}
	day := baseDay(p.Set, now)
	c.Line = fmt.Sprintf(setFullOf, p.Item, day)
	if p.Set.IsDiff() {
		c.Line = fmt.Sprintf(setDiffOf, p.Item, p.Set.DiffNumber, day)
	}
	if p.Total > 0 {
		c.Bytes = fmt.Sprintf(progressBytes, Size(p.Done), Size(p.Total))
	}
	return c
}
