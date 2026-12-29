package view

import (
	"fmt"
	"slices"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// contentStatus returns the status of e, a whole set that has its full
// backup: how far the verification r is with it, else what the logs say about
// its content.
func contentStatus(s *health.Snapshot, e naming.BackupEntry, r *flow.Run, now time.Time) Status {
	state := verifyStateOf(r, e)
	switch state {
	case verifyWaiting:
		return Status{Text: folderWaiting, Tone: ToneSecondary}
	case verifyReading:
		if f := r.Progress.Fraction(); f >= 0 {
			return Status{Text: fmt.Sprintf(statusVerifyingPct, int(f*100)), Tone: ToneNeutral}
		}
		return Status{Text: statusVerifying, Tone: ToneNeutral}
	}
	verified, hasVerify := s.Verified[e.String()]
	// The result of this run counts until the page has read it from the log.
	fresh := state == verifyDone && (!hasVerify || verified.Time.Before(r.Started.Truncate(time.Second)))
	unread := s.SetFacts[e.String()].Unread()
	switch {
	case !fresh && hasVerify && verified.Result == logging.ResultFailed:
		return Status{Text: statusDamaged, Tone: ToneError}
	case unread == 1:
		return Status{Text: statusSkippedOne, Tone: ToneWarning}
	case unread > 1:
		return Status{Text: fmt.Sprintf(statusSkipped, Count(unread)), Tone: ToneWarning}
	case fresh:
		return Status{Text: statusVerified, Tone: ToneSuccess}
	case hasVerify:
		return Status{Text: statusVerified + " " + When(verified.Time, now), Tone: ToneSuccess}
	}
	return Status{Text: statusComplete, Tone: ToneSuccess}
}

// verifyState is how far a verification is with a backup set.
type verifyState int

const (
	// verifyNone: the verification says nothing about the set.
	verifyNone verifyState = iota
	verifyWaiting
	verifyReading
	verifyDone
)

// verifyStateOf returns how far the verification r is with e (GUI spec BK-8).
// It reads its sets in the order of its plan and stops at the first damaged
// one, so every set before the current one is verified.
func verifyStateOf(r *flow.Run, e naming.BackupEntry) verifyState {
	if r == nil || r.Op != flow.OpVerify || r.Verify == nil || r.Started.IsZero() {
		return verifyNone
	}
	i := slices.IndexFunc(r.Verify.Sets, func(p interact.SetPlan) bool { return p.Set == e })
	if i < 0 {
		return verifyNone
	}
	current := -1 // while the keys are unlocked
	if r.Progress.Phase == interact.PhaseVerifying {
		current = r.Progress.Index - 1
	}
	// Without a result it ended before it read anything, as when the user
	// closed the password dialog.
	finished := r.Stage == flow.StageFinished && r.Err == nil && r.Result != nil
	switch {
	case i < current || finished:
		return verifyDone
	case r.Stage != flow.StageRunning:
		return verifyNone
	case i == current:
		return verifyReading
	}
	return verifyWaiting
}
