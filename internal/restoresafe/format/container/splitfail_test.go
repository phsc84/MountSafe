package container

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
)

func numbered(dir string) NameFunc {
	return func(seq int) string { return filepath.Join(dir, fmt.Sprintf("%d.enc", seq)) }
}

func TestWriterTellsAboutEachPart(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	w := NewWriter(numbered(filepath.Join(dir, "new")), 4) // the folder is made
	w.SetSyncOnClose(false)
	var opened []string
	w.SetPartOpenedHook(func(seq int, path string) { opened = append(opened, fmt.Sprintf("%d %s", seq, filepath.Base(path))) })
	if n, err := w.Write([]byte("abcdefghij")); err != nil || n != 10 {
		t.Fatalf("%d, %v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("a second Close: %v", err)
	}
	if want := []string{"1 1.enc", "2 2.enc", "3 3.enc"}; !slices.Equal(opened, want) {
		t.Errorf("opened %q, want %q", opened, want)
	}
	if data, err := os.ReadFile(w.Paths()[2]); err != nil || string(data) != "ij" {
		t.Errorf("the last part: %q, %v", data, err)
	}
}

// The limit is the last number a part can have, not one more.
func TestWriterStopsAtThePartLimit(t *testing.T) {
	t.Parallel()

	w := NewWriter(numbered(t.TempDir()), 1)
	w.SetSyncOnClose(false)
	n, err := w.Write(make([]byte, naming.MaxPartSequence+1))
	if n != naming.MaxPartSequence || err == nil || !strings.Contains(err.Error(), "needs more than") {
		t.Fatalf("wrote %d of %d parts: %v", n, naming.MaxPartSequence, err)
	}
}

// A part that can't be written on, flushed or closed ends the backup with the
// part's name. The file is closed behind the Writer's back, which every one of
// these calls reports.
func TestWriterReportsAPartThatFailsLater(t *testing.T) {
	t.Parallel()

	for _, sync := range []bool{true, false} {
		start := func() *Writer {
			w := NewWriter(numbered(t.TempDir()), 4)
			w.SetSyncOnClose(sync)
			if _, err := w.Write([]byte("ab")); err != nil {
				t.Fatal(err)
			}
			w.current.Close()
			return w
		}
		w := start()
		if n, err := w.Write([]byte("c")); n != 0 || err == nil || !strings.Contains(err.Error(), "1.enc can't be written") {
			t.Errorf("sync %v, write: %d, %v", sync, n, err)
		}
		w = start()
		if err := w.Close(); err == nil || !strings.Contains(err.Error(), "1.enc can't be written") || strings.Count(err.Error(), "1.enc") > 2 {
			t.Errorf("sync %v, close: %v", sync, err)
		}
		if err := w.Close(); err != nil {
			t.Errorf("sync %v, closed twice: %v", sync, err)
		}
	}
	// The folder of the parts is a file.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWriter(numbered(file), 4).Write([]byte("a")); err == nil || !strings.Contains(err.Error(), "can't be written") {
		t.Errorf("no folder: %v", err)
	}
}
