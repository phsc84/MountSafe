package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

func TestLoadAppliesDefaultsAndParsesRetention(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgContent := `source_directories:
  - "C:/Users/Test/Documents"
backup_directory: "C:/Backup"
retention_keep: 3
`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if cfg.SplitSizeMB != DefaultSplitSizeMB {
		t.Fatalf("expected default split size %d, got %d", DefaultSplitSizeMB, cfg.SplitSizeMB)
	}
	if cfg.LogLevel != "info" {
		t.Fatalf("expected default log level info, got %q", cfg.LogLevel)
	}
	if cfg.RetentionKeep != 3 {
		t.Fatalf("expected retention_keep 3, got %d", cfg.RetentionKeep)
	}
}

func loadConfigText(t *testing.T, extra string) (*Config, error) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	content := "source_directories:\n  - \"C:/Users/Test/Documents\"\nbackup_directory: \"C:/Backup\"\n" + extra
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	return Load(cfgPath)
}

func TestLoadKeyOptions(t *testing.T) {
	t.Parallel()

	cfg, err := loadConfigText(t, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PasswordMinLength != DefaultPasswordMinLength || cfg.RecoveryCode || cfg.CreatesRecoveryCode() {
		t.Fatalf("unexpected defaults: min=%d recovery=%v", cfg.PasswordMinLength, cfg.RecoveryCode)
	}

	cfg, err = loadConfigText(t, "recovery_code: true\npassword_min_length: 8\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.RecoveryCode || !cfg.CreatesRecoveryCode() || cfg.PasswordMinLength != 8 {
		t.Fatalf("options not parsed: %+v", cfg)
	}

	// With a YubiKey, new keys always get a recovery code.
	for _, mode := range []string{"2", "3"} {
		cfg, err = loadConfigText(t, "authentication_mode: "+mode+"\nrecovery_code: false\n")
		if err != nil || !cfg.CreatesRecoveryCode() {
			t.Fatalf("mode %s: CreatesRecoveryCode must be true (%v)", mode, err)
		}
	}

	for _, tc := range []struct{ extra, want string }{
		{"password_min_length: 7\n", "password_min_length"},
		{"password_min_length: 257\n", "password_min_length"},
	} {
		if _, err := loadConfigText(t, tc.extra); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%q: expected error about %s, got %v", tc.extra, tc.want, err)
		}
	}
}

func TestLoadBackupOptions(t *testing.T) {
	t.Parallel()

	cfg, err := loadConfigText(t, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SkipUnreadableFiles() || cfg.OnUnreadableFile != OnUnreadableFail || !cfg.ExcludeMatcher.Empty() {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	cfg, err = loadConfigText(t, "on_unreadable_file: skip\nexclude:\n  - \"*.tmp\"\n  - \"/Cache\"\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.SkipUnreadableFiles() || !cfg.ExcludeMatcher.Match("x/a.tmp", false) || !cfg.ExcludeMatcher.Match("Cache", true) {
		t.Fatalf("options not applied: %+v", cfg)
	}

	for _, tc := range []struct{ extra, want string }{
		{"on_unreadable_file: ignore\n", "on_unreadable_file"},
		{"exclude:\n  - \"[abc\"\n", "Invalid exclude pattern"},
	} {
		if _, err := loadConfigText(t, tc.extra); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%q: expected error about %s, got %v", tc.extra, tc.want, err)
		}
	}
}

func TestLoadDifferentialOptions(t *testing.T) {
	t.Parallel()

	cfg, err := loadConfigText(t, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	d := cfg.Differential
	if !d.IsEnabled() || d.IntervalDays() != 30 || d.SizePercent() != 50 || d.RetentionKeepDifferentials != 0 {
		t.Fatalf("unexpected defaults: %+v", d)
	}

	cfg, err = loadConfigText(t, "differential:\n  enabled: false\n  full_backup_interval_days: 7\n  max_size_percent: 25\n  retention_keep_differentials: 5\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	d = cfg.Differential
	if d.IsEnabled() || d.IntervalDays() != 7 || d.SizePercent() != 25 || d.RetentionKeepDifferentials != 5 {
		t.Fatalf("options not parsed: %+v", d)
	}

	for _, extra := range []string{
		"differential:\n  full_backup_interval_days: 366\n",
		"differential:\n  max_size_percent: 101\n",
		"differential:\n  retention_keep_differentials: -1\n",
	} {
		if _, err := loadConfigText(t, extra); err == nil || !strings.Contains(err.Error(), "differential.") {
			t.Fatalf("%q: expected differential error, got %v", extra, err)
		}
	}
}

func TestLoadReminderDays(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		extra string
		want  int
	}{
		{"", DefaultReminderDays},
		{"reminder_days: 14\n", 14},
		{"reminder_days: 0\n", 0},
		{"reminder_days: 365\n", 365},
	} {
		cfg, err := loadConfigText(t, tc.extra)
		if err != nil || cfg.ReminderLimit() != tc.want {
			t.Fatalf("%q: got %v; want limit %d", tc.extra, err, tc.want)
		}
	}
	for _, extra := range []string{"reminder_days: -1\n", "reminder_days: 366\n"} {
		if _, err := loadConfigText(t, extra); err == nil || !strings.Contains(err.Error(), "reminder_days") {
			t.Fatalf("%q: expected a reminder_days error, got %v", extra, err)
		}
	}
}

// TestConfigSampleIsValid keeps config-SAMPLE.yaml loadable and its values
// equal to the documented defaults.
func TestConfigSampleIsValid(t *testing.T) {
	t.Parallel()

	cfg, err := Load(filepath.Join("..", "config-SAMPLE.yaml"))
	if err != nil {
		t.Fatalf("config-SAMPLE.yaml does not load: %v", err)
	}
	d := cfg.Differential
	switch {
	case cfg.AuthenticationMode != AuthModePassword, cfg.RecoveryCode,
		cfg.PasswordMinLength != DefaultPasswordMinLength, cfg.OnUnreadableFile != OnUnreadableFail,
		!cfg.ExcludeMatcher.Empty(), cfg.RetentionKeep != 3, cfg.ReminderLimit() != DefaultReminderDays,
		!d.IsEnabled(), d.IntervalDays() != DefaultFullBackupIntervalDays, d.SizePercent() != DefaultMaxSizePercent, d.RetentionKeepDifferentials != 0:
		t.Fatalf("config-SAMPLE.yaml values differ from the documented defaults: %+v", cfg)
	}
}

// TestRetentionKeepIsAtLeastTwo: 0 keeps all and 2 or more load as they
// are; a 1 is used as 2 and recorded, so the window can ask to fix the file
// (RF-123).
func TestRetentionKeepIsAtLeastTwo(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value, used int
		adjusted    bool
	}{{0, 0, false}, {1, 2, true}, {2, 2, false}, {3, 3, false}} {
		cfg, err := parse(fmt.Appendf(nil, "source_directories: [\"C:/Docs\"]\nbackup_directory: \"C:/Backup\"\nretention_keep: %d\n", tc.value))
		if err != nil {
			t.Fatalf("retention_keep %d: %v", tc.value, err)
		}
		if cfg.RetentionKeep != tc.used {
			t.Fatalf("retention_keep %d is used as %d, want %d", tc.value, cfg.RetentionKeep, tc.used)
		}
		want := []Adjustment(nil)
		if tc.adjusted {
			want = []Adjustment{{Key: "retention_keep", Value: tc.value, Used: tc.used}}
		}
		if !slices.Equal(cfg.Adjusted, want) {
			t.Fatalf("retention_keep %d: adjusted %+v, want %+v", tc.value, cfg.Adjusted, want)
		}
	}
}

func TestLoadRejectsNegativeRetentionKeep(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgContent := `source_directories:
  - "C:/Users/Test/Documents"
backup_directory: "C:/Backup"
retention_keep: -1
`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	_, err := Load(cfgPath)
	if err == nil {
		t.Fatal("expected error for negative retention_keep, got nil")
	}
	if !strings.Contains(err.Error(), "retention_keep") {
		t.Fatalf("expected retention_keep error, got: %v", err)
	}
}

func TestLoadRejectsInvalidLogLevel(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgContent := `source_directories:
  - "C:/Users/Test/Documents"
backup_directory: "C:/Backup"
log_level: "trace"
`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	_, err := Load(cfgPath)
	if err == nil {
		t.Fatal("expected error for invalid log_level, got nil")
	}
	if !strings.Contains(err.Error(), "log_level") {
		t.Fatalf("expected log_level error, got: %v", err)
	}
}

func TestLoadDefaultsAuthenticationMode(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgContent := `source_directories:
  - "C:/Users/Test/Documents"
backup_directory: "C:/Backup"
`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.AuthenticationMode != AuthModePassword {
		t.Fatalf("expected default authentication_mode %d, got %d", AuthModePassword, cfg.AuthenticationMode)
	}
}

func TestLoadRejectsInvalidAuthenticationMode(t *testing.T) {
	t.Parallel()

	for _, bad := range []int{5, -1, 99} {
		bad := bad
		t.Run(fmt.Sprintf("mode_%d", bad), func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.yaml")
			cfgContent := fmt.Sprintf(`source_directories:
  - "C:/Users/Test/Documents"
backup_directory: "C:/Backup"
authentication_mode: %d
`, bad)
			if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
				t.Fatalf("failed to write config: %v", err)
			}

			_, err := Load(cfgPath)
			if err == nil {
				t.Fatalf("expected error for authentication_mode %d, got nil", bad)
			}
			if !strings.Contains(err.Error(), "authentication_mode") {
				t.Fatalf("expected authentication_mode error, got: %v", err)
			}
		})
	}
}

func TestLoadRejectsMissingSourceDirectories(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("backup_directory: \"C:/Backup\"\n"), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	_, err := Load(cfgPath)
	if err == nil {
		t.Fatal("expected error for missing source_directories, got nil")
	}
	if !strings.Contains(err.Error(), "source_directories") {
		t.Fatalf("expected source_directories error, got: %v", err)
	}
}

func TestLoadRejectsMissingBackupDirectory(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("source_directories:\n  - \"C:/Docs\"\n"), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	_, err := Load(cfgPath)
	if err == nil {
		t.Fatal("expected error for missing backup_directory, got nil")
	}
	if !strings.Contains(err.Error(), "backup_directory") {
		t.Fatalf("expected backup_directory error, got: %v", err)
	}
}

func TestLoadDefaultsArgon2Params(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgContent := `source_directories:
  - "C:/Users/Test/Documents"
backup_directory: "C:/Backup"
`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.Argon2.Time != 2 {
		t.Errorf("expected default argon2.time 2, got %d", cfg.Argon2.Time)
	}
	if cfg.Argon2.MemoryMB != 4096 {
		t.Errorf("expected default argon2.memory_mb 4096, got %d", cfg.Argon2.MemoryMB)
	}
	if cfg.Argon2.Threads != 4 {
		t.Errorf("expected default argon2.threads 4, got %d", cfg.Argon2.Threads)
	}
}

func TestAuthModeLabel(t *testing.T) {
	t.Parallel()
	cases := map[AuthMode]string{
		AuthModePassword:        "password only",
		AuthModePasswordYubiKey: "password + YubiKey",
		AuthModeYubiKey:         "YubiKey only (no password)",
	}
	for mode, want := range cases {
		if got := mode.Label(); got != want {
			t.Errorf("AuthMode(%d).Label() = %q, want %q", mode, got, want)
		}
	}
}

func TestConfigUseYubiKeyAndIsYubiKeyOnly(t *testing.T) {
	t.Parallel()

	tests := []struct {
		mode        AuthMode
		useYubiKey  bool
		yubiKeyOnly bool
	}{
		{AuthModePassword, false, false},
		{AuthModePasswordYubiKey, true, false},
		{AuthModeYubiKey, true, true},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(fmt.Sprintf("mode_%d", tc.mode), func(t *testing.T) {
			t.Parallel()
			cfg := &Config{AuthenticationMode: tc.mode}
			if got := cfg.UseYubiKey(); got != tc.useYubiKey {
				t.Errorf("UseYubiKey() = %v, want %v", got, tc.useYubiKey)
			}
			if got := cfg.IsYubiKeyOnly(); got != tc.yubiKeyOnly {
				t.Errorf("IsYubiKeyOnly() = %v, want %v", got, tc.yubiKeyOnly)
			}
		})
	}
}

// A file that can't be read as YAML is refused with the line to look at; the
// path hint shows for backslashes in double quotes (RF-131).
func TestBrokenFilesNameTheLine(t *testing.T) {
	t.Parallel()
	const good = "source_directories:\n  - \"C:/a\"\nbackup_directory: \"D:/b\"\n"
	const pathHint = "prefer forward slashes"
	for name, tc := range map[string]struct{ data, want, remedy string }{
		"tab":                {"source_directories:\n\t- \"C:/a\"\n", "line 2: ", "no tabs"},
		"missing colon":      {"source_directories:\n  - \"C:/a\"\nbackup_directory \"D:/b\"\nlog_level: info\n", "line 3: a colon is missing", "correct colons"},
		"indentation":        {good + "argon2:\n    time: 3\n  threads: 2\n", "line 6: ", "indentation"},
		"backslash, hex":     {"source_directories:\n  - \"C:\\Users\\a\"\n", "line 2: ", pathHint},
		"backslash, escape":  {"source_directories:\n  - \"D:\\Docs\"\n", "line 2: ", pathHint},
		"open list":          {good + "exclude: [a\n", "line 4: ", "YAML syntax"},
		"open quote":         {good + "log_level: \"info\n", "line 4: ", "YAML syntax"},
		"text for a number":  {good + "retention_keep: many\nsplit_size_mb: big\n", "line 4: 'many' isn't a whole number; line 5: 'big' isn't a whole number", "Correct it"},
		"a key twice":        {good + "log_level: info\nlog_level: debug\n", "line 5: 'log_level' is already set in line 4", "Correct it"},
		"a second document":  {good + "---\nlog_level: debug\n", "more than one YAML document", "one document"},
		"no document at all": {"# only a comment\n", "names no folder", "source_directories"},
		"empty":              {"", "names no folder", "source_directories"},
	} {
		_, err := parse([]byte(tc.data))
		text, remedy := problem.Split(err)
		if !strings.Contains(text, tc.want) || !strings.Contains(remedy, tc.remedy) || strings.Contains(text, "yaml: ") {
			t.Errorf("%s: %q, remedy %q; want %q, %q", name, text, remedy, tc.want, tc.remedy)
		}
	}
	// Markers around the one document are fine.
	if _, err := parse([]byte("---\n" + good + "...\n")); err != nil {
		t.Errorf("document markers: %v", err)
	}
}

// A value of another kind than its setting is named with what is expected.
func TestWrongKindsOfValues(t *testing.T) {
	t.Parallel()
	const good = "source_directories:\n  - \"C:/a\"\nbackup_directory: \"D:/b\"\n"
	for data, want := range map[string]string{
		good + "recovery_code: maybe\n":        "'maybe' isn't true or false",
		good + "log_level: [a]\n":              "a list isn't a text",
		good + "exclude: a.txt\n":              "'a.txt' isn't a list",
		good + "argon2: 5\n":                   "'5' isn't a block of settings",
		good + "authentication_mode: {a: 1}\n": "a block of settings isn't a whole number",
	} {
		if _, err := parse([]byte(data)); err == nil || !strings.Contains(err.Error(), "line 4: "+want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}
