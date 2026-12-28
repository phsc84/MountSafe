package job

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

func TestStreamProgressWritesDebugLine(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	logPath := filepath.Join(dir, "progress.log")
	logger, err := logging.NewLogger(logPath, "debug")
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	var inBytes atomic.Int64
	var outBytes atomic.Int64
	var outWriteCalls atomic.Int64
	inBytes.Store(4 * 1024 * 1024)
	outBytes.Store(2 * 1024 * 1024)
	outWriteCalls.Store(2)

	streamProgress{log: logger, name: "Docs", label: "verified", c: fsx.StreamCounters{In: &inBytes, Out: &outBytes, Calls: &outWriteCalls}}.logLine(true)
	logger.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}
	text := string(data)

	if !strings.Contains(text, "I/O progress [Docs] final") {
		t.Fatalf("expected final progress marker in log, got: %s", text)
	}
	if !strings.Contains(text, "verified=2.00 MB") {
		t.Fatalf("expected processed label and value in log, got: %s", text)
	}
	if !strings.Contains(text, "avg write=1024.00 KB") {
		t.Fatalf("expected avg write size in log, got: %s", text)
	}
}

func TestStreamProgressUntilDoneWithNilLogger(t *testing.T) {
	t.Parallel()

	done := make(chan struct{})
	close(done)

	var inBytes atomic.Int64
	var outBytes atomic.Int64
	var outWriteCalls atomic.Int64

	// Should return immediately without panic when logger is nil.
	streamProgress{name: "Docs", label: "verified", c: fsx.StreamCounters{In: &inBytes, Out: &outBytes, Calls: &outWriteCalls}}.untilDone(done)
}

func TestStreamProgressLogsWhenDoneClosedImmediately(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	logPath := filepath.Join(dir, "progress2.log")
	logger, err := logging.NewLogger(logPath, "debug")
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	done := make(chan struct{})
	close(done)

	var inBytes atomic.Int64
	var outBytes atomic.Int64
	var outWriteCalls atomic.Int64
	inBytes.Store(1024 * 1024)

	streamProgress{log: logger, name: "Docs", label: "encrypted", c: fsx.StreamCounters{In: &inBytes, Out: &outBytes, Calls: &outWriteCalls}}.untilDone(done)
	logger.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}
	if !strings.Contains(string(data), "I/O progress [Docs] final") {
		t.Fatalf("expected final progress line in log, got: %s", string(data))
	}
}

func TestStartProgressTrackingStopsCleanly(t *testing.T) {
	t.Parallel()

	var inBytes atomic.Int64
	var outBytes atomic.Int64
	var outWriteCalls atomic.Int64

	stop := StartProgressTracking(nil, "Docs", "encrypted", fsx.StreamCounters{In: &inBytes, Out: &outBytes, Calls: &outWriteCalls})
	stop() // must not deadlock
}

type progressRecorder struct {
	mu      sync.Mutex
	reports []interact.Progress
}

func (r *progressRecorder) Progress(p interact.Progress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, p)
}

func TestTrackProgressReportsStartAndFinalValue(t *testing.T) {
	t.Parallel()
	var done atomic.Int64
	rec := &progressRecorder{}
	stop := TrackProgress(rec, interact.Progress{Item: "Docs", Total: 100}, &done)
	done.Store(100)
	stop()

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.reports) < 2 {
		t.Fatalf("expected at least a start and a final report, got %+v", rec.reports)
	}
	first, last := rec.reports[0], rec.reports[len(rec.reports)-1]
	if first.Done != 0 || last.Done != 100 || last.Total != 100 || last.Item != "Docs" {
		t.Fatalf("unexpected reports: first %+v, last %+v", first, last)
	}
}

func TestTrackProgressWithoutReporterDoesNothing(t *testing.T) {
	t.Parallel()
	var done atomic.Int64
	TrackProgress(nil, interact.Progress{}, &done)()
}

func TestStampAndReportPhase(t *testing.T) {
	t.Parallel()
	rec := &progressRecorder{}
	ReportPhase(rec, interact.PhaseUnlocking)
	Stamp(rec, interact.PhaseRestoring, 2, 3, nil).Progress(interact.Progress{Item: "Docs", Done: 5, Total: 10})
	want := []interact.Progress{
		{Phase: interact.PhaseUnlocking},
		{Phase: interact.PhaseRestoring, Index: 2, Count: 3, Item: "Docs", Done: 5, Total: 10},
	}
	if len(rec.reports) != 2 || rec.reports[0] != want[0] || rec.reports[1] != want[1] {
		t.Fatalf("got %+v, want %+v", rec.reports, want)
	}
	if Stamp(nil, interact.PhaseRestoring, 1, 1, nil) != nil {
		t.Fatal("a nil reporter must stay nil, so TrackProgress reports nothing")
	}
	ReportPhase(nil, interact.PhaseUnlocking) // must not panic
}

// TestStampAddsTheWholePhase: with the sizes of the items, a report
// carries the bytes of the whole phase; an item that reads more than its
// size doesn't move the phase past the next item (GUI spec BR-1).
func TestStampAddsTheWholePhase(t *testing.T) {
	t.Parallel()
	rec := &progressRecorder{}
	sizes := []int64{100, 10, 50}
	Stamp(rec, interact.PhaseBackingUp, 2, 3, sizes).Progress(interact.Progress{Done: 4, Total: 10})
	Stamp(rec, interact.PhaseBackingUp, 2, 3, sizes).Progress(interact.Progress{Done: 12, Total: 10})
	Stamp(rec, interact.PhaseBackingUp, 3, 3, sizes).Progress(interact.Progress{Done: 50, Total: 50})
	Stamp(rec, interact.PhaseBackingUp, 1, 2, sizes).Progress(interact.Progress{Done: 1, Total: 100})
	var got [][2]int64
	for _, p := range rec.reports {
		got = append(got, [2]int64{p.StepDone, p.StepTotal})
	}
	want := [][2]int64{{104, 160}, {110, 160}, {160, 160}, {0, 0}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v (sizes that don't match the count add nothing)", got, want)
	}
	if f := rec.reports[0].StepFraction(); f != 0.65 {
		t.Fatalf("StepFraction %v, want 0.65", f)
	}
	if f := rec.reports[3].StepFraction(); f != 0.01 {
		t.Fatalf("without a phase total StepFraction is the item's, got %v", f)
	}
}

// TestStampFollowsAnEstimate: the total of a differential grows when it
// reads more than expected, and is what it read once it is finished (GUI
// spec BR-3).
func TestStampFollowsAnEstimate(t *testing.T) {
	t.Parallel()
	rec := &progressRecorder{}
	s := Stamp(rec, interact.PhaseBackingUp, 2, 3, []int64{100, 10, 50})
	s.Progress(interact.Progress{Estimated: true, Done: 4, Total: 10})
	s.Progress(interact.Progress{Estimated: true, Done: 30, Total: 10})
	s.Progress(interact.Progress{Estimated: true, Done: 6, Total: 10, Written: 7})
	Stamp(rec, interact.PhaseBackingUp, 1, 1, []int64{0}).Progress(interact.Progress{Estimated: true, Done: 5})
	var got [][3]int64
	for _, p := range rec.reports {
		got = append(got, [3]int64{p.Total, p.StepDone, p.StepTotal})
	}
	want := [][3]int64{{10, 104, 160}, {30, 130, 180}, {10, 106, 156}, {5, 5, 5}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestStreamProgressReadsMissingCountersAsZero(t *testing.T) {
	t.Parallel()

	log, out := testutil.NewLog(t, "debug")
	streamProgress{log: log, name: "Docs", label: "verified"}.logLine(false)
	if !strings.Contains(out(), "input=0.00 MB, verified=0.00 MB, writes=0") {
		t.Fatalf("got %q", out())
	}
}
