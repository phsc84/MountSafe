package archive

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/drive"
)

// The backup directory inside a source is left out by whatever path the two
// are reached (core spec 6.4.2): otherwise a backup holds the older backups,
// and the one it is writing.
func TestTheBackupDirectoryIsLeftOutByAnyPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "doc.txt"), []byte("x"))
	mustWrite(t, filepath.Join(root, "Backups", "old.enc"), []byte("x"))
	mustWrite(t, filepath.Join(root, "Backups 2", "kept.txt"), []byte("x"))
	backups := filepath.Join(root, "Backups")

	link := filepath.Join(t.TempDir(), "Link")
	junction(t, link, backups)
	parent := filepath.Join(t.TempDir(), "Parent")
	junction(t, parent, root)
	letter, _ := drive.Map(t, root)

	for _, c := range []struct{ source, backupDir string }{
		{root, backups},
		{root, link},
		{root, filepath.Join(parent, "Backups")},
		{root, filepath.Join(letter, "backups")},
		{parent, backups},
		{letter, backups},
		{letter, link},
	} {
		m, _ := build(t, c.source, c.backupDir)
		var files []string
		for _, e := range m.Entries {
			if e.Type == manifest.TypeFile {
				files = append(files, e.Path)
			}
		}
		if len(files) != 2 || files[0] != "Backups 2/kept.txt" || files[1] != "doc.txt" {
			t.Errorf("source %s, backup directory %s: backed up %v", c.source, c.backupDir, files)
		}
		size, err := MeasureSource(BuildOptions{SourceDir: c.source, ExcludeDirs: []string{c.backupDir}}, time.Time{})
		if err != nil || size.Files != 2 {
			t.Errorf("source %s, backup directory %s: measured %d files, %v", c.source, c.backupDir, size.Files, err)
		}
	}
}
