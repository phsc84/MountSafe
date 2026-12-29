package archive

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// While a program has a file open, Windows keeps the old size in the listing
// of the folder. On a drive without change times, the size may be all that
// tells that the file grew, so the backup reads it from the file.
func TestAFileThatGrowsWhileItIsOpenIsStoredAgain(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	path := filepath.Join(src, "app.log")
	mustWrite(t, path, []byte("one"))
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// -1 keeps the times as they are when this handle writes.
	keep := fileBasicInfo{LastAccessTime: -1, LastWriteTime: -1, ChangeTime: -1}
	if err := windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&keep)), uint32(unsafe.Sizeof(keep))); err != nil {
		t.Fatal(err)
	}

	full, _ := build(t, src)
	base := full.Entries[0]
	if _, err := f.WriteAt([]byte("one two"), 0); err != nil {
		t.Fatal(err)
	}

	// Nothing looks at the file before the backup does: closing any handle
	// of it would correct the listing.
	diff, _ := buildDiff(t, BuildOptions{SourceDir: src, Base: full})
	e := diff.Entries[0]
	if e.Origin != manifest.OriginDiff || e.Size != 7 {
		t.Errorf("the file that grew wasn't stored: %+v", e)
	}
	if e.ChangeTime != base.ChangeTime || e.ModTime != base.ModTime {
		t.Error("the times changed too, so this shows nothing about the size")
	}
}
