package archive

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// Backups made before 2.4.0 can hold a file whose name has a lone surrogate:
// its TAR entry has the name as Windows gave it, its manifest entry the one
// JSON made of it. It must not keep the rest of the backup from being
// restored.
func TestRestoreReadsALoneSurrogateOfAnOlderBackup(t *testing.T) {
	t.Parallel()

	const raw = "photo \xed\xa0\xbd.jpg"
	line, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var listed string
	if err := json.Unmarshal(line, &listed); err != nil {
		t.Fatal(err)
	}
	if listed == raw {
		t.Fatal("JSON kept the name; the test proves nothing")
	}

	var stream bytes.Buffer
	tw := tar.NewWriter(&stream)
	var entries []manifest.Entry
	for _, f := range []struct{ tarName, listName string }{{raw, listed}, {"z.txt", "z.txt"}} {
		if err := tw.Flush(); err != nil {
			t.Fatal(err)
		}
		off := int64(stream.Len())
		content := []byte("content of " + f.listName)
		if err := tw.WriteHeader(&tar.Header{Name: f.tarName, Size: int64(len(content)), Mode: 0o600, Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		entries = append(entries, manifest.Entry{Path: f.listName, Type: manifest.TypeFile, Size: int64(len(content)), Hash: hex.EncodeToString(sum[:]), Origin: manifest.OriginFull, Offset: &off})
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	m := &manifest.Manifest{Entries: entries}
	dest := t.TempDir()
	r := NewRestorer(m, dest, false)
	if err := r.ExtractSection(&stream, DecideOwn(m)); err != nil {
		t.Fatalf("ExtractSection: %v", err)
	}
	if err := r.Finish(); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(dest, e.Path)); err != nil {
			t.Errorf("not restored: %v", err)
		}
	}
}
