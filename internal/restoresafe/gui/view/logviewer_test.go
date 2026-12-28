package view

import (
	"testing"
	"time"
)

// GUI spec BR-7 (SF-16): while a run goes on, the log window adds the new
// lines; when the text no longer starts with what it shows, it rebuilds.
func TestLogUpdateAddsTheNewLines(t *testing.T) {
	t.Parallel()
	first := "[2026-12-17 10:00:00] INFO  - Backup started\n[2026-12-17 10:00:01] INFO  - Processing source directory: D:\\Docs\n"
	shown := LogLinesOf(first, LogAll)
	more := first + "[2026-12-17 10:00:05] WARN  - A warning\n[2026-12-17 10:00:06] INFO  - Done\n"

	all, added, rebuilt := LogUpdate(shown, more, LogAll)
	if rebuilt || len(added) != 2 || len(all) != 4 || added[0].Tone != ToneWarning {
		t.Fatalf("added %+v, rebuilt %v", added, rebuilt)
	}
	if _, added, rebuilt := LogUpdate(all, more, LogAll); rebuilt || len(added) != 0 {
		t.Fatalf("nothing new: added %+v, rebuilt %v", added, rebuilt)
	}
	// With the filter, the first warning replaces the line that says there
	// are none; a later one is added.
	if _, _, rebuilt := LogUpdate(LogLinesOf(first, LogWarnings), more, LogWarnings); !rebuilt {
		t.Fatal("filtered: the first warning must rebuild")
	}
	later := more + "[2026-12-17 10:00:07] ERROR - An error\n"
	if _, added, rebuilt := LogUpdate(LogLinesOf(more, LogWarnings), later, LogWarnings); rebuilt || len(added) != 1 || added[0].Tone != ToneError {
		t.Fatalf("filtered: added %+v, rebuilt %v", added, rebuilt)
	}
	// A log that changed in front is shown anew.
	if _, _, rebuilt := LogUpdate(all, "[2026-12-17 10:00:07] INFO  - Other\n", LogAll); !rebuilt {
		t.Fatal("a changed log must be rebuilt")
	}
}

func TestLogRunningTitle(t *testing.T) {
	t.Parallel()
	for elapsed, want := range map[time.Duration]string{
		5 * time.Second:                         "Log (x.log) · running for 0:05",
		3*time.Minute + 5*time.Second:           "Log (x.log) · running for 3:05",
		time.Hour + 2*time.Minute + time.Second: "Log (x.log) · running for 1:02:01",
	} {
		if got := LogRunningTitle("Log (x.log)", elapsed); got != want {
			t.Errorf("%v: %q, want %q", elapsed, got, want)
		}
	}
}
