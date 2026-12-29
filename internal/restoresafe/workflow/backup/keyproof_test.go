package backup

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/recovery"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/unlock"
)

// keyProofEnv is a backup directory with one full backup whose keys have a
// password and a recovery slot.
func keyProofEnv(t *testing.T) *previewEnv {
	t.Helper()
	env := newPreviewEnv(t, 0, 0)
	env.cfg.RecoveryCode = true
	code, err := recovery.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ks.AddSlot(env.master, container.SlotRecovery, "Recovery code", code.Secret(), testutil.FastArgon2, nil, code.Check()); err != nil {
		t.Fatal(err)
	}
	env.writeLargeFull(t, "AAA001", "2026-09-01")
	return env
}

// changeRecoverySlot changes the check group of the recovery slot in the
// plaintext header of the set's first file, as someone could who may write to
// the backup directory but doesn't know the password.
func changeRecoverySlot(t *testing.T, dir string) {
	t.Helper()
	parts, err := filepath.Glob(filepath.Join(dir, "*.enc"))
	if err != nil || len(parts) != 1 {
		t.Fatalf("expected one part file, got %v (%v)", parts, err)
	}
	raw, err := os.ReadFile(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	check := regexp.MustCompile(`"check":"([0-9A-Z]{5})"`)
	loc := check.FindSubmatchIndex(raw)
	if loc == nil {
		t.Fatal("no recovery slot in the header")
	}
	old := raw[loc[2]]
	raw[loc[2]] = '7'
	if old == '7' {
		raw[loc[2]] = '8'
	}
	if err := os.WriteFile(parts[0], raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func encFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.enc"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Core spec 6.3: the key set is reused only after the set it was read from
// authenticated with the unlocked keys (SF-1).
func TestBackupStopsWhenTheKeysOfTheNewestSetWereChanged(t *testing.T) {
	env := keyProofEnv(t)
	changeRecoverySlot(t, env.dir)
	if infos, _ := catalog.Inventory(env.dir); len(infos) != 1 || !infos[0].Complete() {
		t.Fatal("the changed set must still look complete without the keys")
	}
	before := encFiles(t, env.dir)
	calls := stubUnlock(t, env.master)

	_, err := runWithAnswers(t, env, startAnswers("y"))
	if err == nil {
		t.Fatal("a backup with changed keys must stop")
	}
	testutil.CheckMessage(t, err)
	if msg := err.Error(); !strings.Contains(msg, "Docs_AAA001_2026-09-01_FULL") || !strings.Contains(msg, "its header was changed or doesn't belong to these keys") || !strings.Contains(msg, "New keys + full backup") {
		t.Fatalf("the error must name the set and the way out, got %q", msg)
	}
	if after := encFiles(t, env.dir); len(after) != len(before) {
		t.Fatalf("nothing may be written, got %v", after)
	}
	if *calls != 1 {
		t.Fatalf("the proof must not ask for the keys again, unlocked %d times", *calls)
	}
}

func TestBackupReusesKeysThatProveThemselves(t *testing.T) {
	env := keyProofEnv(t)
	calls := stubUnlock(t, env.master)

	if _, err := runWithAnswers(t, env, startAnswers("y")); err != nil {
		t.Fatalf("backup with untouched keys: %v", err)
	}
	if *calls != 1 {
		t.Fatalf("unlocked %d times, want 1", *calls)
	}
	infos, _ := catalog.Inventory(env.dir)
	if len(infos) != 2 || infos[0].Header.KeySet.ID != env.ks.ID {
		t.Fatalf("expected a second set with the same keys, got %d sets", len(infos))
	}
}

// GUI spec 11.4 (SF-6): the set and verify facts of a backup carry the
// nonce of the set they are about.
func TestBackupFactsCarryTheSetNonce(t *testing.T) {
	env := newPreviewEnv(t, 0, 0)
	env.cfg.VerifyAfterBackup = true
	env.writeLargeFull(t, "AAA001", "2026-09-01")
	stubUnlock(t, env.master)
	if _, err := runWithAnswers(t, env, startAnswers("y")); err != nil {
		t.Fatal(err)
	}
	infos, _ := catalog.Inventory(env.dir)
	logs, _ := filepath.Glob(filepath.Join(env.dir, "*.log"))
	if len(infos) != 2 || !infos[0].Entry.IsDiff() || len(logs) != 1 {
		t.Fatalf("expected a differential and one log, got %d sets and %v", len(infos), logs)
	}
	facts, err := logging.ReadFacts(logs[0])
	if err != nil {
		t.Fatal(err)
	}
	name, nonce := infos[0].Entry.String(), infos[0].Header.FactNonce()
	if facts.Sets[name].Nonce != nonce || facts.Verify[name].Nonce != nonce || len(nonce) != 16 {
		t.Fatalf("facts %+v / %+v, want nonce %s", facts.Sets[name], facts.Verify[name], nonce)
	}
}

// Core spec 6.3: what is proven must be what is reused. The backup directory
// is read once for the plan and again for the proof, with the user's
// password entry in between; whoever controls it (a NAS, another PC) can
// show a changed header first and the real one for the proof.
func TestBackupStopsWhenTheKeysChangeBetweenPlanAndProof(t *testing.T) {
	env := keyProofEnv(t)
	part := encFiles(t, env.dir)[0]
	genuine, err := os.ReadFile(part)
	if err != nil {
		t.Fatal(err)
	}
	changeRecoverySlot(t, env.dir)

	prev := unlockKeySetFn
	t.Cleanup(func() { unlockKeySetFn = prev })
	unlockKeySetFn = func(interact.UI, *container.KeySet, unlock.Options, *logging.Logger) ([]byte, error) {
		if err := os.WriteFile(part, genuine, 0o600); err != nil {
			t.Fatal(err)
		}
		return append([]byte(nil), env.master...), nil
	}

	_, err = runWithAnswers(t, env, startAnswers("y"))
	infos, _ := catalog.Inventory(env.dir)
	if err == nil {
		want := env.ks.Slots[env.ks.SlotIndexes(container.SlotRecovery)[0]].Check
		for _, info := range infos {
			slot := info.Header.KeySet.Slots[info.Header.KeySet.SlotIndexes(container.SlotRecovery)[0]]
			t.Logf("%s: recovery check %s, genuine %s", info.Entry, slot.Check, want)
		}
		t.Fatal("the backup copied a key set that was never proven")
	}
	testutil.CheckMessage(t, err)
	if len(infos) != 1 {
		t.Fatalf("nothing may be written, got %d sets", len(infos))
	}
}
