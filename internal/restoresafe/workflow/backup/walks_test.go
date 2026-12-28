package backup

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/archive"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
)

// A backup measures each source once, for its plan, and takes the total of
// the progress bar from that measurement instead of walking the source once
// more (refactoring 2.2 RF-143). Not parallel: it replaces measureSourceFn.
func TestRunMeasuresEachSourceOnce(t *testing.T) {
	var walks atomic.Int32
	measureSourceFn = func(opts archive.BuildOptions, since time.Time) (archive.SourceMeasure, error) {
		walks.Add(1)
		return archive.MeasureSource(opts, since)
	}
	t.Cleanup(func() { measureSourceFn = archive.MeasureSource })

	e := newPreviewEnv(t, 0, 0)
	cfg := *e.cfg
	cfg.BackupDirectory = e.dir
	var reports []interact.Progress
	ui := recordProgress{Script: &interacttest.Script{Starts: startAnswers("y"), Secrets: []string{"walks only once, please", "walks only once, please"}}, reports: &reports}
	if err := Run(context.Background(), ui, &cfg, ""); err != nil {
		t.Fatalf("backup failed: %v", err)
	}
	if n := walks.Load(); n != 1 {
		t.Fatalf("the source was measured %d times, want 1 (the plan's)", n)
	}
	total := int64(len("current content"))
	for _, p := range reports {
		if p.Phase == interact.PhaseBackingUp && (p.Total != total || p.StepTotal != total) {
			t.Fatalf("progress total %d, step %d, want the plan's measurement %d: %+v", p.Total, p.StepTotal, total, p)
		}
	}
	if len(reports) == 0 {
		t.Fatal("no progress was reported")
	}
}
