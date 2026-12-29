package gui

import (
	"context"
	"errors"
	"runtime/debug"

	"github.com/phsc84/mountsafe/internal/opening"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/view"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/screen"
	mounted "github.com/phsc84/mountsafe/internal/view"
	"github.com/phsc84/mountsafe/internal/winfsp"

	"github.com/phsc84/safekit/win32"
)

// browse lets the user choose the backup directory.
func (a *app) browse() {
	dir, ok, err := win32.PickFolder(a.hwnd, screen.PickDirectory, a.state.Dir)
	if err != nil {
		a.state.ListErr = err
		a.refresh()
		return
	}
	if ok {
		a.state.Dir, a.state.ConfigErr = dir, nil
		a.state.Runs, a.state.Selected = nil, -1
		if a.state.Work == screen.Listing {
			a.state.Work = screen.Idle // the other directory's list isn't waited for
		}
		a.list()
	}
}

// list reads the backup directory. The chosen run stays chosen.
func (a *app) list() {
	if a.state.Dir == "" || a.state.Work != screen.Idle || a.open != nil {
		return
	}
	a.listing++
	this, dir := a.listing, a.state.Dir
	before, had := a.selected()
	a.state.Work, a.state.ListErr = screen.Listing, nil
	a.refresh()
	a.work(func() func() {
		runs, err := opening.List(dir)
		return func() {
			if this != a.listing {
				return // the user has chosen another directory meanwhile
			}
			a.state.Work = screen.Idle
			a.state.Runs, a.state.ListErr, a.state.Selected = runs, err, -1
			for i, r := range runs {
				if had && r.Created.Equal(before.Created) && r.Incomplete == before.Incomplete {
					a.state.Selected = i
				}
			}
			if a.state.Selected < 0 {
				a.state.Off = nil
				if len(runs) > 0 {
					a.state.Selected = 0
				}
			}
			a.refresh()
		}
	})
}

// openChosen opens the ticked folders of the chosen run as a drive.
func (a *app) openChosen() {
	run, ok := a.selected()
	sets := a.state.Chosen()
	if !ok || len(sets) == 0 || a.state.Work != screen.Idle || a.open != nil || len(a.state.Letters) == 0 {
		return
	}
	letter := a.choose.chosenLetter()
	ctx, cancel := context.WithCancel(context.Background())
	bridge := flow.NewBridge(func(kind int) {
		if kind == flow.NoteQuestion {
			win32.PostMessage(a.hwnd, msgQuestion, 0, 0) //nolint:errcheck // fails only when the window is gone
		}
	})
	a.run = &attempt{bridge: bridge, cancel: cancel}
	a.forgetFailures()
	a.state.Work, a.state.Step, a.state.OpenErr = screen.Opening, opening.Step{}, nil
	a.refresh()

	dir := a.state.Dir
	page := screen.Opened{Created: run.Created, Dir: dir, Letter: letter}
	for _, e := range sets {
		page.Folders = append(page.Folders, e.DirectoryName)
	}
	a.work(func() func() {
		defer cancel()
		b, err := opening.Open(ctx, flow.NewUI(bridge, questions{a: a}), dir, sets, screen.DriveLabel(run.Created), a.readFailed, a.stepped)
		var d *winfsp.Drive
		if err == nil {
			if err = ctx.Err(); err == nil {
				d, err = winfsp.Mount(b.Tree, letter)
			}
			if err != nil {
				b.Close()
			}
		}
		return func() { a.openedOrNot(b, d, page, err) }
	})
}

// stepped notes how far the opening has come. It is called from the worker.
func (a *app) stepped(s opening.Step) {
	a.mu.Lock()
	a.step = s
	a.mu.Unlock()
	win32.PostMessage(a.hwnd, msgStep, 0, 0) //nolint:errcheck // fails only when the window is gone
}

// openedOrNot goes on after an attempt to open a backup.
func (a *app) openedOrNot(b *opening.Backup, d *winfsp.Drive, page screen.Opened, err error) {
	a.run = nil
	// Cancel can come while the drive is made, too late to stop that.
	cancelled := a.state.Work == screen.Cancelling
	a.state.Work = screen.Idle
	if err != nil {
		if !errors.Is(err, interact.ErrCancelled) && !errors.Is(err, context.Canceled) {
			a.state.OpenErr = openError(err, page.Letter)
		}
		a.refresh()
		a.focus()
		return
	}
	t := b.Tree
	page.Files, page.Size = t.Files(), t.Size()
	page.Skipped, page.Unnamed, page.Stale = t.Skipped, t.Unnamed, t.Stale
	a.open = &openBackup{backup: b, drive: d, page: page, closed: make(chan struct{})}
	go watch(d.Lost, a.open.closed, func() {
		win32.PostMessage(a.hwnd, msgLost, 0, 0) //nolint:errcheck // fails only when the window is gone
	})
	a.refresh()
	a.focus()
	if a.closing || cancelled { // a.closing: the window was closed while it opened
		a.closeNow()
		return
	}
	a.browseTo(page.Letter + `\`)
}

// watch calls gone if lost is closed before closed is. It must end with the
// backup: as long as it waits, the file list and the key stay in memory.
func watch(lost, closed <-chan struct{}, gone func()) {
	select {
	case <-lost:
		gone()
	case <-closed:
	}
}

func openError(err error, letter string) error {
	if errors.Is(err, winfsp.ErrLetterTaken) {
		return problem.Errorf("The drive letter %s is in use now.", letter).WithRemedy("Choose another one.")
	}
	return err
}

// cancel ends the opening.
func (a *app) cancel() {
	if a.run == nil || a.state.Work != screen.Opening {
		return
	}
	a.state.Work = screen.Cancelling
	a.run.cancel()
	a.run.bridge.Close()
	a.closeModal()
	a.refresh()
}

// readFailed notes a file that couldn't be read. It is called from the
// drive's threads.
func (a *app) readFailed(path string, err error) {
	a.mu.Lock()
	post := false
	if !a.failedPaths[path] {
		a.failedPaths[path] = true
		a.failed = append(a.failed, mounted.LeftOut{Path: path, Reason: view.ErrorText(err)})
		post = !a.failedPosted
		a.failedPosted = true
	}
	a.mu.Unlock()
	if post {
		win32.PostMessage(a.hwnd, msgFailed, 0, 0) //nolint:errcheck // fails only when the window is gone
	}
}

func (a *app) forgetFailures() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failed, a.failedPaths = nil, map[string]bool{}
}

func (a *app) failures() []mounted.LeftOut {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.failed[:len(a.failed):len(a.failed)]
}

// closeBackup removes the drive, after a question if files on it are open.
// It reports whether it does.
func (a *app) closeBackup() bool {
	if a.open == nil || a.state.Work != screen.Idle {
		return false
	}
	if q, ask := screen.CloseQuestion(a.open.page.Letter, a.open.drive.OpenFiles()); ask && !a.confirm(a.hwnd, q) {
		return false
	}
	if a.open == nil || a.state.Work != screen.Idle { // the drive was lost during the question
		return true
	}
	a.closeNow()
	return true
}

func (a *app) closeNow() {
	o := a.open
	a.state.Work, o.page.Work = screen.Closing, screen.Closing
	a.refresh()
	a.work(func() func() {
		o.drive.Close()
		o.backup.Close()
		close(o.closed)
		return func() {
			a.open = nil
			a.forgetFailures()
			a.state.Work = screen.Idle
			if !a.closing {
				a.list() // first, else Open is enabled for a moment and a click on it is lost
			}
			a.refresh()
			a.focus()
			a.opened.update(screen.Open{}) // it is hidden, but names files
			// Go can't overwrite the file names, but giving their memory back
			// to Windows now clears most of them (spec 7).
			go debug.FreeOSMemory()
		}
	})
}

// lost cleans up after the driver removed the drive by itself.
func (a *app) lost() {
	if a.open == nil || a.state.Work != screen.Idle {
		return
	}
	a.state.OpenErr = problem.Errorf("The drive %s disappeared: WinFsp stopped it.", a.open.page.Letter).WithRemedy("Open the backup again.")
	a.closeNow()
}
