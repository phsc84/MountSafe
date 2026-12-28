package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/drive"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
)

func TestFlusher(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("content"); err != nil {
		t.Fatal(err)
	}
	flushers := []*Flusher{NewFlusher(dir), newFlusher(dir, true), {dir: dir}, {dir: dir, together: true}}
	for _, fl := range flushers {
		if err := errors.Join(fl.File(f), fl.Finish()); err != nil {
			t.Errorf("%+v: %v", *fl, err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// What can't be flushed doesn't pass for done.
	for _, fl := range flushers {
		if fl.File(f) == nil {
			t.Errorf("%+v: a closed file was flushed", *fl)
		}
	}
	for _, bad := range []string{filepath.Join(dir, "missing"), "a\x00b"} {
		if (&Flusher{dir: bad, together: true}).Finish() == nil {
			t.Errorf("%q was flushed", bad)
		}
	}
	// A file on a server is flushed by itself, whatever the server's drive.
	if newFlusher(dir, true).together {
		t.Error("the files of a network drive are flushed together")
	}
}

func TestFlushedAcceptsADriveWithoutFlushes(t *testing.T) {
	t.Parallel()

	for err, want := range map[error]error{
		nil:                            nil,
		windows.ERROR_INVALID_FUNCTION: nil,
		windows.ERROR_NOT_SUPPORTED:    nil,
		windows.ERROR_NO_SUCH_DEVICE:   windows.ERROR_NO_SUCH_DEVICE,
		windows.ERROR_DISK_FULL:        windows.ERROR_DISK_FULL,
	} {
		if got := flushed(err); got != want {
			t.Errorf("%v: got %v", err, got)
		}
	}
}

func TestOnNetwork(t *testing.T) {
	t.Parallel()

	if root, _ := drive.Map(t, t.TempDir()); onNetwork(t.TempDir()) || onNetwork(root) || onNetwork("a\x00b") {
		t.Error("a folder of this PC counts as a network drive")
	}
	const share = `\\localhost\C$\Windows`
	if _, err := os.Stat(share); err != nil {
		t.Skip("this PC has no share to test with")
	}
	if NewFlusher(share).together {
		t.Error("a share doesn't count as a network drive")
	}
}

// A backup directory can be a symbolic link to a network drive: the drive it
// leads to decides how files are flushed (SF-50).
func TestFlusherFollowsALinkToAShare(t *testing.T) {
	t.Parallel()

	const share = `\\localhost\C$\Windows`
	if _, err := os.Stat(share); err != nil {
		t.Skip("this PC has no share to test with")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(share, link); err != nil {
		t.Skipf("no right to create a symbolic link: %v", err)
	}
	if NewFlusher(link).together {
		t.Error("the files of a network drive behind a link are flushed together")
	}
	// Its file system is that of the server's drive, not of this PC's (SF-55).
	if root, err := volumeRoot(link); err != nil || !strings.HasPrefix(windows.UTF16ToString(root), `\\localhost\`) {
		t.Errorf("the drive of %s is %s, %v", link, windows.UTF16ToString(root), err)
	}
}

// SF-51: the names of renamed files are on the drive before anything else
// happens, or the caller learns that they aren't.
func TestFlusherRenamed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path, missing := filepath.Join(dir, "a"), filepath.Join(dir, "missing")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, fl := range []*Flusher{NewFlusher(dir), newFlusher(dir, true)} {
		if err := fl.Renamed([]string{path}); err != nil {
			t.Errorf("%+v: %v", *fl, err)
		}
	}
	if err := (&Flusher{dir: dir}).Renamed([]string{path, missing}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
	if (&Flusher{dir: missing, together: true}).Renamed([]string{path}) == nil {
		t.Error("a missing folder was flushed")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "content" {
		t.Errorf("the flush changed the file: %q, %v", got, err)
	}
}

func TestFlushWhenFreeWaitsForAHeldFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "a")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	release := filelock.Hold(t, path)
	const timeout = 100 * time.Millisecond
	start := time.Now()
	if err := flushWhenFree(path, 10*time.Millisecond, timeout); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || time.Since(start) < timeout {
		t.Fatalf("held: %v after %v", err, time.Since(start))
	}
	go func() { time.Sleep(50 * time.Millisecond); release() }()
	if err := flushWhenFree(path, 10*time.Millisecond, 30*time.Second); err != nil {
		t.Fatalf("free again: %v", err)
	}
	// Where nobody may change a finished file, nothing can be flushed.
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := flushWhenFree(path, 10*time.Millisecond, timeout); err != nil {
		t.Fatalf("read-only: %v", err)
	}
}
