package config

import (
	"fmt"

	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
)

// Argon2Finding is an argon2 setting that new keys shouldn't be created with
// (KDF spec 5.1).
type Argon2Finding struct {
	// Key is the setting's path, Value its value.
	Key   string
	Value int
	// Min and Max are the limits it is outside of: the enrollment limits, or
	// the read limits when OutOfRange is set. New keys can be created with
	// the former, not with the latter.
	Min, Max   int
	OutOfRange bool
}

// Text words the finding as a sentence.
func (f Argon2Finding) Text() string {
	switch {
	case f.OutOfRange:
		return fmt.Sprintf("%s is %d; it must be between %d and %d.", f.Key, f.Value, f.Min, f.Max)
	case f.Value < f.Min:
		return fmt.Sprintf("%s is %d; new keys should use at least %d.", f.Key, f.Value, f.Min)
	}
	return fmt.Sprintf("%s is %d; new keys should use at most %d.", f.Key, f.Value, f.Max)
}

// Findings returns the settings outside the enrollment limits, in the order
// of config.yaml; nil when new keys are as strong as they should be. A
// setting of 0 has its default.
func (a Argon2) Findings() []Argon2Finding {
	const mib = 1024 // KiB
	var out []Argon2Finding
	for _, s := range []struct {
		key                                    string
		value                                  int
		enrollMin, enrollMax, readMin, readMax int
	}{
		{"argon2.time", a.Time, cryptox.EnrollMinArgonTime, cryptox.EnrollMaxArgonTime, Argon2MinTime, Argon2MaxTime},
		{"argon2.memory_mb", a.MemoryMB, cryptox.EnrollMinArgonMemoryKB / mib, cryptox.EnrollMaxArgonMemoryKB / mib, Argon2MinMemoryMB, Argon2MaxMemoryMB},
		{"argon2.threads", a.Threads, cryptox.EnrollMinArgonThreads, cryptox.EnrollMaxArgonThreads, Argon2MinThreads, Argon2MaxThreads},
	} {
		switch {
		case s.value == 0:
		case s.value < s.readMin || s.value > s.readMax:
			out = append(out, Argon2Finding{Key: s.key, Value: s.value, Min: s.readMin, Max: s.readMax, OutOfRange: true})
		case s.value < s.enrollMin || s.value > s.enrollMax:
			out = append(out, Argon2Finding{Key: s.key, Value: s.value, Min: s.enrollMin, Max: s.enrollMax})
		}
	}
	return out
}
