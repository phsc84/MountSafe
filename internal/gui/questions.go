package gui

import (
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/gui/view"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"

	"github.com/phsc84/safekit/win32"
)

// questions shows the questions of unlocking, as RestoreSafe does. The other
// methods of flow.Dialogs belong to backups and restores: unlocking never
// calls them.
type questions struct {
	flow.Dialogs
	a *app
}

// ChooseUnlockMethod offers the recovery code beside the usual way. For keys
// with only a password it takes the password too.
func (q questions) ChooseUnlockMethod(qu interact.UnlockChoice, answer func(bool, []byte, error)) {
	d := view.UnlockChoiceOf(qu)
	res := q.a.runCredentialDialog(d)
	switch {
	case res.link:
		answer(true, nil, nil)
	case !res.ok:
		answer(false, nil, interact.ErrCancelled)
	case len(d.Fields) > 0:
		answer(false, res.values[0], nil)
	default:
		answer(false, nil, nil)
	}
}

// Password asks for the password or the recovery code.
func (q questions) Password(qu interact.SecretQuestion, answer func([]byte, error)) {
	res := q.a.runCredentialDialog(view.UnlockDialogOf(qu))
	if !res.ok {
		answer(nil, interact.ErrCancelled)
		return
	}
	answer(res.values[0], nil)
}

// MemoryShort asks what to do when the memory for the keys is short.
func (q questions) MemoryShort(qu interact.MemoryQuestion, answer func(interact.MemoryAnswer, error)) {
	const retry, goOn = 101, 102
	d := view.MemoryDialogOf(qu)
	buttons := []win32.TaskButton{{ID: retry, Text: d.Retry}}
	if d.Continue != "" {
		buttons = append(buttons, win32.TaskButton{ID: goOn, Text: d.Continue})
	}
	buttons = append(buttons, win32.TaskButton{ID: win32.IDCANCEL, Text: d.Cancel})
	button, _ := q.a.taskDialog(q.a.hwnd, win32.TaskDialog{
		Instruction: d.Instruction, Content: d.Content, Icon: win32.TD_WARNING_ICON, Buttons: buttons, Default: retry,
	})
	switch button {
	case retry:
		answer(interact.MemoryRetry, nil)
	case goOn:
		answer(interact.MemoryContinue, nil)
	default:
		answer(interact.MemoryCancel, nil)
	}
}
