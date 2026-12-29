package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"

	"go.yaml.in/yaml/v4"
)

// setting is a config.yaml key that has a default: its path ("argon2.time"
// for a key of a block) and the default as YAML.
type setting struct {
	key, value string
}

// settings are the keys with a default, in the order of config-SAMPLE.yaml.
// The values are the defaults Load applies to a missing key, which aren't
// always the sample's values (the sample keeps 3 chains, the default all).
var settings = []setting{
	{"split_size_mb", strconv.FormatInt(DefaultSplitSizeMB, 10)},
	{"retention_keep", "0"},
	{"differential.enabled", "true"},
	{"differential.full_backup_interval_days", strconv.Itoa(DefaultFullBackupIntervalDays)},
	{"differential.max_size_percent", strconv.Itoa(DefaultMaxSizePercent)},
	{"differential.retention_keep_differentials", "0"},
	{"exclude", "[]"},
	{"on_unreadable_file", strconv.Quote(OnUnreadableFail)},
	{"log_level", `"info"`},
	{"verify_after_backup", "false"},
	{"reminder_days", strconv.Itoa(DefaultReminderDays)},
	{"authentication_mode", strconv.Itoa(int(AuthModePassword))},
	{"recovery_code", "false"},
	{"password_min_length", strconv.Itoa(DefaultPasswordMinLength)},
	{"argon2.time", strconv.Itoa(int(cryptox.DefaultArgon2Params.Time))},
	{"argon2.memory_mb", strconv.Itoa(int(cryptox.DefaultArgon2Params.MemoryKB / 1024))},
	{"argon2.threads", strconv.Itoa(int(cryptox.DefaultArgon2Params.Threads))},
}

// requiredKeys have no default; validate rejects a file without them.
var requiredKeys = []string{"source_directories", "backup_directory"}

// DefaultOf returns the default of a setting as YAML, "" for a block or an
// unknown key.
func DefaultOf(key string) string {
	for _, s := range settings {
		if s.key == key {
			return s.value
		}
	}
	return ""
}

// Raised is a setting whose recommended value a later version raised, while
// the file still has the one config-SAMPLE.yaml had before: probably copied
// from there, not chosen.
type Raised struct {
	Key       string
	Used, Now int
}

// RaisedDefaults returns the settings of c that still have the former value
// of config-SAMPLE.yaml (KDF spec 5.1).
func (c *Config) RaisedDefaults() []Raised {
	const formerMemoryMB = 512 // the sample of 2.0 and 2.1
	now := int(cryptox.DefaultArgon2Params.MemoryKB / 1024)
	if c.Argon2.MemoryMB != formerMemoryMB {
		return nil
	}
	return []Raised{{Key: "argon2.memory_mb", Used: formerMemoryMB, Now: now}}
}

// blockKeys returns the keys of a block ("differential") in settings, without
// the block's name.
func blockKeys(block string) []string {
	var out []string
	for _, s := range settings {
		if b, key, ok := strings.Cut(s.key, "."); ok && b == block {
			out = append(out, key)
		}
	}
	return out
}

// topMapping returns the top-level mapping of a parsed file, nil for an
// empty file or one whose top level isn't a mapping.
func topMapping(doc *yaml.Node) *yaml.Node {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	return doc.Content[0]
}

// lookup returns the key and value nodes of key in mapping m; nil when m
// isn't a mapping or has no such key.
func lookup(m *yaml.Node, key string) (k, v *yaml.Node) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// missingKeys lists the settings that root lacks, in the order of settings:
// a block missing entirely by its name, otherwise its single keys by path.
func missingKeys(root *yaml.Node) []string {
	var out []string
	seen := make(map[string]bool)
	for _, s := range settings {
		block, _, nested := strings.Cut(s.key, ".")
		if !nested {
			if k, _ := lookup(root, s.key); k == nil {
				out = append(out, s.key)
			}
			continue
		}
		if seen[block] {
			continue
		}
		seen[block] = true
		_, b := lookup(root, block)
		keys := blockKeys(block)
		var missing []string
		for _, key := range keys {
			if k, _ := lookup(b, key); k == nil {
				missing = append(missing, block+"."+key)
			}
		}
		if len(missing) == len(keys) {
			out = append(out, block)
		} else {
			out = append(out, missing...)
		}
	}
	return out
}

// RetiredKeys are settings that earlier versions had. A file that still has
// one loads; the setting is ignored and listed in RetiredKeys (GUI spec
// 11.6). A key belongs here only when ignoring its value is harmless: a
// setting that is renamed, or whose meaning moves to another, needs its
// value carried over instead.
var RetiredKeys = []string{"io_diagnostics", "yubikey_spare"}

// Retired is a setting of an earlier version that a file still has: its
// path and the line it is on.
type Retired struct {
	Key  string
	Line int
}

// String returns the key and its line: "yubikey_spare (line 101)".
func (r Retired) String() string { return fmt.Sprintf("%s (line %d)", r.Key, r.Line) }

// unknownKeys sorts the keys of root, the top-level mapping of a file, that
// are neither in settings nor required into retired ones and an error that
// names the others, nil when there are none. A key of a block is named by
// its path ("differential.interval") and the line it is on.
func unknownKeys(root *yaml.Node) (retired []Retired, unknownErr error) {
	known := make(map[string]bool)
	blocks := make(map[string]bool)
	for _, s := range settings {
		known[s.key] = true
		if block, _, nested := strings.Cut(s.key, "."); nested {
			known[block], blocks[block] = true, true
		}
	}
	for _, key := range requiredKeys {
		known[key] = true
	}
	var unknown []string
	check := func(k *yaml.Node, key string) {
		switch {
		case known[key]:
		case slices.Contains(RetiredKeys, key):
			retired = append(retired, Retired{Key: key, Line: k.Line})
		default:
			unknown = append(unknown, fmt.Sprintf("'%s' (line %d)", key, k.Line))
		}
	}
	if root != nil {
		for i := 0; i+1 < len(root.Content); i += 2 {
			k, v := root.Content[i], root.Content[i+1]
			check(k, k.Value)
			if blocks[k.Value] && v.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(v.Content); j += 2 {
					check(v.Content[j], k.Value+"."+v.Content[j].Value)
				}
			}
		}
	}
	remedy := "Check the spelling, or remove the line; config-SAMPLE.yaml describes every setting."
	switch len(unknown) {
	case 0:
	case 1:
		unknownErr = problem.New("config.yaml has an unknown setting: " + unknown[0] + ".").WithRemedyOnOwnLine(remedy)
	default:
		unknownErr = problem.New("config.yaml has unknown settings: " + strings.Join(unknown, ", ") + ".").WithRemedyOnOwnLine(remedy)
	}
	return retired, unknownErr
}
