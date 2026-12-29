package gui

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/phsc84/mountsafe/internal/opening"
	"github.com/phsc84/mountsafe/internal/restoresafe/buildinfo"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/view"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/screen"
	mounted "github.com/phsc84/mountsafe/internal/view"
	"github.com/phsc84/mountsafe/internal/winfsp"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
	"golang.org/x/sys/windows"
)

// Options configure the window.
type Options struct {
	// Dir is the backup directory from the config.yaml beside the program,
	// "" without one; ConfigErr is why it couldn't be used.
	Dir       string
	ConfigErr error
}

const (
	windowClass   = "MountSafeMainWindow"
	windowStyle   = win32.WS_OVERLAPPEDWINDOW | win32.WS_CLIPCHILDREN
	windowExStyle = win32.WS_EX_CONTROLPARENT
	appIconID     = 1 // safekit docs/SPEC-winres.md

	windowWidth, windowHeight       = 780, 640 // DIPs
	windowMinWidth, windowMinHeight = 640, 560
)

// Messages the window posts to itself.
const (
	msgWorked   = win32.WM_APP + 1 // a worker has finished
	msgQuestion = win32.WM_APP + 2 // the opening has a question
	msgFailed   = win32.WM_APP + 3 // a file couldn't be read
	msgLost     = win32.WM_APP + 4 // the drive is gone
	msgStep     = win32.WM_APP + 5 // the opening has come further
)

// app is the window. Everything but mu's fields belongs to its thread.
type app struct {
	hwnd  win32.HWND
	dpi   uint32
	theme *widget.Theme
	// credential is the open dialog for a password or code, if any.
	credential *credentialDialog

	choose *choosePage
	opened *openPage

	state screen.State
	// letter is the drive letter the user chose, "" for the first free one.
	letter string
	// runsHeight is the height in DIPs the user dragged the list of backups
	// to, 0 until then. It outlives a new choosePage.
	runsHeight int32
	run        *attempt
	open       *openBackup
	// closing is set when the window closes as soon as the work is done.
	closing bool
	// listing counts the readings of the backup directory; only the last
	// one counts.
	listing int

	mu     sync.Mutex
	done   []func()          // what goes on after the workers
	failed []mounted.LeftOut // files that couldn't be read
	step   opening.Step      // how far the opening has come
	// failedPaths are those in failed, so that each is listed once.
	failedPaths map[string]bool
	// failedPosted is set while a msgFailed is on its way: thousands of files
	// can fail at once, and one message shows them all.
	failedPosted bool
}

// attempt is the opening of a backup under way.
type attempt struct {
	bridge *flow.Bridge
	cancel context.CancelFunc
}

// openBackup is the open backup.
type openBackup struct {
	backup *opening.Backup
	drive  *winfsp.Drive
	page   screen.Opened
	closed chan struct{} // closed with the drive
}

// Run shows the window until it is closed. It has to be called from the main
// goroutine.
func Run(o Options) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := win32.InitCommonControls(); err != nil {
		return err
	}
	if err := win32.InitCOM(); err != nil {
		return err
	}
	a := &app{state: screen.State{Dir: o.Dir, ConfigErr: o.ConfigErr, Selected: -1}}
	a.state.Driver = winfsp.Check()
	if err := a.createWindow(); err != nil {
		return err
	}
	a.list()

	var msg win32.Msg
	for {
		more, err := win32.GetMessage(&msg)
		if err != nil {
			return err
		}
		if !more {
			return nil
		}
		if msg.Message == win32.WM_KEYDOWN && msg.WParam == win32.VK_F5 {
			a.list()
			continue
		}
		if !win32.IsDialogMessage(a.hwnd, &msg) {
			win32.TranslateAndDispatch(&msg)
		}
	}
}

// ShowError shows an error that keeps the window from opening.
func ShowError(err error) {
	win32.MessageBox(0, view.ErrorText(err), screen.Title, win32.MB_OK|win32.MB_ICONERROR)
}

func (a *app) createWindow() error {
	work, dpi := win32.CursorMonitor()
	s := widget.Scale(dpi)
	wc := win32.WndClassEx{
		Icon:   win32.LoadIcon(appIconID, win32.SystemMetric(win32.SM_CXICON, dpi)),
		IconSm: win32.LoadIcon(appIconID, win32.SystemMetric(win32.SM_CXSMICON, dpi)),
	}
	if err := registerClass(wc, windowClass); err != nil {
		return err
	}
	frame := win32.WindowRectForClient(win32.Rect{Right: s.Px(windowWidth), Bottom: s.Px(windowHeight)}, windowStyle, windowExStyle, dpi)
	w, h := min(frame.Width(), work.Width()), min(frame.Height(), work.Height())
	hwnd, err := win32.CreateWindow(windowExStyle, windowClass, screen.Title, windowStyle,
		work.Left+(work.Width()-w)/2, work.Top+(work.Height()-h)/2, w, h, 0, 0)
	if err != nil {
		return err
	}
	a.hwnd = hwnd
	addWindow(hwnd, a)
	a.dpi = win32.DpiForWindow(hwnd)
	yubikey.SetParentWindow(uintptr(hwnd))
	if err := a.build(); err != nil {
		return err
	}
	win32.ShowWindow(hwnd, win32.SW_SHOWNORMAL)
	a.focus()
	return nil
}

// build creates the pages in the current colors and size; pages that are
// there already are replaced.
func (a *app) build() error {
	fonts, err := widget.NewFonts(widget.Scale(a.dpi))
	if err != nil {
		return err
	}
	old := a.theme
	theme := &widget.Theme{Palette: widget.CurrentPalette(), Fonts: fonts, Scale: widget.Scale(a.dpi)}
	choose, err := newChoosePage(a, theme)
	if err != nil {
		return err
	}
	opened, err := newOpenPage(a, theme)
	if err != nil {
		return err
	}
	if old != nil {
		a.choose.panel.Destroy()
		a.opened.panel.Destroy()
		old.Fonts.Close()
	}
	a.theme, a.choose, a.opened = theme, choose, opened
	a.refresh()
	return nil
}

// refresh shows the page of the current state.
func (a *app) refresh() {
	if a.open != nil {
		a.open.page.Failed = a.failures()
		a.opened.update(screen.OpenOf(a.open.page, time.Now()))
	} else {
		a.state.Letters = freeLetters()
		a.choose.update(screen.ChooseOf(a.state, time.Now()))
	}
	a.choose.panel.Show(a.open == nil)
	a.opened.panel.Show(a.open != nil)
	a.layout()
}

func (a *app) layout() {
	if a.choose == nil || a.opened == nil {
		return
	}
	r := win32.ClientRect(a.hwnd)
	if a.open != nil {
		win32.SetWindowPos(a.opened.panel.HWND(), r)
		a.opened.layout()
	} else {
		win32.SetWindowPos(a.choose.panel.HWND(), r)
		a.choose.layout()
	}
}

// focus puts the keyboard where the user goes on.
func (a *app) focus() {
	switch {
	case a.open != nil:
		win32.SetFocus(a.opened.show)
	case a.state.Dir == "":
		win32.SetFocus(a.choose.browse)
	default:
		win32.SetFocus(a.choose.runs)
	}
}

// work runs f beside the window. What f returns runs on the window's thread
// afterwards.
func (a *app) work(f func() (then func())) {
	go func() {
		then := f()
		a.mu.Lock()
		a.done = append(a.done, then)
		a.mu.Unlock()
		win32.PostMessage(a.hwnd, msgWorked, 0, 0) //nolint:errcheck // fails only when the window is gone
	}()
}

func (a *app) worked() {
	a.mu.Lock()
	done := a.done
	a.done = nil
	a.mu.Unlock()
	for _, f := range done {
		f()
	}
	a.closeIfDone()
}

// closeIfDone closes the window once nothing is open or under way any more.
func (a *app) closeIfDone() {
	if a.closing && a.state.Work == screen.Idle && a.open == nil {
		win32.DestroyWindow(a.hwnd)
	}
}

func (a *app) message(hwnd win32.HWND, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case msgWorked, msgQuestion, msgFailed, msgLost, msgStep:
		a.heard(msg)
	case win32.WM_GETMINMAXINFO:
		s := widget.Scale(win32.DpiForWindow(hwnd))
		r := win32.WindowRectForClient(win32.Rect{Right: s.Px(windowMinWidth), Bottom: s.Px(windowMinHeight)}, windowStyle, windowExStyle, uint32(s))
		win32.MinMaxInfoParam(lparam).MinTrackSize = win32.Point{X: r.Width(), Y: r.Height()}
	case win32.WM_SIZE:
		a.layout()
	case win32.WM_DPICHANGED:
		a.dpi = uint32(win32.HiWord(wparam))
		win32.SetWindowPos(hwnd, *win32.RectParam(lparam))
		a.build() //nolint:errcheck // the pages stay as they were
	case win32.WM_SETTINGCHANGE, win32.WM_SYSCOLORCHANGE:
		a.paletteChanged()
		return win32.DefWindowProc(hwnd, msg, wparam, lparam)
	case win32.WM_ACTIVATEAPP:
		if wparam != 0 && a.state.Driver != nil && a.open == nil {
			// Perhaps the user has installed WinFsp meanwhile.
			a.state.Driver = winfsp.Check()
			a.refresh()
		}
	case win32.WM_COMMAND: // Enter and Esc, from the dialog manager
		a.key(win32.LoWord(wparam))
	case win32.WM_CLOSE:
		a.close()
	case win32.WM_DESTROY:
		delete(handlers, hwnd)
		win32.PostQuitMessage(0)
	default:
		return win32.DefWindowProc(hwnd, msg, wparam, lparam)
	}
	return 0
}

// heard handles the messages other goroutines of MountSafe send.
func (a *app) heard(msg uint32) {
	switch msg {
	case msgWorked:
		a.worked()
	case msgQuestion:
		if a.run != nil {
			a.run.bridge.ShowNext()
		}
	case msgFailed:
		a.mu.Lock()
		a.failedPosted = false
		a.mu.Unlock()
		if a.open != nil {
			a.refresh()
		}
	case msgLost:
		a.lost()
	case msgStep:
		if a.state.Work == screen.Opening {
			a.mu.Lock()
			a.state.Step = a.step
			a.mu.Unlock()
			a.refresh()
		}
	}
}

// key handles Enter and Esc.
func (a *app) key(id uint16) {
	switch id {
	case win32.IDOK:
		if a.open == nil && a.choose.shown.CanOpen {
			a.openChosen()
		}
	case win32.IDCANCEL:
		a.cancel()
	}
}

// paletteChanged follows a change between light and high contrast.
func (a *app) paletteChanged() {
	if a.theme == nil || widget.CurrentPalette() == a.theme.Palette {
		return
	}
	for hwnd := range handlers {
		applyFrame(hwnd)
	}
	a.build() //nolint:errcheck // the pages stay as they were
}

// close closes the window, and first what is open.
func (a *app) close() {
	switch {
	case a.open != nil && a.state.Work == screen.Idle:
		if a.closeBackup() {
			a.closing = true
			a.closeIfDone()
		}
	case a.state.Work == screen.Opening, a.state.Work == screen.Cancelling, a.state.Work == screen.Closing:
		a.closing = true
		a.cancel()
	default:
		win32.DestroyWindow(a.hwnd)
	}
}

// dialogOwner is the window the dialogs belong to.
func (a *app) dialogOwner() win32.HWND { return a.hwnd }

// browseTo opens a web page or folder.
func (a *app) browseTo(target string) {
	if err := win32.ShellOpen(a.hwnd, target); err != nil {
		win32.MessageBox(a.hwnd, target+"\n\n"+err.Error(), screen.Title, win32.MB_OK|win32.MB_ICONERROR)
	}
}

// about shows the version and the notice of WinFsp (spec 3, MS-10).
func (a *app) about() {
	const page = 101
	instruction, content := screen.AboutText(buildinfo.Version)
	button, _ := a.taskDialog(a.hwnd, win32.TaskDialog{
		Instruction: instruction, Content: content,
		Buttons: []win32.TaskButton{{ID: page, Text: screen.ButtonWinFsp}, {ID: win32.IDCANCEL, Text: screen.ButtonOK}},
		Default: win32.IDCANCEL,
	})
	if button == page {
		a.browseTo(screen.WinFspPage)
	}
}

// freeLetters are the letters no drive has, and no network drive that is
// only disconnected at the moment: Windows would give it back its letter.
func freeLetters() []string {
	used, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	return screen.Letters(used | rememberedDrives())
}

// selected is the chosen run; ok is false if there is none.
func (a *app) selected() (r opening.Run, ok bool) {
	if i := a.state.Selected; i >= 0 && i < len(a.state.Runs) {
		return a.state.Runs[i], true
	}
	return r, false
}

// selectRun chooses run i with all its folders.
func (a *app) selectRun(i int) {
	if i == a.state.Selected {
		return
	}
	a.state.Selected, a.state.Off, a.state.OpenErr = i, map[naming.BackupEntry]bool{}, nil
	a.refresh()
}
