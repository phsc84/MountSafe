package view

import (
	"fmt"
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// PlanRow is one folder of the Create backup window (GUI spec BP-1).
type PlanRow struct {
	Name, Path string
	// Badge is the planned type; nil for a folder that is not backed up.
	Badge *Badge
	// Why explains the type, or says why the folder is not backed up.
	Why string
	// About is the size the run likely stores for the folder.
	About string
	Tone  Tone
}

// PlanLine is a labeled line under the plan's table (GUI spec BP-2).
type PlanLine struct {
	Label, Text string
	Tone        Tone
	Glyph       Glyph
}

// IssueLine is a preflight issue (GUI spec BP-5).
type IssueLine struct {
	Text  string
	Tone  Tone
	Glyph Glyph
}

// BackupPlanView is the Create backup window (GUI spec 6.1).
type BackupPlanView struct {
	Heading string
	// KeysNote says why new keys are created, or that the reused ones are
	// weaker than new ones or keep other settings than config.yaml has; ""
	// otherwise.
	KeysNote string
	Rows     []PlanRow
	Space    PlanLine
	Unlock   PlanLine
	// Afterwards is verification and retention; Removes lists what retention
	// removes, shown by RemovesLink.
	Afterwards  PlanLine
	Removes     []string
	RemovesLink string
	// Note is about the size estimates, "" without a differential.
	Note    string
	Issues  []IssueLine
	Details Button
	// Start is nil when an issue blocks the backup; Full is "Full backup
	// instead" or "Back to plan"; Full and NewKeys are nil when not offered.
	Start, Full, NewKeys *Button
	Cancel               Button
}

// BackupPlanOf words the plan p. opts are the choices the workflow offers;
// nil while it has not asked yet, which disables Start.
func BackupPlanOf(p interact.BackupPlan, opts *interact.BackupStartOptions, cfg *config.Config, now time.Time) BackupPlanView {
	v := BackupPlanView{
		Heading: fmt.Sprintf(planHeading, plural(backedUpCount(p), folderOne, folderMany), Path(p.BackupDir)),
		Space:   spaceLine(p),
		Unlock:  PlanLine{Label: planUnlock, Text: unlockText(p.Keys)},
		Details: Button{Text: linkShowDetails, Action: ActionShowDetails, Enabled: true},
		Cancel:  Button{Text: buttonCancel, Action: ActionCancel, Enabled: true},
	}
	if p.Keys.New {
		v.KeysNote = fmt.Sprintf(planNewKeys, lowerFirst(p.Keys.NewKeysReason))
	} else if p.Keys.WeakMemory > 0 {
		v.KeysNote = fmt.Sprintf(planKeysWeak, Size(int64(p.Keys.WeakMemory)))
	} else if k := p.Keys.Kept; k != nil {
		v.KeysNote = fmt.Sprintf(planKeysKept, Size(int64(k.MemoryMB)<<20), plural(k.Time, "1 pass", "%d passes"), plural(k.Threads, "1 thread", "%d threads"))
	}
	anyDiff := false
	for _, f := range p.Folders {
		v.Rows = append(v.Rows, planRow(f, now))
		anyDiff = anyDiff || (f.Differential && f.Problem == "" && !f.Skipped)
	}
	if anyDiff {
		v.Note = planEstimateNote
	}
	v.Afterwards, v.Removes = afterwards(p, cfg, now)
	if len(v.Removes) > 0 {
		v.RemovesLink = linkShowRemoved
	}
	for _, issue := range p.Issues {
		line := IssueLine{Text: issueText(issue.Text, issue.Remedy), Tone: ToneWarning, Glyph: GlyphWarning}
		if issue.Status == interact.StatusError {
			line.Tone, line.Glyph = ToneError, GlyphError
		}
		v.Issues = append(v.Issues, line)
	}

	if p.HasErrors() || (opts != nil && opts.Blocked) {
		return v
	}
	v.Start = &Button{Text: buttonStart, Action: ActionStartBackup, Enabled: opts != nil}
	if opts == nil {
		return v
	}
	switch {
	case opts.OfferAutomatic:
		v.Full = &Button{Text: buttonBackToPlan, Action: ActionAutomaticPlan, Enabled: true}
	case opts.OfferFull:
		v.Full = &Button{Text: buttonFullInstead, Action: ActionFullBackup, Enabled: true}
	}
	if opts.OfferNewKeys {
		v.NewKeys = &Button{Text: buttonNewKeys, Action: ActionNewKeys, Enabled: true}
	}
	return v
}

func planRow(f interact.FolderPlan, now time.Time) PlanRow {
	row := PlanRow{Name: f.Name, Path: Path(f.Path), Tone: ToneNeutral}
	switch {
	case f.Problem != "":
		row.Why, row.Tone = issueText(f.Problem, f.Remedy), ToneError
		return row
	case f.Skipped:
		row.Why, row.Tone = folderDuplicate, ToneSecondary
		return row
	case f.Differential:
		b := planBadge(f)
		row.Badge = &b
		row.Why = fmt.Sprintf(planWhyDiff, ShortDay(f.BaseCreated, now))
		row.About = Size(f.EstimatedBytes)
	default:
		b := planBadge(f)
		row.Badge = &b
		row.Why = capitalize(f.Reason)
		row.About = Size(f.AllBytes)
	}
	if f.Online > 0 {
		row.Why += ". " + fmt.Sprintf(pick(f.Online, planOnlineOne, planOnline), Count(f.Online), Size(f.OnlineBytes))
	}
	if f.LeftOut > 0 {
		row.Why += ". " + fmt.Sprintf(pick(f.LeftOut, planLeftOutOne, planLeftOut), Count(f.LeftOut))
	}
	if f.Other > 0 {
		row.Why += ". " + fmt.Sprintf(pick(f.Other, planOtherOne, planOther), Count(f.Other))
		row.Tone = ToneWarning
	}
	if f.BadNames > 0 {
		row.Why += ". " + fmt.Sprintf(pick(f.BadNames, planBadNameOne, planBadNames), Count(f.BadNames))
		row.Tone = ToneWarning
	}
	if f.Note != "" {
		row.Why += ". " + capitalize(f.Note)
	}
	if f.Warning != "" {
		row.Why += ". " + capitalize(f.Warning)
		row.Tone = ToneWarning
	}
	return row
}

// pick returns one for n == 1, else many.
func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// plural returns one for n == 1, else many with n: plural(n, folderOne,
// folderMany) is "1 folder" or "3 folders".
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf(many, n)
}

// backedUpCount counts the folders the plan backs up.
func backedUpCount(p interact.BackupPlan) int {
	n := 0
	for _, f := range p.Folders {
		if f.Problem == "" && !f.Skipped {
			n++
		}
	}
	return n
}

// spaceLine compares the space the run needs with the free space; the
// issues of the plan say whether it fits.
func spaceLine(p interact.BackupPlan) PlanLine {
	line := PlanLine{Label: planSpace, Tone: ToneSuccess, Glyph: GlyphCheck}
	needed := fmt.Sprintf(spaceNeeded, Size(p.NeededBytes))
	if p.AllBytes > p.NeededBytes {
		needed = fmt.Sprintf(spaceNeededUpTo, Size(p.NeededBytes), Size(p.AllBytes))
	}
	if p.FreeBytes < 0 {
		line.Text = needed + spaceFreeUnknown
	} else {
		line.Text = needed + fmt.Sprintf(spaceFree, Size(p.FreeBytes))
	}
	for _, issue := range p.Issues {
		switch issue.Code {
		case interact.CodeSpaceInsufficient, interact.CodeFreeSpaceUnknown:
			line.Tone, line.Glyph = ToneError, GlyphError
		case interact.CodeSpaceEstimateOnly:
			if line.Tone != ToneError {
				line.Tone, line.Glyph = ToneWarning, GlyphWarning
			}
		}
	}
	return line
}

// unlockText lists the prompts that follow Start, in their order.
func unlockText(k interact.KeyPlan) string {
	if k.New {
		var steps []string
		if k.Password {
			steps = append(steps, unlockNewPassword)
		}
		if k.YubiKey {
			steps = append(steps, unlockRegisterOne)
		}
		if k.RecoveryCode {
			steps = append(steps, unlockRecoveryCode)
		}
		return capitalize(strings.Join(steps, ", "))
	}
	switch {
	case k.Password && k.YubiKey:
		return unlockTouchAndPassword
	case k.YubiKey:
		return unlockTouch
	}
	return unlockPassword
}

// afterwards words what follows the backup: verification and retention
// (GUI spec BP-2, 11.3), and lists what retention removes.
func afterwards(p interact.BackupPlan, cfg *config.Config, now time.Time) (PlanLine, []string) {
	line := PlanLine{Label: planAfterwards}
	var parts []string
	if p.VerifyAfter {
		parts = append(parts, afterVerify)
	}
	groups := removalGroups(p.Removes)
	var total int64
	for _, info := range p.Removes {
		total += info.SizeBytes
	}
	switch {
	case len(groups) == 0:
		parts = append(parts, keptText(cfg))
	case p.VerifyAfter:
		parts = append(parts, fmt.Sprintf(afterRemoveIfOK, plural(len(p.Removes), oldBackupOne, oldBackupMany), Size(total)))
	default:
		parts = append(parts, fmt.Sprintf(afterRemove, plural(len(p.Removes), oldBackupOne, oldBackupMany), Size(total)))
	}
	line.Text = strings.Join(parts, " ")
	var lines []string
	for _, g := range groups {
		lines = append(lines, g.text(now))
	}
	return line, lines
}

func keptText(cfg *config.Config) string {
	if cfg == nil || (cfg.RetentionKeep <= 0 && cfg.Differential.RetentionKeepDifferentials <= 0) {
		return afterKeepAll
	}
	if cfg.RetentionKeep == 1 {
		return afterKeepOne
	}
	if cfg.RetentionKeep > 1 {
		return fmt.Sprintf(afterKeepChains, cfg.RetentionKeep)
	}
	return afterNothing
}

// removal is the part of one chain that retention removes.
type removal struct {
	folder string
	full   *catalog.SetInfo
	diffs  int
	bytes  int64
}

// removalGroups groups the sets by folder and chain, in their order.
func removalGroups(infos []catalog.SetInfo) []*removal {
	var groups []*removal
	index := map[string]*removal{}
	for i := range infos {
		info := &infos[i]
		key := info.Entry.ChainKey()
		g := index[key]
		if g == nil {
			g = &removal{folder: info.Entry.DirectoryName}
			index[key] = g
			groups = append(groups, g)
		}
		if info.Entry.IsDiff() {
			g.diffs++
		} else {
			g.full = info
		}
		g.bytes += info.SizeBytes
	}
	return groups
}

func (g *removal) text(now time.Time) string {
	diffs := fmt.Sprintf(removeDiffs, g.diffs)
	if g.diffs == 1 {
		diffs = removeDiffOne
	}
	switch {
	case g.full != nil && g.diffs > 0:
		return fmt.Sprintf(removeFullAndDiffs, g.folder, setDay(*g.full, now), diffs, Size(g.bytes))
	case g.full != nil:
		return fmt.Sprintf(removeFull, g.folder, setDay(*g.full, now), Size(g.bytes))
	}
	return fmt.Sprintf(removeOnlyDiffs, g.folder, diffs, Size(g.bytes))
}

// issueText shows a workflow message with its remedy as plain sentences.
// A message that does not end its sentence, such as a wrapped YAML
// error, gets a full stop before the remedy.
func issueText(text, remedy string) string {
	if remedy == "" {
		return text
	}
	return endSentence(text) + " " + remedy
}

// errorText shows a workflow error with its remedy as plain sentences.
func errorText(err error) string { return issueText(problem.Split(err)) }

// endSentence adds a full stop to a message that does not end its
// sentence.
func endSentence(s string) string {
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}

// lowerFirst makes the first letter lower case, for a reason inside a
// sentence.
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// Confirm is a confirmation task dialog.
type Confirm struct {
	Instruction, Content string
	// Yes confirms; No is the default and keeps things as they are.
	Yes, No string
}

// NewKeysConfirm is the confirmation of "New keys + full backup…" (figure
// 6.2), for the configured unlock methods.
func NewKeysConfirm(cfg *config.Config) Confirm {
	var locks []string
	if !cfg.IsYubiKeyOnly() {
		locks = append(locks, lockPassword)
	}
	if cfg.UseYubiKey() {
		locks = append(locks, lockYubiKey)
	}
	if cfg.CreatesRecoveryCode() {
		locks = append(locks, lockRecoveryCode)
	}
	return Confirm{
		Instruction: newKeysInstruction,
		Content:     fmt.Sprintf(newKeysContent, joinAnd(locks)),
		Yes:         newKeysYes,
		No:          newKeysNo,
	}
}

// joinAnd joins "a", "b" and "c" as "a, b and c".
func joinAnd(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// ErrorText shows a workflow error with its remedy as plain sentences.
func ErrorText(err error) string { return errorText(err) }

// Table is the plan's folders as a table (GUI spec BP-2): the planned type, why,
// and about how much the backup stores; a folder that is not backed up
// says why instead.
func (v BackupPlanView) Table() Table {
	t := Table{Name: PlanColumnFolder, Columns: []Column{
		{Title: PlanColumnFolder, Width: 130}, {Title: PlanColumnType, Width: 80},
		{Title: PlanColumnWhy, Fill: true}, {Title: PlanColumnAbout, Width: 80, Right: true},
	}}
	for _, r := range v.Rows {
		why := r.Tone
		if why == ToneNeutral {
			why = ToneSecondary
		}
		t.Rows = append(t.Rows, TableRow{
			Tip:   joinTip(r.Path, r.Why),
			Cells: []TableCell{{Text: r.Name}, {Badge: r.Badge}, {Text: r.Why, Tone: why}, {Text: r.About}},
		})
	}
	return t
}

// setDay is the day a set was made: from its header, or from its name when
// the header can't be read (an incomplete set).
func setDay(info catalog.SetInfo, now time.Time) string {
	if t := info.Created(); !t.IsZero() {
		return ShortDay(t, now)
	}
	return baseDay(info.Entry, now)
}
