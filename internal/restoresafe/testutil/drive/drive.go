// Package drive gives tests a drive that can be pulled out.
package drive

import (
	"errors"
	"os"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
)

// Map makes dir reachable under a free drive letter and returns its root,
// e.g. "Q:\". unplug takes the letter away, as an external drive does that is
// pulled out: nothing on it can be opened any more, and dir itself stays for
// the test to look at. Files that are open stay usable, unlike on a real
// drive. It skips the test when every letter is in use.
func Map(t testing.TB, dir string) (root string, unplug func()) {
	t.Helper()
	target := utf16(t, dir)
	for letter := 'Z'; letter >= 'D'; letter-- {
		root := string(letter) + `:\`
		if !reserve(t, letter) {
			continue
		}
		if _, err := os.Stat(root); err == nil || mapped(letter) {
			continue
		}
		name := utf16(t, string(letter)+":")
		if err := windows.DefineDosDevice(0, name, target); err != nil {
			t.Fatal(err)
		}
		unplug := sync.OnceFunc(func() {
			const removeExact = windows.DDD_REMOVE_DEFINITION | windows.DDD_EXACT_MATCH_ON_REMOVE
			if err := windows.DefineDosDevice(removeExact, name, target); err != nil {
				t.Errorf("the drive %s can't be removed: %v", root, err)
			}
		})
		t.Cleanup(unplug)
		return root, unplug
	}
	t.Skip("every drive letter is in use")
	return "", nil
}

// reserve takes a letter for this test until it ends, also after the drive is
// pulled out: another test that got the letter then would put its own folder
// there, and the code under test would go on in it. The tests of other
// packages run at the same time, so a name of Windows stands for the letter:
// it exists as long as the test that made it.
func reserve(t testing.TB, letter rune) bool {
	t.Helper()
	h, err := windows.CreateMutex(nil, false, utf16(t, "TestDrive-"+string(letter)))
	if h == 0 {
		t.Fatal(err)
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h) //nolint:errcheck
		return false
	}
	t.Cleanup(func() { windows.CloseHandle(h) }) //nolint:errcheck
	return true
}

// mapped reports whether Windows knows the drive letter, also one whose
// drive isn't ready.
func mapped(letter rune) bool {
	drives, err := windows.GetLogicalDrives()
	return err != nil || drives&(1<<(letter-'A')) != 0
}

func utf16(t testing.TB, s string) *uint16 {
	t.Helper()
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
