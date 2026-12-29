//go:build windows

// Package testdrive mounts drives for tests.
package testdrive

import (
	"os"
	"testing"

	"github.com/phsc84/mountsafe/internal/testdrive/letter"
	"github.com/phsc84/mountsafe/internal/winfsp"
)

// Need skips a test on a machine without WinFsp, except where
// MOUNTSAFE_NEEDS_WINFSP says that it must be there.
func Need(t testing.TB) {
	t.Helper()
	if err := winfsp.Check(); err != nil {
		if os.Getenv("MOUNTSAFE_NEEDS_WINFSP") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
}

// Mount shows fs under a free letter, until the test ends. It stops before
// M:, where network drives often begin.
func Mount(t testing.TB, fs winfsp.FS) *winfsp.Drive {
	t.Helper()
	Need(t)
	d, err := winfsp.Mount(fs, letter.Reserve(t, 'G', 'L'))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}
