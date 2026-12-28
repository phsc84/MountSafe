package drive

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLetterStaysReserved: nobody gets the letter of a drive that was pulled
// out before the test that had it has ended.
func TestLetterStaysReserved(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	root, unplug := Map(t, dir)
	if _, err := os.Stat(filepath.Join(root, "a")); err != nil {
		t.Error(err)
	}
	unplug()
	if _, err := os.Stat(root); err == nil {
		t.Error("the drive is still there")
	}
	if again, _ := Map(t, dir); again == root {
		t.Errorf("%s was given out again", root)
	}
}
