package gui

import (
	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
	"golang.org/x/sys/windows"
)

const ringIconClass = "RestoreSafeRingIcon"

// Sizes of a ring icon's parts, in percent of a small icon: the font's empty
// ring is a little larger than the ring of its info icon.
const (
	smallIcon   = 16 // DIPs, as widget.TextIconSmall
	ringPercent = 94
	markPercent = 60
	regular     = 400 // the weight FW_NORMAL
)

// glyphRing is the empty ring of the icon font.
var glyphRing = widget.Glyph{Code: 0xEA3A, Fallback: "◯"}

// ringIcon draws a glyph in a ring, like that of the info icon next to it:
// the icon font has no upward arrow in a ring (GUI spec ST-10).
type ringIcon struct {
	t          *widget.Theme
	mark       widget.Glyph
	fore, back widget.Color
}

// newRingIcon creates the icon on parent, whose background is back. Its
// window takes itself out of handlers when it is destroyed with its panel.
func newRingIcon(t *widget.Theme, parent win32.HWND, mark widget.Glyph, fore, back widget.Color) (win32.HWND, error) {
	if err := registerClass(win32.WndClassEx{}, ringIconClass); err != nil {
		return 0, err
	}
	hwnd, err := win32.CreateWindow(0, ringIconClass, "", win32.WS_CHILD|win32.WS_VISIBLE, 0, 0, 0, 0, parent, 0)
	if err != nil {
		return 0, err
	}
	handlers[hwnd] = &ringIcon{t: t, mark: mark, fore: fore, back: back}
	return hwnd, nil
}

func (i *ringIcon) message(hwnd win32.HWND, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case win32.WM_ERASEBKGND:
		return 1
	case win32.WM_PAINT:
		var ps win32.PaintStruct
		hdc := win32.BeginPaint(hwnd, &ps)
		i.paint(hdc, win32.ClientRect(hwnd))
		win32.EndPaint(hwnd, &ps)
		return 0
	case win32.WM_NCDESTROY:
		delete(handlers, hwnd)
	}
	return win32.DefWindowProc(hwnd, msg, wparam, lparam)
}

func (i *ringIcon) paint(hdc uintptr, r win32.Rect) {
	widget.FillRect(hdc, r, i.back)
	win32.SetBkModeTransparent(hdc)
	win32.SetTextColor(hdc, uint32(i.fore))
	i.draw(hdc, r, glyphRing, ringPercent, regular)
	i.draw(hdc, r, i.mark, markPercent, win32.FW_BOLD)
}

// draw draws g in the middle of r, percent of the size of a small icon.
func (i *ringIcon) draw(hdc uintptr, r win32.Rect, g widget.Glyph, percent, weight int32) {
	const clearType = 5 // CLEARTYPE_QUALITY, as the fonts of the theme
	lf := win32.LogFont{Height: -i.t.Scale.Px(smallIcon) * percent / 100, Weight: weight, Quality: clearType}
	copy(lf.FaceName[:len(lf.FaceName)-1], windows.StringToUTF16(widget.IconFontFace))
	font, err := win32.CreateFont(&lf)
	if err != nil {
		return
	}
	defer win32.DeleteObject(font)
	old := win32.SelectFont(hdc, font)
	win32.DrawText(hdc, i.t.Fonts.GlyphText(g), r, win32.DT_CENTER|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_NOPREFIX)
	win32.SelectFont(hdc, old)
}
