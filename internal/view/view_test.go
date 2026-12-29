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
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/winfsp"
)

// openSource writes files, backs them up and opens the backup, without the
// checks of package opening.
func openSource(t *testing.T, files map[string][]byte) *Source {
	t.Helper()
	return openDamaged(t, files, -1)
}

// openDamaged is openSource with the byte at of the data section changed in
// the backup, if at isn't negative.
func openDamaged(t *testing.T, files map[string][]byte, at int64) *Source {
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
	if at >= 0 {
		flip(t, names, set.Trailer.DataOffset+at)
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

// flip changes the byte at of the part files together.
func flip(t *testing.T, parts []string, at int64) {
	t.Helper()
	for _, name := range parts {
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if at < int64(len(content)) {
			content[at] ^= 1
			if err := os.WriteFile(name, content, 0o600); err != nil {
				t.Fatal(err)
			}
			return
		}
		at -= int64(len(content))
	}
	t.Fatal("the backup is shorter")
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
		"exact": bytes.Repeat([]byte("exactly 1 block\n"), blocks.Size/16),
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
	if n, err := tree.Lookup(`\Data\exact`).ReadAt(make([]byte, 1), 0); n != 0 || err == nil {
		t.Errorf("a file of one block: %d bytes, %v", n, err)
	}
	failed = nil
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
	files["twin"] = files["small"]
	change := map[string]func(s *Source){
		"the header of another file": func(s *Source) { entryOf(t, s, "small").Offset = entryOf(t, s, "large").Offset },
		"another size":               func(s *Source) { entryOf(t, s, "small").Size++ },
		"another name":               func(s *Source) { entryOf(t, s, "small").Offset = entryOf(t, s, "twin").Offset },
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
		if n, err := tree.Lookup(`\Data\small`).ReadAt(make([]byte, 5), 0); n != 0 || err == nil || !strings.Contains(err.Error(), "isn't where") {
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

// TestLeftOutInAnyOrder: the file list only promises a folder before what is
// in it, not that its contents follow at once.
func TestLeftOutInAnyOrder(t *testing.T) {
	t.Parallel()
	at := int64(0)
	list := &manifest.Manifest{Entries: []manifest.Entry{
		{Path: "one.", Type: manifest.TypeDir},
		{Path: "two.", Type: manifest.TypeDir},
		{Path: "one./file", Type: manifest.TypeFile, Offset: &at},
		{Path: "one./folder", Type: manifest.TypeDir},
		{Path: "one./folder/skipped", Type: manifest.TypeSkipped, Reason: "in use"},
		{Path: "seen", Type: manifest.TypeFile, Offset: &at},
	}}
	tree, err := New("Label", []Source{{Name: "Data", List: list}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Unnamed) != 2 || len(tree.Skipped) != 0 || tree.Files() != 1 || tree.Lookup(`\Data\seen`) == nil {
		t.Errorf("unnamed %v, skipped %v, %d files", tree.Unnamed, tree.Skipped, tree.Files())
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

// TestErrorsAreReported: a read that succeeds, or ends with the file, isn't
// an error for the window.
func TestErrorsAreReported(t *testing.T) {
	t.Parallel()
	s := openSource(t, contents())
	reported := 0
	tree, err := New("x", []Source{*s}, func(string, error) { reported++ })
	if err != nil {
		t.Fatal(err)
	}
	small := tree.Lookup(`\Data\small`)
	b := make([]byte, 100)
	if n, err := small.ReadAt(b[:4], 5); err != nil || string(b[:n]) != "text" {
		t.Errorf("%q, %v", b[:n], err)
	}
	if n, err := small.ReadAt(b, 0); !errors.Is(err, io.EOF) || string(b[:n]) != "some text" {
		t.Errorf("past the end: %q, %v", b[:n], err)
	}
	if reported != 0 {
		t.Errorf("%d errors reported", reported)
	}
}

// TestDamagedBlock: a file with a damaged block says that the backup is
// damaged, wherever the block is needed; one that fits into a block gives
// nothing, although its beginning is all right.
func TestDamagedBlock(t *testing.T) {
	t.Parallel()
	files := map[string][]byte{"a": make([]byte, blocks.Size*3/4), "b": make([]byte, blocks.Size*3/4), "c": []byte("c")}
	s := openDamaged(t, files, blocks.Size+blocks.Size/10) // in block 1, where a isn't, b ends, and c is
	reported := 0
	tree, err := New("x", []Source{*s}, func(string, error) { reported++ })
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 5)
	if n, err := tree.Lookup(`\Data\a`).ReadAt(b, 0); n != 5 || err != nil {
		t.Errorf("a: %d bytes, %v", n, err)
	}
	for _, name := range []string{"b", "c"} {
		if n, err := tree.Lookup(`\Data\`+name).ReadAt(b[:1], 0); n != 0 || !errors.Is(err, cryptox.ErrCorrupted) {
			t.Errorf("%s: %d bytes, %v", name, n, err)
		}
	}
	if reported != 2 {
		t.Errorf("%d errors reported", reported)
	}
}

// TestContentOfTheFullBackup: a file that didn't change is read from the full
// backup, and is refused without it.
func TestContentOfTheFullBackup(t *testing.T) {
	t.Parallel()
	full := openSource(t, contents())
	diff := Source{Name: "Data", BaseList: full.List, BaseData: full.Data, List: &manifest.Manifest{}}
	for _, e := range full.List.Entries {
		e.Offset, e.Origin = nil, manifest.OriginFull
		diff.List.Entries = append(diff.List.Entries, e)
	}
	tree, err := New("x", []Source{diff}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 9)
	if _, err := tree.Lookup(`\Data\small`).ReadAt(b, 0); err != nil || string(b) != "some text" {
		t.Errorf("%q, %v", b, err)
	}
	diff.BaseData = nil
	if _, err := New("x", []Source{diff}, nil); err == nil {
		t.Error("the content of the full backup is missing, and nobody says so")
	}
}

// TestFolders: names are sorted without regard to case, the drive is as old
// as its newest folder, and its size is that of its files.
func TestFolders(t *testing.T) {
	t.Parallel()
	at := int64(0)
	var list manifest.Manifest
	for i, name := range []string{"b", "C", "a", "D"} {
		list.Entries = append(list.Entries, manifest.Entry{Path: name, Type: manifest.TypeFile, Offset: &at, Size: int64(i + 1)})
	}
	tree, err := New("x", []Source{{Name: "Two", Created: 20, List: &list}, {Name: "one", Created: 10, List: &manifest.Manifest{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for folder, want := range map[string]string{`\`: "one Two", `\two`: "a b C D", `\one`: ""} {
		var names []string
		for _, n := range tree.Lookup(folder).Children() {
			names = append(names, winfsp.NameOf(n))
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("%s holds %q, want %q", folder, got, want)
		}
	}
	if i := tree.Lookup(`\`).Info(); i.Created != 20 || i.Written != 20 {
		t.Errorf("times of the drive: %d, %d", i.Created, i.Written)
	}
	if tree.Size() != 10 || tree.Files() != 4 {
		t.Errorf("%d bytes in %d files", tree.Size(), tree.Files())
	}
}

func TestListedName(t *testing.T) {
	for name, want := range map[string]string{"Größe 😀": "Größe 😀", "half \xed\xa0\x80": "half \uFFFD\uFFFD\uFFFD"} {
		if got := listedName(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}
