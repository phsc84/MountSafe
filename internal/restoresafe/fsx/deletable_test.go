package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
)

func TestCheckDeletable(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a.enc")
	if err := CheckDeletable(path); !os.IsNotExist(err) {
		t.Errorf("a missing file: %v", err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckDeletable(path); err != nil {
		t.Errorf("a free file: %v", err)
	}
	release := filelock.Hold(t, path)
	if err := CheckDeletable(path); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Errorf("a file in use: %v", err)
	}
	release()
	if err := CheckDeletable("a\x00b"); err == nil {
		t.Error("a name with a NUL")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "x" {
		t.Errorf("the check must change nothing: %q, %v", data, err)
	}
}
