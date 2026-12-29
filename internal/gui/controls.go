package gui

import (
	"slices"
	"strings"

	"github.com/phsc84/mountsafe/internal/screen"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// Sizes in DIPs, those of the copied files among them.
const (
	iconWidth      = 22
	linkPadding    = 12
	buttonPadding  = 24
	minButtonWidth = 88
	titleHeight    = 30
	labelHeight    = 20
	gap            = 8
	bigGap         = 14
)

// glyphUp is the arrow of a copied file.
var glyphUp = widget.Glyph{Code: 0xE74A, Fallback: "↑"}

// buttonWidth is the width of a button for its text.
func buttonWidth(t *widget.Theme, h win32.HWND) int32 {
	w, _ := t.Fonts.Measure(win32.Text(h), widget.TextBody)
	return max(w+t.Scale.Px(buttonPadding), t.Scale.Px(minButtonWidth))
}

// linkWidth is the width of a link for its text.
func linkWidth(t *widget.Theme, text string) int32 {
	w, _ := t.Fonts.Measure(text, widget.TextBody)
	return w + t.Scale.Px(2*widget.LinkPadding+2)
}

// accessLinkWidth is linkWidth for a text that marks its access key with &.
func accessLinkWidth(t *widget.Theme, text string) int32 {
	return linkWidth(t, strings.ReplaceAll(text, "&", ""))
}

// newList creates a list with columns on the panel.
func newList(t *widget.Theme, p *widget.Panel, id uintptr, name string, columns []string, right int, style uint32) win32.HWND {
	h, err := win32.CreateWindow(0, win32.WC_LISTVIEW, "", win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.WS_BORDER|
		win32.LVS_REPORT|win32.LVS_SINGLESEL|win32.LVS_SHOWSELALWAYS|win32.LVS_NOSORTHEADER|style, 0, 0, 0, 0, p.HWND(), id)
	if err != nil {
		return 0
	}
	p.Adopt(h)
	win32.SetFont(h, t.Fonts.Get(widget.TextBody))
	win32.SetAccessibleName(h, name)
	for i, c := range columns {
		win32.ListInsertColumn(h, i, c, t.Scale.Px(100), i == right)
	}
	widget.StyleListHeader(t, h, nil)
	return h
}

// fitColumns gives the columns their widths in DIPs; those with 0 share what
// is left in the ratio of shares.
func fitColumns(t *widget.Theme, list win32.HWND, widths, shares []int32) {
	left := win32.WindowRect(list).Width() - win32.SystemMetric(win32.SM_CXVSCROLL, uint32(t.Scale)) - 2*t.Scale.Px(2)
	total := int32(0)
	for i, w := range widths {
		left -= t.Scale.Px(w)
		total += shares[i]
	}
	for i, w := range widths {
		px := t.Scale.Px(w)
		if w == 0 {
			px = max(left*shares[i]/total, t.Scale.Px(60))
		}
		win32.ListSetColumnWidth(list, i, px)
	}
}

// notices are the lines with icons of a page. They are created again only
// when they or the width change, so that nothing flickers.
type notices struct {
	t     *widget.Theme
	panel *widget.Panel
	st    *stack
	shown []screen.Notice
	link  string // a link below the lines, "" for none
	id    uintptr
}

func newNotices(t *widget.Theme, parent win32.HWND, onLink func(id, code uint16)) (*notices, error) {
	p, err := widget.NewPanel(t, parent, 0, widget.PanelStyle{Back: t.Palette.Surface})
	if err != nil {
		return nil, err
	}
	p.OnCommand = onLink
	return &notices{t: t, panel: p, st: newStack(t, p, 0)}, nil
}

func (n *notices) set(lines []screen.Notice, link string, id uintptr) {
	if slices.Equal(lines, n.shown) && link == n.link {
		return
	}
	n.shown, n.link, n.id = lines, link, id
	n.build(n.st.width)
}

func (n *notices) build(width int32) {
	n.panel.Clear()
	n.st = newStack(n.t, n.panel, width)
	n.st.spacing = 4
	for _, l := range n.shown {
		n.st.para(l.Text, widget.TextBody, toneColor(n.t.Palette, l.Tone), l.Glyph)
	}
	if n.link != "" {
		h := n.panel.Button(n.link, n.id)
		n.st.gap(6)
		n.st.row(widget.ButtonHeight, cell{hwnd: h, px: buttonWidth(n.t, h)})
	}
}

// place puts the lines at the top of the area and returns their height.
func (n *notices) place(a *widget.Area) {
	if w := a.R.Width(); w != n.st.width {
		n.build(w)
	}
	h := n.st.height()
	win32.SetWindowPos(n.panel.HWND(), a.TopPx(h))
	n.st.place(0, 0, n.st.width)
	win32.SetVisible(n.panel.HWND(), h > 0)
	if h > 0 {
		a.Top(gap)
	}
}
