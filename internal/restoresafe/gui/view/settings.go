package view

import (
	"fmt"
	"slices"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// Setting is one value of a Settings card: a label, the value in words,
// and the config.yaml key behind it (tooltip, spec section 10).
type Setting struct {
	Label, Value string
	Key          string
	Tone         Tone
	Glyph        Glyph
}

// FolderSetting is a folder of the Folders card (ST-3).
type FolderSetting struct {
	Name, Path string
	Status     string
	Tone       Tone
}

// SettingsCard is a card of settings.
type SettingsCard struct {
	Title string
	Rows  []Setting
	// Note is a line under the rows, "" for none, in NoteTone.
	Note     string
	NoteTone Tone
	// More are rows behind the link MoreLink ("Key derivation (Argon2id)").
	MoreLink string
	More     []Setting
	MoreNote string
}

// SettingsPage is the Settings page (GUI spec 10): read-only in 2.0.0.
type SettingsPage struct {
	Title string
	// The configuration file card (ST-1, ST-2).
	ConfigTitle string
	ConfigPath  string
	Edit        Button
	ConfigNote  string
	// ConfigError is why the file didn't load when it was last read again;
	// the previous configuration stays in use (ST-2).
	ConfigError string

	FoldersTitle string
	Folders      []FolderSetting
	FolderRows   []Setting

	BackupDirTitle string
	BackupDir      string
	BackupDirState Setting
	BackupDirRows  []Setting
	Open           Button

	Differential, Retention, Checks, Keys, Logging SettingsCard
}

// SettingsOf computes the Settings page from the configuration in use, its
// file, the snapshot (nil while the first check runs) and the error of the
// file's last reading.
func SettingsOf(cfg *config.Config, configPath, backupDir string, s *health.Snapshot, reloadErr error) SettingsPage {
	p := SettingsPage{
		Title:          navSettings,
		ConfigTitle:    settingsConfigFile,
		ConfigPath:     Path(configPath),
		Edit:           Button{Text: buttonEditConfigFile, Action: ActionEditConfig, Enabled: true},
		ConfigNote:     settingsConfigNote,
		FoldersTitle:   settingsFolders,
		BackupDirTitle: settingsBackupDir,
		BackupDir:      Path(backupDir),
		Open:           Button{Text: buttonOpenFolder, Action: ActionOpenBackupDir, Enabled: true},
	}
	if reloadErr != nil {
		p.ConfigError = errorText(reloadErr)
	}
	p.Folders = folderSettings(cfg, s)
	exclude := settingNothing
	if len(cfg.Exclude) > 0 {
		exclude = strings.Join(cfg.Exclude, ", ")
	}
	unreadable := unreadableStop
	if cfg.SkipUnreadableFiles() {
		unreadable = unreadableSkip
	}
	p.FolderRows = []Setting{
		{Label: settingLeaveOut, Value: exclude, Key: "exclude"},
		{Label: settingUnreadable, Value: unreadable, Key: "on_unreadable_file"},
	}
	p.BackupDirState = backupDirState(s)
	p.BackupDirRows = []Setting{{Label: settingSplit, Value: fmt.Sprintf(splitAt, Size(cfg.SplitSizeMB<<20)), Key: "split_size_mb"}}

	d := cfg.Differential
	p.Differential = SettingsCard{Title: cardDifferential, Rows: []Setting{{Label: settingDiffs, Value: onOff(d.IsEnabled()), Key: "differential.enabled"}}}
	if d.IsEnabled() {
		p.Differential.Rows = append(p.Differential.Rows,
			Setting{Label: settingFullAfter, Value: fmt.Sprintf(daysCount, d.IntervalDays()), Key: "differential.full_backup_interval_days"},
			Setting{Label: settingOrWhen, Value: fmt.Sprintf(diffReaches, d.SizePercent()), Key: "differential.max_size_percent"})
	}

	p.Retention = retentionCard(cfg)

	reminder := settingOff
	if n := cfg.ReminderLimit(); n > 0 {
		reminder = fmt.Sprintf(reminderAfter, n)
	}
	p.Checks = SettingsCard{Title: cardChecks, Rows: []Setting{
		{Label: settingVerifyAfter, Value: onOff(cfg.VerifyAfterBackup), Key: "verify_after_backup"},
		{Label: settingReminder, Value: reminder, Key: "reminder_days"},
	}}

	p.Keys = keysCard(cfg, s)
	p.Logging = SettingsCard{Title: cardLogging, Rows: []Setting{
		{Label: settingLogLevel, Value: capitalize(cfg.LogLevel), Key: "log_level"},
	}}
	return p
}

func retentionCard(cfg *config.Config) SettingsCard {
	c := SettingsCard{Title: cardRetention, Note: retentionRuns, NoteTone: ToneSecondary}
	keepDiffs := cfg.Differential.RetentionKeepDifferentials
	switch {
	case cfg.RetentionKeep <= 0 && keepDiffs <= 0:
		c.Rows = []Setting{{Label: settingKeep, Value: keepEverything, Key: "retention_keep"}}
	default:
		chains := keepAllChains
		if cfg.RetentionKeep > 0 {
			chains = fmt.Sprintf(keepNChains, plural(cfg.RetentionKeep, chainOne, chainMany))
		}
		diffs := keepAllDiffs
		if keepDiffs > 0 {
			diffs = fmt.Sprintf(keepNDiffs, keepDiffs)
		}
		c.Rows = []Setting{
			{Label: settingKeep, Value: chains, Key: "retention_keep"},
			{Label: settingKeepDiffs, Value: diffs, Key: "differential.retention_keep_differentials"},
		}
	}
	// Keeping everything is only the default when the file doesn't choose;
	// say so, and what is recommended.
	if slices.Contains(cfg.MissingKeys, "retention_keep") {
		c.Rows[0].Value += fmt.Sprintf(keepDefault, plural(recommendedKeep, chainOne, chainMany))
	}
	// A value Load replaced with a safe one: a warning to fix the file
	// (CONFIG_ADJUSTED).
	if a, ok := adjustment(cfg, "retention_keep"); ok {
		row := &c.Rows[0]
		row.Value += fmt.Sprintf(keepAdjusted, a.Value, a.Used, a.Used)
		row.Tone, row.Glyph = ToneWarning, GlyphWarning
	}
	return c
}

func keysCard(cfg *config.Config, s *health.Snapshot) SettingsCard {
	recovery := onOff(cfg.RecoveryCode)
	if cfg.UseYubiKey() {
		recovery = recoveryAlways
	}
	c := SettingsCard{Title: cardKeysUnlock, Rows: []Setting{
		{Label: settingUnlock, Value: capitalize(cfg.AuthenticationMode.Label()), Key: "authentication_mode"},
		{Label: settingRecovery, Value: recovery, Key: "recovery_code"},
	}}
	if !cfg.IsYubiKeyOnly() {
		c.Rows = append(c.Rows, Setting{Label: settingPwLength, Value: fmt.Sprintf(atLeastChars, cfg.PasswordMinLength), Key: "password_min_length"})
	}
	c.MoreLink = linkArgon2
	c.More = []Setting{
		{Label: settingArgonTime, Value: fmt.Sprintf("%d", cfg.Argon2.Time), Key: "argon2.time"},
		{Label: settingArgonMemory, Value: Size(int64(cfg.Argon2.MemoryMB) << 20), Key: "argon2.memory_mb"},
		{Label: settingArgonThreads, Value: fmt.Sprintf("%d", cfg.Argon2.Threads), Key: "argon2.threads"},
	}
	for i := range c.More {
		for _, f := range cfg.Argon2.Findings() {
			if row := &c.More[i]; row.Key == f.Key {
				row.Value, row.Tone, row.Glyph = row.Value+". "+f.Text(), ToneWarning, GlyphWarning
			}
		}
	}
	c.MoreNote = argon2Note
	if s != nil && s.Keys.NewKeysReason != "" {
		c.Note, c.NoteTone = fmt.Sprintf(keysNewNeeded, s.Keys.NewKeysReason), ToneInfo
	}
	return c
}

// folderSettings lists the configured folders with their state from the
// check (ST-3).
func folderSettings(cfg *config.Config, s *health.Snapshot) []FolderSetting {
	if s == nil {
		var out []FolderSetting
		for _, d := range cfg.SourceDirectories {
			out = append(out, FolderSetting{Path: Path(d), Status: statusChecking, Tone: ToneSecondary})
		}
		return out
	}
	var out []FolderSetting
	for _, f := range s.Folders {
		row := FolderSetting{Name: f.BackupName, Path: Path(f.Resolved), Status: folderFound, Tone: ToneSuccess}
		switch {
		case f.Err != nil:
			row.Status, row.Tone = folderUnreadable, ToneError
			if p := folderProblem(s, f.BackupName); p != nil && p.Code == interact.CodeSourceMissing {
				row.Status = folderNotFound
			}
		case f.Skip:
			row.Status, row.Tone = folderDuplicate, ToneSecondary
		}
		out = append(out, row)
	}
	return out
}

// backupDirState is the backup directory's reachability and free space
// (ST-4).
func backupDirState(s *health.Snapshot) Setting {
	if s == nil {
		return Setting{Value: statusChecking, Tone: ToneSecondary}
	}
	for _, p := range s.Problems {
		switch p.Code {
		case interact.CodeBackupDirUnreachable:
			return Setting{Value: dirUnreachable, Tone: ToneError, Glyph: GlyphError}
		case interact.CodeBackupDirNotWritable:
			return Setting{Value: dirNotWritable, Tone: ToneError, Glyph: GlyphError}
		}
	}
	if s.Storage.Known {
		return Setting{Value: fmt.Sprintf(dirReachableFree, Size(s.Storage.FreeBytes)), Tone: ToneSuccess, Glyph: GlyphCheck}
	}
	return Setting{Value: dirReachable, Tone: ToneSuccess, Glyph: GlyphCheck}
}

func onOff(on bool) string {
	if on {
		return settingOn
	}
	return settingOff
}

// FoldersTable is the configured folders as a table (GUI spec 10): backup
// name, path and whether the folder is there.
func (v SettingsPage) FoldersTable() Table {
	t := Table{Name: v.FoldersTitle, Columns: []Column{{Title: columnFolder, Width: 160}, {Title: columnPath, Fill: true}, {Title: columnStatus, Width: 160}}}
	for _, f := range v.Folders {
		t.Rows = append(t.Rows, TableRow{Tip: f.Path, Cells: []TableCell{{Text: f.Name}, {Text: f.Path}, {Text: f.Status, Tone: f.Tone}}})
	}
	return t
}
