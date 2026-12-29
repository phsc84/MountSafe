package archive

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/drive"
)

// buildFromPulledDrive backs up three files from a drive that is pulled out
// before the second one is opened.
func buildFromPulledDrive(t *testing.T, opts BuildOptions) (BuildStats, error) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "sub/c.txt"} {
		mustWrite(t, filepath.Join(dir, name), []byte(name))
	}
	root, unplug := drive.Map(t, dir)
	testHookOpen = func(path string) {
		if filepath.Base(path) == "b.txt" {
			unplug()
		}
	}
	t.Cleanup(func() { testHookOpen = nil })
	var stats BuildStats
	opts.SourceDir, opts.Stats = root, &stats
	err := BuildTar(context.Background(), io.Discard, opts, manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "Docs"}))
	return stats, err
}

// TestBuildTarStopsWhenTheSourceDriveIsGone: files on a drive that was pulled
// out weren't deleted; a backup without them must not pass for a complete
// one, whatever on_unreadable_file says (SF-35).
func TestBuildTarStopsWhenTheSourceDriveIsGone(t *testing.T) {
	for _, skip := range []bool{false, true} {
		stats, err := buildFromPulledDrive(t, BuildOptions{SkipUnreadable: skip})
		if err == nil || !strings.Contains(err.Error(), "doesn't exist any more") {
			t.Errorf("skip unreadable %v: the backup must stop, got %v with %+v", skip, err, stats)
		}
	}
}
