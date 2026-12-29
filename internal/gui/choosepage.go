package gui

import (
	"slices"

	"github.com/phsc84/mountsafe/internal/restoresafe/buildinfo"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/screen"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// Control IDs of the page; the GUI test finds the controls by them.
const (
	idBrowse = 201 + iota
	idRefresh
	idRuns
	idFolders
	idLetter
	idOpen
	idCancel
	idDownload
	idAbout
	idStatus
	idAll
	idNone
	idSplit
	idProgress
)

const (
	letterWidth = 70 // DIPs
	// minRows is the fewest rows a list shows, however the user drags.
	minRows   = 3
	barHeight = 8 // DIPs
)

// choosePage is the page to choose a backup.
type choosePage struct {
	a     *app
	t     *widget.Theme
	panel *widget.Panel
	shown screen.Choose
	// filling is set while the page changes its own lists.
	filling bool

	title, intro, dirLabel, dir, browse, refresh win32.HWND
	notices                                      *notices
	runsLabel, runs, empty, foldersLabel         win32.HWND
	all, none, folders, letterLabel, letter      win32.HWND
	open, cancel, status, about                  win32.HWND
	letters                                      []string
	// split is the bar between the two lists; runsTop is the top of the
	// upper one.
	split   *widget.Splitter
	runsTop int32
	// step and bar show how far an opening has come.
	step win32.HWND
	bar  *widget.ProgressBar
}

func newChoosePage(a *app, t *widget.Theme) (*choosePage, error) {
	pal := t.Palette
	panel, err := widget.NewPanel(t, a.hwnd, 0, widget.PanelStyle{Back: pal.Surface})
	if err != nil {
		return nil, err
	}
	p := &choosePage{a: a, t: t, panel: panel}
	p.title = panel.Label(screen.ChooseTitle, widget.TextTitle, pal.Text)
	p.intro = panel.Label(screen.ChooseIntro, widget.TextBody, pal.TextSecondary)
	p.dirLabel = panel.Label(screen.DirectoryName, widget.TextStrong, pal.Text)
	p.dir = panel.PathLabel(" ", widget.TextBody, pal.Text)
	p.browse = panel.Button(screen.ButtonBrowse, idBrowse)
	p.refresh = panel.Button(screen.ButtonRefresh, idRefresh)
	if p.notices, err = newNotices(t, panel.HWND(), p.command); err != nil {
		return nil, err
	}
	p.runsLabel = panel.Label(screen.RunsName, widget.TextStrong, pal.Text)
	p.runs = newList(t, panel, idRuns, screen.RunsName, screen.RunColumns, 2, 0)
	win32.ListSetupPlain(p.runs, false)
	p.empty = panel.Label(" ", widget.TextBody, pal.TextSecondary)
	if p.split, err = widget.NewSplitter(t, panel.HWND(), pal.Surface); err != nil {
		return nil, err
	}
	panel.Adopt(p.split.HWND())
	win32.SetControlID(p.split.HWND(), idSplit)
	p.split.OnMove = p.dragged
	p.foldersLabel = panel.Label(screen.FoldersName, widget.TextStrong, pal.Text)
	p.all = panel.AccessLinkButton(screen.ButtonAll, idAll)
	p.none = panel.AccessLinkButton(screen.ButtonNone, idNone)
	p.folders = newList(t, panel, idFolders, screen.FoldersName, screen.FolderColumns, 2, 0)
	win32.ListSetupPlain(p.folders, true)
	win32.ListEnableInfoTips(p.folders)
	p.step = panel.PathLabel(" ", widget.TextBody, pal.Text)
	if p.bar, err = widget.NewProgressBar(panel.HWND()); err != nil {
		return nil, err
	}
	panel.Adopt(p.bar.HWND())
	win32.SetControlID(p.bar.HWND(), idProgress)
	win32.SetAccessibleName(p.bar.HWND(), screen.ProgressName)
	p.about = panel.LinkButton(screen.ButtonAbout, idAbout)
	p.status = panel.Label(" ", widget.TextBody, pal.TextSecondary)
	win32.SetControlID(p.status, idStatus)
	p.letterLabel = panel.Label(screen.LetterName, widget.TextBody, pal.Text)
	p.letter = panel.Combo(idLetter)
	win32.SetAccessibleName(p.letter, screen.LetterName)
	p.cancel = panel.Button(screen.ButtonCancel, idCancel)
	p.open = panel.PrimaryButton(screen.ButtonOpen, idOpen)
	panel.OnCommand = p.command
	panel.OnNotify = p.notify
	return p, nil
}

func (p *choosePage) command(id, code uint16) {
	a := p.a
	if id == idLetter {
		if i := win32.ComboSelected(p.letter); code == win32.CBN_SELCHANGE && i >= 0 {
			a.letter = p.letters[i]
		}
		return
	}
	if code != win32.BN_CLICKED {
		return
	}
	switch id {
	case idBrowse:
		a.browse()
	case idRefresh:
		a.list()
	case idAll, idNone:
		a.state.TickAll(id == idAll)
		a.refresh()
	case idOpen:
		a.openChosen()
	case idCancel:
		a.cancel()
	case idDownload:
		a.browseTo(screen.DownloadPage)
	case idAbout:
		a.about(buildinfo.Version)
	}
}

func (p *choosePage) notify(hdr *win32.NMHdr) uintptr {
	if p.filling {
		return 0
	}
	switch hdr.HwndFrom {
	case p.runs:
		switch hdr.Code {
		case win32.LVN_ITEMCHANGED:
			n := win32.ListChangeOf(hdr)
			if n.Changed&win32.LVIF_STATE != 0 && n.NewState&win32.LVIS_SELECTED != 0 && n.OldState&win32.LVIS_SELECTED == 0 {
				p.a.selectRun(int(n.Item))
			}
		case win32.NM_DBLCLK:
			if p.shown.CanOpen && win32.ListSelected(p.runs) >= 0 {
				p.a.openChosen()
			}
		}
	case p.folders:
		switch hdr.Code {
		case win32.LVN_ITEMCHANGED:
			p.ticked()
		case win32.LVN_GETINFOTIP:
			tip := win32.ListInfoTipOf(hdr)
			if i := int(tip.Item); i >= 0 && i < len(p.shown.Folders) {
				tip.SetText(p.shown.Folders[i].Note)
			}
		}
	}
	return 0
}

// ticked takes over the boxes of the list of folders.
func (p *choosePage) ticked() {
	run, ok := p.a.selected()
	if !ok || len(run.Sets) != win32.ListItemCount(p.folders) {
		return
	}
	off, changed := map[naming.BackupEntry]bool{}, false
	for i, s := range run.Sets {
		if s.Err != nil {
			continue
		}
		off[s.Entry] = !win32.ListChecked(p.folders, i)
		changed = changed || off[s.Entry] != p.a.state.Off[s.Entry]
	}
	if changed {
		p.a.state.Off = off
		p.a.refresh()
	}
}

// update shows v.
func (p *choosePage) update(v screen.Choose) {
	p.filling = true
	defer func() { p.filling = false }()
	old := p.shown
	p.shown = v
	setText(p.dir, v.Dir)
	download := ""
	if v.Download {
		download = screen.ButtonDownload
	}
	p.notices.set(v.Notices, download, idDownload)

	if !slices.Equal(v.Runs, old.Runs) {
		win32.ListClear(p.runs)
		for i, r := range v.Runs {
			win32.ListAddItem(p.runs, r.When, uintptr(i))
			for c, text := range []string{r.Folders, r.Size, r.Note} {
				win32.ListSetText(p.runs, i, c+1, text)
			}
		}
	}
	if s := p.a.state.Selected; s >= 0 && s < len(v.Runs) && win32.ListSelected(p.runs) != s {
		win32.ListSelect(p.runs, s)
	}
	setText(p.empty, v.Empty)

	if !slices.Equal(v.Folders, old.Folders) {
		p.fillFolders(v.Folders, old.Folders)
	}
	if l := p.a.state.Letters; !slices.Equal(l, p.letters) {
		p.letters = l
		win32.ComboSet(p.letter, l, max(slices.Index(l, p.a.letter), 0))
	}
	setText(p.status, v.Status.Text)
	p.panel.SetColor(p.status, toneColor(p.t.Palette, v.Status.Tone))

	setText(p.step, v.Progress.Text)
	p.bar.Set(v.Progress.Fraction)

	// The focus must not stay on a control that is disabled now.
	if f := win32.Focus(); f == p.open && !v.CanOpen || f == p.cancel && !v.CanCancel || (f == p.all || f == p.none) && !v.CanTick {
		win32.SetFocus(p.runs)
	}
	win32.Enable(p.open, v.CanOpen)
	win32.SetVisible(p.cancel, v.CanCancel)
	win32.Enable(p.cancel, v.CanCancel)
	win32.Enable(p.all, v.CanTick)
	win32.Enable(p.none, v.CanTick)
	for _, h := range []win32.HWND{p.browse, p.refresh, p.runs, p.folders, p.letter} {
		win32.Enable(h, v.CanChange)
	}
	if v.CanCancel && !old.CanCancel {
		win32.SetFocus(p.cancel)
	}
}

// fillFolders shows the folders; when only the boxes changed, the rows stay.
func (p *choosePage) fillFolders(rows, old []screen.FolderRow) {
	same := slices.EqualFunc(rows, old, func(a, b screen.FolderRow) bool {
		a.Ticked, b.Ticked = false, false
		return a == b
	})
	if !same {
		win32.ListClear(p.folders)
	}
	for i, f := range rows {
		if !same {
			win32.ListAddItem(p.folders, f.Name, uintptr(i))
			for c, text := range []string{f.Kind, f.Size, f.Note} {
				win32.ListSetText(p.folders, i, c+1, text)
			}
		}
		if !f.Usable {
			win32.ListHideCheck(p.folders, i)
		} else if win32.ListChecked(p.folders, i) != f.Ticked {
			win32.ListSetChecked(p.folders, i, f.Ticked)
		}
	}
}

// chosenLetter is the letter for the drive.
func (p *choosePage) chosenLetter() string {
	return p.letters[max(win32.ComboSelected(p.letter), 0)]
}

func (p *choosePage) layout() {
	t, s := p.t, p.t.Scale
	a := widget.NewArea(s, win32.ClientRect(p.panel.HWND()))
	a.Inset(widget.ContentPaddingX, widget.ContentPaddingY, widget.ContentPaddingX, widget.ContentPaddingY)
	win32.SetWindowPos(p.title, a.Top(titleHeight))
	win32.SetWindowPos(p.intro, a.Top(labelHeight))
	a.Top(bigGap)

	win32.SetWindowPos(p.dirLabel, a.Top(labelHeight))
	row := widget.NewArea(s, a.Top(widget.ButtonHeight))
	win32.SetWindowPos(p.refresh, row.RightPx(buttonWidth(t, p.refresh)))
	row.Right(gap)
	win32.SetWindowPos(p.browse, row.RightPx(buttonWidth(t, p.browse)))
	row.Right(gap)
	win32.SetWindowPos(p.dir, middle(s, row.Rest(), labelHeight))
	a.Top(gap)
	p.notices.place(&a)

	row = widget.NewArea(s, a.Bottom(widget.ButtonHeight))
	win32.SetWindowPos(p.open, row.RightPx(buttonWidth(t, p.open)))
	row.Right(gap)
	if p.shown.CanCancel {
		win32.SetWindowPos(p.cancel, row.RightPx(buttonWidth(t, p.cancel)))
		row.Right(gap)
	}
	// A drop-down list takes the height of its open list.
	box := row.Right(letterWidth)
	box.Bottom = box.Top + s.Px(300)
	box.Top += s.Px(1)
	win32.SetWindowPos(p.letter, box)
	row.Right(gap)
	w, _ := t.Fonts.Measure(screen.LetterName, widget.TextBody)
	win32.SetWindowPos(p.letterLabel, middle(s, row.RightPx(w+s.Px(2)), labelHeight))
	row.Right(bigGap)
	win32.SetWindowPos(p.about, middle(s, row.Left(s.Dip(linkWidth(t, screen.ButtonAbout))), labelHeight))
	row.Left(gap)
	win32.SetWindowPos(p.status, middle(s, row.Rest(), labelHeight))
	a.Bottom(bigGap)

	working := p.shown.Progress.Text != ""
	win32.SetVisible(p.step, working)
	win32.SetVisible(p.bar.HWND(), working)
	if working {
		win32.SetWindowPos(p.bar.HWND(), a.Bottom(barHeight))
		a.Bottom(gap / 2)
		win32.SetWindowPos(p.step, a.Bottom(labelHeight))
		a.Bottom(gap)
	}
	p.layoutLists(a)
}

// layoutLists shares the area between the two lists, with the splitter
// between them.
func (p *choosePage) layoutLists(a widget.Area) {
	t, s := p.t, p.t.Scale
	empty := p.shown.Empty != ""
	for _, h := range []win32.HWND{p.runs, p.split.HWND(), p.foldersLabel, p.all, p.none, p.folders} {
		win32.SetVisible(h, !empty)
	}
	win32.SetVisible(p.empty, empty)
	win32.SetWindowPos(p.runsLabel, a.Top(labelHeight))
	if empty {
		win32.SetWindowPos(p.empty, a.Top(labelHeight))
		return
	}
	p.runsTop = a.R.Top
	room := a.Height() - s.Px(widget.SplitterHeight) - s.Px(labelHeight)
	least := win32.ListViewHeight(p.runs, minRows) + 2*win32.SystemMetric(win32.SM_CXBORDER, uint32(s))
	win32.SetWindowPos(p.runs, a.TopPx(screen.RunsHeight(room, s.Px(p.a.runsHeight), least)))
	win32.SetWindowPos(p.split.HWND(), a.Top(widget.SplitterHeight))
	row := widget.NewArea(s, a.Top(labelHeight))
	win32.SetWindowPos(p.none, row.RightPx(accessLinkWidth(t, screen.ButtonNone)))
	row.Right(gap)
	win32.SetWindowPos(p.all, row.RightPx(accessLinkWidth(t, screen.ButtonAll)))
	row.Right(gap)
	win32.SetWindowPos(p.foldersLabel, row.Rest())
	win32.SetWindowPos(p.folders, a.Rest())
	fitColumns(t, p.runs, []int32{150, 0, 80, 0}, []int32{0, 3, 0, 2})
	fitColumns(t, p.folders, []int32{0, 90, 80, 0}, []int32{2, 0, 0, 3})
}

// dragged lays the lists out for the splitter's new top.
func (p *choosePage) dragged(top int32) {
	s := p.t.Scale
	p.a.runsHeight = max(s.Dip(top-p.runsTop), 1)
	p.layout()
	p.a.runsHeight = s.Dip(win32.WindowRect(p.runs).Height()) // as far as it got
}

// middle is the middle of r, dip high.
func middle(s widget.Scale, r win32.Rect, dip int32) win32.Rect {
	h := s.Px(dip)
	r.Top += (r.Height() - h) / 2
	r.Bottom = r.Top + h
	return r
}

// setText changes a text only if it differs, so that nothing flickers.
func setText(h win32.HWND, text string) {
	if win32.Text(h) != text {
		win32.SetText(h, text)
		win32.Invalidate(h)
	}
}
