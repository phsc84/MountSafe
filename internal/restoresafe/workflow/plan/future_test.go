package plan

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
)

// Core spec 6.1.1 (SF-2): a set dated more than 24 hours after the clock is
// neither the source of the keys nor a base, and retention neither ranks nor
// deletes it; one 23 hours ahead counts as usual.

func TestKeysForPassesOverASetDatedInTheFuture(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{AuthenticationMode: config.AuthModePassword}
	good, _ := testutil.NewPasswordKeySet(t, []byte("pw"))
	ahead, _ := testutil.NewPasswordKeySet(t, []byte("pw"))
	for _, tc := range []struct {
		lead time.Duration
		want string
	}{
		{2 * 24 * time.Hour, good.ID},
		{23 * time.Hour, ahead.ID},
	} {
		future := planInfo("BBB002", 0, planNow.Add(tc.lead), 1000, ahead.ID)
		future.Header.KeySet = *ahead
		past := planInfo("AAA001", 0, planNow.Add(-24*time.Hour), 1000, good.ID)
		past.Header.KeySet = *good
		k := KeysFor(cfg, []catalog.SetInfo{future, past}, planNow)
		if k.Existing == nil || k.Existing.ID != tc.want {
			t.Fatalf("%v ahead: keys %+v, want %s", tc.lead, k.Existing, tc.want)
		}
	}
	only := planInfo("BBB002", 0, planNow.Add(2*24*time.Hour), 1000, ahead.ID)
	only.Header.KeySet = *ahead
	if k := KeysFor(cfg, []catalog.SetInfo{only}, planNow); k.Existing != nil || !strings.Contains(k.NewKeysReason, "No existing keys") {
		t.Fatalf("only a set in the future: %+v", k)
	}
}

func TestFoldersPassOverABaseDatedInTheFuture(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	keys := Keys{Existing: &container.KeySet{ID: "current"}}
	past := planInfo("AAA001", 0, planNow.Add(-24*time.Hour), 1000, "current")

	future := planInfo("BBB002", 0, planNow.Add(2*24*time.Hour), 1000, "current")
	if f := planFor(cfg, []catalog.SetInfo{future, past}, keys, false); !f.IsDiff() || f.Base.Entry.ChainID != "AAA001" {
		t.Fatalf("2 days ahead: %+v, want a differential of AAA001", f)
	}
	if f := planFor(cfg, []catalog.SetInfo{future}, keys, false); f.IsDiff() {
		t.Fatalf("only a full in the future: %+v, want a full backup", f)
	}
	soon := planInfo("BBB002", 0, planNow.Add(23*time.Hour), 1000, "current")
	if f := planFor(cfg, []catalog.SetInfo{soon, past}, keys, false); !f.IsDiff() || f.Base.Entry.ChainID != "BBB002" {
		t.Fatalf("23 hours ahead: %+v, want a differential of BBB002", f)
	}
}

func TestRetentionKeepsChainsDatedInTheFuture(t *testing.T) {
	t.Parallel()

	infos := chainsOf(3, 1) // AAA001, BBB002, CCC003, each with DIFF001
	future := planInfo("ZZZ999", 0, planNow.Add(2*24*time.Hour), 1000, "current")
	all := append([]catalog.SetInfo{future}, infos...)

	removed, err := Retention(docs, all, Rules{Keep: 2, Now: planNow})
	if err != nil {
		t.Fatal(err)
	}
	// ZZZ999 neither counts as one of the 2 newest nor is deleted.
	got := names(removed["Docs"])
	if len(got) != 2 || !strings.Contains(got[0], "AAA001") || !strings.Contains(got[1], "AAA001") {
		t.Fatalf("removed %v, want the chain AAA001 only", got)
	}

	// A differential in the future keeps its chain, outside the ranking.
	diff := planInfo("AAA001", 2, planNow.Add(3*24*time.Hour), 100, "current")
	removed, _ = Retention(docs, append([]catalog.SetInfo{diff}, infos...), Rules{Keep: 2, Now: planNow})
	if got := names(removed["Docs"]); len(got) != 0 {
		t.Fatalf("removed %v, want nothing", got)
	}

	// 23 hours ahead ranks as usual: the newest, so BBB002 goes too.
	soon := planInfo("ZZZ999", 0, planNow.Add(23*time.Hour), 1000, "current")
	removed, _ = Retention(docs, append([]catalog.SetInfo{soon}, infos...), Rules{Keep: 2, Now: planNow})
	if got := names(removed["Docs"]); len(got) != 4 || slices.ContainsFunc(got, func(n string) bool { return strings.Contains(n, "ZZZ999") }) {
		t.Fatalf("removed %v, want AAA001 and BBB002", got)
	}
}

func TestFutureDatedNamesTheSetAndItsDate(t *testing.T) {
	t.Parallel()

	future := planInfo("BBB002", 0, time.Date(2026, 9, 28, 12, 30, 0, 0, time.UTC), 1000, "current")
	sets := FutureDated([]catalog.SetInfo{future, planInfo("AAA001", 0, planNow, 1000, "current")}, planNow)
	if len(sets) != 1 || sets[0].Entry.ChainID != "BBB002" {
		t.Fatalf("FutureDated = %v", names(sets))
	}
	err := FutureDatedError(future)
	testutil.CheckMessage(t, err)
	if msg := err.Error(); !strings.Contains(msg, "Docs_BBB002_2026-09-28_FULL") || !strings.Contains(msg, "2026-09-28 12:30 UTC") || !strings.Contains(msg, "clock") {
		t.Fatalf("message %q", msg)
	}
}
