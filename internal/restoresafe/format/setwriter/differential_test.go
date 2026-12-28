package setwriter

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
)

// baseOf opens the full backup entry as the base of a differential.
func baseOf(t *testing.T, dir string, entry naming.BackupEntry, master []byte) *Base {
	t.Helper()
	set, err := catalog.OpenSet(dir, entry)
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	keys, err := set.SectionKeys(master)
	if err != nil {
		t.Fatal(err)
	}
	m, sum, err := set.ReadManifest(keys)
	if err != nil {
		t.Fatal(err)
	}
	return &Base{Header: set.Header, Manifest: m, ManifestSHA256: sum}
}

// A differential names its base in the header and holds only what changed; the
// counters see every byte read and written.
func TestWriteDifferential(t *testing.T) {
	t.Parallel()

	src, backupDir := t.TempDir(), t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("same.txt", "unchanged")
	write("new.txt", "before")
	ks, master := newKeySet(t)
	full := naming.BackupEntry{DirectoryName: "src", ChainID: "ABC123", Date: "2026-09-26"}
	params := Params{
		SourceDir: src, OutputDir: backupDir, Entry: full, RunID: "ABC123",
		KeySet: *ks, Master: master, SplitSizeBytes: 1 << 20, SyncParts: true,
	}
	res, err := Write(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	if res.Header.SetType != manifest.SetTypeFull || res.Header.DiffNumber != 0 || res.Header.BaseDate != "" {
		t.Errorf("the full backup's header: %+v", res.Header)
	}
	base := baseOf(t, backupDir, full, master)

	write("new.txt", "after the full backup")
	params.Entry = naming.BackupEntry{DirectoryName: "src", ChainID: "ABC123", Date: "2026-09-27", DiffNumber: 1}
	params.Base, params.RunID = base, "RUN002"
	var in, out, calls atomic.Int64
	params.Counters = fsx.StreamCounters{In: &in, Out: &out, Calls: &calls}
	res, err = Write(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	h := res.Header
	if h.SetType != manifest.SetTypeDiff || h.DiffNumber != 1 || h.BaseDate != "2026-09-26" || h.BaseManifestSHA256 != base.ManifestSHA256 {
		t.Errorf("the differential's header: %+v", h)
	}
	if len(res.Parts) != 1 {
		t.Fatalf("parts: %v", res.Parts)
	}
	fi, err := os.Stat(res.Parts[0])
	if err != nil {
		t.Fatal(err)
	}
	if out.Load() != fi.Size() || in.Load() == 0 || calls.Load() == 0 {
		t.Errorf("counted %d read, %d written in %d calls; the file has %d bytes", in.Load(), out.Load(), calls.Load(), fi.Size())
	}
	origins := map[string]string{}
	for _, e := range baseOf(t, backupDir, params.Entry, master).Manifest.Entries {
		origins[e.Path] = e.Origin
	}
	if origins["same.txt"] != manifest.OriginFull || origins["new.txt"] != manifest.OriginDiff {
		t.Errorf("origins: %v", origins)
	}
}

func TestWriteRefusesTheBaseOfAnotherFolder(t *testing.T) {
	t.Parallel()

	ks, master := newKeySet(t)
	entry := naming.BackupEntry{DirectoryName: "src", ChainID: "ABC123", Date: "2026-09-26", DiffNumber: 1}
	base := &Base{Header: &container.Header{ChainID: "ABC123", DirectoryName: "other"}}
	dir := t.TempDir()
	_, err := Write(context.Background(), Params{SourceDir: t.TempDir(), OutputDir: dir, Entry: entry, Base: base, RunID: "RUN001", KeySet: *ks, Master: master, SplitSizeBytes: 1 << 20})
	if err == nil || !strings.Contains(err.Error(), "does not match its base") {
		t.Fatalf("got %v", err)
	}
	if des, _ := os.ReadDir(dir); len(des) != 0 {
		t.Errorf("%d files were written", len(des))
	}
}

// The error of a source that can't be read is the source's own, and a set
// whose name is taken stays under its temporary name.
func TestWriteReportsTheCause(t *testing.T) {
	t.Parallel()

	ks, master := newKeySet(t)
	src, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), bytes.Repeat([]byte("a"), 100), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := naming.BackupEntry{DirectoryName: "src", ChainID: "ABC123", Date: "2026-09-26"}
	params := Params{SourceDir: filepath.Join(src, "gone"), OutputDir: dir, Entry: entry, RunID: "ABC123", KeySet: *ks, Master: master, SplitSizeBytes: 1 << 20}
	if _, err := Write(context.Background(), params); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("a missing source: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	params.SourceDir = src
	if _, err := Write(ctx, params); err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
		t.Errorf("cancelled: %v", err)
	}

	final := naming.PartFileName(dir, entry, 1)
	if err := os.WriteFile(final, []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := Write(context.Background(), params); err == nil || res != nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("a taken name: %v, %v", res, err)
	}
	if data, _ := os.ReadFile(final); string(data) != "in the way" {
		t.Error("the file in the way was changed")
	}
}

func TestFinalizeParts(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	var temp, want []string
	for _, name := range []string{"1.enc", "2.enc"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p+naming.TempSuffix, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		temp, want = append(temp, p+naming.TempSuffix), append(want, p)
	}
	got, err := FinalizeParts(temp)
	if err != nil || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
	if _, err := FinalizeParts(want[:1]); err == nil || !strings.Contains(err.Error(), "no temporary name") {
		t.Errorf("a final name: %v", err)
	}
	if _, err := FinalizeParts(temp[:1]); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("a name that is taken: %v", err)
	}
	if _, err := FinalizeParts([]string{filepath.Join(dir, "gone.enc"+naming.TempSuffix)}); err == nil || !strings.Contains(err.Error(), "can't get its name") {
		t.Errorf("a missing part: %v", err)
	}
}
