package archive

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// socketFile leaves a socket file at path, as a program that ended does.
func socketFile(t *testing.T, path string) {
	t.Helper()
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Skipf("no socket files here: %v", err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
}

// A socket file has no content and can't be opened. It is left out and
// reported; it neither ends the backup nor counts as unreadable (core spec
// 6.4.1, SF-99).
func TestBuildTarLeavesOutASocketFile(t *testing.T) {
	t.Parallel()
	// The path of a socket may have 108 characters at most.
	src, err := os.MkdirTemp("", "rs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(src) })
	mustWrite(t, filepath.Join(src, "own.txt"), []byte("mine"))
	socketFile(t, filepath.Join(src, "agent.sock"))

	for _, skip := range []bool{false, true} {
		var stats BuildStats
		var leftOut []string
		m, _, err := buildWith(t, BuildOptions{SourceDir: src, SkipUnreadable: skip, Stats: &stats, OnLeftOut: func(rel, what string) { leftOut = append(leftOut, rel+" ("+what+")") }})
		if err != nil {
			t.Fatal(err)
		}
		if stats.Other != 1 || stats.Links != 0 || stats.Skipped != 0 || !slices.Equal(leftOut, []string{"agent.sock (not a file or folder)"}) {
			t.Fatalf("stats %+v, reported %v", stats, leftOut)
		}
		if len(m.Entries) != 1 || m.Entries[0].Path != "own.txt" {
			t.Fatalf("entries %+v", m.Entries)
		}
	}
	ms, err := MeasureSource(BuildOptions{SourceDir: src}, time.Time{})
	if err != nil || ms.Other != 1 || ms.LeftOut != 0 || ms.Files != 1 {
		t.Fatalf("measured %+v, %v", ms, err)
	}
}

// An app alias of Windows (WindowsApps\python.exe) leads to a program
// elsewhere and can't be opened: it is left out like a link (SF-99).
func TestAppAliasIsALink(t *testing.T) {
	t.Parallel()
	aliases, _ := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", "*.exe"))
	for _, path := range aliases {
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeIrregular == 0 {
			continue
		}
		if tag, err := reparseTag(path); err != nil || tag != reparseTagAppExecLink {
			continue
		}
		if kind, err := classify(path, info); err != nil || kind != kindLink {
			t.Fatalf("%s: kind %d, %v", path, kind, err)
		}
		return
	}
	t.Skip("no app alias on this computer")
}
