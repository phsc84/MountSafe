package restore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/inventory"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
)

// Core spec 7.2 (SF-48): a differential is read with its full backup, but
// needs only the space of the files it restores.

func TestPreflightDoesNotRefuseADifferentialByItsEstimate(t *testing.T) {
	t.Parallel()

	full := restorePreflightItem{}
	full.Entry, full.TotalSizeBytes = docsEntry, 60
	diff := full
	diff.Entry.DiffNumber, diff.TotalSizeBytes = 1, 60
	for _, tc := range []struct {
		name  string
		items []restorePreflightItem
		free  fsx.FreeSpace
		want  interact.Code
	}{
		{"both fit", []restorePreflightItem{full, diff}, fsx.FreeSpace{Bytes: 120}, ""},
		{"the differential may not fit", []restorePreflightItem{full, diff}, fsx.FreeSpace{Bytes: 119}, interact.CodeRestoreSpaceUncertain},
		{"the full backup just fits", []restorePreflightItem{full, diff}, fsx.FreeSpace{Bytes: 60}, interact.CodeRestoreSpaceUncertain},
		{"the full backup doesn't fit", []restorePreflightItem{full, diff}, fsx.FreeSpace{Bytes: 59}, interact.CodeSpaceInsufficient},
		{"unknown", []restorePreflightItem{full}, fsx.FreeSpace{Err: errors.New("no answer")}, interact.CodeFreeSpaceUnknown},
	} {
		report := restorePreflightReport(&config.Config{}, t.TempDir(), t.TempDir(), tc.free, tc.items, config.AuthModePassword, func() error { return nil })
		var got interact.Code
		for _, issue := range report.Issues {
			got = issue.Code
			if blocks := issue.Status == interact.StatusError; blocks == (got == interact.CodeRestoreSpaceUncertain) {
				t.Errorf("%s: %s has the status %v", tc.name, got, issue.Status)
			}
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		if blocked := validateRestoreTargetSpace(tc.free, tc.items) != nil; blocked != (tc.want == interact.CodeSpaceInsufficient) {
			t.Errorf("%s: blocked %v", tc.name, blocked)
		}
	}
}

func TestCheckSpaceAddsTheFiles(t *testing.T) {
	t.Parallel()

	m := &manifest.Manifest{Entries: []manifest.Entry{
		{Path: "a", Type: manifest.TypeFile, Size: 40}, {Path: "d", Type: manifest.TypeDir}, {Path: "s", Type: manifest.TypeSkipped, Size: 7}, {Path: "b", Type: manifest.TypeFile, Size: 20},
	}}
	for _, free := range []fsx.FreeSpace{{Bytes: 60}, {Err: errors.New("no answer")}} {
		if err := checkSpace(m, free); err != nil {
			t.Errorf("%+v: %v", free, err)
		}
	}
	err := checkSpace(m, fsx.FreeSpace{Bytes: 59})
	if err == nil {
		t.Fatal("60 bytes don't fit into 59")
	}
	testutil.CheckMessage(t, err)
}

// The files of a full backup were deleted since: the differential fits where
// both backups together don't, and what doesn't fit is refused before
// anything is written.
func TestADifferentialIsRestoredWhereItsFilesFit(t *testing.T) {
	prev := freeSpaceFn
	t.Cleanup(func() { freeSpaceFn = prev })

	src, backups := t.TempDir(), t.TempDir()
	for name, size := range map[string]int{"gone.bin": 5000, "kept.bin": 300} {
		if err := os.WriteFile(filepath.Join(src, name), bytes.Repeat([]byte{1}, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fx := testutil.NewRestoreFixture(t, []byte("pw"))
	entry := naming.BackupEntry{DirectoryName: "Src", ChainID: "DEF456", Date: "2026-03-19"}
	testutil.WriteFullSet(t, src, backups, entry, fx.KeySet, fx.Master)
	if err := os.Remove(filepath.Join(src, "gone.bin")); err != nil {
		t.Fatal(err)
	}
	diff := testutil.WriteDiffSet(t, src, backups, entry, 1, "2026-03-20", fx.KeySet, fx.Master)
	infos := inventory.Read(t, backups)
	selected, err := job.SelectSets(infos, []naming.BackupEntry{diff})
	if err != nil {
		t.Fatal(err)
	}

	dest := t.TempDir()
	op := &operation{selected: selected, inventory: infos, backupDir: backups, restorePath: dest, masters: masterKeys(fx.BackupFixture)}
	freeSpaceFn = func(string) fsx.FreeSpace { return fsx.FreeSpace{Bytes: 299} }
	if _, err := op.restoreAll(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "ot enough free space") {
		t.Fatalf("expected the restore to stop, got %v", err)
	}
	if entries, _ := os.ReadDir(dest); len(entries) != 0 {
		t.Fatalf("nothing may be written, found %v", entries)
	}

	freeSpaceFn = func(string) fsx.FreeSpace { return fsx.FreeSpace{Bytes: 300} }
	if _, err := op.restoreAll(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	assertTreesEqual(t, src, filepath.Join(dest, "Src"))
}
