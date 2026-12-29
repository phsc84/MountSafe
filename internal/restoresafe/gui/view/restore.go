package view

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// RestorePointOf names when the run runID was made: "today, 09:12"; "" for
// an unknown run.
func RestorePointOf(s *health.Snapshot, runID naming.BackupID, now time.Time) string {
	if s == nil {
		return ""
	}
	for _, run := range s.Runs {
		if run.RunID == runID {
			return When(run.Created, now)
		}
	}
	return ""
}

// runSets returns the complete sets of a run, by folder name.
func runSets(s *health.Snapshot, runID naming.BackupID) []catalog.SetInfo {
	var sets []catalog.SetInfo
	for _, info := range s.Sets {
		if info.Complete() && naming.BackupID(info.Header.RunID) == runID {
			sets = append(sets, info)
		}
	}
	for i := 1; i < len(sets); i++ {
		for j := i; j > 0 && sets[j].Entry.DirectoryName < sets[j-1].Entry.DirectoryName; j-- {
			sets[j], sets[j-1] = sets[j-1], sets[j]
		}
	}
	return sets
}

// baseOf returns the full backup a set is restored with: none for a full
// backup (ok), the complete full of its chain for a differential (ok), or
// ok=false when that is missing.
func baseOf(s *health.Snapshot, info catalog.SetInfo) (*catalog.SetInfo, bool) {
	if !info.Entry.IsDiff() {
		return nil, true
	}
	for i := range s.Sets {
		b := &s.Sets[i]
		if b.Complete() && !b.Entry.IsDiff() && b.Entry.ChainKey() == info.Entry.ChainKey() {
			return b, true
		}
	}
	return nil, false
}

// FolderChoice is a set of the run, a row of the Restore backup window's table
// (RW-5).
type FolderChoice struct {
	Set    naming.BackupEntry
	Folder string
	Badge  Badge
	// About is the size read: for a differential with its full backup.
	About string
	Bytes int64
	// Enabled is false for a set that cannot be restored: its full backup
	// is missing (UnrestorableNote).
	Enabled bool
}

// RestoreFoldersOf lists the sets of the run runID.
func RestoreFoldersOf(s *health.Snapshot, runID naming.BackupID) []FolderChoice {
	if s == nil {
		return nil
	}
	var out []FolderChoice
	for _, info := range runSets(s, runID) {
		c := FolderChoice{Set: info.Entry, Folder: info.Entry.DirectoryName, Badge: badgeOf(info.Entry), Bytes: info.SizeBytes, Enabled: true}
		base, ok := baseOf(s, info)
		switch {
		case !ok:
			c.Enabled = false
		case base != nil:
			c.Bytes += base.SizeBytes
		}
		c.About = Size(c.Bytes)
		out = append(out, c)
	}
	return out
}

// UnrestorableNote names the folders of choices that can't be restored and
// why (RW-6); "" when all can.
func UnrestorableNote(choices []FolderChoice) string {
	var names []string
	for _, c := range choices {
		if !c.Enabled {
			names = append(names, c.Folder)
		}
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf(unrestorableOne, names[0])
	}
	return fmt.Sprintf(unrestorableMany, joinAnd(names))
}

// Preselected checks the choices that can be restored among sets, the sets
// selected on Restore backup: all of the run's, or the filtered folder's
// (RW-5).
func Preselected(choices []FolderChoice, sets []naming.BackupEntry) map[naming.BackupEntry]bool {
	checked := map[naming.BackupEntry]bool{}
	for _, c := range choices {
		checked[c.Set] = c.Enabled && slices.Contains(sets, c.Set)
	}
	return checked
}

// Chosen returns the checked sets of choices that can be restored.
func Chosen(choices []FolderChoice, checked map[naming.BackupEntry]bool) []naming.BackupEntry {
	var sets []naming.BackupEntry
	for _, c := range choices {
		if c.Enabled && checked[c.Set] {
			sets = append(sets, c.Set)
		}
	}
	return sets
}

// RestoreView is the Restore backup window's choose page below the destination
// (RW-2, RW-5, RW-6), worded like the Create backup window (6.1).
type RestoreView struct {
	Heading string
	// Folders is the table of the run's folders with their check boxes, one
	// row per choice in the same order (RW-5).
	Folders Table
	// Hint replaces Space and Unlock while there is nothing to check.
	Hint     string
	HintTone Tone
	Checking bool
	Space    PlanLine
	Unlock   PlanLine
	Note     string
	Issues   []IssueLine
	Details  Button
	// Start is enabled when nothing blocks the restore.
	Start, Cancel Button
}

// checkNone is the Check cell of a folder that isn't checked.
const checkNone = "-"

// RestoreChoices are what the Restore backup window holds and words: the
// run's folders and which are checked, the run's date, the destination, and
// the check of them.
type RestoreChoices struct {
	Folders []FolderChoice
	Checked map[naming.BackupEntry]bool
	// When is the run's date, e.g. "today, 09:12"; Dest the destination as
	// typed.
	When, Dest string
	// Plan is the check of the choices (restore.PlanDestination), Err why
	// there is none, and Checking is set while it runs.
	Plan     *interact.RestorePlan
	Err      error
	Checking bool
}

// RestoreViewOf words the choices c.
func RestoreViewOf(c RestoreChoices) RestoreView {
	n := len(Chosen(c.Folders, c.Checked))
	v := RestoreView{
		Heading: fmt.Sprintf(restoreHeadingNone, c.When),
		Folders: restoreTable(c.Folders, c.Checked),
		Note:    restoreNote,
		Details: Button{Text: linkShowDetails, Action: ActionShowDetails},
		Start:   Button{Text: buttonStart, Action: ActionStartRestore},
		Cancel:  Button{Text: buttonCancel, Action: ActionCancel, Enabled: true},
	}
	if n > 0 {
		v.Heading = fmt.Sprintf(restoreHeading, plural(n, folderOne, folderMany), c.When)
	}
	if note := UnrestorableNote(c.Folders); note != "" {
		v.Issues = append(v.Issues, IssueLine{Text: note, Tone: ToneWarning, Glyph: GlyphWarning})
	}
	v.Hint, v.HintTone, v.Checking = restoreHint(c, n)
	if v.Hint != "" {
		return v
	}

	plan := c.Plan
	v.destinationChecks(plan.Sets, c.Folders)
	v.Space = restoreSpaceLine(*plan)
	v.Unlock = PlanLine{Label: planUnlock, Text: restoreUnlockText(plan.Unlock)}
	for _, issue := range plan.Issues {
		switch issue.Code {
		case interact.CodeRestoreTargetExists, interact.CodeRestoreTargetInvalid, interact.CodeSpaceInsufficient, interact.CodeFreeSpaceUnknown:
			continue // shown in the Check column, its lines and the Space line
		}
		line := IssueLine{Text: issueText(issue.Text, issue.Remedy), Tone: ToneWarning, Glyph: GlyphWarning}
		if issue.Status == interact.StatusError {
			line.Tone, line.Glyph = ToneError, GlyphError
		}
		v.Issues = append(v.Issues, line)
	}
	v.Details.Enabled = true
	v.Start.Enabled = !plan.HasErrors()
	return v
}

// restoreHint says what is missing before the plan can be shown, "" when
// nothing is; n is the number of chosen folders.
func restoreHint(c RestoreChoices, n int) (hint string, tone Tone, checking bool) {
	switch {
	case n == 0:
		return hintChooseFolder, ToneSecondary, false
	case strings.TrimSpace(c.Dest) == "":
		return destHintEmpty, ToneSecondary, false
	case !filepath.IsAbs(c.Dest) || filepath.VolumeName(c.Dest) == "":
		return destHintFullPath, ToneSecondary, false
	case c.Checking || (c.Plan == nil && c.Err == nil):
		return statusChecking, ToneSecondary, true
	case c.Err != nil:
		return errorText(c.Err), ToneError, false
	}
	return "", ToneNeutral, false
}

// destinationChecks fills the Check column of the chosen folders. The column
// names the folders that already exist; the line below only says what to do.
func (v *RestoreView) destinationChecks(sets []interact.RestoreSetPlan, choices []FolderChoice) {
	exists := 0
	for _, s := range sets {
		dir := Path(s.OutputDir)
		if s.ExistingDir != "" {
			dir = Path(s.ExistingDir)
		}
		check := TableCell{Text: destNew, Tone: ToneSuccess}
		switch {
		case s.OutputCode == interact.CodeRestoreTargetExists:
			check = TableCell{Text: destExists, Tone: ToneError}
			exists++
		case s.OutputProblem != "":
			check = TableCell{Text: destInvalid, Tone: ToneError}
			v.Issues = append(v.Issues, IssueLine{Text: fmt.Sprintf(destInvalidLine, s.Set.DirectoryName, issueText(s.OutputProblem, s.OutputRemedy)), Tone: ToneError, Glyph: GlyphError})
		}
		for i, c := range choices {
			if row := &v.Folders.Rows[i]; c.Set == s.Set && row.Checked {
				row.Cells[restoreCheckCell], row.Tip = check, joinTip(dir, check.Text)
			}
		}
	}
	switch exists {
	case 0:
	case 1:
		v.Issues = append(v.Issues, IssueLine{Text: destExistsOne, Tone: ToneError, Glyph: GlyphError})
	default:
		v.Issues = append(v.Issues, IssueLine{Text: destExistsMany, Tone: ToneError, Glyph: GlyphError})
	}
}

// restoreCheckCell is the column of the Check cells in restoreTable.
const restoreCheckCell = 3

// restoreTable is the table of choices before their check (RW-5): no folder
// has one yet, and a folder that can't be restored is grey throughout, its
// type too.
func restoreTable(choices []FolderChoice, checked map[naming.BackupEntry]bool) Table {
	t := Table{Name: PlanColumnFolder, Columns: []Column{
		{Title: PlanColumnFolder, Fill: true}, {Title: PlanColumnType, Width: 80},
		{Title: PlanColumnAbout, Width: 80, Right: true}, {Title: columnCheck, Width: 130},
	}}
	for _, c := range choices {
		none := TableCell{Text: checkNone, Tone: ToneSecondary}
		row := TableRow{Checked: c.Enabled && checked[c.Set], Disabled: !c.Enabled}
		if c.Enabled {
			row.Cells = []TableCell{{Text: c.Folder}, {Badge: &c.Badge}, {Text: c.About}, none}
		} else {
			row.Cells = []TableCell{{Text: c.Folder, Tone: ToneSecondary}, {Text: c.Badge.Text, Tone: ToneSecondary}, {Text: c.About, Tone: ToneSecondary}, none}
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// restoreSpaceLine compares the space a restore needs with the free space,
// worded as the Create backup window's Space line (BP-2).
func restoreSpaceLine(p interact.RestorePlan) PlanLine {
	line := PlanLine{Label: planSpace, Tone: ToneSuccess, Glyph: GlyphCheck}
	line.Text = fmt.Sprintf(spaceNeeded, Size(p.NeededBytes))
	switch {
	case p.FreeBytes < 0:
		line.Text += spaceFreeUnknown
		line.Tone, line.Glyph = ToneError, GlyphError
		return line
	case hasCode(p.Issues, interact.CodeSpaceInsufficient):
		line.Tone, line.Glyph = ToneError, GlyphError
	case float64(p.NeededBytes) > 0.9*float64(p.FreeBytes):
		line.Tone, line.Glyph = ToneWarning, GlyphWarning
	}
	line.Text += fmt.Sprintf(spaceFree, Size(p.FreeBytes))
	return line
}

func hasCode(issues []interact.Issue, code interact.Code) bool {
	for _, i := range issues {
		if i.Code == code {
			return true
		}
	}
	return false
}

// restoreUnlockText lists the prompts that follow Start, worded as the
// Create backup window's Unlock line (BP-2): "One YubiKey touch, then your
// password, or recovery code".
func restoreUnlockText(u interact.UnlockPlan) string {
	text := unlockPassword
	switch {
	case u.Password && u.YubiKey:
		text = unlockTouchAndPassword
	case u.YubiKey:
		text = unlockTouch
	}
	if u.RecoveryCode {
		text += unlockOrRecovery
	}
	return text
}
