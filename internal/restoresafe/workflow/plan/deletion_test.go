package plan

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
)

// ordered returns the set names of infos in their order.
func ordered(infos []catalog.SetInfo) []string {
	out := make([]string, 0, len(infos))
	for _, info := range infos {
		out = append(out, info.Entry.String())
	}
	return out
}

// TestDeletionTakesTheChainOfAFullBackup: a full backup goes with every set
// of its chain, also an incomplete one and those of later runs, the
// differentials first, the highest number first; a differential goes alone
// (core spec 9.1, SF-17).
func TestDeletionTakesTheChainOfAFullBackup(t *testing.T) {
	t.Parallel()
	infos := chainsOf(2, 3) // AAA001 and BBB002, each with DIFF001-003
	broken := planInfo("AAA001", 4, planNow.Add(-time.Hour), 10, "current")
	broken.Header, broken.Err = nil, &container.ErrIncomplete{Reason: "no trailer"}
	infos = append(infos, broken)
	pics := planInfo("PIC001", 0, planNow.Add(-20*24*time.Hour), 500, "current")
	pics.Entry.DirectoryName = "Pics"
	infos = append(infos, pics)
	entry := func(chain string, diff int) naming.BackupEntry {
		for _, info := range infos {
			if string(info.Entry.ChainID) == chain && info.Entry.DiffNumber == diff {
				return info.Entry
			}
		}
		t.Fatalf("no set %s %d", chain, diff)
		return naming.BackupEntry{}
	}

	got, err := Deletion([]naming.BackupEntry{entry("AAA001", 0), pics.Entry}, infos)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		entry("AAA001", 4).String(), entry("AAA001", 3).String(), entry("AAA001", 2).String(),
		entry("AAA001", 1).String(), entry("AAA001", 0).String(), pics.Entry.String(),
	}
	if !slices.Equal(ordered(got), want) {
		t.Fatalf("a full backup with its chain:\n got %v\nwant %v", ordered(got), want)
	}

	got, err = Deletion([]naming.BackupEntry{entry("BBB002", 2)}, infos)
	if err != nil || !slices.Equal(ordered(got), []string{entry("BBB002", 2).String()}) {
		t.Fatalf("a differential alone: got %v, %v", ordered(got), err)
	}
}

// TestDeletionOrderIgnoresTheDates: after a clock was set back, a
// differential can be dated before its full backup; the full backup is
// still deleted last (core spec 9).
func TestDeletionOrderIgnoresTheDates(t *testing.T) {
	t.Parallel()
	full := planInfo("AAA001", 0, planNow, 1000, "current")
	early := planInfo("AAA001", 1, planNow.Add(-48*time.Hour), 100, "current")
	got, err := Deletion([]naming.BackupEntry{full.Entry}, []catalog.SetInfo{full, early})
	if err != nil || !slices.Equal(ordered(got), []string{early.Entry.String(), full.Entry.String()}) {
		t.Fatalf("got %v, %v", ordered(got), err)
	}
}

func TestDeletionRefusesASetThatIsGone(t *testing.T) {
	t.Parallel()
	infos := chainsOf(1, 1)
	gone := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ZZZ999", Date: "2026-01-01"}
	_, err := Deletion([]naming.BackupEntry{gone}, infos)
	if err == nil || !strings.Contains(err.Error(), "no longer in the backup directory") {
		t.Fatalf("expected the set to be named as gone, got %v", err)
	}
	var unreadable *UnreadableSetError
	if errors.As(err, &unreadable) {
		t.Fatal("a gone set isn't an unreadable one")
	}
}

func TestSameDeletion(t *testing.T) {
	t.Parallel()
	a := chainsOf(1, 2)
	for i := range a {
		a[i].Parts = []string{a[i].Entry.String() + "-001.enc"}
	}
	b := slices.Clone(a)
	if !SameDeletion(a, b) {
		t.Fatal("equal lists must match")
	}
	b[1].Parts = append(slices.Clone(b[1].Parts), "x-002.enc")
	if SameDeletion(a, b) {
		t.Fatal("a set with another part must not match")
	}
	if SameDeletion(a, a[:2]) {
		t.Fatal("a shorter list must not match")
	}
	c := slices.Clone(a)
	c[0].SizeBytes++
	if SameDeletion(a, c) {
		t.Fatal("a set of another size must not match")
	}
}
