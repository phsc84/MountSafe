package view

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// AllFolders is the filter value that shows every folder.
const AllFolders = ""

// FilterOption is an entry of the folder filter (GUI spec BK-3).
type FilterOption struct {
	Text string
	// Folder is the backup name it shows, AllFolders for all.
	Folder string
}

// Status is a status cell: text with a meaning.
type Status struct {
	Text string
	Tone Tone
}

// InfoLine is a line above the list: a problem, an information or the
// retention rule, with an optional action.
type InfoLine struct {
	Text   string
	Tone   Tone
	Glyph  Glyph
	Button *Button
}

// BackupRow is one backup set in the list (GUI spec BK-2).
type BackupRow struct {
	// Set is the set's name, which identifies the row.
	Set string
	// Tip describes the row in full: set name, path, created, full backup.
	Tip    string
	Folder string
	Path   string
	Badge  Badge
	// DiffNumber is the number of a differential, 0 for a full backup.
	DiffNumber int
	// Day is the day of the set's backup run in words ("today"), "" for an
	// incomplete set, which has no run.
	Day        string
	BasedOn    string
	BasedOnTip string
	Size       string
	Chain      string
	Status     Status
	// Usable is false for a set that can be neither restored nor verified;
	// Reason says why.
	Usable bool
	Reason string
}

// RunGroup is one backup run in the list (GUI spec BK-1).
type RunGroup struct {
	RunID  naming.BackupID
	Header string
	// Expanded is set for the newest run.
	Expanded bool
	Rows     []BackupRow
	// Hidden counts the sets of the run the folder filter hides.
	Hidden int
	// LogPath is the run's log, "" when there is none.
	LogPath string
	// When is the run's date in words, for the selection and the log title.
	When string
	// Placeholder is the text of the only row of a run without sets: a list
	// does not show an empty group.
	Placeholder string
	// Deleted is set for a run whose sets were deleted by hand (BK-10).
	Deleted bool
	// LogOnly names what Delete… deletes of a run without sets, whose log is
	// all that is left: "cancelled backup of today, 09:12"; "" for others.
	LogOnly string
}

// RestorePage is everything the Restore backup page shows (GUI spec 7).
type RestorePage struct {
	Title     string
	Filters   []FilterOption
	Filter    int // index of the selected filter
	Retention *InfoLine
	Lines     []InfoLine
	Columns   []string
	Groups    []RunGroup
}

// RestorePageOf computes the Restore backup page from the snapshot s, the
// configuration, the operation r (nil when none) and the folder filter.
func RestorePageOf(s *health.Snapshot, cfg *config.Config, r *flow.Run, folder string, now time.Time) RestorePage {
	p := RestorePage{Title: navRestore, Columns: backupColumns()}
	if s == nil {
		return p
	}
	p.Filters, p.Filter = filtersOf(s, folder)
	p.Retention = retentionLine(s, now)
	p.Lines = problemLines(s, cfg, now)
	p.Groups = groupsOf(s, r, folder, now)
	return p
}

func backupColumns() []string {
	return []string{columnFolder, PlanColumnType, columnBasedOn, columnSize, columnChain, columnStatus}
}

// filtersOf lists "All folders", the configured folders and the folders
// that only exist in the backup directory.
func filtersOf(s *health.Snapshot, selected string) ([]FilterOption, int) {
	opts := []FilterOption{{Text: filterAll, Folder: AllFolders}}
	known := map[string]bool{}
	for _, f := range s.Folders {
		if f.BackupName != "" && !known[f.BackupName] {
			known[f.BackupName] = true
			opts = append(opts, FilterOption{Text: f.BackupName, Folder: f.BackupName})
		}
	}
	var old []string
	for _, info := range s.Sets {
		name := info.Entry.DirectoryName
		if !known[name] {
			known[name] = true
			old = append(old, name)
		}
	}
	slices.Sort(old)
	for _, name := range old {
		opts = append(opts, FilterOption{Text: fmt.Sprintf(filterOld, name), Folder: name})
	}
	index := 0
	for i, o := range opts {
		if o.Folder == selected {
			index = i
		}
	}
	return opts, index
}

// retentionLine names what the next backup removes (GUI spec BK-7); nil
// when it removes nothing. The rule itself is on Settings.
func retentionLine(s *health.Snapshot, now time.Time) *InfoLine {
	if len(s.Retention) == 0 {
		return nil
	}
	var bytes int64
	for _, info := range s.Retention {
		bytes += info.SizeBytes
	}
	var groups []string
	for _, g := range removalGroups(s.Retention) {
		groups = append(groups, g.text(now))
	}
	text := fmt.Sprintf(nextRemoves, plural(len(s.Retention), oldBackupOne, oldBackupMany), Size(bytes), strings.Join(groups, "; "))
	return &InfoLine{Text: text, Tone: ToneInfo, Glyph: GlyphInfo}
}

// AddProblemHint adds a line to a successful result card when other backups
// have a problem (BR-7): the green check vouches only for what the run
// did. below is set on the page that lists the problems under the card.
func AddProblemHint(c *ResultCard, s *health.Snapshot, cfg *config.Config, now time.Time, below bool) {
	if c == nil || c.Tone != ToneSuccess || s == nil {
		return
	}
	for _, l := range problemLines(s, cfg, now) {
		if l.Tone == ToneError {
			hint := resultOtherProblem
			if below {
				hint = resultOtherProblemBelow
			}
			c.Lines = append(c.Lines, hint)
			return
		}
	}
}

// problemLines are the findings about the backups (GUI spec BK-6): errors and
// warnings with their remedy, and information.
func problemLines(s *health.Snapshot, cfg *config.Config, now time.Time) []InfoLine {
	var lines []InfoLine
	openDir := &Button{Text: buttonOpenBackupDir, Action: ActionOpenBackupDir, Enabled: true}
	for _, p := range s.Problems {
		switch p.Code {
		case interact.CodeBaseMissing, interact.CodeSetIncomplete, interact.CodeIncompleteNewest, interact.CodeIncompleteOlder, interact.CodeVerifyFailed, interact.CodeSetFutureDate:
			h := problemHero(p, s, cfg, now, Button{})
			line := InfoLine{Text: h.Title + ". " + h.Line, Tone: ToneWarning, Glyph: GlyphWarning}
			if p.Status == interact.StatusError {
				line.Tone, line.Glyph = ToneError, GlyphError
			}
			if p.Code == interact.CodeBaseMissing {
				line.Button = openDir
			}
			lines = append(lines, line)
		}
	}
	for _, n := range s.Notes {
		switch n.Code {
		case interact.CodeLegacyBackups:
			lines = append(lines, InfoLine{Text: fmt.Sprintf(legacyLine, Count(n.Count)), Tone: ToneInfo, Glyph: GlyphInfo})
		case interact.CodeLeftoverTempFiles:
			lines = append(lines, InfoLine{Text: fmt.Sprintf(leftoverLine, Count(n.Count)), Tone: ToneInfo, Glyph: GlyphInfo})
		}
	}
	return lines
}

// groupAt is a run with the time it is sorted by.
type groupAt struct {
	at time.Time
	g  RunGroup
}

// groupsOf builds one group per run, newest first: the runs that wrote
// sets, the runs whose log tells they failed or were cancelled without a
// set, and the incomplete sets.
func groupsOf(s *health.Snapshot, r *flow.Run, folder string, now time.Time) []RunGroup {
	all := writtenRuns(s, r, folder, now)
	if folder == AllFolders {
		all = append(all, loggedRuns(s, now)...)
	}
	all = append(all, incompleteSets(s, r, folder, now)...)

	slices.SortStableFunc(all, func(a, b groupAt) int { return b.at.Compare(a.at) })
	groups := make([]RunGroup, len(all))
	for i, ga := range all {
		groups[i] = ga.g
	}
	if len(groups) > 0 {
		groups[0].Expanded = true
	}
	return groups
}

// writtenRuns are the runs with complete sets of folder.
func writtenRuns(s *health.Snapshot, r *flow.Run, folder string, now time.Time) []groupAt {
	var out []groupAt
	keysOfRun := keySetsByRun(s)
	// Oldest first, to tell when the keys changed.
	runs := slices.Clone(s.Runs)
	slices.Reverse(runs)
	var previous time.Time
	for _, run := range runs {
		// The run created its keys when they are newer than the run before
		// it (for the oldest run left: created just before it).
		keysCreated := keysOfRun[run.RunID]
		newKeys := !keysCreated.IsZero() && keysCreated.After(previous) && !keysCreated.After(run.Created)
		if previous.IsZero() {
			newKeys = !keysCreated.IsZero() && run.Created.Sub(keysCreated) < time.Hour
		}
		previous = run.Created
		g := RunGroup{RunID: run.RunID, When: When(run.Created, now)}
		if l := s.LogOf(run.RunID); l != nil {
			g.LogPath = l.Path
		}
		var bytes int64
		for _, info := range s.Sets {
			if !info.Complete() || naming.BackupID(info.Header.RunID) != run.RunID {
				continue
			}
			bytes += info.SizeBytes
			if folder != AllFolders && info.Entry.DirectoryName != folder {
				g.Hidden++
				continue
			}
			row := rowOf(s, info, r, now)
			row.Day = Day(run.Created, now)
			g.Rows = append(g.Rows, row)
		}
		if len(g.Rows) == 0 {
			continue
		}
		g.Header = runHeader(g.When, len(run.Entries), bytes, s.Facts[run.RunID], newKeys)
		out = append(out, groupAt{run.Created, g})
	}
	return out
}

// loggedRuns are the runs that left only their log.
func loggedRuns(s *health.Snapshot, now time.Time) []groupAt {
	var out []groupAt
	withSets := map[naming.BackupID]bool{}
	for _, run := range s.Runs {
		withSets[run.RunID] = true
	}
	for _, l := range s.Logs {
		b, deleted := s.Facts[l.RunID].Backup, s.Facts[l.RunID].Delete
		// A run whose sets were deleted by hand keeps its log, which says
		// so (BK-10).
		if withSets[l.RunID] || (deleted == nil && (b == nil || (b.Result != logging.ResultFailed && b.Result != logging.ResultCancelled))) {
			continue
		}
		at := l.Modified
		if b != nil && !b.Time.IsZero() {
			at = b.Time
		}
		g := RunGroup{RunID: l.RunID, LogPath: l.Path, When: When(at, now)}
		g.Placeholder = runNoSets
		switch {
		case deleted != nil:
			g.Placeholder, g.Deleted = runDeletedSets, true
			g.LogOnly = fmt.Sprintf(logOfDeleted, g.When)
			g.Header = fmt.Sprintf(runDeleted, capitalize(g.When), ShortDay(deleted.Time, now))
		case b.Result == logging.ResultFailed:
			g.Header = fmt.Sprintf(runFailed, capitalize(g.When))
			g.LogOnly = fmt.Sprintf(logOfFailed, g.When)
		default:
			g.Header = fmt.Sprintf(runCancelled, capitalize(g.When))
			g.LogOnly = fmt.Sprintf(logOfCancelled, g.When)
		}
		out = append(out, groupAt{at, g})
	}
	return out
}

// incompleteSets are the incomplete sets of folder. Each is a group of its
// own, as it is selected and deleted alone (BK-4, SF-102).
func incompleteSets(s *health.Snapshot, r *flow.Run, folder string, now time.Time) []groupAt {
	var out []groupAt
	for _, info := range s.Sets {
		e := info.Entry
		if info.Complete() || (folder != AllFolders && e.DirectoryName != folder) {
			continue
		}
		at, _ := time.ParseInLocation("2006-01-02", e.Date, time.Local)
		out = append(out, groupAt{at, RunGroup{Header: fmt.Sprintf(runIncomplete, e.DirectoryName, e.Date), Rows: []BackupRow{rowOf(s, info, r, now)}}})
	}
	return out
}

// keySetsByRun returns when the key set of each run was created.
func keySetsByRun(s *health.Snapshot) map[naming.BackupID]time.Time {
	keys := map[naming.BackupID]time.Time{}
	for _, info := range s.Sets {
		if info.Complete() {
			keys[naming.BackupID(info.Header.RunID)] = info.Header.KeySet.Created()
		}
	}
	return keys
}

// runHeader words a run: "Today, 09:12 · 3 folders · 3.4 GB · 1 warning".
func runHeader(when string, folders int, bytes int64, facts logging.RunFacts, newKeys bool) string {
	parts := []string{capitalize(when), plural(folders, folderOne, folderMany), Size(bytes)}
	if b := facts.Backup; b != nil {
		switch {
		case b.Result == logging.ResultCancelled:
			parts = append(parts, runPartCancelled)
		case b.Result == logging.ResultFailed:
			parts = append(parts, runPartFailed)
		case b.Warnings > 0:
			parts = append(parts, plural(b.Warnings, warningOne, warningMany))
		}
	}
	if newKeys {
		parts = append(parts, runPartNewKeys)
	}
	return strings.Join(parts, " · ")
}

// rowOf words one backup set (GUI spec BK-2).
func rowOf(s *health.Snapshot, info catalog.SetInfo, r *flow.Run, now time.Time) BackupRow {
	e := info.Entry
	set := e.String()
	row := BackupRow{
		Set:        set,
		Folder:     e.DirectoryName,
		Badge:      badgeOf(e),
		DiffNumber: e.DiffNumber,
		BasedOn:    "-",
		Size:       Size(info.SizeBytes),
		Chain:      string(e.ChainID),
		Usable:     true,
	}
	for _, f := range s.Folders {
		if f.BackupName == e.DirectoryName {
			row.Path = Path(f.Resolved)
		}
	}
	baseFound := true
	if e.IsDiff() {
		baseFound = false
		for _, b := range s.Sets {
			if b.Complete() && !b.Entry.IsDiff() && b.Entry.ChainKey() == e.ChainKey() {
				row.BasedOn = fmt.Sprintf(basedOnFullShort, ShortDay(b.Created(), now))
				row.BasedOnTip = b.Entry.String()
				baseFound = true
			}
		}
		if !baseFound {
			row.BasedOn = basedOnNone
		}
	}
	switch {
	case !info.Complete():
		row.Status = Status{Text: statusIncomplete, Tone: ToneError}
		row.Usable, row.Reason = false, reasonIncomplete
	case !baseFound:
		row.Status = Status{Text: statusBaseMissing, Tone: ToneError}
		row.Usable, row.Reason = false, reasonBaseMissing
	default:
		row.Status = contentStatus(s, e, r, now)
	}
	tip := []string{set}
	if row.Path != "" {
		tip = append(tip, row.Path)
	}
	if info.Complete() {
		tip = append(tip, fmt.Sprintf(tipCreated, Exact(info.Created())))
	}
	if row.BasedOnTip != "" {
		tip = append(tip, fmt.Sprintf(tipBasedOn, row.BasedOnTip))
	}
	tip = append(tip, ExactSize(info.SizeBytes))
	row.Tip = strings.Join(tip, "\n")
	return row
}

// RunLogLink is the link in a run's header that opens its log (GUI spec
// BK-5).
const RunLogLink = linkRunLog

// Menu are the items of the list's context menu (GUI spec BK-4).
type Menu struct {
	Restore, Verify, Delete, ShowLog, CopyName, OpenFolder string
}

// RestoreMenu returns the context menu of the list.
func RestoreMenu() Menu {
	return Menu{Restore: menuRestoreText, Verify: menuVerifyText, Delete: menuDeleteText, ShowLog: menuShowLog, CopyName: menuCopyName, OpenFolder: menuOpenFolder}
}
