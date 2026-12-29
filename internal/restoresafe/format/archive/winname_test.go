package archive

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// verbatim returns path in the \\?\ form, in which Windows takes a name as
// it is: "a." keeps its dot, "CON" is a file.
func verbatim(path string) string { return `\\?\` + path }

// A file or folder whose name Windows can't restore is left out like a
// link, counted and reported, before anything opens it (core spec 5.2.1).
func TestBuildTarLeavesOutNamesWindowsCantRestore(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "own.txt"), []byte("mine"))
	mustWrite(t, filepath.Join(src, "aux.c"), []byte("int")) // Windows 11 creates it as a file
	for _, name := range []string{"trailing.", "CON", "aux", `dotted.\inside.txt`} {
		mustWrite(t, verbatim(filepath.Join(src, name)), []byte("x"))
	}

	var stats BuildStats
	var leftOut []string
	m, _, err := buildWith(t, BuildOptions{SourceDir: src, Stats: &stats, OnLeftOut: func(rel, what string) { leftOut = append(leftOut, rel+" ("+what+")") }})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(leftOut)
	want := []string{"CON (" + badNameWords + ")", "aux (" + badNameWords + ")", "dotted. (" + badNameWords + ")", "trailing. (" + badNameWords + ")"}
	if stats.BadNames != 4 || !slices.Equal(leftOut, want) {
		t.Fatalf("bad names %d, reported %v", stats.BadNames, leftOut)
	}
	if len(m.Entries) != 2 || m.Entries[0].Path != "aux.c" || m.Entries[1].Path != "own.txt" {
		t.Fatalf("entries %+v", m.Entries)
	}

	ms, err := MeasureSource(BuildOptions{SourceDir: src}, time.Time{})
	if err != nil || ms.BadNames != 4 || ms.Total != int64(len("mine")+len("int")) {
		t.Fatalf("measure %+v, %v", ms, err)
	}
}

// olderBackup writes the manifest and TAR stream of a full backup the way
// a version before 2.2 wrote them, which recorded any name: dirs first, then
// files with their content.
func olderBackup(t *testing.T, dirs []string, files map[string]string) (*manifest.Manifest, []byte) {
	t.Helper()
	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: `C:\src`})
	now := time.Now().UnixNano()
	for _, d := range dirs {
		mb.Add(manifest.Entry{Path: d, Type: manifest.TypeDir, ModTime: now, CreationTime: now})
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		data := files[name]
		if err := tw.Flush(); err != nil {
			t.Fatal(err)
		}
		off := int64(buf.Len())
		if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(data)), Mode: 0o600, Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(data))
		mb.Add(manifest.Entry{Path: name, Type: manifest.TypeFile, Size: int64(len(data)), ModTime: now, CreationTime: now, Hash: hex.EncodeToString(sum[:]), Origin: manifest.OriginFull, Offset: &off})
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return roundTrip(t, mb), buf.Bytes()
}

// A backup made before 2.2 may hold names Windows can't create: they are
// not created, but checked, and everything else restores (core spec 5.2.1).
func TestRestoreSkipsNamesWindowsCantCreate(t *testing.T) {
	t.Parallel()
	m, data := olderBackup(t, []string{"dir", "dir.", "dir./sub"}, map[string]string{
		"dir/ok.txt":      "fine",
		"dir/CON":         "console",
		"dir./sub/in.txt": "inside",
		"trailing ":       "space",
	})

	paths, reasons := UnrestorableNames(m)
	if !slices.Equal(paths, []string{"dir.", "dir/CON", "trailing "}) || len(reasons) != 3 || !strings.Contains(reasons[1], "device name") {
		t.Fatalf("UnrestorableNames = %q, %q", paths, reasons)
	}

	dest := t.TempDir()
	if err := restore(t, m, data, dest, false); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "dir", "ok.txt")); err != nil || string(got) != "fine" {
		t.Fatalf("dir/ok.txt: %q, %v", got, err)
	}
	for _, name := range []string{`dir\CON`, "dir.", "trailing "} {
		if _, err := os.Lstat(verbatim(filepath.Join(dest, name))); !os.IsNotExist(err) {
			t.Errorf("%q was created: %v", name, err)
		}
	}
	if err := restore(t, m, data, t.TempDir(), true); err != nil {
		t.Fatalf("verify: %v", err)
	}

	// Its content is still checked.
	damaged := bytes.Replace(data, []byte("console"), []byte("CONSOLE"), 1)
	if err := restore(t, m, damaged, t.TempDir(), false); err == nil || !strings.Contains(err.Error(), "doesn't match its checksum") {
		t.Fatalf("damaged content of a name not restored: got %v", err)
	}
}

// A file named only with a no-break space, as a slip of the keyboard makes
// it, ended the backup of its folder with an internal error.
func TestANameOfOnlyANoBreakSpaceIsBackedUp(t *testing.T) {
	t.Parallel()

	src, dest := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(src, "\u00a0"), []byte("x"))
	m, tarData := build(t, src)
	if err := restore(t, m, tarData, dest, false); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "\u00a0")); err != nil || string(got) != "x" {
		t.Errorf("restored %q, %v", got, err)
	}
}
