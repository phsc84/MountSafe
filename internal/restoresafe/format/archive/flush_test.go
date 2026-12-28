package archive

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// fakeDrive records the flushes of a restore: the name of each file, and
// "folder" for the last one. The flush of failAt fails.
type fakeDrive struct {
	seen   []string
	failAt string
}

var errRefused = errors.New("a device attached to the system is not functioning")

func (d *fakeDrive) flush(name string) error {
	d.seen = append(d.seen, name)
	if name == d.failAt {
		return errRefused
	}
	return nil
}

func (d *fakeDrive) File(f *os.File) error { return d.flush(filepath.Base(f.Name())) }
func (d *fakeDrive) Finish() error         { return d.flush("folder") }

func useDrive(t testing.TB, d flusher) {
	old := newFlusher
	newFlusher = func(string) flusher { return d }
	t.Cleanup(func() { newFlusher = old })
}

// A restore is only complete once its files are on the drive: a power cut
// afterwards must not leave empty files in a folder that counts as complete
// (SF-40). Not parallel: it replaces the flushes.
func TestRestoreFlushesBeforeItIsComplete(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	mustWrite(t, filepath.Join(src, "sub", "b.txt"), []byte("beta"))
	m, tarData := build(t, src)

	d := &fakeDrive{}
	useDrive(t, d)
	if err := restore(t, m, tarData, t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.seen, " "); got != "a.txt b.txt folder" {
		t.Errorf("flushed: %s", got)
	}

	// Verifying writes nothing.
	d.seen = nil
	if err := restore(t, m, tarData, "", true); err != nil || len(d.seen) != 0 {
		t.Errorf("a verification: %v, flushed %v", err, d.seen)
	}
}

// Windows reports a write that failed only when the data went to the drive:
// the restore fails, and the file doesn't stay.
func TestRestoreFailsWhenTheDriveRefusesTheData(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	m, tarData := build(t, src)

	for _, at := range []string{"a.txt", "folder"} {
		useDrive(t, &fakeDrive{failAt: at})
		dest := t.TempDir()
		err := restore(t, m, tarData, dest, false)
		if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "can't be written") {
			t.Errorf("%s: %v", at, err)
		}
		if _, statErr := os.Stat(filepath.Join(dest, "a.txt")); at == "a.txt" && !os.IsNotExist(statErr) {
			t.Errorf("the file with lost content is still there: %v", statErr)
		}
	}
}

// BenchmarkRestoreSmallFiles restores 500 files of 20 KiB, with the flushes
// and without.
func BenchmarkRestoreSmallFiles(b *testing.B) {
	src := b.TempDir()
	for i := range 500 {
		if err := os.WriteFile(filepath.Join(src, strings.Repeat("f", 1+i%50)+string(rune('a'+i/50))), make([]byte, 20<<10), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src})
	var tarData, list bytes.Buffer
	if err := BuildTar(b.Context(), &tarData, BuildOptions{SourceDir: src}, mb); err != nil {
		b.Fatal(err)
	}
	if err := mb.Encode(&list); err != nil {
		b.Fatal(err)
	}
	m, err := manifest.Decode(&list)
	if err != nil {
		b.Fatal(err)
	}
	for name, flush := range map[string]bool{"flushed": true, "not flushed": false} {
		b.Run(name, func(b *testing.B) {
			if !flush {
				useDrive(b, &fakeDrive{})
			}
			for b.Loop() {
				r := NewRestorer(m, b.TempDir(), false)
				if err := r.CreateDirectories(); err != nil {
					b.Fatal(err)
				}

				if err := r.ExtractSection(bytes.NewReader(tarData.Bytes()), DecideOwn(m)); err != nil {
					b.Fatal(err)
				}
				if err := r.Finish(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
