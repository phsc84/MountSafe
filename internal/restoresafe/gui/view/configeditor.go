package view

import (
	"fmt"
	"path/filepath"
)

// ConfigEditor are the texts of the window that edits the configuration file
// (GUI spec 10.3).
type ConfigEditor struct {
	Title string
	// Above stands over the text, Name is what screen readers say for it.
	Above, Name string
	// The buttons.
	Check, Save, Close string
	// HintsTitle stands over the explanations beside the text of a file that
	// is out of date; HintsNone replaces them once it no longer is.
	HintsTitle, HintsNone string
}

// ConfigEditorOf returns the texts of the window for the file at configPath.
func ConfigEditorOf(configPath string) ConfigEditor {
	name := filepath.Base(configPath)
	return ConfigEditor{
		Title: fmt.Sprintf(editorTitle, name),
		Above: editorAbove,
		Name:  name,
		Check: buttonCheckConfig, Save: buttonSaveConfig, Close: buttonClose,
		HintsTitle: hintsTitle, HintsNone: hintsNone,
	}
}

// EditorMessage is a line under the text of the configuration editor.
type EditorMessage struct {
	Text  string
	Tone  Tone
	Glyph Glyph
}

// ConfigCorrect says that Check found nothing wrong.
func ConfigCorrect() EditorMessage {
	return EditorMessage{Text: editorCorrect, Tone: ToneSuccess, Glyph: GlyphCheck}
}

// ConfigSaved says that the file was saved, or that there was no change to
// save. While an operation is running, the new values wait for its end.
func ConfigSaved(changed, running bool) EditorMessage {
	switch {
	case !changed:
		return EditorMessage{Text: editorNoChange, Tone: ToneNeutral, Glyph: GlyphInfo}
	case running:
		return EditorMessage{Text: editorSavedLater, Tone: ToneSuccess, Glyph: GlyphCheck}
	}
	return EditorMessage{Text: editorSaved, Tone: ToneSuccess, Glyph: GlyphCheck}
}

// ConfigNotSaved says what is wrong with the text, or why it wasn't saved.
func ConfigNotSaved(err error) EditorMessage {
	return EditorMessage{Text: errorText(err) + " " + editorNothingSaved, Tone: ToneError, Glyph: GlyphError}
}

// Unsaved is the question before the editor closes with changes. Cancel, the
// third answer, goes back to the text.
type Unsaved struct{ Instruction, Content, Save, DontSave, Cancel string }

// UnsavedChanges asks what to do with the changes to the file at configPath.
func UnsavedChanges(configPath string) Unsaved {
	return Unsaved{
		Instruction: fmt.Sprintf(unsavedInstruction, filepath.Base(configPath)),
		Content:     unsavedContent,
		Save:        buttonSaveConfig, DontSave: buttonDontSave, Cancel: buttonCancel,
	}
}

// ConfigNotEditable says why the file at configPath can't be edited in the
// app, and offers another program.
func ConfigNotEditable(configPath string, err error) Confirm {
	return Confirm{
		Instruction: fmt.Sprintf(notEditableInstruction, filepath.Base(configPath)),
		Content:     errorText(err),
		Yes:         buttonOpenLog,
		No:          buttonCancel,
	}
}
