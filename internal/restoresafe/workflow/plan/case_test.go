package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Windows takes "[Data]_…" and "[data]_…" as the same file, so two sources
// whose names differ only in case need the alias as equal names do.
func TestResolveSourcesAssignsAliasForNamesThatDifferInCase(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	a, b := filepath.Join(root, "one", "Data"), filepath.Join(root, "two", "data")
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	s := ResolveSources([]string{a, b}, root, "")
	if s[0].Err != nil || s[1].Err != nil {
		t.Fatalf("unexpected errors: %v, %v", s[0].Err, s[1].Err)
	}
	if strings.EqualFold(s[0].BackupName, s[1].BackupName) {
		t.Fatalf("%q and %q name the same files on Windows", s[0].BackupName, s[1].BackupName)
	}
	if !strings.HasPrefix(s[0].BackupName, "Data__from__") || !strings.HasPrefix(s[1].BackupName, "data__from__") {
		t.Fatalf("each name keeps its own case, got %q and %q", s[0].BackupName, s[1].BackupName)
	}
}
