//go:build windows

package view

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/blocks"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
)

// openSource writes files, backs them up and opens the backup, without the
// checks of package opening.
func openSource(t *testing.T, files map[string][]byte) *Source {
	t.Helper()
	root := t.TempDir()
	dir, backups := filepath.Join(root, "Data"), filepath.Join(root, "Backups")
	for _, d := range []string{dir, backups} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ks, master := testutil.NewPasswordKeySet(t, []byte("a password for tests"))
	e := naming.BackupEntry{DirectoryName: "Data", ChainID: "ABC123", Date: "2026-10-01"}
	testutil.WriteFullSet(t, dir, backups, e, ks, master)
	names, err := catalog.CollectParts(backups, e)
	if err != nil {
		t.Fatal(err)
	}
	set, err := container.Open(names)
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close() //nolint:errcheck
	keys, err := set.SectionKeys(master)
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := set.ReadManifest(keys)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := blocks.OpenParts(names)
	if err != nil {
		t.Fatal(err)
	}
	cache := blocks.NewCache(4)
	t.Cleanup(func() { cache.Close(); parts.Close() })
	data, err := blocks.NewSection(parts, set.Trailer.DataOffset, set.Trailer.DataLength, keys.Data, set.HeaderHash, cache)
	if err != nil {
		t.Fatal(err)
	}
	return &Source{Name: "Data", Created: 1, List: list, Data: data}
}

func entryOf(t *testing.T, s *Source, name string) *manifest.Entry {
	t.Helper()
	for i := range s.List.Entries {
		if s.List.Entries[i].Path == name {
			return &s.List.Entries[i]
		}
	}
	t.Fatalf("no %s in the file list", name)
	return nil
}

func contents() map[string][]byte {
	return map[string][]byte{
		"small": []byte("some text"),
		"large": bytes.Repeat([]byte("0123456789abcde\n"), 3*blocks.Size/32), // 1.5 blocks
	}
}

// TestChecksum: every block is authentic, but the content isn't what the
// file list says. A small file gives nothing at all; a large one fails with
// its last block, however it is read.
func TestChecksum(t *testing.T) {
	t.Parallel()
	files := contents()
	s := openSource(t, files)
	other := sha256.Sum256([]byte("other"))
	for name := range files {
		entryOf(t, s, name).Hash = hex.EncodeToString(other[:])
	}
	var failed []string
	tree, err := New("x", []Source{*s}, func(p string, err error) { failed = append(failed, p) })
	if err != nil {
		t.Fatal(err)
	}
	small, large := tree.Lookup(`\data\SMALL`), tree.Lookup(`\Data\large`)
	b := make([]byte, 3*blocks.Size)
	for range 2 { // the second read doesn't forget it
		if n, err := small.ReadAt(b[:1], 3); n != 0 || err == nil || errors.Is(err, io.EOF) {
			t.Errorf("small: %d bytes, %v", n, err)
		}
	}
	size := len(files["large"])
	if n, err := large.ReadAt(b[:1000], 0); n != 1000 || err != nil {
		t.Errorf("the beginning of the large file: %d bytes, %v", n, err)
	}
	n, err := large.ReadAt(b[:size], 0)
	if err == nil || errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "checksum") || n >= size {
		t.Errorf("the whole large file: %d bytes, %v", n, err)
	}
	if _, err := large.ReadAt(b[:1], 5); err == nil {
		t.Error("a file whose content is known to be wrong is still read")
	}
	if len(failed) < 3 || failed[0] != `\Data\small` {
		t.Errorf("reported: %q", failed)
	}
}

// TestRandomThenWhole: reading in any order first doesn't disturb the
// checksum of a later copy, and copying in small pieces checks it too.
func TestRandomThenWhole(t *testing.T) {
	t.Parallel()
	files := contents()
	s := openSource(t, files)
	tree, err := New("x", []Source{*s}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := files["large"]
	n := tree.Lookup(`\Data\large`)
	b := make([]byte, 70_000)
	for _, off := range []int{len(want) - 10, 5, blocks.Size, 0} {
		c, err := n.ReadAt(b, int64(off))
		if !bytes.Equal(b[:c], want[off:min(off+len(b), len(want))]) || err != nil && !errors.Is(err, io.EOF) {
			t.Errorf("at %d: %d bytes, %v", off, c, err)
		}
	}
	got, err := io.ReadAll(io.NewSectionReader(n, 0, int64(len(want))))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("whole: %d bytes, %v", len(got), err)
	}
	if f := n.(*node).file; !f.checked {
		t.Error("the checksum wasn't compared")
	}
	if c, err := n.ReadAt(b, int64(len(want))); c != 0 || !errors.Is(err, io.EOF) {
		t.Errorf("behind the end: %d, %v", c, err)
	}
}

// TestWrongPlace: the file list points somewhere else.
func TestWrongPlace(t *testing.T) {
	t.Parallel()
	files := contents()
	change := map[string]func(s *Source){
		"the header of another file": func(s *Source) { entryOf(t, s, "small").Offset = entryOf(t, s, "large").Offset },
		"another size":               func(s *Source) { entryOf(t, s, "small").Size++ },
		"the middle of content":      func(s *Source) { at := *entryOf(t, s, "large").Offset + 5120; entryOf(t, s, "small").Offset = &at },
		"behind the end":             func(s *Source) { at := s.Data.Size() + 512; entryOf(t, s, "small").Offset = &at },
	}
	for what, f := range change {
		s := openSource(t, files)
		f(s)
		tree, err := New("x", []Source{*s}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := tree.Lookup(`\Data\small`).ReadAt(make([]byte, 5), 0); n != 0 || err == nil || errors.Is(err, io.EOF) {
			t.Errorf("%s: %d bytes, %v", what, n, err)
		}
	}
}

// TestLeftOut: skipped files, names Windows can't open with all below them,
// and older files.
func TestLeftOut(t *testing.T) {
	t.Parallel()
	at := int64(0)
	list := &manifest.Manifest{Entries: []manifest.Entry{
		{Path: "bad.", Type: manifest.TypeDir},
		{Path: "bad./inside", Type: manifest.TypeFile, Offset: &at},
		{Path: "bad.no", Type: manifest.TypeFile, Offset: &at, Stale: true},
		{Path: "con", Type: manifest.TypeFile, Offset: &at},
		{Path: "dir", Type: manifest.TypeDir},
		{Path: "dir/skipped", Type: manifest.TypeSkipped, Reason: "in use"},
	}}
	tree, err := New("Label", []Source{{Name: "Data", List: list}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Skipped) != 1 || tree.Skipped[0] != (LeftOut{`\Data\dir\skipped`, "in use"}) {
		t.Errorf("skipped: %v", tree.Skipped)
	}
	if len(tree.Stale) != 1 || tree.Stale[0].Path != `\Data\bad.no` {
		t.Errorf("stale: %v", tree.Stale)
	}
	names := ""
	for _, l := range tree.Unnamed {
		names += l.Path + "|"
		if l.Reason == "" {
			t.Errorf("%s: no reason", l.Path)
		}
	}
	if names != `\Data\bad.|\Data\con|` {
		t.Errorf("unnamed: %s", names)
	}
	for p, there := range map[string]bool{`\Data\bad.`: false, `\Data\bad.\inside`: false, `\Data\bad.no`: true, `\DATA\Dir`: true, `\Data\dir\skipped`: false, `\`: true} {
		if (tree.Lookup(p) != nil) != there {
			t.Errorf("%s: there %v", p, !there)
		}
	}
	if tree.Files() != 1 || tree.Label() != "Label" {
		t.Errorf("%d files, label %q", tree.Files(), tree.Label())
	}
}

func TestNewRefuses(t *testing.T) {
	t.Parallel()
	list := &manifest.Manifest{Entries: []manifest.Entry{{Path: "a", Type: manifest.TypeFile, Origin: manifest.OriginFull}}}
	for what, sources := range map[string][]Source{
		"two folders of one name":            {{Name: "Data", List: &manifest.Manifest{}}, {Name: "DATA", List: &manifest.Manifest{}}},
		"content that is nowhere":            {{Name: "Data", List: list}},
		"content the full backup has not":    {{Name: "Data", List: list, BaseList: &manifest.Manifest{}, BaseData: &blocks.Section{}}},
		"a file only listed in the full one": {{Name: "Data", List: list, BaseList: list, BaseData: &blocks.Section{}}},
	} {
		if _, err := New("x", sources, nil); err == nil {
			t.Errorf("%s: no error", what)
		}
	}
}
