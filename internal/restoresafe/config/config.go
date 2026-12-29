// Package config loads and validates config.yaml, including the exclude
// patterns.
package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"

	"go.yaml.in/yaml/v4"
)

// AuthMode represents the authentication mode for backup operations.
type AuthMode int

// AuthMode values.
const (
	AuthModePassword        AuthMode = 1 // password only
	AuthModePasswordYubiKey AuthMode = 2 // password + YubiKey FIDO2 hmac-secret
	AuthModeYubiKey         AuthMode = 3 // YubiKey only, no password
)

// UsesYubiKey reports whether unlocking in this mode needs a YubiKey.
func (a AuthMode) UsesYubiKey() bool { return a == AuthModePasswordYubiKey || a == AuthModeYubiKey }

// Label returns a human-readable description of the authentication mode.
// It is the single source of truth for these labels.
func (a AuthMode) Label() string {
	switch a {
	case AuthModeYubiKey:
		return "YubiKey only (no password)"
	case AuthModePasswordYubiKey:
		return "password + YubiKey"
	default:
		return "password only"
	}
}

// The read limits of the Argon2 settings, derived from those of package
// cryptox, with the memory in MiB as in config.yaml. A file with other values
// still loads, since the settings matter only when new keys are created
// (Argon2.Findings); such a backup doesn't start.
const (
	Argon2MinTime     = cryptox.MinArgonTime
	Argon2MinMemoryMB = cryptox.MinArgonMemoryKB / 1024
	Argon2MinThreads  = cryptox.MinArgonThreads

	Argon2MaxTime     = cryptox.MaxArgonTime
	Argon2MaxMemoryMB = cryptox.MaxArgonMemoryKB / 1024
	Argon2MaxThreads  = cryptox.MaxArgonThreads
)

// Argon2 holds the Argon2id key-derivation settings for new keys (KDF spec
// 2): the passes over the memory, the memory in MiB, and the threads that
// fill it.
type Argon2 struct {
	Time     int `yaml:"time"`
	MemoryMB int `yaml:"memory_mb"`
	Threads  int `yaml:"threads"`
}

// Config holds all application configuration.
type Config struct {
	SourceDirectories  []string     `yaml:"source_directories"`
	BackupDirectory    string       `yaml:"backup_directory"`
	SplitSizeMB        int64        `yaml:"split_size_mb"`
	RetentionKeep      int          `yaml:"retention_keep"`
	LogLevel           string       `yaml:"log_level"`
	VerifyAfterBackup  bool         `yaml:"verify_after_backup"`
	ReminderDays       *int         `yaml:"reminder_days"`
	AuthenticationMode AuthMode     `yaml:"authentication_mode"`
	RecoveryCode       bool         `yaml:"recovery_code"`
	PasswordMinLength  int          `yaml:"password_min_length"`
	Exclude            []string     `yaml:"exclude"`
	OnUnreadableFile   string       `yaml:"on_unreadable_file"`
	Differential       Differential `yaml:"differential"`
	Argon2             Argon2       `yaml:"argon2"`

	// ExcludeMatcher is the parsed form of Exclude, set by Load. A nil
	// matcher excludes nothing.
	ExcludeMatcher *ExcludeMatcher `yaml:"-"`

	// Adjusted lists the settings Load used with another value than the
	// file's, because the file's would be unsafe; the health check reports
	// each (CONFIG_ADJUSTED, GUI spec 11.8). Set by Load.
	Adjusted []Adjustment `yaml:"-"`

	// MissingKeys lists the settings the file doesn't contain, in the order
	// of config-SAMPLE.yaml; their defaults apply. A block missing entirely
	// is listed by its name ("differential"), single keys of a block by
	// their path ("differential.max_size_percent"). Set by Load.
	MissingKeys []string `yaml:"-"`

	// RetiredKeys lists the settings of earlier versions that the file still
	// has, in the order of the file; they are ignored. Set by Load.
	RetiredKeys []Retired `yaml:"-"`
}

// Adjustment is a setting of config.yaml that Load uses with another value:
// Key with the file's Value is used as Used.
type Adjustment struct {
	Key         string
	Value, Used int
}

// MinRetentionKeep is the least number of chains retention keeps, besides 0
// for all (refactoring after 2.1.0 RF-123): retention deletes old chains
// right after a backup, and a backup directory that loses power then can
// lose the new chain's last writes; the second chain is the backup that is
// left.
const MinRetentionKeep = 2

// Backup reminder: the start screen warns when the newest backup is older
// than reminder_days. 0 turns the reminder off.
const (
	DefaultReminderDays = 7
	MaxReminderDays     = 365
)

// ReminderLimit returns after how many days without a backup the start
// screen warns; 0 means never.
func (c *Config) ReminderLimit() int {
	if c.ReminderDays == nil {
		return DefaultReminderDays
	}
	return *c.ReminderDays
}

// UseYubiKey reports whether the configured authentication mode requires a YubiKey.
func (c *Config) UseYubiKey() bool {
	return c.AuthenticationMode.UsesYubiKey()
}

// CreatesRecoveryCode reports whether new keys get a recovery code: when
// recovery_code asks for one, and always with a YubiKey, so that a lost
// YubiKey doesn't lose the backups.
func (c *Config) CreatesRecoveryCode() bool {
	return c.RecoveryCode || c.UseYubiKey()
}

// IsYubiKeyOnly reports whether authentication relies solely on the YubiKey (no password).
func (c *Config) IsYubiKeyOnly() bool {
	return c.AuthenticationMode == AuthModeYubiKey
}

// Differential holds the settings of differential backups. Zero values
// mean "use the default"; use the accessor methods.
type Differential struct {
	Enabled                    *bool `yaml:"enabled"`
	FullBackupIntervalDays     int   `yaml:"full_backup_interval_days"`
	MaxSizePercent             int   `yaml:"max_size_percent"`
	RetentionKeepDifferentials int   `yaml:"retention_keep_differentials"`
}

// Differential backup defaults and bounds.
const (
	DefaultFullBackupIntervalDays = 30
	MaxFullBackupIntervalDays     = 365
	DefaultMaxSizePercent         = 50
)

// IsEnabled reports whether differential backups are enabled (default true).
func (d Differential) IsEnabled() bool { return d.Enabled == nil || *d.Enabled }

// IntervalDays returns the maximum age of a full backup used as base.
func (d Differential) IntervalDays() int {
	if d.FullBackupIntervalDays <= 0 {
		return DefaultFullBackupIntervalDays
	}
	return d.FullBackupIntervalDays
}

// SizePercent returns the differential size, in percent of the full backup,
// at which a new full backup is created.
func (d Differential) SizePercent() int {
	if d.MaxSizePercent <= 0 {
		return DefaultMaxSizePercent
	}
	return d.MaxSizePercent
}

// on_unreadable_file values.
const (
	OnUnreadableFail = "fail"
	OnUnreadableSkip = "skip"
)

// SkipUnreadableFiles reports whether files that cannot be read are skipped
// (listed as warnings) instead of aborting the backup.
func (c *Config) SkipUnreadableFiles() bool {
	return c.OnUnreadableFile == OnUnreadableSkip
}

// DefaultSplitSizeMB is 4 GB expressed in megabytes.
const DefaultSplitSizeMB int64 = 4096

// Password length bounds (in characters) for new keys. The floor keeps a typo
// in config.yaml from allowing trivially short passwords.
const (
	DefaultPasswordMinLength = 12
	PasswordMinLengthFloor   = 8
	PasswordMinLengthMax     = 256
)

// Load reads and validates the YAML configuration file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, problem.New("config.yaml can't be read: " + problem.Reason(err) + ".").WithCause(err).
			WithRemedyOnOwnLine("Put config.yaml into the folder of RestoreSafe.exe, or start RestoreSafe with -config=<full path of config.yaml>.")
	}

	return parse(data)
}

// parse decodes and validates the contents of a configuration file. Unknown
// keys are an error; retired keys are ignored and listed in RetiredKeys;
// missing keys get their defaults and are listed in MissingKeys (GUI spec
// 11.6).
func parse(data []byte) (*Config, error) {
	doc, err := document(data)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if doc.Kind != 0 { // an empty file has no document
		if err := doc.Load(&cfg); err != nil {
			return nil, syntaxError(err)
		}
	}
	root := topMapping(doc)
	retired, unknown := unknownKeys(root)
	if unknown != nil {
		return nil, unknown
	}
	cfg.RetiredKeys = retired
	cfg.MissingKeys = missingKeys(root)

	cfg.withDefaults()
	cfg.adjust()
	return &cfg, cfg.validate()
}

// adjust uses a safe value for a setting whose value in the file would be
// unsafe, and records it in Adjusted: such a file still loads, so restores
// keep working, and the window asks to fix it.
func (c *Config) adjust() {
	if c.RetentionKeep > 0 && c.RetentionKeep < MinRetentionKeep {
		c.Adjusted = append(c.Adjusted, Adjustment{Key: "retention_keep", Value: c.RetentionKeep, Used: MinRetentionKeep})
		c.RetentionKeep = MinRetentionKeep
	}
}

// document parses data, the contents of a configuration file, as its one YAML
// document; a file without any, empty or only comments, gives a node of
// Kind 0.
func document(data []byte) (*yaml.Node, error) {
	var docs []yaml.Node
	if err := yaml.Load(data, &docs, yaml.WithAllDocuments()); err != nil {
		return nil, syntaxError(err)
	}
	switch len(docs) {
	case 0:
		return &yaml.Node{}, nil
	case 1:
		return &docs[0], nil
	}
	return nil, problem.New("config.yaml is invalid: it has more than one YAML document.").WithRemedyOnOwnLine("Keep the settings in one document: remove the line \"---\" between them, and what doesn't belong to the settings.")
}

// syntaxError explains an error of yaml: the file is no valid YAML, or a
// value doesn't fit its setting.
func syntaxError(err error) error {
	// yaml's own text names its processing stages; its message and the line
	// are what helps.
	var many *yaml.LoadErrors
	if errors.As(err, &many) {
		var lines []string
		// Valid YAML whose values don't fit their settings.
		for _, e := range many.Errors {
			lines = append(lines, lineMessage(e))
		}
		return problem.New("config.yaml is invalid: " + strings.Join(lines, "; ") + ".").WithCause(err).
			WithRemedyOnOwnLine("Correct it; config-SAMPLE.yaml describes every setting.")
	}
	text := err.Error()
	var one *yaml.LoadError
	if errors.As(err, &one) {
		text = lineMessage(one)
	}
	remedy := "Check the YAML syntax (space indentation, correct colons, no tabs); config-SAMPLE.yaml shows every setting."
	if strings.Contains(text, yamlWords["found unknown escape character"]) {
		remedy += " For Windows paths, prefer forward slashes (e.g. C:/Users/Name) or escaped backslashes inside quotes (C:\\\\Users\\\\Name)."
	}
	return problem.New("config.yaml is invalid: " + text + ".").WithCause(err).WithRemedyOnOwnLine(remedy)
}

// lineMessage is the message of e with the line it is about, if known: where
// the quote, list or key began that yaml found unfinished further down. A
// block began at the top of the file, which wouldn't help.
func lineMessage(e *yaml.LoadError) string {
	line := e.Mark.Line
	if e.ContextMark.Line > 0 && !strings.Contains(e.ContextMsg, "block") {
		line = e.ContextMark.Line
	}
	message := e.Message
	if words, ok := yamlWords[message]; ok {
		message = words
	} else if m := wrongKind.FindStringSubmatch(message); m != nil {
		message = wrongValue(m[1], m[2], m[3])
	} else if m := twice.FindStringSubmatch(message); m != nil {
		message = fmt.Sprintf("'%s' is already set in line %s", m[1], m[2])
	}
	if line == 0 {
		return message
	}
	return fmt.Sprintf("line %d: %s", line, message)
}

// yamlWords say what yaml's commonest messages mean in a config.yaml; any
// other keeps yaml's text.
var yamlWords = map[string]string{
	"found character that cannot start any token":                  "a tab or another character that isn't allowed here",
	"found a tab character where an indentation space is expected": "a tab where spaces are needed",
	"could not find expected ':'":                                  "a colon is missing",
	"mapping values are not allowed in this context":               "a colon isn't allowed here, or the indentation is wrong",
	"did not find expected key":                                    "the indentation doesn't match the lines above",
	"did not find expected ',' or ']'":                             "the list in brackets isn't closed",
	"found unexpected end of stream":                               "the quotation mark isn't closed",
	"did not find expected hexadecimal number":                     "a backslash isn't allowed here",
	"found unknown escape character":                               "a backslash isn't allowed here",
}

var (
	wrongKind = regexp.MustCompile(`^cannot construct !!(\w+) (?:\x60(.*)\x60 )?into (\S+)$`)
	twice     = regexp.MustCompile(`^mapping key "(.*)" already defined at line (\d+)$`)
)

// wrongValue words a value of another kind than its setting: the value of
// yaml's kind tag ("" for a list or a block) for a setting of Go's type.
func wrongValue(tag, value, goType string) string {
	found := fmt.Sprintf("'%s'", value)
	switch {
	case tag == "seq":
		found = "a list"
	case tag == "map":
		found = "a block of settings"
	}
	want := "a block of settings"
	switch {
	case strings.HasPrefix(goType, "int"), strings.HasSuffix(goType, "AuthMode"):
		want = "a whole number"
	case goType == "bool":
		want = "true or false"
	case goType == "string":
		want = "a text"
	case strings.HasPrefix(goType, "[]"):
		want = "a list"
	}
	return found + " isn't " + want
}

func (c *Config) withDefaults() {
	if c.SplitSizeMB <= 0 {
		c.SplitSizeMB = DefaultSplitSizeMB
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.AuthenticationMode == 0 {
		c.AuthenticationMode = AuthModePassword
	}
	if c.PasswordMinLength == 0 {
		c.PasswordMinLength = DefaultPasswordMinLength
	}
	if c.OnUnreadableFile == "" {
		c.OnUnreadableFile = OnUnreadableFail
	}
	if c.Argon2.Time == 0 {
		c.Argon2.Time = int(cryptox.DefaultArgon2Params.Time)
	}
	if c.Argon2.MemoryMB == 0 {
		c.Argon2.MemoryMB = int(cryptox.DefaultArgon2Params.MemoryKB / 1024)
	}
	if c.Argon2.Threads == 0 {
		c.Argon2.Threads = int(cryptox.DefaultArgon2Params.Threads)
	}
}

func (c *Config) validate() error {
	if len(c.SourceDirectories) == 0 {
		return problem.New("config.yaml names no folder to back up.").WithRemedy("Add at least one folder under 'source_directories', e.g. \"C:/Users/Name/Documents\".")
	}
	if c.BackupDirectory == "" {
		return problem.New("config.yaml names no backup directory.").WithRemedy("Set 'backup_directory', e.g. \"C:/Backups\".")
	}
	switch c.LogLevel {
	case "debug", "info":
	default:
		return problem.Errorf("Invalid 'log_level': %q (allowed: debug, info).", c.LogLevel).WithRemedy("Set 'log_level' to 'info' or 'debug'.")
	}
	if c.RetentionKeep < 0 {
		return problem.Errorf("Invalid 'retention_keep': %d (must be 0 or at least %d).", c.RetentionKeep, MinRetentionKeep).WithRemedy(fmt.Sprintf("Use 0 (keep all backups) or %d or more, e.g. 3.", MinRetentionKeep))
	}
	switch c.AuthenticationMode {
	case AuthModePassword, AuthModePasswordYubiKey, AuthModeYubiKey:
	default:
		return problem.Errorf("Invalid 'authentication_mode': %d (allowed: 1 = password only, 2 = password + YubiKey, 3 = YubiKey only).", c.AuthenticationMode).WithRemedy("Set 'authentication_mode' to 1, 2, or 3.")
	}
	switch c.OnUnreadableFile {
	case OnUnreadableFail, OnUnreadableSkip:
	default:
		return problem.Errorf("Invalid 'on_unreadable_file': %q (allowed: fail, skip).", c.OnUnreadableFile).WithRemedy("Set 'on_unreadable_file' to \"fail\" or \"skip\".")
	}
	if c.ReminderDays != nil && (*c.ReminderDays < 0 || *c.ReminderDays > MaxReminderDays) {
		return problem.Errorf("Invalid 'reminder_days': %d (allowed 0-%d).", *c.ReminderDays, MaxReminderDays).WithRemedy(fmt.Sprintf("Set it to the number of days without a backup after which RestoreSafe reminds you, or 0 to turn the reminder off; the default is %d.", DefaultReminderDays))
	}
	d := c.Differential
	if d.FullBackupIntervalDays < 0 || d.FullBackupIntervalDays > MaxFullBackupIntervalDays {
		return problem.Errorf("Invalid 'differential.full_backup_interval_days': %d (allowed 1-%d).", d.FullBackupIntervalDays, MaxFullBackupIntervalDays).WithRemedy(fmt.Sprintf("Set it to the maximum age in days of a full backup; the default is %d.", DefaultFullBackupIntervalDays))
	}
	if d.MaxSizePercent < 0 || d.MaxSizePercent > 100 {
		return problem.Errorf("Invalid 'differential.max_size_percent': %d (allowed 1-100).", d.MaxSizePercent).WithRemedy(fmt.Sprintf("Set it to a percentage of the full backup size; the default is %d.", DefaultMaxSizePercent))
	}
	if d.RetentionKeepDifferentials < 0 {
		return problem.Errorf("Invalid 'differential.retention_keep_differentials': %d (must be >= 0).", d.RetentionKeepDifferentials).WithRemedy("Use 0 (keep all) or a positive number.")
	}
	matcher, err := NewExcludeMatcher(c.Exclude)
	if err != nil {
		return err
	}
	c.ExcludeMatcher = matcher
	if c.PasswordMinLength < PasswordMinLengthFloor || c.PasswordMinLength > PasswordMinLengthMax {
		return problem.Errorf("Invalid 'password_min_length': %d (allowed %d-%d).", c.PasswordMinLength, PasswordMinLengthFloor, PasswordMinLengthMax).WithRemedy(fmt.Sprintf("Set 'password_min_length' to at least %d; the recommended value is %d.", PasswordMinLengthFloor, DefaultPasswordMinLength))
	}
	return nil
}
