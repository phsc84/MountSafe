package gui

import (
	"errors"

	"github.com/phsc84/mountsafe/internal/restoresafe/gui/view"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
	"golang.org/x/sys/windows"
)

// credentialClass is the window class of the credential dialogs; the GUI
// tests find them by it.
const credentialClass = "MountSafeInputDialog"

// Sizes of the credential dialogs, in DIPs.
const (
	credentialWidth  = 440
	credentialMargin = 18
	fieldLabelHeight = 20
	codeLineHeight   = 32
	checkLineHeight  = 24
	dialogButton     = 96
)

// Control IDs of the credential dialogs.
const (
	idCredentialOK     = win32.IDOK
	idCredentialCancel = 470
	idCredentialLink   = 471
	idCredentialCopy   = 472
	idCredentialCheck  = 473
	// idCredentialField is the ID of the first field; the others follow.
	idCredentialField = 480
)

// credentialDialog is the open credential dialog (GUI spec 9); the GUI shows
// at most one at a time.
type credentialDialog struct {
	win *dialogWindow
	// v is what the dialog shows; its Code is the secret Copy copies.
	v        view.CredentialDialog
	st       *stack
	edits    []win32.HWND
	values   [][]byte
	code     win32.HWND
	codeFont windows.Handle
	// The buttons and the checkbox; cancel, copyButton and check are 0
	// when the dialog has none.
	okButton, cancel, copyButton, check win32.HWND
	// copied is the clipboard's sequence number after Copy put the code
	// on it, 0 while it didn't.
	copied uint32
	// codeLeft is set when the code couldn't be taken off the clipboard.
	codeLeft bool
	// copiedLine is the text and icon of v.Copied, hidden until Copy.
	copiedLine []win32.HWND
	// nonASCIILine is the text and icon of v.NonASCII, shown while a field
	// holds a character outside printable ASCII.
	nonASCIILine []win32.HWND
	ok, open     bool
	// linked is set when the user chose the link.
	linked bool
	// invalid is set when OK found a field that isn't valid UTF-16.
	invalid bool
}

// credentialAnswer is how the user closed a credential dialog.
type credentialAnswer struct {
	// values are the fields, read when ok; all are secrets, which the
	// caller zeroes.
	values [][]byte
	ok     bool
	// link is set when the user chose the dialog's link.
	link bool
}

// runCredentialDialog shows v modal to the main window until the user
// answers. A field whose text isn't valid UTF-16 (a lone surrogate, core
// spec 6.6) is refused without an answer: the dialog opens again, empty,
// with the error under the fields, so an unlock attempt isn't used up.
func (a *app) runCredentialDialog(v view.CredentialDialog) credentialAnswer {
	for {
		res, invalid := a.showCredentialDialog(v)
		if !invalid {
			return res
		}
		v = v.WithInvalidText()
	}
}

// showCredentialDialog shows v until the user answers; invalid reports that
// OK was chosen while a field held text that isn't valid UTF-16, and the
// answer then has no values.
func (a *app) showCredentialDialog(v view.CredentialDialog) (res credentialAnswer, invalid bool) {
	owner := a.dialogOwner()
	t := a.theme
	if dw, ok := handlers[owner].(*dialogWindow); ok {
		t = dw.theme // the Restore backup window, at its scale
	}
	win, err := newDialogWindow(t, owner, credentialClass, v.Title)
	if err != nil {
		return credentialAnswer{}, false
	}
	d := &credentialDialog{win: win, v: v, open: true}
	a.credential = d
	win.onCommand = d.command
	win.onEditChange = d.fieldChanged
	win.defID = func() uint16 {
		if d.checked() {
			return idCredentialOK
		}
		return 0
	}
	// A DPI change scales the controls in place: rebuilding would lose
	// what was typed.
	win.onDpi = func(old widget.Scale) { d.rescale(old, win.theme) }
	d.build()
	d.layout()
	d.run(owner)
	win.destroy()
	win32.DeleteObject(d.codeFont)
	a.credential = nil
	if d.codeLeft {
		a.tellCodeLeft(owner)
	}
	return credentialAnswer{values: d.values, ok: d.ok, link: d.linked}, d.invalid
}

// tellCodeLeft tells the user that the recovery code is still on the
// clipboard (GUI spec 13.3). The text doesn't show the code: a task dialog
// copies its text on Ctrl+C.
func (a *app) tellCodeLeft(owner win32.HWND) {
	n := view.CodeLeftNotice()
	a.taskDialog(owner, win32.TaskDialog{
		Instruction: n.Instruction,
		Content:     n.Content,
		Icon:        win32.TD_WARNING_ICON,
		Buttons:     []win32.TaskButton{{ID: win32.IDOK, Text: n.Yes}},
		Default:     win32.IDOK,
	})
}

// checked is whether OK may close the dialog: the checkbox, if any, is
// ticked. OK is disabled until then, and Enter does nothing.
func (d *credentialDialog) checked() bool { return d.check == 0 || win32.IsChecked(d.check) }

// command handles the dialog's buttons, checkbox and link.
func (d *credentialDialog) command(id uint16) {
	switch id {
	case idCredentialOK:
		if !d.checked() {
			return
		}
		d.close(true)
	case idCredentialCheck:
		win32.Enable(d.okButton, d.checked())
	case idCredentialCancel, win32.IDCANCEL:
		d.close(false)
	case idCredentialLink:
		d.linked = true
		d.close(false)
	case idCredentialCopy:
		// Into a password manager, say; out of the clipboard history.
		if seq, err := win32.CopySecret(d.win.hwnd, d.v.Code); err == nil {
			d.copied = seq
			win32.SetText(d.copyButton, view.ButtonCopied)
			setVisible(d.copiedLine, true)
		}
	}
}

// build creates the dialog's controls in the order they show: the intro
// and hint, the code to store, the checkbox, the fields, the error, the
// link and the note, then the buttons.
func (d *credentialDialog) build() {
	v, t, panel := d.v, d.win.theme, d.win.panel
	s, pal := t.Scale, t.Palette
	st := newStack(t, panel, s.Px(credentialWidth-2*credentialMargin))
	d.st = st
	st.para(v.Intro, widget.TextBody, pal.Text, view.GlyphNone)
	if v.Hint != "" {
		st.gap(4)
		st.para(v.Hint, widget.TextSmall, pal.TextSecondary, view.GlyphNone)
	}
	if v.Code != nil {
		d.buildCode()
	}
	if v.Check != "" {
		st.gap(4)
		d.check = panel.Checkbox(v.Check, idCredentialCheck)
		st.row(checkLineHeight, cell{hwnd: d.check, fill: true})
	}
	d.buildFields()
	if v.NonASCII != "" {
		// Its place is kept, so the dialog doesn't change its size while
		// the user types (core spec 6.6). It names no character: the
		// password is never shown (GUI spec 13.1).
		st.gap(8)
		d.nonASCIILine = d.hiddenInfoLine(v.NonASCII)
	}
	if v.Error != "" {
		st.gap(8)
		st.para(v.Error, widget.TextSmall, pal.Error, view.GlyphError)
	}
	if v.Link != "" {
		st.gap(10)
		w, _ := t.Fonts.Measure(v.Link, widget.TextSmall)
		st.row(stackLineHeight, cell{hwnd: panel.Link(v.Link, idCredentialLink), px: w + s.Px(linkPadding)})
	}
	if v.Note != "" {
		st.gap(10)
		st.para(v.Note, widget.TextSmall, pal.TextSecondary, view.GlyphNone)
	}
	if v.Code != nil && v.Copied != "" {
		// Its place is kept from the start, so that the dialog doesn't
		// change its size when Copy shows it.
		st.gap(10)
		d.copiedLine = d.hiddenInfoLine(v.Copied)
	}

	d.okButton = panel.PrimaryButton(v.OK, idCredentialOK)
	win32.Enable(d.okButton, d.checked())
	if v.Cancel != "" {
		d.cancel = panel.Button(v.Cancel, idCredentialCancel)
	}
	if v.Code != nil {
		d.copyButton = panel.Button(view.ButtonCopy, idCredentialCopy)
	}
}

// hiddenInfoLine adds a line of information that keeps its place while it is
// hidden, and returns its text and icon to show it with setVisible.
func (d *credentialDialog) hiddenInfoLine(text string) []win32.HWND {
	st := d.st
	color := toneColor(d.win.theme.Palette, view.ToneInfo)
	c := st.text(text, widget.TextSmall, color)
	c.icon = st.icon(view.GlyphInfo, color)
	st.row(stackLineHeight, c)
	line := []win32.HWND{c.hwnd, c.icon}
	setVisible(line, false)
	return line
}

// setVisible shows or hides the controls of a line.
func setVisible(line []win32.HWND, visible bool) {
	for _, h := range line {
		if h != 0 {
			win32.SetVisible(h, visible)
		}
	}
}

// fieldChanged shows the line about characters that not every keyboard has
// while a field holds one (core spec 6.6). The fields are read into buffers
// that are zeroed (win32.HasNonASCII), as on OK.
func (d *credentialDialog) fieldChanged(id uint16) {
	if d.nonASCIILine == nil || id < idCredentialField || int(id-idCredentialField) >= len(d.edits) {
		return
	}
	found := false
	for _, e := range d.edits {
		if win32.HasNonASCII(e) {
			found = true
			break
		}
	}
	setVisible(d.nonASCIILine, found)
}

// buildCode adds the code to store on one line.
func (d *credentialDialog) buildCode() {
	st, panel := d.st, d.win.panel
	st.gap(12)
	font, err := codeFont(uint32(d.win.theme.Scale))
	if err == nil {
		d.codeFont = font
	}
	// A static control: the code is copied only with the Copy button
	// (GUI spec 13.3). SetSecretText zeroes its UTF-16 copy; the control
	// keeps its own until the window is destroyed.
	h, _ := win32.CreateWindow(0, "STATIC", "", win32.WS_CHILD|win32.WS_VISIBLE|win32.SS_NOPREFIX|win32.SS_CENTER, 0, 0, 0, 0, panel.HWND(), 0)
	panel.Adopt(h)
	win32.SetSecretText(h, d.v.Code)
	if font != 0 {
		win32.SetFont(h, font)
	}
	d.code = h
	st.row(codeLineHeight, cell{hwnd: h, fill: true})
	st.gap(8)
}

// buildFields adds each field with its label: a password masked, a typed
// recovery code not. Both are read as secrets (close).
func (d *credentialDialog) buildFields() {
	st, t, panel := d.st, d.win.theme, d.win.panel
	for i, f := range d.v.Fields {
		st.gap(10)
		st.row(fieldLabelHeight, cell{hwnd: panel.Label(f.Label, widget.TextSmall, t.Palette.Text), fill: true})
		style := uint32(win32.WS_TABSTOP | win32.WS_BORDER | win32.ES_AUTOHSCROLL)
		if f.Masked {
			style |= win32.ES_PASSWORD
		}
		e, _ := win32.CreateWindow(0, "EDIT", "", win32.WS_CHILD|win32.WS_VISIBLE|style, 0, 0, 0, 0, panel.HWND(), uintptr(idCredentialField+i))
		panel.Adopt(e)
		win32.SetFont(e, t.Fonts.Get(widget.TextBody))
		win32.SetAccessibleName(e, f.Label)
		d.edits = append(d.edits, e)
		st.row(widget.EditHeight, cell{hwnd: e, fill: true})
	}
}

// layout sizes the dialog to its content and puts the buttons in the row
// at the bottom: Cancel and OK at the right, Copy at the left.
func (d *credentialDialog) layout() {
	t := d.win.theme
	s := t.Scale
	margin := s.Px(credentialMargin)
	buttonsH := s.Px(widget.ButtonHeight)
	w := s.Px(credentialWidth)
	h := margin + d.st.height() + 2*margin + buttonsH
	d.win.resize(w, h, true)
	d.st.place(margin, margin, d.st.width)
	row := widget.NewArea(s, win32.Rect{Left: margin, Top: h - margin - buttonsH, Right: w - margin, Bottom: h - margin})
	if d.cancel != 0 {
		win32.SetWindowPos(d.cancel, row.RightPx(max(buttonWidth(t, d.cancel), s.Px(dialogButton))))
		row.Right(8)
	}
	win32.SetWindowPos(d.okButton, row.RightPx(max(buttonWidth(t, d.okButton), s.Px(dialogButton))))
	if d.copyButton != 0 {
		r := row.Rest()
		r.Right = r.Left + max(buttonWidth(t, d.copyButton), s.Px(dialogButton))
		win32.SetWindowPos(d.copyButton, r)
	}
}

// run shows the dialog modal to owner and handles its messages until it
// closes. A WM_QUIT closes it and goes on to the main loop.
func (d *credentialDialog) run(owner win32.HWND) {
	win32.Enable(owner, false)
	win32.ShowWindow(d.win.hwnd, win32.SW_SHOWNORMAL)
	switch {
	case len(d.edits) > 0:
		win32.SetFocus(d.edits[0])
	case d.check != 0:
		win32.SetFocus(d.check)
	default:
		win32.SetFocus(d.okButton)
	}

	var msg win32.Msg
	for d.open {
		more, err := win32.GetMessage(&msg)
		if err != nil || !more {
			// WM_QUIT: end the dialog and let the main loop see it.
			win32.PostQuitMessage(int32(msg.WParam))
			d.close(false)
			break
		}
		if !win32.IsDialogMessage(d.win.hwnd, &msg) {
			win32.TranslateAndDispatch(&msg)
		}
	}
	// Enable the owner before the dialog disappears, so the activation
	// returns to it and not to another application.
	win32.Enable(owner, true)
}

// codeFont creates the font for a displayed code at dpi: monospaced, bold,
// and one and a half times the message font's size, so a recovery code
// fits on one line. The caller deletes it.
func codeFont(dpi uint32) (windows.Handle, error) {
	lf, err := win32.MessageFont(dpi)
	if err != nil {
		return 0, err
	}
	lf.Height = lf.Height * 3 / 2
	lf.Weight = win32.FW_BOLD
	lf.FaceName = [32]uint16{}
	copy(lf.FaceName[:], windows.StringToUTF16("Consolas"))
	return win32.CreateFont(&lf)
}

// close ends the dialog; with ok, the field values are read first. Every
// field holds a secret, a password or a typed recovery code, masked or not:
// each is read without a Go string and its control cleared (GUI spec 13.1),
// on Cancel too. A displayed code is overwritten, and its copy taken off
// the clipboard if nothing was copied since (13.3); codeLeft says that this
// failed. OK with a field that isn't valid UTF-16 ends the dialog as invalid,
// without values.
func (d *credentialDialog) close(ok bool) {
	if !d.open {
		return
	}
	if d.code != 0 {
		win32.OverwriteText(d.code)
	}
	if d.copied != 0 {
		d.codeLeft = win32.ClearSecretCopy(d.win.hwnd, d.copied) != nil
	}
	for _, e := range d.edits {
		secret, err := win32.ReadSecret(e)
		if errors.Is(err, win32.ErrLoneSurrogate) && ok {
			d.invalid = true
		}
		if ok {
			d.values = append(d.values, secret)
		} else {
			cryptox.ZeroBytes(secret)
		}
	}
	if d.invalid {
		for _, v := range d.values {
			cryptox.ZeroBytes(v)
		}
		d.values, ok = nil, false
	}
	d.ok = ok
	d.open = false
}

// closeModal cancels the open credential dialog, if any (e.g. the
// operation was cancelled while it waited for an answer).
func (a *app) closeModal() {
	if d := a.credential; d != nil {
		d.close(false)
	}
}

// taskDialog shows a task dialog owned by owner and returns the chosen
// button and radio button (IDCANCEL when it was closed).
func (a *app) taskDialog(owner win32.HWND, d win32.TaskDialog) (button, radio int32) {
	if d.Title == "" {
		d.Title = "MountSafe"
	}
	button, radio, err := d.Show(owner)
	if err != nil {
		return win32.IDCANCEL, 0
	}
	return button, radio
}

// confirm asks c in a warning task dialog owned by owner; No is the
// default. It reports whether the user chose Yes.
func (a *app) confirm(owner win32.HWND, c view.Confirm) bool {
	button, _ := a.taskDialog(owner, win32.TaskDialog{
		Instruction: c.Instruction,
		Content:     c.Content,
		Icon:        win32.TD_WARNING_ICON,
		Buttons:     []win32.TaskButton{{ID: win32.IDOK, Text: c.Yes}, {ID: win32.IDCANCEL, Text: c.No}},
		Default:     win32.IDCANCEL,
	})
	return button == win32.IDOK
}

// rescale moves and sizes the dialog's controls from the scale old to the
// theme's, and gives the edits and the code their fonts at it.
func (d *credentialDialog) rescale(old widget.Scale, t *widget.Theme) {
	ratio := func(v int32) int32 { return v * int32(t.Scale) / int32(old) }
	for _, c := range win32.ChildWindows(d.win.panel.HWND()) {
		r := win32.ChildRect(c)
		win32.SetWindowPos(c, win32.Rect{Left: ratio(r.Left), Top: ratio(r.Top), Right: ratio(r.Right), Bottom: ratio(r.Bottom)})
	}
	for _, e := range d.edits {
		win32.SetFont(e, t.Fonts.Get(widget.TextBody))
	}
	if d.code != 0 {
		if font, err := codeFont(uint32(t.Scale)); err == nil {
			win32.SetFont(d.code, font)
			win32.DeleteObject(d.codeFont)
			d.codeFont = font
		}
	}
}
