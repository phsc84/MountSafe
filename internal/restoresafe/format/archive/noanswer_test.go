package archive

import (
	"path/filepath"
	"testing"
)

// Without an answer of Windows, a file counts as open for writing and its
// times as late: then its content decides (SF-62).
func TestNoAnswerCountsAsChanged(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	mustWrite(t, file, []byte("x"))
	if openForWriting(file) {
		t.Error("a file nobody has open counts as open")
	}
	for _, path := range []string{filepath.Join(dir, "gone"), dir + "\x00"} {
		if !openForWriting(path) {
			t.Errorf("%q: no answer was taken for a file nobody has open", path)
		}
	}
	if lateTimes(dir) {
		t.Skip("the temporary folder is on a FAT drive")
	}
	if !lateTimes(`\\?\Volume{00000000-0000-0000-0000-000000000000}\x`) {
		t.Error("a drive without an answer counts as one with exact times")
	}
}
