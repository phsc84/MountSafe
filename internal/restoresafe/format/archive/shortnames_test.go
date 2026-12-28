package archive

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

func TestLooksShort(t *testing.T) {
	for name, want := range map[string]bool{
		"RECHNU~1.PDF": true, "rechnu~1.pdf": true, "PROGRA~1": true, "~1": true, "A~12.B": true,
		"rechnung 2020.pdf": false, "RECHNUN~1.PDF": false, "RECHNU~1.JSON": false, "a.b~1": false, "backup.txt": false,
	} {
		if looksShort(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}

// A name that another file of its folder has as its short name (8.3) is
// restored all the same (core spec 7.2.1, SF-54). Where the drive gives no
// short names, the test shows only that nothing else changed.
func TestRestoreOfNamesThatLookShort(t *testing.T) {
	src := t.TempDir()
	// In this order, no name is taken when its file is created. The walk lists
	// the long names first.
	files := []struct{ name, content string }{
		{"rechnu~1.pdf", "short"},
		{"Rechnung 2020.pdf", "long"},
		{"rechnung 2021.pdf", "long, too"},
		{"progra~1/a.txt", "in the short folder"},
		{"programme alt/dokume~1.txt", "short, one folder deeper"},
		{"programme alt/dokumente 2020.txt", "long, one folder deeper"},
		{"programme alt/a.txt", "in the long folder"},
	}
	for _, f := range files {
		p := filepath.Join(src, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, p, []byte(f.content))
	}
	m, data := build(t, src)

	dest := t.TempDir()
	r := NewRestorer(m, dest, false)
	if err := r.CreateDirectories(); err != nil {
		t.Fatal(err)
	}
	if err := r.ExtractSection(bytes.NewReader(data), DecideOwn(m)); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}
	restored, _ := build(t, dest)
	if len(restored.Entries) != len(m.Entries) {
		t.Errorf("%d entries restored, want %d", len(restored.Entries), len(m.Entries))
	}
	for _, f := range files {
		e, want := entryOf(restored, f.name), entryOf(m, f.name)
		got, _ := os.ReadFile(filepath.Join(dest, filepath.FromSlash(f.name)))
		if e == nil || want == nil || string(got) != f.content || e.ModTime != want.ModTime || e.CreationTime != want.CreationTime {
			t.Errorf("%s: %q, %+v, want %+v", f.name, got, e, want)
		}
	}
}

func TestReserveRefusesATakenName(t *testing.T) {
	for _, typ := range []string{manifest.TypeFile, manifest.TypeDir} {
		dest := t.TempDir()
		mustWrite(t, filepath.Join(dest, "A~1"), nil)
		r := NewRestorer(&manifest.Manifest{Entries: []manifest.Entry{{Path: "A~1", Type: typ}}}, dest, false)
		if err := r.CreateDirectories(); err == nil {
			t.Errorf("%s: the name was taken", typ)
		}
	}
	r := NewRestorer(&manifest.Manifest{}, t.TempDir(), false)
	r.reserved["A~1"] = true
	if err := r.release("A~1", filepath.Join(r.destDir, "A~1")); err == nil {
		t.Error("the reserved file is gone")
	}
}
