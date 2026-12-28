package unlock

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
)

const gib = 1 << 30

// memoryUI records the progress reports besides the questions.
type memoryUI struct {
	interacttest.Script
	makingRoom int
}

func (u *memoryUI) Progress(p interact.Progress) {
	if p.MakingRoom {
		u.makingRoom++
	}
}

// fakeMemory gives this PC the memory mems, one per query, the last one for
// all further ones; probe answers the probe. It returns the sizes probed. Not
// safe for parallel use.
func fakeMemory(t *testing.T, probe bool, mems ...fsx.Memory) *[]uint64 {
	t.Helper()
	prevQuery, prevProbe := queryMemoryFn, probeCommitFn
	t.Cleanup(func() { queryMemoryFn, probeCommitFn = prevQuery, prevProbe })
	queryMemoryFn = func() (fsx.Memory, error) {
		m := mems[0]
		if len(mems) > 1 {
			mems = mems[1:]
		}
		return m, nil
	}
	probed := new([]uint64)
	probeCommitFn = func(size uint64) bool {
		*probed = append(*probed, size)
		return probe
	}
	return probed
}

// KDF spec 4.4, the memory check before a derivation with 4 GiB.
func TestMemoryEnsure(t *testing.T) {
	plenty := fsx.Memory{Installed: 16 * gib, Total: 14 * gib, Available: 7 * gib, Commit: 9 * gib}
	everyday := fsx.Memory{Installed: 16 * gib, Total: 14 * gib, Available: 3 * gib, Commit: 4 * gib}
	small := fsx.Memory{Installed: 8 * gib, Total: 59 * gib / 10, Available: 3 * gib, Commit: 9 * gib}
	retry, goOn, cancel := interact.MemoryRetry, interact.MemoryContinue, interact.MemoryCancel
	for _, tc := range []struct {
		name       string
		mems       []fsx.Memory
		probe      bool
		answers    []interact.MemoryAnswer
		ok         bool
		probes     int
		makingRoom int
	}{
		{"enough", []fsx.Memory{plenty}, false, nil, true, 0, 0},
		{"the page file can grow", []fsx.Memory{everyday}, true, nil, true, 1, 1},
		{"it can't, cancelled", []fsx.Memory{everyday}, false, []interact.MemoryAnswer{cancel}, false, 1, 0},
		{"it can't, continuing isn't offered", []fsx.Memory{everyday}, false, []interact.MemoryAnswer{goOn}, false, 1, 0},
		{"it can after programs were closed", []fsx.Memory{everyday, plenty}, false, []interact.MemoryAnswer{retry}, true, 1, 0},
		{"near the total, cancelled before the probe", []fsx.Memory{small}, false, []interact.MemoryAnswer{cancel}, false, 0, 0},
		{"near the total, continued", []fsx.Memory{small}, true, []interact.MemoryAnswer{goOn}, true, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probed := fakeMemory(t, tc.probe, tc.mems...)
			u := &memoryUI{Script: interacttest.Script{Memory: tc.answers}}
			err := NewMemory(u).Ensure(4 << 20)
			if (err == nil) != tc.ok || !tc.ok && !errors.Is(err, interact.ErrCancelled) {
				t.Fatalf("got %v, want ok %v", err, tc.ok)
			}
			if len(*probed) != tc.probes || tc.probes > 0 && (*probed)[0] != 4*gib+512<<20 {
				t.Errorf("probed %v, want %d times 4.5 GiB", *probed, tc.probes)
			}
			if u.makingRoom != tc.makingRoom || len(u.Memory) != 0 {
				t.Errorf("%d times making room, want %d; %d answers left", u.makingRoom, tc.makingRoom, len(u.Memory))
			}
		})
	}
}

// Accepted once, the long wait isn't asked about again for the next
// derivation of the operation; and figures Windows doesn't give ask nothing.
func TestMemoryAsksOnce(t *testing.T) {
	fakeMemory(t, true, fsx.Memory{Installed: 8 * gib, Total: 5 * gib, Available: 5 * gib, Commit: 9 * gib})
	u := &memoryUI{Script: interacttest.Script{Memory: []interact.MemoryAnswer{interact.MemoryContinue}}}
	m := NewMemory(u)
	for range 3 {
		if err := m.Ensure(4 << 20); err != nil {
			t.Fatal(err)
		}
	}
	queryMemoryFn = func() (fsx.Memory, error) { return fsx.Memory{}, errors.New("no figures") }
	if err := NewMemory(u).Ensure(4 << 20); err != nil || EnrollError(4096) != nil {
		t.Fatalf("without figures: %v", err)
	}
}

// Every way to unlock asks before it derives: cancelled, nothing is opened.
func TestKeySetChecksTheMemoryFirst(t *testing.T) {
	ks, master := testutil.NewPasswordKeySet(t, []byte("pw"))
	stub := stubUnlockInputs(t, []string{"pw"}, nil)
	fakeMemory(t, false, fsx.Memory{Installed: gib, Total: gib, Available: 1, Commit: 1})
	stub.ui.Memory = []interact.MemoryAnswer{interact.MemoryCancel}
	if _, err := stub.unlock(t, ks, Options{}); !errors.Is(err, interact.ErrCancelled) {
		t.Fatalf("expected the cancel, got %v", err)
	}
	stub.ui.Secrets, stub.ui.Memory = []string{"pw"}, []interact.MemoryAnswer{interact.MemoryContinue}
	probeCommitFn = func(uint64) bool { return true }
	if got, err := stub.unlock(t, ks, Options{}); err != nil || !bytes.Equal(got, master) {
		t.Fatalf("continued: %v", err)
	}
}

// KDF spec 4.4 step 2: half of the memory built in, whatever Windows sees.
func TestEnrollError(t *testing.T) {
	fakeMemory(t, true, fsx.Memory{Installed: 8 * gib, Total: 78 * gib / 10})
	if err := EnrollError(4096); err != nil {
		t.Errorf("4 GiB on a PC with 8: %v", err)
	}
	err := EnrollError(8192)
	if err == nil || !strings.HasPrefix(err.Error(), "These key settings need 8 GB of memory; this PC has 8 GB. Use at most 4 GB.") {
		t.Errorf("8 GiB on a PC with 8: %v", err)
	}
	testutil.CheckMessage(t, err)
}
