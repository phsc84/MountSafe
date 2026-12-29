package catalog

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
)

// keySet is a key set of mode with slots of the given types; KeySetMismatch
// reads nothing else.
func keySet(mode config.AuthMode, slots ...string) *container.KeySet {
	ks := &container.KeySet{AuthMode: mode}
	for _, s := range slots {
		ks.Slots = append(ks.Slots, container.Slot{Type: s})
	}
	return ks
}

func TestKeySetMismatchNamesTheChangedSetting(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		cfg  config.Config
		ks   *container.KeySet
		want string
	}{
		{config.Config{AuthenticationMode: config.AuthModePassword}, keySet(config.AuthModePassword, container.SlotPassword), ""},
		{config.Config{AuthenticationMode: config.AuthModeYubiKey}, keySet(config.AuthModePassword, container.SlotPassword), "authentication_mode changed"},
		// With a YubiKey, recovery_code is not compared: new keys always get a code.
		{config.Config{AuthenticationMode: config.AuthModePasswordYubiKey}, keySet(config.AuthModePasswordYubiKey, container.SlotPasswordYubiKey, container.SlotRecovery), ""},
		{config.Config{AuthenticationMode: config.AuthModePassword, RecoveryCode: true}, keySet(config.AuthModePassword, container.SlotPassword), "recovery_code enabled"},
		{config.Config{AuthenticationMode: config.AuthModePassword}, keySet(config.AuthModePassword, container.SlotPassword, container.SlotRecovery), "recovery_code disabled"},
	} {
		if got := KeySetMismatch(&tc.cfg, tc.ks); !strings.HasPrefix(got, tc.want) || (tc.want == "") != (got == "") {
			t.Fatalf("%+v with %+v: got %q, want %q", tc.cfg, tc.ks.Slots, got, tc.want)
		}
	}
}

func TestCurrentKeySetIsTheNewestCompleteSet(t *testing.T) {
	t.Parallel()

	older := &container.Header{KeySet: container.KeySet{ID: "older"}}
	infos := []SetInfo{
		{Err: errors.New("damaged")},
		{Header: older},
	}
	if ks := CurrentKeySet(infos, time.Now()); ks == nil || ks.ID != "older" {
		t.Fatalf("expected the newest complete set's keys, got %+v", ks)
	}
	if CurrentKeySet(infos[:1], time.Now()) != nil {
		t.Fatal("no complete set: no current keys")
	}
}

func TestBaseOfFindsTheFullBackupOfTheChain(t *testing.T) {
	t.Parallel()

	full := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-03-14"}
	diff := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-03-20", DiffNumber: 1}
	other := naming.BackupEntry{DirectoryName: "Pics", ChainID: "ABC123", Date: "2026-03-14"}
	complete := []SetInfo{{Entry: diff, Header: &container.Header{}}, {Entry: other, Header: &container.Header{}}, {Entry: full, Header: &container.Header{}}}

	if base, err := BaseOf(complete, diff); err != nil || base.Entry != full {
		t.Fatalf("expected %s, got %+v, %v", full, base, err)
	}
	damaged := []SetInfo{{Entry: diff, Header: &container.Header{}}, {Entry: full, Err: errors.New("trailer not found")}}
	if _, err := BaseOf(damaged, diff); err == nil || !strings.Contains(err.Error(), "can't be used") {
		t.Fatalf("an incomplete full backup: %v", err)
	}
	if _, err := BaseOf(complete[:2], diff); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Fatalf("a missing full backup: %v", err)
	}
}

func TestCollectPartsReportsAnUnreadableDirectory(t *testing.T) {
	t.Parallel()

	entry := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-03-14"}
	if _, err := CollectParts(filepath.Join(t.TempDir(), "missing"), entry); err == nil || !strings.Contains(err.Error(), "can't be read: it doesn't exist") {
		t.Fatalf("expected the directory error, got %v", err)
	}
	if parts, err := CollectParts(t.TempDir(), entry); err != nil || len(parts) != 0 {
		t.Fatalf("an empty directory: %v, %v", parts, err)
	}
}

// Core spec 6.1.1 (SF-2).
func TestCurrentKeySetPassesOverASetDatedInTheFuture(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
	at := func(id string, created time.Time) SetInfo {
		return SetInfo{Header: &container.Header{CreatedUTC: created.Format(time.RFC3339Nano), KeySet: container.KeySet{ID: id}}}
	}
	ahead := at("ahead", now.Add(48*time.Hour))
	soon := at("soon", now.Add(23*time.Hour))
	older := at("older", now.Add(-time.Hour))
	if !ahead.InFuture(now) || soon.InFuture(now) || older.InFuture(now) || (SetInfo{}).InFuture(now) {
		t.Fatal("only a set more than 24 hours ahead is in the future")
	}
	if ks := CurrentKeySet([]SetInfo{ahead, older}, now); ks == nil || ks.ID != "older" {
		t.Fatalf("got %+v, want the keys of the older set", ks)
	}
	if src := KeySource([]SetInfo{soon, older}, now); src == nil || src.Header.KeySet.ID != "soon" {
		t.Fatalf("a set 23 hours ahead must count as usual, got %+v", src)
	}
	if CurrentKeySet([]SetInfo{ahead}, now) != nil {
		t.Fatal("only a set in the future: no current keys")
	}
}
