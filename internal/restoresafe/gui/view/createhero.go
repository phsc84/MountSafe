package view

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// Hero is the status at the top of the Create backup page (GUI spec OV-1).
type Hero struct {
	Tone  Tone
	Glyph Glyph
	Title string
	// TitleIsPath is set when the title holds a path, whose end (the folder)
	// is kept when the title is shortened.
	TitleIsPath bool
	// Line carries the facts.
	Line string
	// Primary is the one fix action; Secondary is optional (errors only).
	Primary   Button
	Secondary *Button
}

// ReloadErrorHero is the hero while config.yaml could not be read again. Check
// again reads it once more, for a file that was locked (ST-2).
func ReloadErrorHero(err error) Hero {
	reason := errorText(err)
	return Hero{
		Tone: ToneError, Glyph: GlyphError,
		Title:     heroReloadTitle,
		Line:      fmt.Sprintf(heroReloadLine, reason),
		Primary:   Button{Text: buttonEditConfig, Action: ActionEditConfig, Enabled: true},
		Secondary: &Button{Text: buttonCheckAgain, Action: ActionCheckAgain, Enabled: true},
	}
}

func heroOf(s *health.Snapshot, cfg *config.Config, now time.Time) Hero {
	backUp := Button{Text: buttonBackUp, Action: ActionBackUp, Enabled: !s.BlocksBackup}
	if !backUp.Enabled {
		backUp.Reason = reasonBlockedCheck
	}
	folders := folderCount(s)

	problems := backupProblems(s.Problems)
	switch {
	case s.State == health.StateEmpty:
		return Hero{Tone: ToneNeutral, Glyph: GlyphShield, Title: heroEmpty, Primary: backUp}
	case len(problems) == 0:
		line := folders
		if newest := newestRun(s); newest != nil {
			line = fmt.Sprintf(heroFacts, folders, When(newest.Created, now))
		}
		if len(s.Problems) > 0 {
			// Existing backups have a problem: not protected, but nothing to
			// fix here.
			return Hero{Tone: ToneNeutral, Glyph: GlyphShield, Title: heroReady, Line: line, Primary: backUp}
		}
		return Hero{Tone: ToneSuccess, Glyph: GlyphCheck, Title: heroProtected, Line: line, Primary: backUp}
	}

	p := problems[0]
	h := problemHero(p, s, cfg, now, backUp)
	if p.Status == interact.StatusWarn && backUp.Enabled && h.Primary.Action != ActionBackUp {
		// A warning doesn't keep anyone from backing up (GUI spec OV-2): its
		// fix stands next to the backup, not in its place.
		fix := h.Primary
		h.Primary, h.Secondary = backUp, &fix
	}
	if n := len(problems) - 1; n > 0 {
		h.Line += plural(n, heroMoreOne, heroMore)
	}
	if slices.ContainsFunc(problems, func(p health.Problem) bool { return p.Status == interact.StatusError }) {
		h.Tone, h.Glyph = ToneError, GlyphError
	} else {
		h.Tone, h.Glyph = ToneWarning, GlyphWarning
	}
	return h
}

// backupProblems leaves out the problems of existing backups that a new
// backup doesn't fix by itself and that don't keep it from running: Restore
// backup lists them (BK-6).
func backupProblems(problems []health.Problem) []health.Problem {
	var out []health.Problem
	for _, p := range problems {
		switch p.Code {
		case interact.CodeBaseMissing, interact.CodeSetIncomplete, interact.CodeIncompleteNewest, interact.CodeIncompleteOlder, interact.CodeSetFutureDate:
			continue
		}
		out = append(out, p)
	}
	return out
}

// adjustedLine names the settings Load used with a safe value (CONFIG_ADJUSTED):
// "retention_keep: 1 is used as 2. Set 2 or more in config.yaml."
func adjustedLine(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	var lines []string
	for _, a := range cfg.Adjusted {
		lines = append(lines, fmt.Sprintf(heroAdjustedLine, a.Key, a.Value, a.Used, a.Used))
	}
	return strings.Join(lines, " ")
}

// argon2Line names the argon2 settings new keys shouldn't or can't be created
// with, and says that the backups at hand don't depend on them.
func argon2Line(cfg *config.Config) string {
	var lines []string
	for _, f := range cfg.Argon2.Findings() {
		lines = append(lines, f.Text())
	}
	return strings.Join(append(lines, heroArgon2Line), " ")
}

// adjustment returns how Load adjusted key, if it did.
func adjustment(cfg *config.Config, key string) (config.Adjustment, bool) {
	if cfg != nil {
		for _, a := range cfg.Adjusted {
			if a.Key == key {
				return a, true
			}
		}
	}
	return config.Adjustment{}, false
}

// problemHero words the most urgent problem with its fix action.
func problemHero(p health.Problem, s *health.Snapshot, cfg *config.Config, now time.Time, backUp Button) Hero {
	checkAgain := Button{Text: buttonCheckAgain, Action: ActionCheckAgain, Enabled: true}
	editConfig := &Button{Text: buttonEditConfig, Action: ActionEditConfig, Enabled: true}
	showBackups := Button{Text: buttonShowBackups, Action: ActionShowInBackups, Enabled: true}
	switch p.Code {
	case interact.CodeConfigInvalid:
		return Hero{Title: heroConfigInvalid, Line: heroConfigLine, Primary: *editConfig}
	case interact.CodeBackupDirUnreachable:
		return Hero{Title: heroDirUnreachable, Line: fmt.Sprintf(heroDirUnreachLine, Path(p.Path)), Primary: checkAgain}
	case interact.CodeBackupDirNotWritable:
		return Hero{Title: heroDirNotWritable, Line: fmt.Sprintf(heroDirNotWritLine, Path(p.Path)), Primary: checkAgain}
	case interact.CodeSourceMissing:
		return Hero{Title: fmt.Sprintf(heroSourceMissing, Path(p.Path)), TitleIsPath: true, Line: heroSourceMissLine, Primary: checkAgain, Secondary: editConfig}
	case interact.CodeSourceInvalid:
		return Hero{Title: fmt.Sprintf(heroSourceInvalid, Path(p.Path)), TitleIsPath: true, Line: heroSourceInvLine, Primary: checkAgain, Secondary: editConfig}
	case interact.CodeBaseMissing:
		return baseMissingHero(p, showBackups)
	case interact.CodeSetIncomplete:
		return setProblemHero(p, now, showBackups)
	case interact.CodeVerifyFailed:
		return Hero{Title: fmt.Sprintf(heroVerifyFailed, p.Folder), Line: heroVerifyLine, Primary: backUp}
	case interact.CodeOverdue:
		return overdueHero(p, s, cfg, now, backUp)
	case interact.CodeFolderNotBackedUp:
		return Hero{Title: fmt.Sprintf(heroNotBackedUp, p.Folder), Line: heroNotBackedUpLine, Primary: backUp}
	case interact.CodeSkippedFiles:
		return skippedHero(p, backUp)
	case interact.CodeIncompleteNewest:
		return Hero{Title: fmt.Sprintf(heroIncomplete, p.Folder), Line: heroIncompleteLine, Primary: showBackups}
	case interact.CodeIncompleteOlder:
		return Hero{Title: fmt.Sprintf(heroIncompleteOlder, p.Folder), Line: heroIncompleteOldLine, Primary: showBackups}
	case interact.CodeSetFutureDate:
		return futureSetHero(p, now, showBackups)
	case interact.CodeSpaceLow:
		return Hero{Title: heroSpaceLow, Line: fmt.Sprintf(heroSpaceLowLine, Size(p.Bytes), Size(s.Storage.FreeBytes)), Primary: showBackups}
	case interact.CodeArgon2OutOfRange:
		return Hero{Title: heroArgon2Range, Line: argon2Line(cfg), Primary: *editConfig}
	case interact.CodeArgon2NotAdvised:
		return Hero{Title: heroArgon2, Line: argon2Line(cfg), Primary: *editConfig}
	case interact.CodeConfigAdjusted:
		return Hero{Title: heroAdjusted, Line: adjustedLine(cfg), Primary: *editConfig}
	case interact.CodeYubiKeysConnected:
		return Hero{Title: heroYubiKeys, Line: heroYubiKeysLine, Primary: checkAgain}
	}
	return Hero{Title: string(p.Code), Line: p.Detail, Primary: checkAgain}
}

func baseMissingHero(p health.Problem, showBackups Button) Hero {
	title, line := fmt.Sprintf(heroBaseMissing, p.Count, p.Folder), heroBaseMissingLine
	if p.Count == 1 {
		title, line = fmt.Sprintf(heroBaseMissingOne, p.Folder), heroBaseMissingLineOne
	}
	return Hero{Title: title, Line: fmt.Sprintf(line, p.ChainID, faultWords(p), p.ChainID), Primary: showBackups}
}

func overdueHero(p health.Problem, s *health.Snapshot, cfg *config.Config, now time.Time, backUp Button) Hero {
	last := ""
	if newest := newestRun(s); newest != nil {
		last = When(newest.Created, now)
	}
	title := fmt.Sprintf(heroOverdue, p.Count)
	if p.Folder != "" {
		title = fmt.Sprintf(heroOverdueFolder, p.Folder, p.Count)
	}
	return Hero{Title: title, Line: fmt.Sprintf(heroOverdueLine, cfg.ReminderLimit(), last), Primary: backUp}
}

func skippedHero(p health.Problem, backUp Button) Hero {
	title := fmt.Sprintf(heroSkipped, p.Count, p.Folder)
	if p.Count == 1 {
		title = fmt.Sprintf(heroSkippedOne, p.Folder)
	}
	return Hero{Title: title, Line: fmt.Sprintf(heroSkippedLine, p.Folder), Primary: backUp}
}

// setProblemHero words a set that can't be used (SET_INCOMPLETE): which set,
// why, and the remedy for that reason.
func setProblemHero(p health.Problem, now time.Time, primary Button) Hero {
	title, remedy := heroSetUnusable, remedyFromCopy
	switch p.Fault {
	case catalog.FaultRenamed:
		remedy = remedyNames
	case catalog.FaultUnreadable:
		title, remedy = heroSetUnreadable, remedyDrive
	}
	day := baseDay(p.Set, now)
	line := fmt.Sprintf(heroSetFullLine, day, p.Set.ChainID, faultWords(p), remedy)
	if p.Set.IsDiff() {
		line = fmt.Sprintf(heroSetDiffLine, p.Set.DiffNumber, day, p.Set.ChainID, faultWords(p), remedy)
	}
	h := Hero{Title: fmt.Sprintf(title, p.Folder), Line: line, Primary: primary}
	if p.Fault == catalog.FaultUnreadable {
		// A drive that comes back while the window is in front: the check on
		// the return doesn't run (OV-8).
		h.Secondary = &Button{Text: buttonCheckAgain, Action: ActionCheckAgain, Enabled: true}
	}
	return h
}

// futureSetHero names the set of p, dated in the future (SET_FUTURE_DATE),
// and what that means.
func futureSetHero(p health.Problem, now time.Time, primary Button) Hero {
	day := baseDay(p.Set, now)
	line := fmt.Sprintf(heroSetFullLine, day, p.Set.ChainID, faultFuture, remedyClock)
	if p.Set.IsDiff() {
		line = fmt.Sprintf(heroSetDiffLine, p.Set.DiffNumber, day, p.Set.ChainID, faultFuture, remedyClock)
	}
	return Hero{Title: fmt.Sprintf(heroSetFuture, p.Folder), Line: line, Primary: primary}
}

// faultWords says why the set of p can't be used ("is missing part 001").
// Without a set (BASE_MISSING), the full backup is missing.
func faultWords(p health.Problem) string {
	if p.Set == (naming.BackupEntry{}) {
		return faultGone
	}
	switch p.Fault {
	case catalog.FaultIncomplete:
		return faultIncomplete
	case catalog.FaultMissingParts:
		if len(p.Parts) == 1 {
			return fmt.Sprintf(faultPartMissing, p.Parts[0])
		}
		if len(p.Parts) > 1 {
			return fmt.Sprintf(faultPartsMissing, len(p.Parts), p.Parts[0], p.Parts[len(p.Parts)-1])
		}
	case catalog.FaultRenamed:
		return faultRenamed
	case catalog.FaultUnreadable:
		return faultUnreadable
	}
	return faultDamaged
}
