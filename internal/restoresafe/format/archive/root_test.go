package archive

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A source that is a link to a drive whose final paths Windows doesn't know,
// as some virtual drives, is backed up all the same, not empty (SF-58).
// Not parallel: it replaces resolvePath.
func TestLinkThatCantBeResolved(t *testing.T) {
	old := resolvePath
	resolvePath = func(string) (string, bool) { return "", false }
	t.Cleanup(func() { resolvePath = old })
	target := t.TempDir()
	mustWrite(t, filepath.Join(target, "dir", "f.txt"), []byte("content"))
	link := filepath.Join(t.TempDir(), "link")
	junction(t, link, target)

	m, data := build(t, link)
	if m.Footer.Files != 1 || m.Footer.Dirs != 1 {
		t.Fatalf("not everything was backed up: %+v", m.Footer)
	}
	dest := t.TempDir()
	if err := restore(t, m, data, dest, false); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "dir", "f.txt")); err != nil || string(got) != "content" {
		t.Errorf("%q %v", got, err)
	}
	if size, err := MeasureSource(BuildOptions{SourceDir: link}, time.Time{}); err != nil || size.Files != 1 {
		t.Errorf("measured %+v %v", size, err)
	}
}

// A file where the source folder was isn't an empty folder (SF-58).
func TestSourceBecameAFile(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "f")
	mustWrite(t, file, []byte("x"))
	b := newTarBuilder(t.Context(), nil, BuildOptions{SourceDir: file}, nil)
	if err := walk(b.srcDir, b.visit); err == nil {
		t.Error("a file was backed up as an empty folder")
	}
}
