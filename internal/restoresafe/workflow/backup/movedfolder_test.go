package backup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/archive"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// A differential stores the files of a renamed folder again. The plan can't
// know them, but the progress has the right total from its first report, and
// a folder that stayed where it was adds nothing (SF-92).
func TestProgressCountsRenamedFolders(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	const moved, stayed = 5000, 300
	for name, size := range map[string]int{`old\deep\a.bin`: moved, `stays\b.bin`: stayed} {
		p := filepath.Join(env.srcDir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		createFile(t, p, string(bytes.Repeat([]byte("x"), size)))
	}
	env.run(t, "OPS040")
	infos, err := catalog.Inventory(env.backupDir)
	if err != nil || len(infos) != 1 {
		t.Fatalf("inventory: %v, %d sets", err, len(infos))
	}
	if err := os.Rename(filepath.Join(env.srcDir, "old"), filepath.Join(env.srcDir, "new")); err != nil {
		t.Fatal(err)
	}

	// Later than the files, as for a full backup of days ago.
	m, err := archive.MeasureSource(archive.BuildOptions{SourceDir: env.srcDir}, time.Now().Add(time.Hour))
	if err != nil || m.Changed != 0 {
		t.Fatalf("the plan's estimate: %+v, %v", m, err)
	}
	name := env.sources[0].BackupName
	plans := map[string]*plan.Folder{name: {Base: &infos[0], DiffNumber: 1}}
	sizes := sourceSizes{names: []string{name}, measures: map[string]archive.SourceMeasure{name: m}, diffs: map[string]bool{name: true}}.estimate(plans).folders
	log, out := testutil.NewLog(t, "info")
	op := &operation{cfg: env.cfg, log: log, logPath: env.logPath, backupDir: env.backupDir, date: "2026-06-01", runID: "OPS041", keySet: env.ks, master: env.master, sizes: sizes}
	var reports []interact.Progress
	if err := op.run(context.Background(), recordProgress{Script: &interacttest.Script{}, reports: &reports}, env.sources, plans); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range reports {
		if p.Phase != interact.PhaseBackingUp {
			continue
		}
		n++
		if p.Total != moved || p.StepTotal != moved {
			t.Errorf("total %d, step %d, want %d from the start: %+v", p.Total, p.StepTotal, moved, p)
		}
		if p.Written > 0 && p.Done != moved {
			t.Errorf("the differential read %d bytes, want %d", p.Done, moved)
		}
	}
	if n == 0 || !strings.Contains(out(), "moved or renamed since the full backup") {
		t.Errorf("%d reports, log:\n%s", n, out())
	}
}
