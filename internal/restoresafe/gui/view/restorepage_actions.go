package view

import (
	"fmt"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
)

// ActionBar is the selection in words and its actions (GUI spec BK-4).
type ActionBar struct {
	Text                    string
	Restore, Verify, Delete Button
	// Sets are the selected sets that can be restored or verified.
	Sets []string
	// What names the selection in a question: "today, 09:12"; Whole is set
	// when Sets are every folder of that backup, which the folder filter
	// can hide.
	What  string
	Whole bool
	// Hidden counts the sets of the selected run the folder filter hides.
	Hidden int
	// DeleteRun is the run Delete… deletes, DeleteSet the incomplete set it
	// deletes instead; both empty when Delete… is disabled (BK-10).
	DeleteRun naming.BackupID
	DeleteSet string
	// DeleteFolder is the only folder of DeleteRun that Delete… deletes, ""
	// for all of them: the one the folder filter shows.
	DeleteFolder string
	// DeleteLog is, instead of DeleteRun, a run without sets, whose log
	// Delete… deletes; What then names it, and LogDeleted is set when its
	// sets were deleted by hand.
	DeleteLog  naming.BackupID
	LogDeleted bool
}

// SelectionOf words the selection: a set (set != "") or a whole run.
func SelectionOf(p RestorePage, runID naming.BackupID, set string) ActionBar {
	bar := ActionBar{
		Text:    selectionHint,
		Restore: Button{Text: buttonRestore, Action: ActionRestore},
		Verify:  Button{Text: buttonVerify, Action: ActionVerify},
		Delete:  Button{Text: buttonDelete, Action: ActionDelete},
	}
	for _, g := range p.Groups {
		if g.RunID != runID || (runID == "" && set == "") {
			continue
		}
		if set == "" {
			if len(g.Rows) == 0 {
				bar.Text = fmt.Sprintf(selectionLogOnly, capitalize(g.When))
				if g.Deleted {
					bar.Text = fmt.Sprintf(selectionDeleted, capitalize(g.When))
				}
				bar.DeleteLog, bar.LogDeleted, bar.What = runID, g.Deleted, g.LogOnly
				bar.Delete.Enabled = true
				return bar
			}
			bar.DeleteRun, bar.Delete.Enabled = runID, true
			bar.Text = fmt.Sprintf(selectionRun, g.When, plural(len(g.Rows), folderOne, folderMany))
			bar.What = g.When
			unusable := ""
			for _, row := range g.Rows {
				if row.Usable {
					bar.Sets = append(bar.Sets, row.Set)
				} else {
					unusable = row.Reason
				}
			}
			bar.Hidden = g.Hidden
			if g.Hidden > 0 {
				bar.DeleteFolder = g.Rows[0].Folder
			}
			bar.Whole = unusable == "" && g.Hidden == 0
			return enable(bar, unusable)
		}
		for _, row := range g.Rows {
			if row.Set != set {
				continue
			}
			bar.Text = setWords(row, row.Day)
			bar.What = bar.Text
			if runID == "" {
				// An incomplete set, which belongs to no run, is deleted alone.
				bar.DeleteSet, bar.Delete.Enabled = set, true
			}
			if row.Usable {
				bar.Sets = []string{row.Set}
			}
			return enable(bar, row.Reason)
		}
	}
	// Incomplete sets have no run.
	for _, g := range p.Groups {
		for _, row := range g.Rows {
			if row.Set == set && set != "" {
				bar.Text = setWords(row, row.Set)
				bar.DeleteSet, bar.Delete.Enabled = set, true
				return enable(bar, row.Reason)
			}
		}
	}
	return bar
}

// enable enables the actions when sets are selected, with reason as the
// tooltip otherwise.
func enable(bar ActionBar, reason string) ActionBar {
	ok := len(bar.Sets) > 0
	bar.Restore.Enabled, bar.Verify.Enabled = ok, ok
	if !ok {
		bar.Restore.Reason, bar.Verify.Reason = reason, reason
		if reason != "" {
			bar.Text += " " + reason
		}
	}
	return bar
}

// setWords names a set as GUI spec 3.6 writes it: "Documents, differential 3
// of today".
func setWords(row BackupRow, day string) string {
	if row.DiffNumber > 0 {
		return fmt.Sprintf(setDiffOf, row.Folder, row.DiffNumber, day)
	}
	return fmt.Sprintf(setFullOf, row.Folder, day)
}
