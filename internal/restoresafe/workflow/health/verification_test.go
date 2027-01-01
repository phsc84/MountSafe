package health

import (
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
)

// A differential is verified only with its full backup: verify_after_backup
// reads the differential's own data, and the full backup may have been written
// while the setting was off (SF-108).
func TestVerificationOfADifferentialNeedsItsFullBackup(t *testing.T) {
	t.Parallel()
	full := naming.BackupEntry{DirectoryName: "Docs", ChainID: "AAA001", Date: "2026-09-01"}
	diff, other := full, full
	diff.DiffNumber = 1
	other.ChainID = "BBB002"
	fact := func(result string, hour int, own bool) *logging.Fact {
		return &logging.Fact{Result: result, Time: time.Date(2026, 9, 1, hour, 0, 0, 0, time.UTC), OwnData: own}
	}
	ok, failed := logging.ResultOK, logging.ResultFailed
	for name, tc := range map[string]struct {
		base, diff *logging.Fact
		want       string // the result, "" for none
	}{
		"nothing":                              {nil, nil, ""},
		"own data, full unverified":            {nil, fact(ok, 2, true), ""},
		"own data, full verified":              {fact(ok, 1, true), fact(ok, 2, true), ok},
		"both read":                            {nil, fact(ok, 2, false), ok},
		"only the full verified":               {fact(ok, 1, true), nil, ""},
		"full damaged":                         {fact(failed, 3, false), nil, failed},
		"full damaged after own data":          {fact(failed, 3, false), fact(ok, 2, true), failed},
		"own data after the full was damaged":  {fact(failed, 1, false), fact(ok, 2, true), failed},
		"full damaged after both were read":    {fact(failed, 3, false), fact(ok, 2, false), failed},
		"both read after the full was damaged": {fact(failed, 1, false), fact(ok, 2, false), ok},
		"differential damaged":                 {fact(ok, 1, true), fact(failed, 2, true), failed},
	} {
		s := Snapshot{
			Sets:     []catalog.SetInfo{{Entry: other}, {Entry: diff}, {Entry: full}},
			Verified: map[string]logging.Fact{other.String(): *fact(failed, 9, false)},
		}
		if tc.base != nil {
			s.Verified[full.String()] = *tc.base
		}
		if tc.diff != nil {
			s.Verified[diff.String()] = *tc.diff
		}
		if got, known := s.Verification(diff); got.Result != tc.want || known != (tc.want != "") {
			t.Errorf("%s: %q (%v), want %q", name, got.Result, known, tc.want)
		}
		if got, known := s.Verification(full); known != (tc.base != nil) || known && got != *tc.base {
			t.Errorf("%s: the full backup has %+v (%v)", name, got, known)
		}
	}
}
