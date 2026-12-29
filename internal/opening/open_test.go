//go:build windows

package opening

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/blocks"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/drive"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/restorepoint"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/unlock"
	"github.com/phsc84/mountsafe/internal/testdrive"
	"github.com/phsc84/mountsafe/internal/view"
	"github.com/phsc84/mountsafe/internal/winfsp"
)

const password = "a password for tests"

// answers is an interact.UI that answers the questions of an opening; any
// other question panics.
type answers struct {
	interact.UI
	passwords []string // one for each question; the last one again after it
	recovery  string   // the recovery code, if it is to be used
	asked     int
	cancel    bool
}

func (a *answers) ChooseUnlockMethod(interact.UnlockChoice) (bool, error) {
	return a.recovery != "", nil
}

func (a *answers) Password(q interact.SecretQuestion) ([]byte, error) {
	a.asked++
	if a.cancel {
		return nil, interact.ErrCancelled
	}
	if q.Kind == interact.SecretRecoveryCode {
		return []byte(a.recovery), nil
	}
	return []byte(a.passwords[min(a.asked, len(a.passwords))-1]), nil
}

func right() *answers { return &answers{passwords: []string{password}} }

// source is a folder with the cases that matter, and the backups of it.
type source struct {
	dir, backups string
	ks           *container.KeySet
	master       []byte
	full, diff   naming.BackupEntry
}

func write(t testing.TB, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func random(seed uint64, n int) []byte {
	b, r := make([]byte, n), rand.New(rand.NewPCG(seed, 5))
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// newSource writes the folder, a full backup, changes, and a differential.
func newSource(t *testing.T) *source {
	t.Helper()
	root := t.TempDir()
	s := &source{dir: filepath.Join(root, "Documents"), backups: filepath.Join(root, "Backups")}
	if err := os.MkdirAll(s.backups, 0o700); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(strings.Repeat("d", 100), strings.Repeat("e", 100), strings.Repeat("n", 116)+".txt")
	for name, content := range map[string][]byte{
		"letter.txt":           []byte("Dear MountSafe"),
		"empty.txt":            nil,
		"Ünïcødé ✓ 日本語 😀.txt":  []byte("unicode"),
		"changed.txt":          []byte("version 1"),
		"deleted.txt":          []byte("only in the full backup"),
		"busy.db":              []byte("database, version 1"),
		"Folder/a.txt":         []byte("a"),
		"Folder/B.txt":         []byte("b"),
		"Folder/Deeper/c.txt":  []byte("c"),
		"block.bin":            random(1, blocks.Size-512), // its end is that of a block, or near it
		"exact.bin":            random(2, blocks.Size),
		"large.bin":            random(3, 2*blocks.Size+4321),
		filepath.ToSlash(deep): []byte("a long path"),
	} {
		write(t, filepath.Join(s.dir, name), content)
	}
	if err := os.Mkdir(filepath.Join(s.dir, "Empty folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]uint32{"letter.txt": syscall.FILE_ATTRIBUTE_READONLY, "Folder": syscall.FILE_ATTRIBUTE_HIDDEN} {
		p, err := syscall.UTF16PtrFromString(filepath.Join(s.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.SetFileAttributes(p, a); err != nil {
			t.Fatal(err)
		}
	}
	s.ks, s.master = testutil.NewPasswordKeySet(t, []byte(password))
	s.full = naming.BackupEntry{DirectoryName: "Documents", ChainID: "ABC123", Date: "2026-10-01"}
	testutil.WriteFullSet(t, s.dir, s.backups, s.full, s.ks, s.master)

	write(t, filepath.Join(s.dir, "changed.txt"), []byte("version 2, longer"))
	write(t, filepath.Join(s.dir, "New", "new.bin"), random(4, blocks.Size+77))
	write(t, filepath.Join(s.dir, "locked and new.db"), []byte("x"))
	write(t, filepath.Join(s.dir, "busy.db"), []byte("database, version 2"))
	if err := os.Remove(filepath.Join(s.dir, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	releaseOld := filelock.Hold(t, filepath.Join(s.dir, "busy.db"))
	releaseNew := filelock.Hold(t, filepath.Join(s.dir, "locked and new.db"))
	s.diff = testutil.WriteDiffSet(t, s.dir, s.backups, s.full, 1, "2026-10-02", s.ks, s.master)
	releaseOld()
	releaseNew()
	return s
}

func (s *source) open(t testing.TB, u interact.UI, sets ...naming.BackupEntry) (*Backup, error) {
	t.Helper()
	b, err := Open(context.Background(), u, s.backups, sets, "Test", func(path string, err error) { t.Logf("%s: %v", path, err) }, noStep)
	if err == nil {
		t.Cleanup(b.Close)
	}
	return b, err
}

// restore restores the set with RestoreSafe's own code.
func (s *source) restore(t testing.TB, master []byte, e naming.BackupEntry) string {
	t.Helper()
	infos, err := catalog.Inventory(s.backups)
	if err != nil {
		t.Fatal(err)
	}
	var base *naming.BackupEntry
	if e.IsDiff() {
		b, err := catalog.BaseOf(infos, e)
		if err != nil {
			t.Fatal(err)
		}
		base = &b.Entry
	}
	set, baseSet, _, closeAll, err := job.OpenRestorePoint(s.backups, e, base)
	if err != nil {
		t.Fatal(err)
	}
	defer closeAll()
	dir := filepath.Join(t.TempDir(), "restored")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restorepoint.Restore(context.Background(), set, baseSet, master, dir, restorepoint.Output{}); err != nil {
		t.Fatal(err)
	}
	return dir
}

// entry is what is compared of a file or folder.
type entry struct {
	dir        bool
	size       int64
	written    int64
	created    int64
	attributes uint32
}

func restoredEntries(t testing.TB, dir string) map[string]entry {
	t.Helper()
	found := map[string]entry{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		sys := fi.Sys().(*syscall.Win32FileAttributeData)
		e := entry{dir: d.IsDir(), written: sys.LastWriteTime.Nanoseconds(), created: sys.CreationTime.Nanoseconds(), attributes: sys.FileAttributes & 7}
		if !e.dir {
			e.size = fi.Size()
		}
		found[p[len(dir)+1:]] = e
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func treeEntries(tree *view.Tree, name string) map[string]entry {
	found := map[string]entry{}
	var walk func(n winfsp.Node)
	walk = func(n winfsp.Node) {
		for _, c := range n.Children() {
			i := c.Info()
			found[c.Path()[len(name)+2:]] = entry{dir: i.Dir, size: i.Size, written: i.Written, created: i.Created, attributes: i.Attributes}
			walk(c)
		}
	}
	walk(tree.Lookup(`\` + name))
	return found
}

// compare compares the folder name of the tree with a restored folder:
// names, times, attributes, and the content read at once and in pieces.
func compare(t *testing.T, tree *view.Tree, name, dir string) {
	t.Helper()
	want, got := restoredEntries(t, dir), treeEntries(tree, name)
	for p, e := range want {
		if got[p] != e {
			t.Errorf("%s: %+v, restored %+v", p, got[p], e)
		}
	}
	for p, e := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s isn't in the restored folder", p)
			continue
		}
		if e.dir {
			continue
		}
		content, err := os.ReadFile(filepath.Join(dir, p))
		if err != nil {
			t.Fatal(err)
		}
		n := tree.Lookup(`\` + name + `\` + p)
		r := rand.New(rand.NewPCG(1, uint64(len(content))))
		for range 5 { // anywhere, before the file was read as a whole
			if len(content) == 0 {
				break
			}
			off := r.IntN(len(content))
			b := make([]byte, 1+r.IntN(100_000))
			c, err := n.ReadAt(b, int64(off))
			if rest := content[off:min(off+len(b), len(content))]; !bytes.Equal(b[:c], rest) || err != nil && c == len(b) {
				t.Errorf("%s at %d: %d bytes, %v", p, off, c, err)
			}
		}
		whole := make([]byte, len(content)+1)
		if c, err := n.ReadAt(whole, 0); c != len(content) || err == nil || !bytes.Equal(whole[:c], content) {
			t.Errorf("%s: %d of %d bytes, %v", p, c, len(content), err)
		}
	}
}

func paths(l []view.LeftOut) (p []string) {
	for _, x := range l {
		p = append(p, x.Path)
	}
	return p
}

func TestSameAsARestore(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	t.Run("full", func(t *testing.T) {
		b, err := s.open(t, right(), s.full)
		if err != nil {
			t.Fatal(err)
		}
		compare(t, b.Tree, "Documents", s.restore(t, s.master, s.full))
		if len(b.Tree.Skipped)+len(b.Tree.Stale)+len(b.Tree.Unnamed) != 0 {
			t.Errorf("left out: %v %v %v", b.Tree.Skipped, b.Tree.Stale, b.Tree.Unnamed)
		}
	})
	t.Run("differential", func(t *testing.T) {
		b, err := s.open(t, right(), s.diff)
		if err != nil {
			t.Fatal(err)
		}
		compare(t, b.Tree, "Documents", s.restore(t, s.master, s.diff))
		if got := paths(b.Tree.Skipped); !slices.Equal(got, []string{`\Documents\locked and new.db`}) || b.Tree.Skipped[0].Reason == "" {
			t.Errorf("skipped: %v", b.Tree.Skipped)
		}
		if got := paths(b.Tree.Stale); !slices.Equal(got, []string{`\Documents\busy.db`}) {
			t.Errorf("stale: %v", got)
		}
		if b.Tree.Lookup(`\Documents\deleted.txt`) != nil {
			t.Error("a deleted file is there")
		}
	})
}

// TestBackupsOf200 opens the backups RestoreSafe 2.0.0 wrote.
func TestBackupsOf200(t *testing.T) {
	t.Parallel()
	fixtures := filepath.Join("..", "restoresafe", "format", "testdata", "v2.0.0")
	code, err := os.ReadFile(filepath.Join(fixtures, "recovery-code.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for dir, u := range map[string]*answers{
		"password": {passwords: []string{"fixture password 2.0.0"}},
		"recovery": {recovery: strings.TrimSpace(string(code))},
	} {
		s := &source{backups: filepath.Join(fixtures, dir)}
		infos, err := catalog.Inventory(s.backups)
		if err != nil || len(infos) != 2 {
			t.Fatalf("%d sets, %v", len(infos), err)
		}
		for _, info := range infos {
			t.Run(dir+" "+info.Entry.String(), func(t *testing.T) {
				b, err := s.open(t, u, info.Entry)
				if err != nil {
					t.Fatal(err)
				}
				master, err := unlockWith(u, info)
				if err != nil {
					t.Fatal(err)
				}
				compare(t, b.Tree, "Documents", s.restore(t, master, info.Entry))
				if b.Tree.Files() < 10 {
					t.Errorf("only %d files", b.Tree.Files())
				}
			})
		}
	}
}

// TestOnADrive reads the differential through the driver, as Explorer does.
func TestOnADrive(t *testing.T) {
	t.Parallel()
	testdrive.Need(t)
	s := newSource(t)
	b, err := s.open(t, right(), s.diff)
	if err != nil {
		t.Fatal(err)
	}
	d := testdrive.Mount(t, b.Tree)
	dir := s.restore(t, s.master, s.diff)
	want, got := restoredEntries(t, dir), restoredEntries(t, d.Letter()+`\Documents`)
	for p, e := range want {
		if got[p] != e {
			t.Errorf("%s: %+v, restored %+v", p, got[p], e)
		}
		if e.dir {
			continue
		}
		a, err1 := os.ReadFile(filepath.Join(dir, p))
		b, err2 := os.ReadFile(d.Letter() + `\Documents\` + p)
		if err1 != nil || err2 != nil || !bytes.Equal(a, b) {
			t.Errorf("%s: other content, %v, %v", p, err1, err2)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d entries, restored %d", len(got), len(want))
	}
}

func TestSeveralFolders(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	second := filepath.Join(filepath.Dir(s.dir), "Pictures")
	write(t, filepath.Join(second, "p.txt"), []byte("picture"))
	e := naming.BackupEntry{DirectoryName: "Pictures", ChainID: "XYZ789", Date: "2026-10-02"}
	testutil.WriteFullSet(t, second, s.backups, e, s.ks, s.master)
	u := right()
	b, err := s.open(t, u, s.diff, e)
	if err != nil {
		t.Fatal(err)
	}
	if u.asked != 1 {
		t.Errorf("asked %d times for one key set", u.asked)
	}
	names := []string{}
	for _, c := range b.Tree.Lookup(`\`).Children() {
		names = append(names, c.Path())
	}
	if !slices.Equal(names, []string{`\Documents`, `\Pictures`}) {
		t.Errorf("folders: %v", names)
	}
	if _, err := s.open(t, right(), s.diff, s.full); err == nil {
		t.Error("two sets of the same folder were opened together")
	}
}

func TestPasswordQuestions(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	if b, err := s.open(t, &answers{passwords: []string{"wrong", password}}, s.full); err != nil {
		t.Errorf("right at the second try: %v", err)
	} else {
		b.Close()
	}
	if _, err := s.open(t, &answers{passwords: []string{"wrong"}}, s.full); err == nil {
		t.Error("a wrong password opened the backup")
	}
	if _, err := s.open(t, &answers{cancel: true}, s.full); !errors.Is(err, interact.ErrCancelled) {
		t.Errorf("cancelled: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ctx, right(), s.backups, []naming.BackupEntry{s.full}, "", nil, noStep); !errors.Is(err, interact.ErrCancelled) {
		t.Errorf("cancelled after unlocking: %v", err)
	}
	// After every failure the files are free again.
	for _, p := range s.parts(t, s.full) {
		if err := fsx.CheckDeletable(p); err != nil {
			t.Errorf("a part is still open: %v", err)
		}
	}
}

func (s *source) parts(t testing.TB, e naming.BackupEntry) []string {
	t.Helper()
	p, err := catalog.CollectParts(s.backups, e)
	if err != nil || len(p) == 0 {
		t.Fatalf("no parts of %s: %v", e.String(), err)
	}
	return p
}

// TestOpenBackupsAreProtected: RestoreSafe's own way to delete a set leaves
// it whole while it is open, the full backup of a differential too, and
// deletes it afterwards (spec 6.1).
func TestOpenBackupsAreProtected(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	b, err := s.open(t, right(), s.diff)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []naming.BackupEntry{s.full, s.diff} {
		parts := s.parts(t, e)
		if deleted, err := job.DeleteParts(parts); err == nil || len(deleted) != 0 {
			t.Errorf("%s: deleted %v, %v", e.String(), deleted, err)
		}
		if len(s.parts(t, e)) != len(parts) {
			t.Errorf("%s isn't whole", e.String())
		}
	}
	// RestoreSafe's lock is free: a backup can run.
	lock, err := fsx.AcquireBackupLock(s.backups)
	if err != nil {
		t.Errorf("a backup would have to wait: %v", err)
	} else {
		lock.Release()
	}
	b.Close()
	for _, e := range []naming.BackupEntry{s.full, s.diff} {
		if _, err := job.DeleteParts(s.parts(t, e)); err != nil {
			t.Errorf("after closing: %v", err)
		}
	}
}

// TestDamagedContent changes one byte of a large file's data in the backup:
// what lies in that block fails, everything else can be read.
func TestDamagedContent(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	parts := s.parts(t, s.full)
	set, err := container.Open(parts)
	if err != nil {
		t.Fatal(err)
	}
	at := set.Trailer.DataOffset + set.Trailer.DataLength/2
	set.Close()
	part := parts[at>>20] // parts of 1 MiB
	at %= 1 << 20
	f, err := os.OpenFile(part, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	one := make([]byte, 1)
	f.ReadAt(one, at)                 //nolint:errcheck
	f.WriteAt([]byte{one[0] ^ 1}, at) //nolint:errcheck
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	var reported []string
	b, err := Open(context.Background(), right(), s.backups, []naming.BackupEntry{s.full}, "", func(p string, err error) { reported = append(reported, p) }, noStep)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	good, bad := 0, 0
	for p, e := range treeEntries(b.Tree, "Documents") {
		if e.dir || e.size == 0 {
			continue
		}
		content, err := os.ReadFile(filepath.Join(s.dir, p))
		got := make([]byte, e.size)
		_, readErr := b.Tree.Lookup(`\Documents\`+p).ReadAt(got, 0)
		switch {
		case readErr != nil:
			bad++
			if !errors.Is(readErr, cryptox.ErrCorrupted) {
				t.Errorf("%s: %v", p, readErr)
			}
		case err == nil && int64(len(content)) == e.size && p != "changed.txt" && p != "busy.db" && !bytes.Equal(got, content):
			t.Errorf("%s: other content without an error", p)
		default:
			good++
		}
	}
	if bad == 0 || good == 0 || len(reported) != bad {
		t.Errorf("%d files failed, %d are readable, %d were reported", bad, good, len(reported))
	}
}

func TestNotThereAnyMore(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	if _, err := s.open(t, right(), naming.BackupEntry{DirectoryName: "Other", ChainID: "ABC123", Date: "2026-10-01"}); err == nil {
		t.Error("a set that isn't there was opened")
	}
	if _, err := Open(context.Background(), right(), filepath.Join(s.backups, "missing"), nil, "", nil, noStep); err == nil {
		t.Error("a directory that isn't there was opened")
	}
	if _, err := job.DeleteParts(s.parts(t, s.full)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.open(t, right(), s.diff); err == nil {
		t.Error("a differential was opened without its full backup")
	}
}

func TestList(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	runs, err := List(s.backups)
	if err != nil || len(runs) != 2 {
		t.Fatalf("%d runs, %v", len(runs), err)
	}
	if runs[0].Sets[0].Entry != s.diff || runs[1].Sets[0].Entry != s.full || !runs[0].Usable() || !runs[1].Usable() {
		t.Errorf("runs: %+v", runs)
	}
	if runs[1].Size() < 4*blocks.Size {
		t.Errorf("size %d", runs[1].Size())
	}

	// A full backup whose last part is missing: neither it nor its differential can be opened.
	all := s.parts(t, s.full)
	part := all[len(all)-1]
	if err := os.Remove(part); err != nil {
		t.Fatal(err)
	}
	runs, err = List(s.backups)
	if err != nil || len(runs) != 2 {
		t.Fatalf("%d runs, %v", len(runs), err)
	}
	for _, r := range runs {
		if r.Usable() || r.Sets[0].Err == nil {
			t.Errorf("can be opened: %+v", r)
		}
	}
	if runs[0].Incomplete || !runs[1].Incomplete {
		t.Errorf("order: %+v", runs)
	}
	if _, err := List(filepath.Join(s.backups, "missing")); err == nil {
		t.Error("a missing directory was listed")
	}
}

// TestNewerFormat: a backup in a newer format names MountSafe as what has to
// be newer, whatever the copied code says.
func TestNewerFormat(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	part := s.parts(t, s.full)[0]
	f, err := os.OpenFile(part, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte{3}, 6) //nolint:errcheck // the format version
	f.Close()
	runs, err := List(s.backups)
	if err != nil {
		t.Fatal(err)
	}
	last := runs[len(runs)-1].Sets[0].Err
	if last == nil || !strings.Contains(last.Error(), "newer MountSafe") {
		t.Errorf("error: %v", last)
	}
}

// TestNewerTexts: the same for every error with which the copied code asks
// for another RestoreSafe, as it is and inside another one.
func TestNewerTexts(t *testing.T) {
	t.Parallel()
	list := manifest.Manifest{Header: manifest.Header{ManifestVersion: manifest.Version + 1}}
	s := newSource(t)
	set, err := container.Open(s.parts(t, s.full))
	if err != nil {
		t.Fatal(err)
	}
	header := *set.Header
	set.Close() //nolint:errcheck
	header.Compression = "zstd"
	for what, err := range map[string]error{"file list": list.Validate(), "compression": header.Validate()} {
		if err == nil {
			t.Fatalf("%s: no error", what)
		}
		for _, e := range []error{err, problem.Errorf("The full backup can't be used: %w.", err)} {
			if got := forMountSafe(e); !strings.Contains(got.Error(), "newer MountSafe") {
				t.Errorf("%s: %v", what, got)
			}
		}
	}
	if other := errors.New("other"); forMountSafe(other) != other {
		t.Error("another error is changed")
	}
}

// TestCreatedOnFolder: the folder of a backup carries the time of the
// backup.
func TestCreatedOnFolder(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	b, err := s.open(t, right(), s.full)
	if err != nil {
		t.Fatal(err)
	}
	if at := time.Unix(0, b.Tree.Lookup(`\Documents`).Info().Written); time.Since(at) > time.Hour || time.Since(at) < 0 {
		t.Errorf("the folder is of %v", at)
	}
}

func unlockWith(u interact.UI, info catalog.SetInfo) ([]byte, error) {
	masters, err := unlock.KeySets(u, []catalog.SetInfo{info}, nil)
	if err != nil {
		return nil, err
	}
	for _, m := range masters {
		return m, nil
	}
	return nil, fmt.Errorf("no key")
}

// TestWriteBackups writes the backups for the test of the window
// (scripts/gui-test) to the folder MOUNTSAFE_WRITE_BACKUPS names, and what
// RestoreSafe restores from the newest one beside them.
func TestWriteBackups(t *testing.T) {
	to := os.Getenv("MOUNTSAFE_WRITE_BACKUPS")
	if to == "" {
		t.Skip("only for the test of the window")
	}
	s := newSource(t)
	second := filepath.Join(filepath.Dir(s.dir), "Pictures")
	write(t, filepath.Join(second, "photo.bin"), random(9, 300_000))
	e := naming.BackupEntry{DirectoryName: "Pictures", ChainID: "XYZ789", Date: "2026-10-02"}
	testutil.WriteFullSet(t, second, s.backups, e, s.ks, s.master)
	for from, name := range map[string]string{s.backups: "backups", s.restore(t, s.master, s.diff): "restored"} {
		if err := os.CopyFS(filepath.Join(to, name), os.DirFS(from)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDriveGone: a drive that is pulled out before a backup is opened gives
// an error that says so, and leaves nothing open.
func TestDriveGone(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	folder := s.backups
	root, unplug := drive.Map(t, folder)
	s.backups = root
	if runs, err := List(root); err != nil || len(runs) != 2 {
		t.Fatalf("%d runs, %v", len(runs), err)
	}
	unplug()
	if _, err := List(root); err == nil {
		t.Error("the list of a missing drive")
	} else {
		testutil.CheckMessage(t, err)
	}
	if _, err := s.open(t, right(), s.full); err == nil {
		t.Error("a backup on a missing drive opens")
	} else {
		testutil.CheckMessage(t, err)
	}
}

// cancelling answers the password and cancels the opening right after it.
type cancelling struct {
	*answers
	cancel context.CancelFunc
}

func (c *cancelling) Password(q interact.SecretQuestion) ([]byte, error) {
	c.cancel()
	return c.answers.Password(q)
}

// TestCancelledOpening: an opening that is cancelled after the password
// closes the part files again.
func TestCancelledOpening(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := Open(ctx, &cancelling{right(), cancel}, s.backups, []naming.BackupEntry{s.diff}, "Test", nil, noStep)
	if !errors.Is(err, interact.ErrCancelled) {
		t.Fatalf("got %v", err)
	}
	for _, e := range []naming.BackupEntry{s.full, s.diff} {
		if _, err := job.DeleteParts(s.parts(t, e)); err != nil {
			t.Errorf("%s stayed open: %v", e, err)
		}
	}
}

// TestAnotherFullBackup: a differential isn't combined with a full backup it
// wasn't made from, even if that has the same name and keys.
func TestAnotherFullBackup(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	if _, err := job.DeleteParts(s.parts(t, s.full)); err != nil {
		t.Fatal(err)
	}
	testutil.WriteFullSet(t, s.dir, s.backups, s.full, s.ks, s.master)
	_, err := s.open(t, right(), s.diff)
	if err == nil || !strings.Contains(err.Error(), "isn't the one differential 1 was made from") {
		t.Fatalf("got %v", err)
	}
	testutil.CheckMessage(t, err)

	// One with other keys.
	if _, err := job.DeleteParts(s.parts(t, s.full)); err != nil {
		t.Fatal(err)
	}
	ks, master := testutil.NewPasswordKeySet(t, []byte(password))
	testutil.WriteFullSet(t, s.dir, s.backups, s.full, ks, master)
	if _, err := s.open(t, right(), s.diff); err == nil {
		t.Error("a full backup with other keys is used")
	}
	for _, e := range []naming.BackupEntry{s.full, s.diff} {
		if _, err := job.DeleteParts(s.parts(t, e)); err != nil {
			t.Errorf("%s stayed open: %v", e, err)
		}
	}
}

// TestDamagedList: without its file list, or that of its full backup, a
// backup doesn't open at all.
func TestDamagedList(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	parts := s.parts(t, s.full)
	set, err := container.Open(parts)
	if err != nil {
		t.Fatal(err)
	}
	at := set.Trailer.ManifestOffset + set.Trailer.ManifestLength/2
	set.Close()
	f, err := os.OpenFile(parts[at>>20], os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	one := make([]byte, 1)
	f.ReadAt(one, at%(1<<20))                 //nolint:errcheck
	f.WriteAt([]byte{one[0] ^ 1}, at%(1<<20)) //nolint:errcheck
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.open(t, right(), s.full); !errors.Is(err, cryptox.ErrCorrupted) {
		t.Errorf("the full backup: %v", err)
	}
	_, err = s.open(t, right(), s.diff)
	if !errors.Is(err, cryptox.ErrCorrupted) || !strings.Contains(err.Error(), "The full backup of 2026-10-01 can't be used") {
		t.Fatalf("the differential: %v", err)
	}
	testutil.CheckMessage(t, err)
}

// TestSameFolderTwice: two sets of one folder have no place side by side.
func TestSameFolderTwice(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	_, err := s.open(t, right(), s.full, s.diff)
	if err == nil {
		t.Fatal("both were opened")
	}
	testutil.CheckMessage(t, err)
}

func noStep(Step) {}

// TestSteps: the bar of the window goes on with every file list, that of the
// full backup too, and only forwards.
func TestSteps(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	var steps []Step
	b, err := Open(context.Background(), right(), s.backups, []naming.BackupEntry{s.diff}, "", nil, func(p Step) { steps = append(steps, p) })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var stages []Stage
	for _, p := range steps {
		stages = append(stages, p.Stage)
	}
	if !slices.Equal(stages, []Stage{Finding, Unlocking, Reading, Reading, Showing}) {
		t.Fatalf("%+v", steps)
	}
	first, second := steps[2], steps[3]
	if first.Folder != "Documents" || first.Index != 1 || first.Count != 2 || first.Done != 0 || first.Total <= 0 {
		t.Errorf("first list: %+v", first)
	}
	if second.Index != 2 || second.Total != first.Total || second.Done <= 0 || second.Done >= second.Total {
		t.Errorf("second list: %+v", second)
	}
}

// TestClosedBackup: nothing can be read after closing, not even what was
// read before and lay in memory.
func TestClosedBackup(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	b, err := s.open(t, right(), s.full)
	if err != nil {
		t.Fatal(err)
	}
	letter := b.Tree.Lookup(`\Documents\letter.txt`)
	buf := make([]byte, 4)
	if _, err := letter.ReadAt(buf, 0); err != nil || string(buf) != "Dear" {
		t.Fatalf("%q, %v", buf, err)
	}
	b.Close()
	if n, err := letter.ReadAt(buf, 0); n != 0 || !errors.Is(err, os.ErrClosed) {
		t.Errorf("after closing: %d bytes, %v", n, err)
	}
}

// TestIncompleteBackup: a backup without one of its files is refused, and
// the message says why.
func TestIncompleteBackup(t *testing.T) {
	t.Parallel()
	s := newSource(t)
	parts := s.parts(t, s.full)
	if err := os.Remove(parts[1]); err != nil {
		t.Fatal(err)
	}
	_, err := s.open(t, right(), s.full)
	if err == nil {
		t.Fatal("it was opened")
	}
	testutil.CheckMessage(t, err)
}

// TestBaseLink: only the full backup a differential was made from will do.
func TestBaseLink(t *testing.T) {
	diff := func() *container.Header {
		return &container.Header{SetType: manifest.SetTypeDiff, DirectoryName: "Data", ChainID: "ABC123", Date: "2026-10-02", BaseDate: "2026-10-01", DiffNumber: 1, BaseManifestSHA256: "sum", KeySet: container.KeySet{ID: "keys"}}
	}
	for what, change := range map[string]func(base *container.Header){
		"":                func(*container.Header) {},
		"a differential":  func(b *container.Header) { b.SetType = manifest.SetTypeDiff },
		"another chain":   func(b *container.Header) { b.ChainID = "XYZ789" },
		"another folder":  func(b *container.Header) { b.DirectoryName = "Other" },
		"another date":    func(b *container.Header) { b.Date = "2026-09-30" },
		"with other keys": func(b *container.Header) { b.KeySet.ID = "others" },
	} {
		base := &container.Header{SetType: manifest.SetTypeFull, DirectoryName: "Data", ChainID: "ABC123", Date: "2026-10-01", KeySet: container.KeySet{ID: "keys"}}
		change(base)
		err := checkBaseLink(diff(), base, "sum")
		if (err == nil) != (what == "") {
			t.Errorf("%q: %v", what, err)
		}
		if err != nil {
			testutil.CheckMessage(t, err)
		}
	}
	if checkBaseLink(diff(), &container.Header{SetType: manifest.SetTypeFull, DirectoryName: "Data", ChainID: "ABC123", Date: "2026-10-01", KeySet: container.KeySet{ID: "keys"}}, "other") == nil {
		t.Error("another file list is accepted")
	}
}
