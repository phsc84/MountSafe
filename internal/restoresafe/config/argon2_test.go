package config

import (
	"fmt"
	"testing"
)

// KDF spec 5.1: every value loads and is kept as it is; the findings say
// which ones new keys shouldn't (4.2) or can't (4.3) be created with.
func TestArgon2Findings(t *testing.T) {
	t.Parallel()
	const notAdvised, outOfRange = false, true
	for _, tc := range []struct {
		time, memory, threads int
		want                  []Argon2Finding
	}{
		{2, 4096, 4, nil},
		{1, 4096, 1, nil},
		{10, 32768, 16, nil},
		{3, 512, 4, []Argon2Finding{{"argon2.memory_mb", 512, 4096, 32768, notAdvised}}}, // config-SAMPLE.yaml up to 2.1
		{2, 4095, 4, []Argon2Finding{{"argon2.memory_mb", 4095, 4096, 32768, notAdvised}}},
		{2, 64, 4, []Argon2Finding{{"argon2.memory_mb", 64, 4096, 32768, notAdvised}}},
		{2, 63, 4, []Argon2Finding{{"argon2.memory_mb", 63, 64, 32768, outOfRange}}},
		{2, 32769, 4, []Argon2Finding{{"argon2.memory_mb", 32769, 64, 32768, outOfRange}}},
		{11, 4096, 17, []Argon2Finding{{"argon2.time", 11, 1, 10, notAdvised}, {"argon2.threads", 17, 1, 16, notAdvised}}},
		{20, 4096, 255, []Argon2Finding{{"argon2.time", 20, 1, 10, notAdvised}, {"argon2.threads", 255, 1, 16, notAdvised}}},
		{21, 4096, 256, []Argon2Finding{{"argon2.time", 21, 1, 20, outOfRange}, {"argon2.threads", 256, 1, 255, outOfRange}}},
		{-1, 4096, -1, []Argon2Finding{{"argon2.time", -1, 1, 20, outOfRange}, {"argon2.threads", -1, 1, 255, outOfRange}}},
	} {
		cfg, err := loadConfigText(t, fmt.Sprintf("argon2:\n  time: %d\n  memory_mb: %d\n  threads: %d\n", tc.time, tc.memory, tc.threads))
		if err != nil {
			t.Errorf("%d/%d/%d: %v", tc.time, tc.memory, tc.threads, err)
			continue
		}
		if cfg.Argon2 != (Argon2{Time: tc.time, MemoryMB: tc.memory, Threads: tc.threads}) {
			t.Errorf("%d/%d/%d was changed to %+v", tc.time, tc.memory, tc.threads, cfg.Argon2)
		}
		got := cfg.Argon2.Findings()
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%d/%d/%d: findings %+v, want %+v", tc.time, tc.memory, tc.threads, got, tc.want)
		}
	}
	if f := (Argon2{}).Findings(); f != nil {
		t.Errorf("settings that are missing have their defaults, got %+v", f)
	}
}

func TestArgon2FindingText(t *testing.T) {
	t.Parallel()
	for want, f := range map[string]Argon2Finding{
		"argon2.memory_mb is 512; new keys should use at least 4096.": {"argon2.memory_mb", 512, 4096, 32768, false},
		"argon2.time is 15; new keys should use at most 10.":          {"argon2.time", 15, 1, 10, false},
		"argon2.threads is 300; it must be between 1 and 255.":        {"argon2.threads", 300, 1, 255, true},
	} {
		if got := f.Text(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
