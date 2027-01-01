package logging

import (
	"bufio"
	"encoding/json"
	"os"
	"time"
)

// Fact is a machine-readable result of an operation. It is written to the
// log file as one line (never to the user's output), so the results of a
// backup run stay with its backup sets and are deleted with them.
type Fact struct {
	// Kind is FactBackup, FactSet, FactVerify, FactCleanup, FactRestore or
	// FactDelete.
	Kind string `json:"kind"`
	// Result is ResultOK, ResultWarnings, ResultFailed or ResultCancelled.
	Result string `json:"result"`
	// Set is the backup set a set, verify or restore fact is about.
	Set string `json:"set,omitempty"`
	// Nonce is the first 16 hex digits of the set nonce of Set (set and
	// verify facts since 2.3): a set that a later one replaced under the same
	// name keeps its facts to itself. Logs of 2.2 and earlier have none.
	Nonce string `json:"nonce,omitempty"`
	// Warnings counts the warnings of a backup run.
	Warnings int `json:"warnings,omitempty"`
	// Skipped counts the files a backup set misses because they could not
	// be read.
	Skipped int `json:"skipped,omitempty"`
	// Stale counts the files a differential could not read and holds in
	// their older version from the full backup.
	Stale int `json:"stale,omitempty"`
	// LeftOut counts the links a backup set doesn't record, Other the
	// sockets, pipes and devices (core spec 6.4.1); logs of 2.3 and earlier
	// count both as LeftOut.
	LeftOut int `json:"left_out,omitempty"`
	Other   int `json:"other,omitempty"`
	// BadNames counts the files and folders whose names Windows can't
	// restore (core spec 5.2.1): left out of a backup set, or not created
	// by a restore of a set made before 2.2.
	BadNames int `json:"bad_names,omitempty"`
	// NoMetadata counts the files and folders a restore wrote and checked,
	// but whose times or attributes the destination refused (core spec 7.2;
	// since 2.3).
	NoMetadata int `json:"no_metadata,omitempty"`
	// Kept is the folder of a restore that completed but couldn't be renamed
	// from its "(incomplete)" name (core spec 7.2.1).
	Kept string `json:"kept,omitempty"`
	// Bytes is what a backup set takes in the backup directory, or what a
	// cleanup or a deletion removed.
	Bytes int64 `json:"bytes,omitempty"`
	// Removed counts the backup sets a cleanup or a deletion removed.
	Removed int `json:"removed,omitempty"`
	// Seconds is the duration of a backup run, rounded up to whole seconds.
	Seconds int64 `json:"seconds,omitempty"`
	// Error is the reason of a failure.
	Error string `json:"error,omitempty"`
	// Unreadable is set when a verification failed because the set couldn't
	// be read, as when a network drive was gone: that says nothing about the
	// set (since 2.4).
	Unreadable bool `json:"unreadable,omitempty"`
	// Whole is set for a verification of a differential that read its full
	// backup too (since 2.4).
	Whole bool `json:"whole,omitempty"`
	// At is when a verification ended, in UTC (since 2.4). It is later than
	// the results of the set known before, also after a clock that was ahead
	// was corrected.
	At time.Time `json:"at,omitzero"`
	// OwnData is set for a verification right after the backup
	// (verify_after_backup), which reads the set's own data and not the full
	// backup of a differential. The log tells by its order: only then does a
	// result that isn't Whole come before that of the run.
	OwnData bool `json:"-"`
	// Time is At, or when the fact was written, from the log line.
	Time time.Time `json:"-"`
}

// Fact kinds and results.
const (
	FactBackup  = "backup"
	FactVerify  = "verify"
	FactSet     = "set"
	FactCleanup = "cleanup"
	FactRestore = "restore"
	FactDelete  = "delete"

	ResultOK        = "ok"
	ResultWarnings  = "warnings"
	ResultFailed    = "failed"
	ResultCancelled = "cancelled"
)

// Fact writes f to the log file.
func (l *Logger) Fact(f Fact) {
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	l.write(SeverityFact, "%s", data)
}

// RunFacts are the facts of one log file.
type RunFacts struct {
	// Backup is the result of the backup run, nil when the log has none.
	Backup *Fact
	// Sets holds what the backup run wrote per backup set name.
	Sets map[string]Fact
	// Verify holds the newest verification result per backup set name; one
	// that is Unreadable only without another.
	Verify map[string]Fact
	// Cleanup is what retention removed after the backup run, nil when it
	// did not run (cancelled, verification failed, or retention disabled).
	Cleanup *Fact
	// Restored holds what a restore found per backup set name: the files
	// the set lacks or holds in an older version.
	Restored map[string]Fact
	// Delete is the newest deletion by hand of the log's sets (core spec
	// 9.1), nil when there was none.
	Delete *Fact
}

// Unread counts the files a backup set could not read when it was made:
// skipped and stale.
func (f Fact) Unread() int { return f.Skipped + f.Stale }

// ReadFacts reads the facts of the log file at path. Lines that are not
// facts, or facts it cannot parse, are skipped: a log written by an older
// version, or edited by hand, yields fewer facts, never an error. Only a log
// that cannot be read is an error.
func ReadFacts(path string) (RunFacts, error) {
	facts := RunFacts{Sets: make(map[string]Fact), Verify: make(map[string]Fact), Restored: make(map[string]Fact)}
	f, err := os.Open(path)
	if err != nil {
		return facts, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		fact, ok := parseFact(scanner.Text())
		if !ok {
			continue
		}
		switch fact.Kind {
		case FactBackup:
			facts.Backup = &fact
		case FactSet:
			if fact.Set != "" {
				facts.Sets[fact.Set] = fact
			}
		case FactCleanup:
			facts.Cleanup = &fact
		case FactDelete:
			facts.Delete = &fact
		case FactVerify:
			fact.OwnData = facts.Backup == nil && !fact.Whole
			if _, known := facts.Verify[fact.Set]; fact.Set != "" && !(known && fact.Unreadable) {
				facts.Verify[fact.Set] = fact
			}
		case FactRestore:
			if fact.Set != "" {
				facts.Restored[fact.Set] = fact
			}
		}
	}
	return facts, scanner.Err()
}

// parseFact parses a line "[2006-01-02 15:04:05] FACT  - {...}".
func parseFact(line string) (Fact, bool) {
	var fact Fact
	l, ok := ParseLine(line)
	if !ok || l.Severity != SeverityFact || json.Unmarshal([]byte(l.Message), &fact) != nil || fact.Kind == "" {
		return Fact{}, false
	}
	fact.Time = l.Time
	if !fact.At.IsZero() {
		fact.Time = fact.At
	}
	return fact, true
}
