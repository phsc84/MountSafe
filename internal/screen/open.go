package screen

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/gui/view"
	mounted "github.com/phsc84/mountsafe/internal/view"
)

// Opened is what the page of an open backup depends on.
type Opened struct {
	Created time.Time
	Dir     string
	Letter  string
	Folders []string
	Files   int
	Size    int64

	Skipped, Unnamed, Stale []mounted.LeftOut
	// Failed are the files that couldn't be read, with the reason.
	Failed []mounted.LeftOut
	Work   Work
}

// FileRow is a line of the list of files to know about.
type FileRow struct{ Path, What string }

// Open is the page of an open backup.
type Open struct {
	Title, Line string
	Notices     []Notice
	Files       []FileRow
	// Status is beside the buttons.
	Status   string
	CanClose bool
}

// OpenOf words the page.
func OpenOf(o Opened, now time.Time) Open {
	v := Open{
		Title:    fmt.Sprintf(openTitle, o.Letter),
		Line:     fmt.Sprintf(openLine, view.When(o.Created, now), strings.Join(o.Folders, ", "), count(o.Files, oneFile, manyFiles), view.Size(o.Size)),
		CanClose: o.Work == Idle,
	}
	if o.Work == Closing {
		v.Status = closes
	}
	v.Notices = append(v.Notices, Notice{protects, view.ToneNeutral, view.GlyphInfo})
	if n := len(o.Failed); n > 0 {
		v.Notices = append(v.Notices, Notice{count(n, failedOne, failedMany), view.ToneError, view.GlyphError})
	}
	if n := len(o.Skipped); n > 0 {
		v.Notices = append(v.Notices, Notice{count(n, skippedOne, skippedMany), view.ToneWarning, view.GlyphWarning})
	}
	if n := len(o.Unnamed); n > 0 {
		v.Notices = append(v.Notices, Notice{count(n, unnamedOne, unnamedMany), view.ToneWarning, view.GlyphWarning})
	}
	if n := len(o.Stale); n > 0 {
		v.Notices = append(v.Notices, Notice{count(n, staleOne, staleMany), view.ToneWarning, view.GlyphWarning})
	}
	add := func(files []mounted.LeftOut, what func(reason string) string) {
		for _, f := range files {
			v.Files = append(v.Files, FileRow{o.Letter + f.Path, what(f.Reason)})
		}
	}
	add(o.Failed, func(r string) string { return fmt.Sprintf(whatFailed, r) })
	add(o.Skipped, func(r string) string { return fmt.Sprintf(whatSkipped, r) })
	add(o.Unnamed, func(r string) string { return fmt.Sprintf(whatUnnamed, r) })
	add(o.Stale, func(string) string { return whatStale })
	return v
}

func count(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf(many, view.Count(n))
}

// shownFiles is how many open files the question before closing names.
const shownFiles = 5

// CloseQuestion asks before a drive disappears on which files are open;
// ok is false if there is nothing to ask.
func CloseQuestion(letter string, open []string) (c view.Confirm, ok bool) {
	if len(open) == 0 {
		return view.Confirm{}, false
	}
	open = slices.Sorted(slices.Values(open))
	var lines []string
	for _, p := range open[:min(len(open), shownFiles)] {
		lines = append(lines, letter+p)
	}
	if more := len(open) - shownFiles; more > 0 {
		lines = append(lines, count(more, moreFile, moreFiles))
	}
	return view.Confirm{
		Instruction: closeTitle,
		Content:     fmt.Sprintf(closeText, strings.Join(lines, "\n")),
		Yes:         closeYes, No: closeNo,
	}, true
}

// AboutText is the text of About, with the notice the licence of WinFsp asks
// for (spec 3, MS-10).
func AboutText(version string) (instruction, content string) {
	return "MountSafe " + version, aboutText
}
