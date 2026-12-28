package gui

import (
	"slices"

	"github.com/phsc84/mountsafe/internal/restoresafe/buildinfo"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/view"
	"github.com/phsc84/mountsafe/internal/screen"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// Control IDs of the page.
const (
	idShow = 301 + iota
	idClose
	idFiles
	idOpenTitle
	idOpenAbout
)

// openPage is the page while a backup is open.
type openPage struct {
	a     *app
	t     *widget.Theme
	panel *widget.Panel
	shown screen.Open

	icon                      *widget.Icon
	title, line, show, close  win32.HWND
	status, filesLabel, files win32.HWND
	about                     win32.HWND
	notices                   *notices
}

func newOpenPage(a *app, t *widget.Theme) (*openPage, error) {
	pal := t.Palette
	panel, err := widget.NewPanel(t, a.hwnd, 0, widget.PanelStyle{Back: pal.Surface})
	if err != nil {
		return nil, err
	}
	p := &openPage{a: a, t: t, panel: panel}
	if p.icon, err = widget.NewIcon(t, panel.HWND(), pal.Surface, widget.TextIcon); err != nil {
		return nil, err
	}
	panel.Adopt(p.icon.HWND())
	fore, circle := heroColors(pal, view.ToneSuccess)
	p.icon.Set(glyphOf(view.GlyphDrive), fore, circle, "")
	p.title = panel.Label(" ", widget.TextHero, pal.Text)
	win32.SetControlID(p.title, idOpenTitle)
	p.line = panel.Label(" ", widget.TextBody, pal.TextSecondary)
	p.show = panel.PrimaryButton(screen.ButtonShow, idShow)
	p.close = panel.Button(screen.ButtonClose, idClose)
	p.status = panel.Label(" ", widget.TextBody, pal.TextSecondary)
	if p.notices, err = newNotices(t, panel.HWND(), nil); err != nil {
		return nil, err
	}
	p.filesLabel = panel.Label(screen.FilesName, widget.TextStrong, pal.Text)
	p.files = newList(t, panel, idFiles, screen.FilesName, screen.FileColumns, -1, win32.LVS_OWNERDATA)
	win32.ListSetupPlain(p.files, false)
	p.about = panel.LinkButton(screen.ButtonAbout, idOpenAbout)
	panel.OnCommand = p.command
	panel.OnNotify = p.notify
	return p, nil
}

func (p *openPage) command(id, code uint16) {
	if code != win32.BN_CLICKED || p.a.open == nil {
		return
	}
	switch id {
	case idShow:
		p.a.browseTo(p.a.open.page.Letter + `\`)
	case idClose:
		p.a.closeBackup()
	case idOpenAbout:
		p.a.about(buildinfo.Version)
	}
}

// notify gives the list its texts: it may be long, and asks for what it
// shows.
func (p *openPage) notify(hdr *win32.NMHdr) uintptr {
	if hdr.HwndFrom != p.files || hdr.Code != win32.LVN_GETDISPINFO {
		return 0
	}
	d := win32.ListDispInfoOf(hdr)
	if row, col, ok := d.Cell(); ok && row >= 0 && row < len(p.shown.Files) {
		f := p.shown.Files[row]
		d.SetText([]string{f.Path, f.What}[min(max(col, 0), 1)])
	}
	return 0
}

// update shows v.
func (p *openPage) update(v screen.Open) {
	old := p.shown
	p.shown = v
	setText(p.title, v.Title)
	setText(p.line, v.Line)
	setText(p.status, v.Status)
	p.notices.set(v.Notices, "", 0)
	if !slices.Equal(v.Files, old.Files) {
		win32.ListSetCount(p.files, len(v.Files))
		win32.Invalidate(p.files)
	}
	win32.Enable(p.show, v.CanClose)
	win32.Enable(p.close, v.CanClose)
}

func (p *openPage) layout() {
	t, s := p.t, p.t.Scale
	a := widget.NewArea(s, win32.ClientRect(p.panel.HWND()))
	a.Inset(widget.ContentPaddingX, widget.ContentPaddingY, widget.ContentPaddingX, widget.ContentPaddingY)
	head := widget.NewArea(s, a.Top(widget.HeroIconSize))
	win32.SetWindowPos(p.icon.HWND(), head.Left(widget.HeroIconSize))
	head.Left(bigGap)
	win32.SetWindowPos(p.title, head.Top(titleHeight))
	win32.SetWindowPos(p.line, head.Top(labelHeight))
	a.Top(bigGap)
	row := widget.NewArea(s, a.Top(widget.ButtonHeight))
	win32.SetWindowPos(p.show, row.Left(s.Dip(buttonWidth(t, p.show))))
	row.Left(gap)
	win32.SetWindowPos(p.close, row.Left(s.Dip(buttonWidth(t, p.close))))
	row.Left(bigGap)
	win32.SetWindowPos(p.status, middle(s, row.Rest(), labelHeight))
	a.Top(bigGap)
	p.notices.place(&a)
	w, _ := t.Fonts.Measure(screen.ButtonAbout, widget.TextBody)
	about := widget.NewArea(s, a.Bottom(widget.ButtonHeight))
	win32.SetWindowPos(p.about, middle(s, about.Left(s.Dip(w)+2), labelHeight))
	a.Bottom(gap)
	win32.SetWindowPos(p.filesLabel, a.Top(labelHeight))
	win32.SetWindowPos(p.files, a.Rest())
	some := len(p.shown.Files) > 0
	win32.SetVisible(p.filesLabel, some)
	win32.SetVisible(p.files, some)
	fitColumns(t, p.files, []int32{0, 0}, []int32{3, 2})
}
