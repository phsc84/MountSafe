package archive

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// The backup directory is left out of its own source, not of one whose name
// differs in case only (SF-59).
func TestNormalizeExcludesAsksForTheFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if out, err := caseSensitive(dir); err != nil {
		t.Skipf("no folder with case-sensitive names: %v: %s", err, out)
	}
	for _, d := range []string{"Data", "data"} {
		mustWrite(t, filepath.Join(dir, d, "backup", "f.txt"), []byte(d))
	}
	upper, lower := filepath.Join(dir, "Data"), filepath.Join(dir, "data")
	if ex := normalizeExcludes(upper, []string{filepath.Join(lower, "backup")}); len(ex) != 0 {
		t.Errorf("left out: %q", ex)
	}
	if ex := normalizeExcludes(lower, []string{filepath.Join(lower, "backup")}); len(ex) != 1 {
		t.Errorf("not left out: %q", ex)
	}
}

// caseSensitive makes the names in the empty folder dir case-sensitive.
func caseSensitive(dir string) ([]byte, error) {
	return exec.Command("fsutil", "file", "setCaseSensitiveInfo", dir, "enable").CombinedOutput()
}
