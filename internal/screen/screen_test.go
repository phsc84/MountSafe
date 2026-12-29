package screen

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/opening"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	mounted "github.com/phsc84/mountsafe/internal/view"
	"github.com/phsc84/mountsafe/internal/winfsp"
)

var now = time.Date(2026, 12, 28, 20, 0, 0, 0, time.Local)

var (
	docs     = naming.BackupEntry{DirectoryName: "Documents", ChainID: "ABC123", Date: "2026-12-27", DiffNumber: 2}
	pictures = naming.BackupEntry{DirectoryName: "Pictures", ChainID: "XYZ789", Date: "2026-12-27"}
	broken   = problem.New("A part is missing.").WithRemedy("Look for it.")
)

// ready is a state in which Open works.
func ready() State {
	return State{
		Dir: `D:\Backups`, Letters: []string{"M:", "N:"}, Off: map[naming.BackupEntry]bool{},
		Runs: []opening.Run{
			{Created: now.Add(-25 * time.Hour), Sets: []opening.Set{{Entry: docs, Size: 1 << 20}, {Entry: pictures, Size: 3 << 20}}},
			{Created: now.Add(-49 * time.Hour), Sets: []opening.Set{{Entry: docs, Size: 1 << 20, Err: broken}, {Entry: pictures}}},
			{Created: now.Add(-73 * time.Hour), Incomplete: true, Sets: []opening.Set{{Entry: docs, Err: broken}}},
		},
	}
}

func TestChoose(t *testing.T) {
	t.Parallel()
	c := ChooseOf(ready(), now)
	if !c.CanOpen || !c.CanChange || c.CanCancel || c.Status.Text != "" || c.Empty != "" || len(c.Notices) != 0 || c.Download {
		t.Errorf("ready: %+v", c)
	}
	want := []RunRow{
		{"yesterday, 19:00", "Documents, Pictures", "4.0 MB", ""},
		{"Sat 26 Dec, 19:00", "Documents, Pictures", "1.0 MB", "1 of 2 folders can't be opened"},
		{"Fri 25 Dec", "Documents", "0 B", "Can't be opened"},
	}
	if !slices.Equal(c.Runs, want) {
		t.Errorf("runs: %q", c.Runs)
	}
	if f := []FolderRow{{"Documents", "Differential", "1.0 MB", "", true, true}, {"Pictures", "Full", "3.0 MB", "", true, true}}; !slices.Equal(c.Folders, f) {
		t.Errorf("folders: %+v", c.Folders)
	}
	s := ready()
	s.Selected = 1
	c = ChooseOf(s, now)
	if !c.CanOpen || c.Folders[0].Usable || c.Folders[0].Ticked || c.Folders[0].Note != "A part is missing. Look for it." {
		t.Errorf("one bad folder: %+v", c)
	}
}

// TestChooseStatus: every reason why Open doesn't work is named somewhere on
// the page.
func TestChooseStatus(t *testing.T) {
	t.Parallel()
	for what, test := range map[string]struct {
		change func(s *State)
		text   string // of the status, a notice or the empty list
	}{
		"nothing ticked":        {func(s *State) { s.Off = map[naming.BackupEntry]bool{docs: true, pictures: true} }, tickOne},
		"a bad run":             {func(s *State) { s.Selected = 2 }, notUsable},
		"no letter":             {func(s *State) { s.Letters = nil }, noLetter},
		"opening":               {func(s *State) { s.Work = Opening }, finds},
		"cancelling":            {func(s *State) { s.Work = Cancelling }, cancels},
		"closing":               {func(s *State) { s.Work = Closing }, closes},
		"reading again":         {func(s *State) { s.Work = Listing }, reading},
		"reading at first":      {func(s *State) { s.Work, s.Runs, s.Selected = Listing, nil, -1 }, reading},
		"no directory":          {func(s *State) { *s = State{Selected: -1} }, chooseDirectory},
		"no backups":            {func(s *State) { s.Runs, s.Selected = nil, -1 }, noBackups},
		"the directory is gone": {func(s *State) { s.Runs, s.Selected, s.ListErr = nil, -1, broken }, "A part is missing. Look for it."},
		"no WinFsp":             {func(s *State) { s.Driver = winfsp.ErrMissing }, driverMissing},
		"an old WinFsp":         {func(s *State) { s.Driver = &winfsp.ErrOutdated{Major: 2, Minor: 1} }, "WinFsp 2.1 is installed, but MountSafe needs 2.2"},
		"a broken WinFsp":       {func(s *State) { s.Driver = errors.New("no such file") }, "WinFsp can't be used: no such file."},
	} {
		s := ready()
		test.change(&s)
		c := ChooseOf(s, now)
		texts := c.Status.Text + "|" + c.Progress.Text + "|" + c.Empty
		for _, n := range c.Notices {
			texts += "|" + n.Text
		}
		if c.CanOpen || !strings.Contains(texts, test.text) {
			t.Errorf("%s: can open %v, texts %q", what, c.CanOpen, texts)
		}
		if c.Download != (s.Driver != nil) || c.CanCancel != (s.Work == Opening) || c.CanChange != (s.Work != Opening && s.Work != Cancelling) {
			t.Errorf("%s: %+v", what, c)
		}
	}
}

func TestProgress(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		work Work
		step opening.Step
		want Progress
	}{
		{Idle, opening.Step{Stage: opening.Unlocking}, Progress{}}, // left from the last time
		{Opening, opening.Step{}, Progress{finds, -1}},
		{Opening, opening.Step{Stage: opening.Unlocking}, Progress{unlocks, -1}},
		{Opening, opening.Step{Stage: opening.Reading, Folder: "Documents", Index: 2, Count: 4, Done: 25, Total: 100}, Progress{"Reading the file lists: Documents (2 of 4)…", 0.25}},
		{Opening, opening.Step{Stage: opening.Showing}, Progress{showsDrive, 1}},
		{Cancelling, opening.Step{Stage: opening.Reading}, Progress{cancels, -1}},
	} {
		s := ready()
		s.Work, s.Step = c.work, c.step
		if got := ChooseOf(s, now).Progress; got != c.want {
			t.Errorf("%v %+v: %+v", c.work, c.step, got)
		}
	}
}

// TestChooseNotices: a failed attempt and a config.yaml that can't be read
// are told, and don't keep the user from going on.
func TestChooseNotices(t *testing.T) {
	t.Parallel()
	s := ready()
	s.OpenErr, s.ConfigErr = broken, broken
	if c := ChooseOf(s, now); !c.CanOpen || len(c.Notices) != 2 {
		t.Errorf("%+v", c)
	}
	s.Work = Opening
	if c := ChooseOf(s, now); len(c.Notices) != 1 {
		t.Errorf("the old error is still there during the next attempt: %+v", c.Notices)
	}
}

func TestChosen(t *testing.T) {
	t.Parallel()
	s := ready()
	if got := s.Chosen(); !slices.Equal(got, []naming.BackupEntry{docs, pictures}) {
		t.Errorf("all: %v", got)
	}
	s.Off[docs] = true
	if got := s.Chosen(); !slices.Equal(got, []naming.BackupEntry{pictures}) {
		t.Errorf("one: %v", got)
	}
	s.Selected, s.Off = 1, nil
	if got := s.Chosen(); !slices.Equal(got, []naming.BackupEntry{pictures}) {
		t.Errorf("a bad set was chosen: %v", got)
	}
	for _, i := range []int{-1, 3} {
		if s.Selected = i; s.Chosen() != nil {
			t.Errorf("run %d", i)
		}
	}
}

// TestTickAll: a folder that can't be opened stays without a tick.
func TestTickAll(t *testing.T) {
	t.Parallel()
	for selected, usable := range []int{2, 1, 0} {
		s := ready()
		s.Selected = selected
		for _, on := range []bool{false, true, false} {
			s.TickAll(on)
			want := 0
			if on {
				want = usable
			}
			if got := len(s.Chosen()); got != want {
				t.Errorf("run %d, all %v: %d folders, want %d", selected, on, got, want)
			}
			c := ChooseOf(s, now)
			if c.CanTick != (usable > 0) || c.CanOpen != (want > 0) {
				t.Errorf("run %d, all %v: %+v", selected, on, c)
			}
		}
	}
	s := ready()
	s.Work = Opening
	if ChooseOf(s, now).CanTick {
		t.Error("the boxes can be ticked during an opening")
	}
	s = State{Selected: -1}
	s.TickAll(false)
	if len(s.Off) != 0 || ChooseOf(s, now).CanTick {
		t.Errorf("without a run: %+v", s)
	}
}

func TestRunsHeight(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ room, dragged, least, want int32 }{
		{500, 0, 90, 300}, // never dragged
		{500, 200, 90, 200},
		{500, 10, 90, 90},   // too far up
		{500, 499, 90, 410}, // too far down
		{200, 0, 90, 110},   // a small window
		{100, 0, 90, 50},    // too small for both
		{100, 300, 90, 50},
		{0, 300, 90, 0},
	} {
		if got := RunsHeight(c.room, c.dragged, c.least); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
}

func TestOpen(t *testing.T) {
	t.Parallel()
	o := Opened{Created: now.Add(-time.Hour), Letter: "M:", Folders: []string{"Documents", "Pictures"}, Files: 1234, Size: 5 << 30}
	v := OpenOf(o, now)
	if v.Title != "The backup is open on M:" || v.Line != "Backup of today, 19:00: Documents, Pictures (1,234 files, 5.0 GB)" || !v.CanClose || len(v.Notices) != 1 || len(v.Files) != 0 {
		t.Errorf("%+v", v)
	}
	one := []mounted.LeftOut{{Path: `\Documents\a`, Reason: "why"}}
	o.Failed, o.Skipped, o.Unnamed, o.Stale, o.Files = one, one, one, one, 1
	v = OpenOf(o, now)
	want := []FileRow{
		{`M:\Documents\a`, "Couldn't be read: why"}, {`M:\Documents\a`, "Not in the backup: why"},
		{`M:\Documents\a`, "Not on the drive: why"}, {`M:\Documents\a`, "Older version"},
	}
	if !slices.Equal(v.Files, want) || len(v.Notices) != 5 || !strings.Contains(v.Line, "(1 file,") {
		t.Errorf("one of each: %+v", v)
	}
	two := slices.Repeat(one, 2000)
	o.Failed, o.Skipped, o.Unnamed, o.Stale = two, two, two, two
	for _, n := range OpenOf(o, now).Notices[1:] {
		if !strings.HasPrefix(n.Text, "2,000 files") {
			t.Errorf("many: %q", n.Text)
		}
	}
	o.Work = Closing
	if v = OpenOf(o, now); v.CanClose || v.Status == "" {
		t.Errorf("closing: %+v", v)
	}
}

func TestCloseQuestion(t *testing.T) {
	t.Parallel()
	if _, ok := CloseQuestion("M:", nil); ok {
		t.Error("asked for nothing")
	}
	var open []string
	for i := range 7 {
		open = append(open, fmt.Sprintf(`\f%d`, 6-i))
	}
	for n, end := range map[int]string{5: "M:\\f6\n", 6: "and 1 more", 7: "and 2 more"} {
		q, ok := CloseQuestion("M:", open[:n])
		if !ok || !strings.Contains(q.Content, end) {
			t.Errorf("%d files: %q", n, q.Content)
		}
	}
	if q, _ := CloseQuestion("M:", open); !strings.Contains(q.Content, "M:\\f0\nM:\\f1\nM:\\f2\nM:\\f3\nM:\\f4\nand") {
		t.Errorf("order: %q", q.Content)
	}
}

func TestLetters(t *testing.T) {
	t.Parallel()
	for used, want := range map[uint32]string{
		0: "MNOPQRSTUVWXYZDEFGHIJKL",
		1<<('M'-'A') | 1<<('N'-'A') | 1<<('C'-'A') | 1<<('D'-'A'): "OPQRSTUVWXYZEFGHIJKL",
		1<<26 - 1: "",
	} {
		if got := strings.ReplaceAll(strings.Join(Letters(used), ""), ":", ""); got != want {
			t.Errorf("%b: %s", used, got)
		}
	}
}

func TestDriveLabel(t *testing.T) {
	t.Parallel()
	if l := DriveLabel(now); l != "Backup 2026-12-28 20.00" || len(l) > 32 {
		t.Errorf("%q", l)
	}
}

// TestAbout: the licence of WinFsp asks for this notice and a link.
func TestAbout(t *testing.T) {
	t.Parallel()
	title, text := AboutText("1.2.3")
	if title != "MountSafe 1.2.3" || !strings.Contains(text, "WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos") || !strings.Contains(text, WinFspPage) {
		t.Errorf("%q %q", title, text)
	}
}
