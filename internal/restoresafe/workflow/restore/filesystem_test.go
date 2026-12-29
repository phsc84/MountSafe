package restore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/inventory"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
)

// Core spec 7.2 (SF-5): the destination's file system, faked.

// fakeFileSystem makes the destination's file system name. Tests that call
// it don't run in parallel.
func fakeFileSystem(t *testing.T, name string) {
	t.Helper()
	prev := fileSystemFn
	t.Cleanup(func() { fileSystemFn = prev })
	fileSystemFn = func(string) (string, error) { return name, nil }
}

func TestPreflightNamesTheLimitsOfFATDrives(t *testing.T) {
	small := restorePreflightItem{}
	small.Entry, small.TotalSizeBytes = docsEntry, 1<<30
	large := small
	large.TotalSizeBytes = 4 << 30
	for _, tc := range []struct {
		fs    string
		items []restorePreflightItem
		want  []interact.Code
	}{
		{"NTFS", []restorePreflightItem{large}, nil},
		{"exFAT", []restorePreflightItem{large}, []interact.Code{interact.CodeRestoreTimesRounded}},
		{"FAT32", []restorePreflightItem{small}, []interact.Code{interact.CodeRestoreTimesRounded}},
		{"FAT32", []restorePreflightItem{large}, []interact.Code{interact.CodeRestoreTimesRounded, interact.CodeRestoreFileTooLarge}},
	} {
		fakeFileSystem(t, tc.fs)
		report := restorePreflightReport(&config.Config{}, t.TempDir(), t.TempDir(), fsx.FreeSpace{Bytes: 1 << 40}, tc.items, config.AuthModePassword, func() error { return nil })
		var got []interact.Code
		for _, issue := range report.Issues {
			if issue.Code == interact.CodeRestoreTimesRounded || issue.Code == interact.CodeRestoreFileTooLarge {
				if issue.Status != interact.StatusWarn {
					t.Errorf("%s: %s must be a warning", tc.fs, issue.Code)
				}
				got = append(got, issue.Code)
			}
		}
		if strings.Join(codeStrings(got), ",") != strings.Join(codeStrings(tc.want), ",") {
			t.Errorf("%s, %d bytes: issues %v, want %v", tc.fs, tc.items[0].TotalSizeBytes, got, tc.want)
		}
	}
}

func codeStrings(codes []interact.Code) []string {
	out := make([]string, len(codes))
	for i, c := range codes {
		out[i] = string(c)
	}
	return out
}

func TestCheckFAT32SizesRefusesAFileOf4GiB(t *testing.T) {
	t.Parallel()

	m := &manifest.Manifest{Entries: []manifest.Entry{{Path: "small.bin", Type: manifest.TypeFile, Size: 4<<30 - 1}}}
	if err := checkFAT32Sizes(m); err != nil {
		t.Fatalf("a file below 4 GiB fits: %v", err)
	}
	m.Entries = append(m.Entries, manifest.Entry{Path: "video.mp4", Type: manifest.TypeFile, Size: 4 << 30})
	err := checkFAT32Sizes(m)
	if err == nil || !strings.Contains(err.Error(), "video.mp4") || !strings.Contains(err.Error(), "FAT32") {
		t.Fatalf("expected the file to be named, got %v", err)
	}
	testutil.CheckMessage(t, err)
}

// A restore to FAT32 whose file list holds a file too large stops before it
// writes anything: no folder is left behind.
func TestRestoreToFAT32RefusesALargeFileBeforeWriting(t *testing.T) {
	prev := fat32Limit
	t.Cleanup(func() { fat32Limit = prev })
	fat32Limit = 4 // every file of the fixture is larger

	fx := testutil.NewRestoreFixture(t, []byte("restore-pw"))
	infos := inventory.Read(t, fx.BackupDir)
	log, _ := logging.NewLogger(filepath.Join(t.TempDir(), "restore.log"), "info")
	defer log.Close()
	op := &operation{selected: infos, inventory: infos, backupDir: fx.BackupDir, restorePath: fx.RestoreRoot, masters: masterKeys(fx.BackupFixture), log: log, fat32: true}

	_, err := op.restoreAll(context.Background(), &interacttest.Script{})
	if err == nil || !strings.Contains(err.Error(), "FAT32") {
		t.Fatalf("expected the restore to stop, got %v", err)
	}
	entries, _ := os.ReadDir(fx.RestoreRoot)
	if len(entries) != 0 {
		t.Fatalf("nothing may be written, found %v", entries)
	}
}
