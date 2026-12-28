//go:build windows

package fsx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFinalPathResolvesJunctionsAndCase(t *testing.T) {
	t.Parallel()

	target := filepath.Join(t.TempDir(), "Target")
	if err := os.Mkdir(target, 0o750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "Link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	want := FinalPath(target)
	if got := FinalPath(link); !strings.EqualFold(got, want) {
		t.Fatalf("FinalPath(junction) = %s, want %s", got, want)
	}
	if got := FinalPath(strings.ToUpper(target)); got != want {
		t.Fatalf("FinalPath(upper case) = %s, want %s", got, want)
	}
	// A folder that doesn't exist yet keeps its name below the resolved part.
	if got := FinalPath(filepath.Join(link, "new", "Backups")); !strings.EqualFold(got, filepath.Join(want, "new", "Backups")) {
		t.Fatalf("FinalPath(new folder) = %s", got)
	}
}

func TestIsWithin(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		path, dir string
		want      bool
	}{
		{`D:\Docs`, `D:\Docs`, true},
		{`D:\Docs\Sub`, `d:\docs`, true},
		{`D:\Docs2`, `D:\Docs`, false},
		{`D:\Docs`, `D:\Docs\Sub`, false},
		{`D:\Docs`, `D:\`, true},
		{`\\nas\share\Backups`, `\\NAS\share`, true},
	} {
		if got := IsWithin(tc.path, tc.dir); got != tc.want {
			t.Errorf("IsWithin(%s, %s) = %v, want %v", tc.path, tc.dir, got, tc.want)
		}
	}
}

// A path Windows can't resolve at all comes back cleaned.
func TestFinalPathFallsBackToTheCleanedPath(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"C:/bad\x00path", `Q:\no\such\drive\..\x`} {
		if got := FinalPath(p); got != filepath.Clean(p) {
			t.Errorf("FinalPath(%q) = %q, want %q", p, got, filepath.Clean(p))
		}
	}
}
