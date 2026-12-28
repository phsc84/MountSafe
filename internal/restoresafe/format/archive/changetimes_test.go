package archive

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// setChangeTime sets the change time of a file, which os and setTimes can't.
func setChangeTime(t *testing.T, path string, at time.Time) {
	t.Helper()
	h, err := openForAttributes(path, windows.FILE_WRITE_ATTRIBUTES)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)                                              //nolint:errcheck
	info := fileBasicInfo{ChangeTime: at.UnixNano()/100 + filetimeEpochDelta} // 0 keeps the others
	if err := windows.SetFileInformationByHandle(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		t.Fatal(err)
	}
}

// On some network drives a copy keeps the creation time of its original too,
// so that only its change time is new. The plan showed "0 B" for it (SF-91).
func TestMeasureSourceCountsCopiesWithOldTimes(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	fullBackup := time.Now().Add(-24 * time.Hour)
	before := fullBackup.Add(-24 * time.Hour)
	add := func(rel string, size int, changed time.Time) {
		p := filepath.Join(src, rel)
		mustWrite(t, p, make([]byte, size))
		setFileTimes(t, p, before, before)
		setChangeTime(t, p, changed)
	}
	add("large.bin", 1000, before)
	add("large - Kopie ü.bin", 200, fullBackup.Add(time.Hour))
	add(`sub\deep\copy.bin`, 30, fullBackup.Add(time.Hour))
	add(`sub\deep\old.bin`, 4000, before)

	m, err := MeasureSource(BuildOptions{SourceDir: src}, fullBackup)
	if err != nil || m.Total != 5230 || m.Changed != 230 {
		t.Errorf("got %+v, %v; want total 5230, changed 230", m, err)
	}
}

func TestAddChangedIn(t *testing.T) {
	t.Parallel()

	// More entries than one call returns, in a folder with a long path.
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 200), strings.Repeat("e", 100))
	const files = 600
	for i := range files {
		mustWrite(t, filepath.Join(dir, fmt.Sprintf("%03d%s", i, strings.Repeat("n", 100))), nil)
	}
	old := filepath.Join(dir, "old")
	mustWrite(t, old, nil)
	since := time.Now().Add(-time.Hour)
	setChangeTime(t, old, since.Add(-time.Hour))
	changed := make(map[string]bool)
	addChangedIn(dir, since, changed)
	got := 0
	for path := range changed {
		if strings.HasSuffix(path, "n") && filepath.Dir(path) == dir {
			got++
		}
	}
	if got != files || changed[old] {
		t.Errorf("%d of %d new files, the old one: %v", got, files, changed[old])
	}

	clear(changed)
	addChangedIn(filepath.Join(dir, "gone"), since, changed)
	addChangedIn("no\x00folder", since, changed)
	if len(changed) != 0 {
		t.Errorf("folders that can't be listed: %v", changed)
	}
}
