package plan

import (
	"slices"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
)

// fail marks the sets of chain with the number diff as damaged.
func fail(infos []catalog.SetInfo, chain string, diff int) []catalog.SetInfo {
	infos = slices.Clone(infos)
	for i := range infos {
		if string(infos[i].Entry.ChainID) == chain && infos[i].Entry.DiffNumber == diff {
			infos[i].VerifyFailed = true
		}
	}
	return infos
}

func TestNothingIsBasedOnAChainWithDamage(t *testing.T) {
	t.Parallel()
	keys := Keys{Existing: &container.KeySet{ID: "current"}}
	infos := chainsOf(2, 2)
	for name, tc := range map[string]struct {
		infos  []catalog.SetInfo
		diff   bool
		reason string
	}{
		"whole":                      {infos, true, ""},
		"full backup damaged":        {fail(infos, "BBB002", 0), false, "the full backup of 2026-09-16 is damaged"},
		"older differential damaged": {fail(infos, "BBB002", 1), false, "the differential of 2026-09-16 is damaged"},
		"older chain damaged":        {fail(infos, "AAA001", 0), true, ""},
	} {
		got := planFor(&config.Config{}, tc.infos, keys, false)
		if got.IsDiff() != tc.diff || !tc.diff && got.Reason != tc.reason {
			t.Errorf("%s: %s (%s)", name, got.Label(), got.Reason)
		}
	}
}

func TestRetentionDoesntCountDamagedChains(t *testing.T) {
	t.Parallel()
	infos := chainsOf(4, 2)
	removed := func(infos []catalog.SetInfo, rules Rules) []string {
		t.Helper()
		rules.Now = planNow
		got, err := Retention(docs, infos, rules)
		if err != nil {
			t.Fatal(err)
		}
		return names(got["Docs"])
	}
	chain := func(ids ...string) []string {
		var out []catalog.SetInfo
		for _, info := range infos {
			if slices.Contains(ids, string(info.Entry.ChainID)) {
				out = append(out, info)
			}
		}
		return names(out)
	}
	check := func(what string, got, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: removed %v, want %v", what, got, want)
		}
	}
	two := Rules{Keep: 2}
	check("all good", removed(infos, two), chain("AAA001", "BBB002"))
	check("newest damaged", removed(fail(infos, "DDD004", 0), two), chain("AAA001"))
	check("a differential damaged", removed(fail(infos, "CCC003", 2), two), chain("AAA001"))
	check("two damaged", removed(fail(fail(infos, "CCC003", 0), "DDD004", 0), two), nil)
	check("an old one damaged", removed(fail(infos, "BBB002", 0), two), chain("AAA001", "BBB002"))

	// The newest differential is the damaged one: the older ones are good.
	got := removed(fail(infos, "DDD004", 2), Rules{KeepDiffs: 1})
	if len(got) != 3 || slices.ContainsFunc(got, func(n string) bool { return n[:11] == "Docs_DDD004" }) {
		t.Errorf("the damaged chain must keep its differentials, removed %v", got)
	}
}

// Usable reads from the backup directory, so it is asked only about a chain
// that decides whether another goes.
func TestRetentionAsksOnlyWhatItNeeds(t *testing.T) {
	t.Parallel()
	infos := chainsOf(4, 0)
	for name, tc := range map[string]struct {
		keep    int
		bad     []string
		written []string
		asked   []string
		removed int
	}{
		"nothing to remove": {4, nil, nil, nil, 0},
		"no limit":          {0, nil, nil, nil, 0},
		"two good":          {2, nil, nil, []string{"DDD004", "CCC003"}, 2},
		"written":           {2, nil, []string{"DDD004"}, []string{"CCC003"}, 2},
		"one bad":           {2, []string{"CCC003"}, nil, []string{"DDD004", "CCC003", "BBB002"}, 1},
		"two bad":           {2, []string{"CCC003", "DDD004"}, nil, []string{"DDD004", "CCC003"}, 0},
	} {
		var asked []string
		rules := Rules{Keep: tc.keep, Now: planNow, Usable: func(info catalog.SetInfo) bool {
			asked = append(asked, string(info.Entry.ChainID))
			return !slices.Contains(tc.bad, string(info.Entry.ChainID))
		}}
		for _, info := range infos {
			if slices.Contains(tc.written, string(info.Entry.ChainID)) {
				rules.Written = append(rules.Written, info.Entry)
			}
		}
		removed, err := Retention(docs, infos, rules)
		if err != nil || len(removed["Docs"]) != tc.removed || !slices.Equal(asked, tc.asked) {
			t.Errorf("%s: asked about %v, removed %v (%v)", name, asked, names(removed["Docs"]), err)
		}
	}
}
