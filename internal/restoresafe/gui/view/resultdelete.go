package view

import (
	"context"
	"errors"
	"fmt"

	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// deletionEnded words the end of a deletion (BK-10); it reports false when
// there is nothing to show.
func deletionEnded(c *ResultCard, r *flow.Run) bool {
	err := r.Err
	plan := flow.DeletePlan{}
	if r.Delete != nil {
		plan = *r.Delete
	}
	switch {
	case err == nil && r.Result == nil:
		return false
	case err == nil && plan.LogOnly:
		c.Tone, c.Glyph, c.Title = ToneSuccess, GlyphCheck, fmt.Sprintf(resultDeletedLog, r.What)
		return true
	case err == nil:
		c.Tone, c.Glyph = ToneSuccess, GlyphCheck
		c.Title = fmt.Sprintf(resultDeleted, r.What)
		if plan.Alone {
			c.Title = fmt.Sprintf(resultDeletedAlone, r.What)
		}
		c.Lines = []string{fmt.Sprintf(deletedLine, plural(plan.Sets, backupOne, backupMany), Size(plan.Bytes))}
		return true
	case errors.Is(err, interact.ErrDeletionChanged):
		c.Tone, c.Glyph, c.Title = ToneError, GlyphError, fmt.Sprintf(resultNotStarted, nounDeletion)
		c.Lines = []string{deleteChangedLine}
	case errors.Is(err, context.Canceled):
		c.Tone, c.Glyph, c.Title = ToneNeutral, GlyphNone, fmt.Sprintf(resultCancelled, nounDeletion)
		if !plan.LogOnly {
			c.Lines = []string{deletionStopped(r, plan)}
		}
	default:
		c.Tone, c.Glyph, c.Title = ToneError, GlyphError, fmt.Sprintf(resultFailed, nounDeletion)
		c.Lines = []string{firstSentences(problem.Split(err))}
		if !plan.LogOnly {
			c.Lines = append(c.Lines, deletionStopped(r, plan))
		}
	}
	c.Detail = err.Error()
	c.Details = &Button{Text: linkShowDetails, Action: ActionShowDetails, Enabled: true}
	return true
}

// deletionStopped says how many sets a deletion that stopped deleted, from
// its fact; without one (no log), only that what is left can be restored.
func deletionStopped(r *flow.Run, plan flow.DeletePlan) string {
	f := r.Facts.Delete
	if f == nil && r.LogFailure != nil {
		return deleteNoLogLine
	}
	removed := 0
	if f != nil {
		removed = f.Removed
	}
	return fmt.Sprintf(deleteStoppedLine, removed, plan.Sets)
}
