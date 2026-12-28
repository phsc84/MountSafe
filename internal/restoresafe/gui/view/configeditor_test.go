package view

import (
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

func TestConfigEditorTexts(t *testing.T) {
	t.Parallel()
	const path = `C:\Tools\private.yaml`
	v := ConfigEditorOf(path)
	if v.Title != "Edit private.yaml" || v.Name != "private.yaml" || v.Above == "" {
		t.Errorf("%+v", v)
	}
	m := ConfigNotSaved(config.CheckText("source_directories: [\"C:/Data\"]\nbackup_directory: \"C:/B\"\nretention: 3\n"))
	if m.Tone != ToneError || !strings.Contains(m.Text, "'retention' (line 3)") || !strings.Contains(m.Text, "Check the spelling") || !strings.HasSuffix(m.Text, " Nothing was saved.") {
		t.Errorf("%+v", m)
	}
	if m := ConfigCorrect(); m.Tone != ToneSuccess || !strings.Contains(m.Text, "isn't saved yet") {
		t.Errorf("%+v", m)
	}
	if q := UnsavedChanges(path); q.Instruction != "Save your changes to private.yaml?" || q.Content == "" || q.Save == "" || q.DontSave == "" || q.Cancel == "" {
		t.Errorf("%+v", q)
	}
	for _, c := range []struct {
		changed, running bool
		tone             Tone
		want             string
	}{{true, false, ToneSuccess, "from now on"}, {true, true, ToneSuccess, "once the current operation has ended"}, {false, false, ToneNeutral, "nothing to save"}} {
		if m := ConfigSaved(c.changed, c.running); m.Tone != c.tone || !strings.Contains(m.Text, c.want) {
			t.Errorf("changed %t, running %t: %+v", c.changed, c.running, m)
		}
	}
	c := ConfigNotEditable(path, problem.New("config.yaml isn't a text in UTF-8.").WithRemedy("Open it in another editor."))
	if !strings.HasPrefix(c.Instruction, "private.yaml ") || !strings.Contains(c.Content, "another editor") || c.Yes == "" || c.No == "" {
		t.Errorf("%+v", c)
	}
}
