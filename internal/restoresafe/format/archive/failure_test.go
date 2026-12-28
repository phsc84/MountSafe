package archive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"golang.org/x/sys/windows"
)

// brokenEntry is an entry of the walk whose information can't be read.
type brokenEntry struct {
	name string
	dir  bool
	err  error
}

func (e brokenEntry) Name() string               { return e.name }
func (e brokenEntry) IsDir() bool                { return e.dir }
func (e brokenEntry) Info() (fs.FileInfo, error) { return nil, e.err }
func (e brokenEntry) Type() fs.FileMode {
	if e.dir {
		return fs.ModeDir
	}
	return 0
}

// newWalk returns a builder over an empty source, for calling visit with
// entries no file system gives on demand.
func newWalk(t *testing.T, opts BuildOptions) *tarBuilder {
	t.Helper()
	opts.SourceDir = t.TempDir()
	if opts.Stats == nil {
		opts.Stats = &BuildStats{}
	}
	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: opts.SourceDir})
	return newTarBuilder(context.Background(), io.Discard, opts, mb)
}

// An entry whose information can't be read has vanished, or stops the
// backup, or is recorded as skipped; a folder is skipped with its content.
func TestVisitHandlesAnEntryItCannotRead(t *testing.T) {
	t.Parallel()

	denied := &os.PathError{Op: "open", Path: "x", Err: windows.ERROR_ACCESS_DENIED}
	for _, tc := range []struct {
		name     string
		entry    brokenEntry
		skip     bool
		want     error // SkipDir, or nil
		stops    bool
		vanished int
		skipped  int
	}{
		{name: "a file that vanished", entry: brokenEntry{"x", false, fs.ErrNotExist}, vanished: 1},
		{name: "a folder that vanished", entry: brokenEntry{"x", true, fs.ErrNotExist}, want: filepath.SkipDir, vanished: 1},
		{name: "a file, by default", entry: brokenEntry{"x", false, denied}, stops: true},
		{name: "a folder, by default", entry: brokenEntry{"x", true, denied}, stops: true},
		{name: "a file, with skip", entry: brokenEntry{"x", false, denied}, skip: true, skipped: 1},
		{name: "a folder, with skip", entry: brokenEntry{"x", true, denied}, skip: true, want: filepath.SkipDir, skipped: 1},
	} {
		var reported []string
		b := newWalk(t, BuildOptions{SkipUnreadable: tc.skip, OnSkip: func(rel, _ string, stale bool) {
			if stale {
				t.Errorf("%s: reported as stale", tc.name)
			}
			reported = append(reported, rel)
		}})
		err := b.visit(filepath.Join(b.srcDir, "x"), tc.entry, nil)
		if tc.stops {
			if err == nil || !strings.Contains(err.Error(), "on_unreadable_file: skip") {
				t.Errorf("%s: got %v", tc.name, err)
			}
			continue
		}
		if err != tc.want || b.stats.Vanished != tc.vanished || b.stats.Skipped != tc.skipped || len(reported) != tc.skipped {
			t.Errorf("%s: %v, %+v, reported %v", tc.name, err, b.stats, reported)
		}
	}
}

// A folder deleted between its listing and its record has vanished; one
// whose times can't be read is skipped or stops the backup.
func TestAddDirWithoutItsTimes(t *testing.T) {
	t.Parallel()

	b := newWalk(t, BuildOptions{})
	if err := b.addDir(filepath.Join(b.srcDir, "gone"), "gone"); err != filepath.SkipDir || b.stats.Vanished != 1 {
		t.Errorf("a folder that is gone: %v, %+v", err, b.stats)
	}
	const noPath = "bad\x00name"
	if err := b.addDir(noPath, "bad"); err == nil || !strings.Contains(err.Error(), "can't be read") {
		t.Errorf("by default: %v", err)
	}
	b = newWalk(t, BuildOptions{SkipUnreadable: true})
	if err := b.addDir(noPath, "bad"); err != filepath.SkipDir || b.stats.Skipped != 1 {
		t.Errorf("with skip: %v, %+v", err, b.stats)
	}
}

// A folder the walk couldn't list and never recorded is still in the
// manifest, as skipped.
func TestUnlistedFolderThatWasNotRecorded(t *testing.T) {
	t.Parallel()

	b := newWalk(t, BuildOptions{SkipUnreadable: true})
	d := brokenEntry{name: "x", dir: true}
	if err := b.visit(filepath.Join(b.srcDir, "x"), d, windows.ERROR_ACCESS_DENIED); err != filepath.SkipDir {
		t.Errorf("got %v", err)
	}
	if b.stats.Skipped != 1 {
		t.Errorf("%+v", b.stats)
	}
	if err := b.visit(filepath.Join(b.srcDir, "y"), brokenEntry{name: "y", dir: true}, fs.ErrNotExist); err != filepath.SkipDir || b.stats.Vanished != 1 {
		t.Errorf("a folder that vanished: %v, %+v", err, b.stats)
	}
}

func TestSourceGoneNamesWhatToDo(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		err  error
		want string
	}{
		{fs.ErrNotExist, "doesn't exist any more"},
		{windows.ERROR_ACCESS_DENIED, "can't be read"},
	} {
		b := newWalk(t, BuildOptions{})
		if err := b.visit(b.srcDir, nil, tc.err); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}

func TestExcludedFolders(t *testing.T) {
	t.Parallel()

	src := `C:\src`
	got := normalizeExcludes(src, []string{"", `C:\src\backup\`, `C:\other`, `D:\src`, `C:\src`, `C:\srcs`})
	if strings.Join(got, "|") != `C:\src\backup|C:\src` {
		t.Errorf("excludes inside the source: %q", got)
	}
	ex := []string{`C:\src\Backup`}
	for path, want := range map[string]bool{
		`C:\src\backup`: true, `C:\src\Backup\a\b.enc`: true, `C:\src`: false, `C:\src\Backups`: false, `C:\src\..Backup`: false, `D:\src\Backup`: false,
	} {
		if isExcluded(path, ex) != want {
			t.Errorf("isExcluded(%s) = %v", path, !want)
		}
	}
}

// Nothing leaves the restore folder, whatever name the file list has.
func TestRestorerRefusesAPathOutOfItsFolder(t *testing.T) {
	t.Parallel()

	for _, rel := range []string{"../x", "a/../../x", "/x", "C:/x", ""} {
		dest := t.TempDir()
		m := &manifest.Manifest{Entries: []manifest.Entry{{Path: rel, Type: manifest.TypeDir}}}
		r := NewRestorer(m, dest, false)
		if p, err := r.targetPath(rel); err == nil {
			t.Errorf("%q leads to %s", rel, p)
		}
		_ = r.CreateDirectories() // a name Windows can't create is left out, any other refused
		if _, err := os.Stat(filepath.Join(dest, "..", "x")); err == nil {
			t.Errorf("%q was created outside the restore folder", rel)
		}
	}
}

func TestCreateDirectoriesRefuses(t *testing.T) {
	t.Parallel()

	m := &manifest.Manifest{Entries: []manifest.Entry{{Path: "dir", Type: manifest.TypeDir}}}
	if err := NewRestorer(m, filepath.Join(t.TempDir(), "gone"), false).CreateDirectories(); err == nil || !strings.Contains(err.Error(), "can't be checked") {
		t.Errorf("a missing destination: %v", err)
	}
	dest := t.TempDir()
	mustWrite(t, filepath.Join(dest, "dir"), []byte("a file in the way"))
	if err := NewRestorer(m, dest, false).CreateDirectories(); err == nil || !strings.Contains(err.Error(), "can't be created") {
		t.Errorf("a file in the way: %v", err)
	}
	dest = t.TempDir()
	if err := NewRestorer(m, dest, true).CreateDirectories(); err != nil {
		t.Error(err)
	}
	if des, _ := os.ReadDir(dest); len(des) != 0 {
		t.Error("a check without a restore created folders")
	}
}

// oneFile is the file list of a.txt = "alpha" at the start of its section.
func oneFile(t *testing.T) (*manifest.Manifest, []byte) {
	t.Helper()
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	return build(t, src)
}

// A stream that breaks off or fails inside an entry is reported for the
// entry, whether it is restored, only checked, or passed over.
func TestExtractSectionReportsABrokenStream(t *testing.T) {
	t.Parallel()

	m, data := oneFile(t)
	broken := errors.New("the drive is gone")
	header := bytes.Index(data, []byte("alpha"))
	if header < 0 {
		t.Fatal("no content in the section")
	}
	stream := func(n int) io.Reader {
		return io.MultiReader(bytes.NewReader(data[:n]), iotest.ErrReader(broken))
	}
	skip := func(name string) (*manifest.Entry, Action, error) { return nil, ActionSkip, nil }
	for _, tc := range []struct {
		name       string
		at         int
		verifyOnly bool
		decide     Decide
		want       string
	}{
		{"restored", header + 2, false, DecideOwn(m), "can't be written"},
		{"checked", header + 2, true, DecideOwn(m), "can't be read from the backup"},
		{"passed over", header + 2, false, skip, "can't be read from the backup"},
		{"after the end", len(data), false, DecideOwn(m), "The end of the backup data can't be read"},
	} {
		dest := t.TempDir()
		err := NewRestorer(m, dest, tc.verifyOnly).ExtractSection(stream(tc.at), tc.decide)
		if !errors.Is(err, broken) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.name, err)
		}
		if _, err := os.Stat(filepath.Join(dest, "a.txt")); tc.at < len(data) && err == nil {
			t.Errorf("%s: the incomplete file stayed", tc.name)
		}
	}
}

func TestExtractSectionChecksWhatDecideReturns(t *testing.T) {
	t.Parallel()

	m, data := oneFile(t)
	wrong := int64(512)
	own := entryOf(m, "a.txt")
	moved := *own
	moved.Offset = &wrong
	for _, tc := range []struct {
		name   string
		entry  *manifest.Entry
		action Action
		want   string
	}{
		{"no entry", nil, ActionExtract, "Internal error"},
		{"a folder", &manifest.Entry{Path: "a.txt", Type: manifest.TypeDir}, ActionExtract, "Internal error"},
		{"another file", &manifest.Entry{Path: "b.txt", Type: manifest.TypeFile}, ActionExtract, "Internal error"},
		{"another place", &moved, ActionExtract, "by the backup's file list"},
		{"another place, passed over", &moved, ActionSkip, "by the backup's file list"},
	} {
		err := NewRestorer(m, t.TempDir(), true).ExtractSection(bytes.NewReader(data), func(string) (*manifest.Entry, Action, error) {
			return tc.entry, tc.action, nil
		})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
	tail := append(bytes.Clone(data), 0, 0, 1)
	if err := NewRestorer(m, t.TempDir(), true).ExtractSection(bytes.NewReader(tail), DecideOwn(m)); err == nil || !strings.Contains(err.Error(), "goes on after its end") {
		t.Errorf("data after the end: %v", err)
	}
}

// A file whose folder is missing, or was swapped for a link, isn't written.
func TestExtractFileChecksItsFolder(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "dir", "a.txt"), []byte("alpha"))
	m, data := build(t, src)
	dest, elsewhere := t.TempDir(), t.TempDir()
	if err := NewRestorer(m, dest, false).ExtractSection(bytes.NewReader(data), DecideOwn(m)); err == nil || !strings.Contains(err.Error(), "can't be checked") {
		t.Errorf("a missing folder: %v", err)
	}
	junction(t, filepath.Join(dest, "dir"), elsewhere)
	if err := NewRestorer(m, dest, false).ExtractSection(bytes.NewReader(data), DecideOwn(m)); err == nil || !strings.Contains(err.Error(), "is a link to another place") {
		t.Errorf("a link: %v", err)
	}
	if des, _ := os.ReadDir(elsewhere); len(des) != 0 {
		t.Error("the file was written through the link")
	}
}

func TestFinishNamesTheMissingFiles(t *testing.T) {
	t.Parallel()

	m := &manifest.Manifest{Entries: []manifest.Entry{
		{Path: "a.txt", Type: manifest.TypeFile, Origin: manifest.OriginFull},
		{Path: "b.txt", Type: manifest.TypeFile, Origin: manifest.OriginFull},
	}}
	r := NewRestorer(m, t.TempDir(), true)
	err := r.Finish()
	if err == nil || !strings.Contains(err.Error(), "2 file(s)") || strings.Join(r.MissingFiles(), "|") != "a.txt|b.txt" {
		t.Errorf("got %v, missing %q", err, r.MissingFiles())
	}
}

// The metadata functions report a path that isn't there, by name.
func TestMetadataOfAMissingPath(t *testing.T) {
	t.Parallel()

	gone := filepath.Join(t.TempDir(), "gone")
	if err := setTimes(gone, 1, 1); err == nil || !strings.Contains(err.Error(), "The times of") {
		t.Errorf("setTimes: %v", err)
	}
	if err := setAttributes(gone, windows.FILE_ATTRIBUTE_HIDDEN); err == nil || !strings.Contains(err.Error(), "The attributes of") {
		t.Errorf("setAttributes: %v", err)
	}
	if err := setAttributes(gone, 0); err != nil {
		t.Errorf("no attributes to set: %v", err)
	}
	const noPath = "bad\x00name"
	if err := setAttributes(noPath, windows.FILE_ATTRIBUTE_HIDDEN); err == nil {
		t.Error("setAttributes took a name with a NUL")
	}
	if _, err := openSource(noPath); err == nil {
		t.Error("openSource took a name with a NUL")
	}
	if err := checkNotReparsePoint(noPath); err == nil {
		t.Error("checkNotReparsePoint took a name with a NUL")
	}
	if _, err := basicInfoFromHandle(windows.InvalidHandle); err == nil {
		t.Error("an invalid handle has metadata")
	}
	if _, err := reparseTag(gone); err == nil {
		t.Error("a missing path has a reparse tag")
	}
}

func TestFileTimes(t *testing.T) {
	t.Parallel()

	if filetimeToUnixNano(0) != 0 || unixNanoToFiletime(0) != (windows.Filetime{}) {
		t.Error("no time must stay no time")
	}
	at := time.Date(2026, 9, 26, 12, 0, 0, 1234500, time.UTC).UnixNano()
	ft := unixNanoToFiletime(at)
	if want := windows.NsecToFiletime(at); ft != want {
		t.Errorf("got %+v, want %+v", ft, want)
	}
	if got := filetimeToUnixNano(int64(ft.HighDateTime)<<32 | int64(ft.LowDateTime)); got != at {
		t.Errorf("round trip: %d, want %d", got, at)
	}
}

func TestExtendedPath(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("a", 240)
	for in, want := range map[string]string{
		`C:\short`:             `C:\short`,
		`C:\folder\` + long:    `\\?\C:\folder\` + long,
		`C:\` + long + "aaaa":  `C:\` + long + "aaaa",
		`C:\` + long + "aaaaa": `\\?\C:\` + long + "aaaaa",
		`\\nas\share\` + long:  `\\?\UNC\nas\share\` + long,
		`\\?\C:\` + long:       `\\?\C:\` + long,
		long + "aaaaaaaaaa":    long + "aaaaaaaaaa",
	} {
		if got := extendedPath(in); got != want {
			t.Errorf("%s: got %s", in, got)
		}
	}
}

// A linked source is measured like the folder it stands for, and a missing
// one is an error.
func TestMeasureSourceRoot(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	mustWrite(t, filepath.Join(src, "dir", "b.txt"), []byte("beta"))
	link := filepath.Join(t.TempDir(), "link")
	junction(t, link, src)
	m, err := MeasureSource(BuildOptions{SourceDir: link}, time.Time{})
	if err != nil || m.Files != 2 || m.Total != 9 || m.Changed != 9 || m.Online != 0 || m.OnlineBytes != 0 {
		t.Errorf("got %+v, %v", m, err)
	}
	if _, err := MeasureSource(BuildOptions{SourceDir: filepath.Join(src, "gone")}, time.Time{}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing source: %v", err)
	}
}

func TestSourceReaderKeepsReadErrorsOnly(t *testing.T) {
	t.Parallel()

	broken := errors.New("broken")
	s := &sourceReader{r: iotest.ErrReader(broken)}
	if _, err := s.Read(make([]byte, 1)); err != broken || s.err != broken {
		t.Errorf("got %v, kept %v", err, s.err)
	}
	s = &sourceReader{r: strings.NewReader("")}
	if _, err := s.Read(make([]byte, 1)); err != io.EOF || s.err != nil {
		t.Errorf("the end: got %v, kept %v", err, s.err)
	}
}

// "Doesn't exist" isn't enough for a deletion when Windows answers something
// else a moment later, as for a share that comes and goes (SF-41).
func TestDeletedNeedsTheSameAnswerTwice(t *testing.T) {
	t.Parallel()

	b := newWalk(t, BuildOptions{})
	if deleted, err := b.deleted(filepath.Join(b.srcDir, "no\x00answer"), fs.ErrNotExist); deleted || err != nil || b.stats.Vanished != 0 {
		t.Errorf("no answer: %v, %v, %+v", deleted, err, b.stats)
	}
	if deleted, err := b.deleted(filepath.Join(b.srcDir, "gone"), fs.ErrNotExist); !deleted || err != nil || b.stats.Vanished != 1 {
		t.Errorf("gone: %v, %v, %+v", deleted, err, b.stats)
	}
}
