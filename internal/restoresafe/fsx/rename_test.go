package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"

	"golang.org/x/sys/windows"
)

func TestRenameNoReplaceNeverReplaces(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	from, to := filepath.Join(dir, "Docs (incomplete)"), filepath.Join(dir, "Docs")
	if err := os.MkdirAll(filepath.Join(from, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(to, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := RenameNoReplace(from, to); !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		t.Fatalf("renaming onto an existing folder: got %v, want ERROR_ALREADY_EXISTS", err)
	}
	if err := os.Remove(to); err != nil {
		t.Fatal(err)
	}
	if err := RenameNoReplace(from, to); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(to, "sub")); err != nil {
		t.Fatalf("the folder's content didn't move: %v", err)
	}
}

func TestRenameNoReplaceRefusesAPathWindowsDoesntAllow(t *testing.T) {
	t.Parallel()
	if RenameNoReplace("a\x00", "b") == nil || RenameNoReplace("a", "b\x00") == nil {
		t.Fatal("a path with a NUL byte must be refused")
	}
}

// While a virus scanner holds a file, neither the file nor the folder it is
// in can be renamed: the rename is tried again until the file is free, but
// not beyond the timeout.
func TestRenameWhenFreeWaitsForAHeldFile(t *testing.T) {
	t.Parallel()
	for name, held := range map[string]string{"the file itself": "", "a file in the folder": "scanned.txt"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			from, to := filepath.Join(dir, "a.tmp"), filepath.Join(dir, "a")
			file := filepath.Join(from, held)
			if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			release := filelock.Hold(t, file)
			const timeout = 100 * time.Millisecond
			start := time.Now()
			if err := renameWhenFree(from, to, 10*time.Millisecond, timeout); err == nil || time.Since(start) < timeout {
				t.Fatalf("expected the rename to fail after %v, got %v after %v", timeout, err, time.Since(start))
			}
			go func() { time.Sleep(50 * time.Millisecond); release() }()
			if err := RenameWhenFree(from, to); err != nil {
				t.Fatalf("the rename must succeed once the file is free, got %v", err)
			}
		})
	}
}

func TestRenameWhenFreeDoesntWaitForAnExistingName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	from, to := filepath.Join(dir, "a.tmp"), filepath.Join(dir, "a")
	for path, content := range map[string]string{from: "new", to: "old"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	if err := RenameWhenFree(from, to); !errors.Is(err, windows.ERROR_ALREADY_EXISTS) || time.Since(start) > 20*time.Second {
		t.Fatalf("got %v after %v, want ERROR_ALREADY_EXISTS at once", err, time.Since(start))
	}
	if got, err := os.ReadFile(to); err != nil || string(got) != "old" {
		t.Fatalf("the existing file was replaced: %q, %v", got, err)
	}
}
