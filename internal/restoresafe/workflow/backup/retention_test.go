package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"

	"golang.org/x/sys/windows"
)

type retentionEnv struct {
	dir    string
	ks     *container.KeySet
	master []byte
}

func newRetentionEnv(t *testing.T) *retentionEnv {
	t.Helper()
	ks, master := testutil.NewPasswordKeySet(t, []byte("pw"))
	return &retentionEnv{dir: t.TempDir(), ks: ks, master: master}
}

// writeFull writes a small, complete full backup set and returns its entry.
func (e *retentionEnv) writeFull(t *testing.T, directory, chainID, date string) naming.BackupEntry {
	t.Helper()
	src := filepath.Join(t.TempDir(), directory)
	createFile(t, filepath.Join(src, "f.txt"), "content of "+chainID)
	entry := naming.BackupEntry{DirectoryName: directory, ChainID: naming.BackupID(chainID), Date: date}
	testutil.WriteFullSet(t, src, e.dir, entry, e.ks, e.master)
	return entry
}

// writeDiffs writes differentials 1..n of the full backup base (created
// with writeFull) and returns their entries.
func (e *retentionEnv) writeDiffs(t *testing.T, base naming.BackupEntry, n int) []naming.BackupEntry {
	t.Helper()
	src := filepath.Join(t.TempDir(), base.DirectoryName)
	var out []naming.BackupEntry
	for i := 1; i <= n; i++ {
		createFile(t, filepath.Join(src, "f.txt"), fmt.Sprintf("content of %s, change %d", base.ChainID, i))
		out = append(out, testutil.WriteDiffSet(t, src, e.dir, base, i, base.Date, e.ks, e.master))
	}
	return out
}

func (e *retentionEnv) parts(t *testing.T, entry naming.BackupEntry) []string {
	t.Helper()
	parts, err := catalog.CollectParts(e.dir, entry)
	if err != nil {
		t.Fatal(err)
	}
	return parts
}

func docsSources() []plan.Source {
	return []plan.Source{{Resolved: "C:/src/Docs", BackupName: "Docs"}}
}

func TestApplyRetentionPolicySkipsWhenDisabled(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var log *logging.Logger
	if err := applyRetentionPolicy(dir, knownSets{}, 0, 0, []plan.Source{{Resolved: dir}}, nil, log); err != nil {
		t.Fatalf("expected no error when retention is disabled, got: %v", err)
	}
}

func TestApplyRetentionPolicySkipsWhenAllSourcesHaveErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sources := []plan.Source{{Resolved: dir, Err: errors.New("inaccessible")}}
	if err := applyRetentionPolicy(dir, knownSets{}, 1, 0, sources, nil, nil); err != nil {
		t.Fatalf("expected nil when directorySet is empty, got: %v", err)
	}
}

func TestApplyRetentionPolicyKeepsAllWhenBelowRetentionLimit(t *testing.T) {
	env := newRetentionEnv(t)
	entry := env.writeFull(t, "Docs", "ONE001", "2026-03-14")
	if err := applyRetentionPolicy(env.dir, knownSets{}, 2, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range env.parts(t, entry) {
		assertExists(t, p)
	}
}

func TestApplyRetentionPolicyDeletesOlderChains(t *testing.T) {
	env := newRetentionEnv(t)
	older := env.writeFull(t, "Docs", "AAA001", "2026-03-13")
	olderParts := env.parts(t, older)
	newer := env.writeFull(t, "Docs", "BBB002", "2026-03-14")
	other := env.writeFull(t, "Pics", "AAA001", "2026-03-13")

	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range olderParts {
		assertNotExists(t, p)
	}
	for _, p := range env.parts(t, newer) {
		assertExists(t, p)
	}
	// Directories that are not configured sources are never touched.
	for _, p := range env.parts(t, other) {
		assertExists(t, p)
	}
}

// truncateSet damages a set's last part so its trailer is missing (the set
// becomes incomplete) and sets the part's modification time.
func (e *retentionEnv) truncateSet(t *testing.T, entry naming.BackupEntry, mtime time.Time) string {
	t.Helper()
	parts := e.parts(t, entry)
	last := parts[len(parts)-1]
	fi, err := os.Stat(last)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(last, fi.Size()-10); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(last, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return last
}

// Core spec 9 (SF-98): an incomplete set may be a backup that the user is
// moving back, so the cleanup deletes none by itself, however old.
func TestApplyRetentionPolicyKeepsIncompleteSets(t *testing.T) {
	env := newRetentionEnv(t)
	oldEntry := env.writeFull(t, "Docs", "OLD001", "2026-03-10")
	recentEntry := env.writeFull(t, "Docs", "NEW003", "2026-03-15")
	env.writeFull(t, "Docs", "BBB002", "2026-03-14")

	old := env.truncateSet(t, oldEntry, time.Now().Add(-24*time.Hour))
	recent := env.truncateSet(t, recentEntry, time.Now().Add(time.Hour))

	if err := applyRetentionPolicy(env.dir, knownSets{}, 5, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	assertExists(t, old)
	assertExists(t, recent)
}

// Core spec 9 (SF-98): what the user puts into the backup directory while a
// backup runs wasn't in the plan they confirmed, so this run deletes nothing
// of its chain; the next one does.
func TestBackupKeepsWhatArrivesWhileItRuns(t *testing.T) {
	for _, tc := range []struct {
		name string
		// away are the sets that arrive during the run.
		away func(full naming.BackupEntry, diffs []naming.BackupEntry) []naming.BackupEntry
	}{
		{"a whole backup", func(full naming.BackupEntry, diffs []naming.BackupEntry) []naming.BackupEntry {
			return append([]naming.BackupEntry{full}, diffs...)
		}},
		{"the last differential", func(_ naming.BackupEntry, diffs []naming.BackupEntry) []naming.BackupEntry { return diffs[1:] }},
		{"the full backup", func(full naming.BackupEntry, _ []naming.BackupEntry) []naming.BackupEntry {
			return []naming.BackupEntry{full}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newPreviewEnv(t, 1, 0)
			full := env.writeLargeFull(t, "OLD001", "2026-03-10")
			diffs := env.writeDiffs(t, full, 2)
			env.writeFull(t, "Docs", "NEW002", "2026-03-15")
			elsewhere := t.TempDir()
			var arriving []string
			for _, e := range tc.away(full, diffs) {
				arriving = append(arriving, env.parts(t, e)...)
			}
			for _, p := range arriving {
				if err := os.Rename(p, filepath.Join(elsewhere, filepath.Base(p))); err != nil {
					t.Fatal(err)
				}
			}
			prev := testHookBeforeVerify
			t.Cleanup(func() { testHookBeforeVerify = prev })
			testHookBeforeVerify = func(string, []naming.BackupEntry) {
				testHookBeforeVerify = prev
				for _, p := range arriving {
					if err := os.Rename(filepath.Join(elsewhere, filepath.Base(p)), p); err != nil {
						t.Error(err)
					}
				}
			}

			env.previewAndRun(t, "f")
			for _, e := range append([]naming.BackupEntry{full}, diffs...) {
				if len(env.parts(t, e)) == 0 {
					t.Errorf("%s was deleted by the run it arrived in", e)
				}
			}
			env.previewAndRun(t, "f")
			if parts := env.parts(t, full); len(parts) != 0 {
				t.Errorf("the next run lists the chain in its plan and deletes it; left: %v", parts)
			}
		})
	}
}

func TestApplyRetentionPolicySkipsWhenASetIsUnreadable(t *testing.T) {
	env := newRetentionEnv(t)
	older := env.writeFull(t, "Docs", "AAA001", "2026-03-13")
	env.writeFull(t, "Docs", "BBB002", "2026-03-14")
	foreign := naming.PartFileName(env.dir, naming.BackupEntry{DirectoryName: "Docs", ChainID: "ZZZ999", Date: "2026-03-15"}, 1)
	createFile(t, foreign, "not a RestoreSafe backup")

	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range env.parts(t, older) {
		assertExists(t, p)
	}
	assertExists(t, foreign)
}

func TestApplyRetentionPolicyNeverTouchesLegacyFiles(t *testing.T) {
	env := newRetentionEnv(t)
	env.writeFull(t, "Docs", "BBB002", "2026-03-14")
	legacyPart := filepath.Join(env.dir, "[Docs]_2026-01-01_OLD001-001.enc")
	legacyChallenge := filepath.Join(env.dir, "[Docs]_2026-01-01_OLD001.challenge")
	legacyLog := filepath.Join(env.dir, "2026-01-01_OLD001.log")
	for _, p := range []string{legacyPart, legacyChallenge, legacyLog} {
		createFile(t, p, "1.x")
	}

	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{legacyPart, legacyChallenge, legacyLog} {
		assertExists(t, p)
	}
}

func TestApplyRetentionPolicyDeletesChainWithItsDifferentials(t *testing.T) {
	env := newRetentionEnv(t)
	older := env.writeFull(t, "Docs", "AAA001", "2026-03-13")
	olderDiffs := env.writeDiffs(t, older, 2)
	var olderParts []string
	for _, e := range append([]naming.BackupEntry{older}, olderDiffs...) {
		olderParts = append(olderParts, env.parts(t, e)...)
	}
	newer := env.writeFull(t, "Docs", "BBB002", "2026-03-14")
	newerDiffs := env.writeDiffs(t, newer, 1)

	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range olderParts {
		assertNotExists(t, p)
	}
	for _, e := range append([]naming.BackupEntry{newer}, newerDiffs...) {
		for _, p := range env.parts(t, e) {
			assertExists(t, p)
		}
	}
}

func TestApplyRetentionPolicyKeepsNewestDifferentials(t *testing.T) {
	env := newRetentionEnv(t)
	// A large file in the full backup keeps the differentials small relative
	// to it, so the next backup is planned as a differential.
	src := filepath.Join(t.TempDir(), "Docs")
	createFile(t, filepath.Join(src, "big.bin"), strings.Repeat("x", 200_000))
	full := naming.BackupEntry{DirectoryName: "Docs", ChainID: "AAA001", Date: "2026-03-13"}
	testutil.WriteFullSet(t, src, env.dir, full, env.ks, env.master)
	diffs := env.writeDiffs(t, full, 3)

	log, out := testutil.NewLog(t, "info")
	if err := applyRetentionPolicy(env.dir, knownSets{}, 0, 1, docsSources(), nil, log); err != nil {
		t.Fatal(err)
	}
	infos, _ := catalog.Inventory(env.dir)
	kept := map[naming.BackupEntry]bool{}
	for _, info := range infos {
		kept[info.Entry] = true
	}
	if !kept[full] || !kept[diffs[2]] || kept[diffs[0]] || kept[diffs[1]] || len(infos) != 2 {
		t.Fatalf("expected full + DIFF003 to remain, got %v", kept)
	}
	if !strings.Contains(out(), "retention: keep all chains, 1 differential(s) per chain") {
		t.Fatalf("expected the policy in the log, got %q", out())
	}

	// The next differential continues the numbering: numbers are never reused.
	cfg := &config.Config{}
	p := plan.Folders(cfg, infos, docsSources(), plan.Keys{Existing: env.ks}, false, time.Now())["Docs"]
	if !p.IsDiff() || p.DiffNumber != 4 {
		t.Fatalf("expected differential 004 next, got %+v", p)
	}
}

func TestApplyRetentionPolicyAppliesDifferentialLimitToEveryKeptChain(t *testing.T) {
	env := newRetentionEnv(t)
	older := env.writeFull(t, "Docs", "AAA001", "2026-03-13")
	olderDiffs := env.writeDiffs(t, older, 2)
	newer := env.writeFull(t, "Docs", "BBB002", "2026-03-14")
	newerDiffs := env.writeDiffs(t, newer, 2)

	if err := applyRetentionPolicy(env.dir, knownSets{}, 2, 1, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []naming.BackupEntry{olderDiffs[0], newerDiffs[0]} {
		for _, p := range env.parts(t, gone) {
			assertNotExists(t, p)
		}
	}
	infos, _ := catalog.Inventory(env.dir)
	if len(infos) != 4 {
		t.Fatalf("expected 2 fulls + newest differential of each, got %d sets", len(infos))
	}
}

func TestApplyRetentionPolicyHoldsDirectoriesWithSkippedFiles(t *testing.T) {
	env := newRetentionEnv(t)
	older := env.writeFull(t, "Docs", "AAA001", "2026-03-13")
	env.writeFull(t, "Docs", "BBB002", "2026-03-14")

	log, out := testutil.NewLog(t, "info")
	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), map[string]bool{"Docs": true}, log); err != nil {
		t.Fatal(err)
	}
	for _, p := range env.parts(t, older) {
		assertExists(t, p)
	}
	if !strings.Contains(out(), "Cleanup old data skipped for [Docs]") {
		t.Fatalf("expected hold message, got %q", out())
	}
}

func TestDeleteOrphanLogFilesKeepsActiveRunLogs(t *testing.T) {
	env := newRetentionEnv(t)
	active := env.writeFull(t, "Docs", "ABC123", "2026-03-14")

	activeLog := naming.LogFileName(env.dir, active.Date, active.ChainID)
	orphanLog := naming.LogFileName(env.dir, "2026-03-13", "ZZZ999")
	unrelated := filepath.Join(env.dir, "notes.log")
	createFile(t, activeLog, "active")
	createFile(t, orphanLog, "orphan")
	createFile(t, unrelated, "keep")

	deleted, err := deleteOrphanLogFiles(env.dir)
	if err != nil {
		t.Fatalf("deleteOrphanLogFiles returned error: %v", err)
	}
	if len(deleted) != 1 {
		t.Fatalf("expected exactly 1 deleted orphan log, got %v", deleted)
	}
	assertExists(t, activeLog)
	assertNotExists(t, orphanLog)
	assertExists(t, unrelated)
}

func TestDeleteOrphanLogFilesReturnZeroWhenTargetMissing(t *testing.T) {
	t.Parallel()
	deleted, err := deleteOrphanLogFiles(filepath.Join(t.TempDir(), "nonexistent"))
	if err != nil || len(deleted) != 0 {
		t.Fatalf("expected no error and no deletions, got %v, %v", deleted, err)
	}
}

func createFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("failed to create parent directories: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to create file %s: %v", path, err)
	}
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected file to exist: %s (%v)", path, err)
	}
}

func assertNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected file to be removed: %s", path)
	}
}

// TestApplyRetentionPolicyCountsOnlyChainsWithACompleteFull: a newer chain
// whose full backup is incomplete doesn't count, so the older complete
// chain is the one retention keeps (core spec 9, counting).
func TestApplyRetentionPolicyCountsOnlyChainsWithACompleteFull(t *testing.T) {
	env := newRetentionEnv(t)
	older := env.writeFull(t, "Docs", "AAA001", "2026-03-13")
	newer := env.writeFull(t, "Docs", "BBB002", "2026-03-14")
	env.truncateSet(t, newer, time.Now().Add(time.Hour))

	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, e := range []naming.BackupEntry{older, newer} {
		for _, p := range env.parts(t, e) {
			assertExists(t, p)
		}
	}
}

// TestApplyRetentionPolicyDeletesDifferentialsFirstAndStopsAChain: a chain
// is deleted from its highest differential down to its full backup, and a
// deletion that fails stops that chain, so no differential is ever left
// without its full backup (core spec 9).
func TestApplyRetentionPolicyDeletesDifferentialsFirstAndStopsAChain(t *testing.T) {
	env := newRetentionEnv(t)
	older := env.writeFull(t, "Docs", "AAA001", "2026-03-13")
	diffs := env.writeDiffs(t, older, 2)
	env.writeFull(t, "Docs", "BBB002", "2026-03-14")

	// The highest differential can't be deleted: nothing of the chain is.
	release := holdAgainstDelete(t, env.parts(t, diffs[1])[0])
	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, nil); err == nil {
		t.Fatal("a locked differential must fail the cleanup")
	}
	release()
	for _, e := range []naming.BackupEntry{older, diffs[0], diffs[1]} {
		for _, p := range env.parts(t, e) {
			assertExists(t, p)
		}
	}

	// The full backup can't be deleted: both differentials go first, the
	// full stays.
	fullParts := env.parts(t, older)
	release = holdAgainstDelete(t, fullParts[0])
	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, nil); err == nil {
		t.Fatal("a locked full backup must fail the cleanup")
	}
	release()
	for _, e := range diffs {
		if parts, _ := catalog.CollectParts(env.dir, e); len(parts) != 0 {
			t.Fatalf("differential %s should be gone, has %v", e, parts)
		}
	}
	for _, p := range fullParts {
		assertExists(t, p)
	}
}

// holdAgainstDelete opens path so that it can be read but not deleted, as
// another program reading a part does; unlike filelock.Hold, the inventory
// still reads it.
func holdAgainstDelete(t *testing.T, path string) (release func()) {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	release = sync.OnceFunc(func() { windows.CloseHandle(h) })
	t.Cleanup(release)
	return release
}

// TestApplyRetentionPolicyKeepsTheNewestCompleteDifferential: with one
// differential per chain, the newest complete one stays, and so does an
// incomplete one with a higher number, so numbers are never reused (core
// spec 9).
func TestApplyRetentionPolicyKeepsTheNewestCompleteDifferential(t *testing.T) {
	env := newRetentionEnv(t)
	src := filepath.Join(t.TempDir(), "Docs")
	createFile(t, filepath.Join(src, "big.bin"), strings.Repeat("x", 200_000))
	full := naming.BackupEntry{DirectoryName: "Docs", ChainID: "AAA001", Date: "2026-03-13"}
	testutil.WriteFullSet(t, src, env.dir, full, env.ks, env.master)
	diffs := env.writeDiffs(t, full, 3)
	env.truncateSet(t, diffs[2], time.Now().Add(time.Hour))

	if err := applyRetentionPolicy(env.dir, knownSets{}, 0, 1, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	infos, _ := catalog.Inventory(env.dir)
	kept := map[naming.BackupEntry]bool{}
	for _, info := range infos {
		kept[info.Entry] = true
	}
	if !kept[full] || kept[diffs[0]] || !kept[diffs[1]] || !kept[diffs[2]] || len(infos) != 3 {
		t.Fatalf("expected the full, DIFF002 (newest complete) and DIFF003 (incomplete, higher), got %v", kept)
	}
}

// Core spec 9: a full backup whose last file is missing, for example while
// the user copies it back, is all that its differentials have. Its other
// files stay as long as a complete differential needs them.
func TestApplyRetentionPolicyKeepsAnIncompleteFullThatDifferentialsNeed(t *testing.T) {
	env := newRetentionEnv(t)
	base := env.writeFull(t, "Docs", "OLD001", "2026-03-10")
	env.writeDiffs(t, base, 1)
	env.writeFull(t, "Docs", "NEW003", "2026-03-15")
	last := env.truncateSet(t, base, time.Now().Add(-24*time.Hour))

	if err := applyRetentionPolicy(env.dir, knownSets{}, 3, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	assertExists(t, last)
}
