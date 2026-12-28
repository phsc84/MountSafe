package fsx

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// RenameNoReplace renames the file or folder from to to, on the same volume,
// and fails when to exists: unlike os.Rename, it never replaces anything
// (MoveFileW without MOVEFILE_REPLACE_EXISTING).
func RenameNoReplace(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFile(f, t)
}

// RenameWhenFree is RenameNoReplace for a file or folder that a virus
// scanner or the search indexer may still hold, which makes the rename fail
// for a moment: it tries again for up to 30 seconds. What appeared under the
// new name meanwhile is never replaced.
func RenameWhenFree(from, to string) error {
	return renameWhenFree(from, to, 500*time.Millisecond, 30*time.Second)
}

func renameWhenFree(from, to string, wait, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := RenameNoReplace(from, to)
		if err == nil || errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(wait)
	}
}
