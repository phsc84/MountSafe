package fsx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateSourceDirectoryAcceptsOnlyAReadableFolder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSourceDirectory(dir); err != nil {
		t.Fatalf("a readable folder: %v", err)
	}
	for path, want := range map[string]string{
		filepath.Join(dir, "missing"): "The folder doesn't exist.",
		file:                          "is a file, not a folder",
		dir + "\x00":                  "The folder can't be opened: ",
	} {
		if err := ValidateSourceDirectory(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: expected %q, got %v", path, want, err)
		}
	}
}
