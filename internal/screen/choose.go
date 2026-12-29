package screen

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/opening"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/view"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/winfsp"
)

// Work is what the program is busy with.
type Work int

const (
	Idle Work = iota
	Listing
	Opening
	Cancelling
	Closing
)

// State is what the page for choosing a backup depends on.
type State struct {
	// Dir is the backup directory, "" if none is chosen yet; ConfigErr is
	// why config.yaml beside the program couldn't be used.
	Dir       string
	ConfigErr error
	Runs      []opening.Run
	ListErr   error
	// Selected is the chosen run, -1 for none; Off are the folders the user
	// unticked in it.
	Selected int
	Off      map[naming.BackupEntry]bool
	// Driver is why WinFsp can't be used, nil if it can.
	Driver error
	// Letters are the free drive letters.
	Letters []string
	Work    Work
	// Step is how far the opening has come.
	Step opening.Step
	// OpenErr is why the last attempt to open a backup failed.
	OpenErr error
}

// Notice is a line with an icon.
type Notice struct {
	Text  string
	Tone  view.Tone
	Glyph view.Glyph
}

// RunRow is a line of the list of backups.
type RunRow struct{ When, Folders, Size, Note string }

// FolderRow is a line of the list of folders. Usable folders have a box to
// tick.
type FolderRow struct {
	Name, Kind, Size, Note string
	Usable, Ticked         bool
}

// Progress is a line over a bar. Fraction is from 0 to 1, or negative while
// nobody knows how long it takes.
type Progress struct {
	Text     string
	Fraction float64
}

// Choose is the page for choosing a backup.
type Choose struct {
	Dir     string
	Notices []Notice
	// Download offers the page of WinFsp.
	Download bool
	Runs     []RunRow
	// Empty is shown when there are no runs.
	Empty   string
	Folders []FolderRow
	// CanTick is whether there are boxes the user may tick.
	CanTick bool
	// Status is beside the buttons: what is going on, or what is missing.
	Status Notice
	// Progress is that of the opening; without a text there is none.
	Progress Progress
	CanOpen  bool
	// CanCancel shows Cancel; CanChange is false while the choice is fixed.
	CanCancel, CanChange bool
}

// ChooseOf words the page.
func ChooseOf(s State, now time.Time) Choose {
	busy := s.Work == Opening || s.Work == Cancelling
	c := Choose{Dir: s.Dir, CanCancel: s.Work == Opening, CanChange: !busy}
	if c.Dir == "" {
		c.Dir = noDirectory
	}
	c.Download, c.Notices = s.Driver != nil, notices(s, busy)
	for _, r := range s.Runs {
		c.Runs = append(c.Runs, runRow(r, now))
	}
	c.Empty = empty(s)
	ticked := 0
	if s.Selected >= 0 && s.Selected < len(s.Runs) {
		for _, set := range s.Runs[s.Selected].Sets {
			f := folderRow(set)
			f.Ticked = f.Usable && !s.Off[set.Entry]
			if f.Ticked {
				ticked++
			}
			c.CanTick = c.CanTick || f.Usable && c.CanChange
			c.Folders = append(c.Folders, f)
		}
	}
	c.Status = status(s, c.Folders, ticked)
	c.Progress = progress(s)
	c.CanOpen = !busy && c.Status.Text == "" && ticked > 0 && s.Driver == nil
	return c
}

// notices are the problems shown at the top of the page.
func notices(s State, busy bool) (list []Notice) {
	if s.Driver != nil {
		list = append(list, Notice{driverText(s.Driver), view.ToneError, view.GlyphError})
	}
	if s.ConfigErr != nil {
		list = append(list, Notice{fmt.Sprintf(configFailed, view.ErrorText(s.ConfigErr)), view.ToneWarning, view.GlyphWarning})
	}
	if s.ListErr != nil {
		list = append(list, Notice{view.ErrorText(s.ListErr), view.ToneError, view.GlyphError})
	}
	if s.OpenErr != nil && !busy {
		list = append(list, Notice{view.ErrorText(s.OpenErr), view.ToneError, view.GlyphError})
	}
	return list
}

// empty says why the list of backups is empty.
func empty(s State) string {
	switch {
	case s.Dir == "":
		return chooseDirectory
	case s.Work == Listing && len(s.Runs) == 0:
		return reading
	case s.ListErr == nil && len(s.Runs) == 0:
		return noBackups
	}
	return ""
}

// status says what goes on, or why the chosen backup can't be opened.
func status(s State, folders []FolderRow, ticked int) Notice {
	info := func(text string) Notice { return Notice{text, view.ToneSecondary, view.GlyphNone} }
	switch {
	case s.Work == Opening || s.Work == Cancelling:
		return Notice{} // Progress says it
	case s.Work == Closing:
		return info(closes)
	case s.Work == Listing && len(s.Runs) > 0:
		return info(reading)
	case s.Driver != nil || len(folders) == 0:
		return Notice{}
	case !slices.ContainsFunc(folders, func(f FolderRow) bool { return f.Usable }):
		return Notice{notUsable, view.ToneError, view.GlyphNone}
	case ticked == 0:
		return info(tickOne)
	case len(s.Letters) == 0:
		return Notice{noLetter, view.ToneError, view.GlyphNone}
	}
	return Notice{}
}

// progress says how far the opening has come.
func progress(s State) Progress {
	switch {
	case s.Work == Cancelling:
		return Progress{cancels, -1}
	case s.Work != Opening:
		return Progress{}
	}
	switch p := s.Step; p.Stage {
	case opening.Unlocking:
		return Progress{unlocks, -1}
	case opening.Reading:
		return Progress{fmt.Sprintf(readsLists, p.Folder, p.Index, p.Count), float64(p.Done) / float64(max(p.Total, 1))}
	case opening.Showing:
		return Progress{showsDrive, 1}
	}
	return Progress{finds, -1}
}

func driverText(err error) string {
	var outdated *winfsp.ErrOutdated
	switch {
	case errors.Is(err, winfsp.ErrMissing):
		return driverMissing
	case errors.As(err, &outdated):
		return fmt.Sprintf(driverOutdated, outdated.Major, outdated.Minor, winfsp.MinMajor, winfsp.MinMinor)
	}
	return fmt.Sprintf(driverFailed, err)
}

func runRow(r opening.Run, now time.Time) RunRow {
	row := RunRow{When: view.When(r.Created, now), Size: view.Size(r.Size())}
	if r.Incomplete {
		row.When = view.Day(r.Created, now)
	}
	var names []string
	bad := 0
	for _, s := range r.Sets {
		names = append(names, s.Entry.DirectoryName)
		if s.Err != nil {
			bad++
		}
	}
	row.Folders = strings.Join(names, ", ")
	switch {
	case bad == len(r.Sets):
		row.Note = runBad
	case bad > 0:
		row.Note = fmt.Sprintf(runPartlyBad, bad, len(r.Sets))
	}
	return row
}

func folderRow(s opening.Set) FolderRow {
	f := FolderRow{Name: s.Entry.DirectoryName, Kind: kindFull, Size: view.Size(s.Size), Usable: s.Err == nil}
	if s.Entry.IsDiff() {
		f.Kind = kindDiff
	}
	if s.Err != nil {
		message, remedy := problem.Split(s.Err)
		f.Note = strings.TrimSpace(message + " " + remedy)
	}
	return f
}

// Chosen lists the sets of the chosen run that are to be opened.
func (s State) Chosen() (sets []naming.BackupEntry) {
	if s.Selected < 0 || s.Selected >= len(s.Runs) {
		return nil
	}
	for _, set := range s.Runs[s.Selected].Sets {
		if set.Err == nil && !s.Off[set.Entry] {
			sets = append(sets, set.Entry)
		}
	}
	return sets
}

// TickAll ticks or unticks all folders of the chosen run.
func (s *State) TickAll(on bool) {
	s.Off = map[naming.BackupEntry]bool{}
	if on {
		return
	}
	for _, e := range s.Chosen() {
		s.Off[e] = true
	}
}

// DriveLabel names the drive after the time of the backup; Windows takes at
// most 32 characters and no colon in a file name made of it.
func DriveLabel(created time.Time) string { return created.Local().Format(driveLabel) }
