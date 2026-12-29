package view

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
)

// ConfigNotice is about the settings the configuration file lacks and the
// ones it has that RestoreSafe no longer uses (GUI spec ST-10): a dialog at
// start and after each reading of the file, and the explanations beside the
// text in the configuration editor.
type ConfigNotice struct {
	Title string
	// Hints explain each setting that is out of date.
	Hints []HintSection
	// Question stands over Choices: Update brings the file up to date; Edit
	// opens it in the editor and changes nothing; Not now keeps it as it is
	// until the next start.
	Question string
	Choices  [3]Choice
}

// Choice is an answer, with what it does.
type Choice struct{ Name, Text string }

// HintSection are the settings of one kind, under a heading with an icon.
type HintSection struct {
	Heading string
	Tone    Tone
	Glyph   Glyph
	Hints   []Hint
}

// Hint names a setting, with its line or its default, and explains it.
type Hint struct{ Setting, Text string }

// ConfigNoticeOf returns the notice for the configuration loaded from
// configPath, nil when the file has every setting and no retired one.
func ConfigNoticeOf(cfg *config.Config, configPath string) *ConfigNotice {
	if len(cfg.MissingKeys) == 0 && len(cfg.RetiredKeys) == 0 {
		return nil
	}
	return &ConfigNotice{
		Title:    fmt.Sprintf(noticeTitle, filepath.Base(configPath)),
		Hints:    configHints(cfg),
		Question: noticeQuestion,
		Choices:  [3]Choice{{choiceUpdate, choiceUpdateDoes}, {choiceEdit, choiceEditDoes}, {choiceLater, choiceLaterDoes}},
	}
}

// configHints explains the retired settings of the file, the missing ones,
// and those whose recommended value was raised, in this order. Those that can
// need an action of the user are in the warning tone: an update doesn't change
// a value.
func configHints(cfg *config.Config) []HintSection {
	var retired, missing, raised []Hint
	for _, r := range cfg.RetiredKeys {
		retired = append(retired, Hint{Setting: r.String(), Text: retiredTexts[r.Key]})
	}
	for _, key := range cfg.MissingKeys {
		name := key
		switch value := strings.Trim(config.DefaultOf(key), `"`); value {
		case "": // a block: each of its settings has a default
		case "[]":
			name += fmt.Sprintf(missingDefault, missingNone)
		default:
			name += fmt.Sprintf(missingDefault, value)
		}
		missing = append(missing, Hint{Setting: name, Text: settingTexts[key]})
	}
	for _, r := range cfg.RaisedDefaults() {
		raised = append(raised, Hint{Setting: r.Key, Text: fmt.Sprintf(raisedLine, r.Now, r.Used) + " " + raisedTexts[r.Key]})
	}
	var out []HintSection
	for _, s := range []HintSection{
		{retiredHeading, ToneWarning, GlyphWarning, retired},
		{missingHeading, ToneInfo, GlyphInfo, missing},
		{raisedHeading, ToneWarning, GlyphUp, raised},
	} {
		if len(s.Hints) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// ConfigUpdated is the line on the Settings page after an update of the
// configuration file: where the copy of the previous file is.
func ConfigUpdated(copyPath string) string {
	return fmt.Sprintf(updatedCopy, filepath.Base(copyPath))
}

// ConfigNotUpdated is the message when the file couldn't be brought up to
// date; the configuration stays in use as it is.
func ConfigNotUpdated(configPath string, err error) Confirm {
	return Confirm{
		Instruction: fmt.Sprintf(notUpdatedInstruction, filepath.Base(configPath)),
		Content:     errorText(err) + "\n\n" + notUpdatedLine,
		Yes:         buttonOK,
	}
}
