//go:build windows

package winfsp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// installed makes load look for WinFsp in dir, or get err for it.
func installed(t *testing.T, dir string, err error) {
	t.Helper()
	was, wasLoaded := installDir, loaded
	installDir, loaded = func() (string, error) { return dir, err }, nil
	t.Cleanup(func() { installDir, loaded = was, wasLoaded })
}

func TestMissing(t *testing.T) {
	for name, i := range map[string]struct {
		dir string
		err error
	}{
		"not in the registry": {"", registry.ErrNotExist},
		"no folder":           {"", nil},
		"relative folder":     {`WinFsp\`, nil},
		"folder gone":         {filepath.Join(t.TempDir(), "gone"), nil},
	} {
		t.Run(name, func(t *testing.T) {
			installed(t, i.dir, i.err)
			if err := Check(); !errors.Is(err, ErrMissing) {
				t.Errorf("got %v", err)
			}
		})
	}
	installed(t, "", windows.ERROR_ACCESS_DENIED)
	if err := Check(); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("got %v", err)
	}
	if _, err := Mount(newFakeFS(), "Z:"); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("mounted without WinFsp: %v", err)
	}
}

// TestUnusableIsReleased: a DLL that won't do is refused and not kept
// loaded: else the installer of a newer WinFsp couldn't replace it, and
// MountSafe would see the old one until its end.
func TestUnusableIsReleased(t *testing.T) {
	dir := t.TempDir()
	dll := filepath.Join(dir, "bin", "winfsp-x64.dll")
	if err := os.Mkdir(filepath.Dir(dll), 0o700); err != nil {
		t.Fatal(err)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.ReadFile(filepath.Join(system, "version.dll")) // has none of WinFsp's functions
	if err != nil {
		t.Fatal(err)
	}
	installed(t, dir, nil)
	for what, content := range map[string][]byte{"another DLL": other, "no DLL": []byte("text")} {
		if err := os.WriteFile(dll, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Check(); err == nil || errors.Is(err, ErrMissing) {
			t.Errorf("%s: %v", what, err)
		}
		if err := os.Remove(dll); err != nil {
			t.Errorf("%s stays loaded: %v", what, err)
		}
	}
}
