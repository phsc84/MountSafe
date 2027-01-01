package restorepoint

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/archive"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/inventory"
)

func TestVerifyOwnDataChecksTheSetsOwnFiles(t *testing.T) {
	t.Parallel()

	fx, diff := diffFixture(t)
	for _, e := range []struct {
		name  string
		set   *container.Set
		files int
	}{
		{"full", openSet(t, fx.BackupDir, fx.Entry), 2},
		// The differential's own section holds the changed and the new file;
		// its full backup is not read.
		{"differential", openSet(t, fx.BackupDir, diff), 2},
	} {
		m, err := VerifyOwnData(context.Background(), e.set, fx.Master, Output{})
		if err != nil {
			t.Fatalf("%s: %v", e.name, err)
		}
		if m.Footer.Files != e.files {
			t.Fatalf("%s: %d files, want %d", e.name, m.Footer.Files, e.files)
		}
	}
}

func TestVerifyOwnDataDetectsCorruptedPart(t *testing.T) {
	t.Parallel()

	fx := testutil.NewBackupFixture(t, []byte("pw"))
	parts, _ := catalog.CollectParts(fx.BackupDir, fx.Entry)
	data, err := os.ReadFile(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xFF
	if err := os.WriteFile(parts[1], data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = VerifyOwnData(context.Background(), openSet(t, fx.BackupDir, fx.Entry), fx.Master, Output{})
	if err == nil || !strings.Contains(err.Error(), "damaged or was modified") {
		t.Fatalf("expected corruption error, got %v", err)
	}
}

func TestVerifyAndVerifyOwnDataRejectAWrongKey(t *testing.T) {
	t.Parallel()

	fx := testutil.NewBackupFixture(t, []byte("pw"))
	set := openSet(t, fx.BackupDir, fx.Entry)
	wrong, _ := cryptox.RandomBytes(cryptox.KeyLen)
	if _, err := Verify(context.Background(), set, nil, wrong, Output{}); err == nil {
		t.Fatal("Verify must fail with a wrong key")
	}
	if _, err := VerifyOwnData(context.Background(), set, wrong, Output{}); err == nil {
		t.Fatal("VerifyOwnData must fail with a wrong key")
	}
}

func TestVerifyStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	fx := testutil.NewBackupFixture(t, []byte("pw"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Verify(ctx, openSet(t, fx.BackupDir, fx.Entry), nil, fx.Master, Output{}); err == nil {
		t.Fatal("a cancelled Verify must fail")
	}
}

func TestCheckBaseLinkRejectsEveryMismatch(t *testing.T) {
	t.Parallel()

	diff := &container.Header{SetType: manifest.SetTypeDiff, ChainID: "ABC123", DirectoryName: "Docs", DiffNumber: 2, BaseDate: "2026-03-14", BaseManifestSHA256: "sum", KeySet: container.KeySet{ID: "keys"}}
	base := func(change func(*container.Header)) *container.Header {
		h := &container.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "Docs", Date: "2026-03-14", KeySet: container.KeySet{ID: "keys"}}
		if change != nil {
			change(h)
		}
		return h
	}
	if err := checkBaseLink(diff, base(nil), "sum"); err != nil {
		t.Fatalf("matching base rejected: %v", err)
	}
	for _, c := range []struct {
		name string
		base *container.Header
		sum  string
		want string
	}{
		{"differential as base", base(func(h *container.Header) { h.SetType = manifest.SetTypeDiff }), "sum", "isn't a full backup"},
		{"other chain", base(func(h *container.Header) { h.ChainID = "XYZ999" }), "sum", "doesn't belong to differential 2"},
		{"other folder", base(func(h *container.Header) { h.DirectoryName = "Mail" }), "sum", "doesn't belong"},
		{"other date", base(func(h *container.Header) { h.Date = "2026-03-15" }), "sum", "doesn't belong"},
		{"other keys", base(func(h *container.Header) { h.KeySet.ID = "other" }), "sum", "has other keys"},
		{"other manifest", base(nil), "other", "the checksum of its file list differs"},
	} {
		if err := checkBaseLink(diff, c.base, c.sum); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: expected %q, got %v", c.name, c.want, err)
		}
	}
}

func TestReportSkippedAndStaleFiles(t *testing.T) {
	t.Parallel()

	m := &manifest.Manifest{Entries: []manifest.Entry{
		{Path: "ok.txt", Type: manifest.TypeFile},
		{Path: "Mail/archive.pst", Type: manifest.TypeSkipped},
		{Path: "busy.db", Type: manifest.TypeFile, Stale: true},
	}}
	log, out := testutil.NewLog(t, "info")
	if n := ReportSkippedFiles(m, "Docs", log); n != 1 {
		t.Fatalf("ReportSkippedFiles = %d, want 1", n)
	}
	if n := ReportStaleFiles(m, "Docs", log); n != 1 {
		t.Fatalf("ReportStaleFiles = %d, want 1", n)
	}
	for _, want := range []string{"[Docs] 1 file(s) aren't in this backup", "Mail\\archive.pst", "older version of the full backup", "busy.db"} {
		if !strings.Contains(out(), want) {
			t.Fatalf("expected %q in %q", want, out())
		}
	}

	clean := &manifest.Manifest{Entries: []manifest.Entry{{Path: "ok.txt", Type: manifest.TypeFile}}}
	log, quiet := testutil.NewLog(t, "info")
	if ReportSkippedFiles(clean, "Docs", log) != 0 || ReportStaleFiles(clean, "Docs", log) != 0 || ReportUnrestorableNames(clean, "Docs", log) != 0 || strings.Contains(quiet(), "Docs") {
		t.Fatalf("a clean manifest reports nothing, got %q", quiet())
	}
}

// A set made before 2.2 may hold names Windows can't create: the restore
// names each, a folder once for its contents (core spec 5.2.1, RF-121).
func TestReportUnrestorableNamesNamesEachOnce(t *testing.T) {
	t.Parallel()
	m := &manifest.Manifest{Entries: []manifest.Entry{
		{Path: "dir.", Type: manifest.TypeDir},
		{Path: "dir./in.txt", Type: manifest.TypeFile},
		{Path: "ok", Type: manifest.TypeDir},
		{Path: "ok/aux", Type: manifest.TypeFile},
		{Path: "ok/aux.c", Type: manifest.TypeFile},
		{Path: "ok/fine.txt", Type: manifest.TypeFile},
	}}
	log, out := testutil.NewLog(t, "info")
	if n := ReportUnrestorableNames(m, "Docs", log); n != 2 {
		t.Fatalf("ReportUnrestorableNames = %d, want 2", n)
	}
	for _, want := range []string{"[Docs] 2 file(s) or folder(s) can't be restored because Windows doesn't allow their names", `dir. ("dir." ends with a dot or a space)`, `ok\aux ("aux" is a device name)`} {
		if !strings.Contains(out(), want) {
			t.Fatalf("expected %q in %q", want, out())
		}
	}
	if strings.Contains(out(), "in.txt") || strings.Contains(out(), "fine.txt") {
		t.Fatalf("only the top names are listed: %q", out())
	}
}

func TestSectionSizeAddsTheFullBackup(t *testing.T) {
	t.Parallel()

	set := &container.Set{Trailer: container.Trailer{DataLength: 300}}
	base := &container.Set{Trailer: container.Trailer{DataLength: 1000}}
	if got := SectionSize(set, nil); got != 300 {
		t.Fatalf("without base: %d", got)
	}
	if got := SectionSize(set, base); got != 1300 {
		t.Fatalf("with base: %d", got)
	}
}

// A destination that refuses times or attributes doesn't fail the restore;
// the log names each file and folder with the reason (core spec 7.2, SF-21).
func TestReportMetadataFailuresNamesEachFile(t *testing.T) {
	t.Parallel()

	refused := errors.New("the share refuses it")
	log, out := testutil.NewLog(t, "info")
	failures := []archive.MetadataFailure{{Path: "Mail/a.txt", Err: refused}, {Path: "Mail", Err: refused}}
	if n := ReportMetadataFailures(failures, "Docs", log); n != 2 {
		t.Fatalf("ReportMetadataFailures = %d, want 2", n)
	}
	for _, want := range []string{"[Docs] 2 file(s) or folder(s) are restored and checked, but without their times or attributes", "Mail\\a.txt: the share refuses it"} {
		if !strings.Contains(out(), want) {
			t.Fatalf("expected %q in %q", want, out())
		}
	}
	log, quiet := testutil.NewLog(t, "info")
	if ReportMetadataFailures(nil, "Docs", log) != 0 || strings.Contains(quiet(), "Docs") {
		t.Fatalf("no failures report nothing, got %q", quiet())
	}
}

// OnBaseError tells damage in the full backup from damage in the differential
// (SF-107); without it, the error is the same.
func TestVerifySaysInWhichSetTheDamageIs(t *testing.T) {
	t.Parallel()
	for _, inBase := range []bool{true, false} {
		fx, diff := diffFixture(t)
		damaged := diff
		if inBase {
			damaged = fx.Entry
		}
		inventory.DamageData(t, fx.BackupDir, damaged)
		set, base := openSet(t, fx.BackupDir, diff), openSet(t, fx.BackupDir, fx.Entry)
		var reported error
		_, err := Verify(context.Background(), set, base, fx.Master, Output{OnBaseError: func(err error) { reported = err }})
		if !errors.Is(err, cryptox.ErrCorrupted) {
			t.Fatalf("damage in the full backup %v: %v", inBase, err)
		}
		if inBase && reported != err || !inBase && reported != nil {
			t.Errorf("damage in the full backup %v: reported %v, returned %v", inBase, reported, err)
		}
		if _, plain := Verify(context.Background(), set, base, fx.Master, Output{}); plain == nil || plain.Error() != err.Error() {
			t.Errorf("without OnBaseError: %v, want %v", plain, err)
		}
	}
}
