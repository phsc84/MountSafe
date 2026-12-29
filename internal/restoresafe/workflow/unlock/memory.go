package unlock

import (
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// The memory of this PC; replaced in tests.
var (
	queryMemoryFn = fsx.QueryMemory
	probeCommitFn = fsx.ProbeCommit
)

const (
	// processMemory is what RestoreSafe needs besides the memory of a
	// derivation: the Go runtime, the file list and the buffers.
	processMemory = 512 << 20
	// slowMargin below the total memory, a derivation is paged out itself
	// and takes a multiple of its time (measured, KDF spec 6).
	slowMargin = 2 << 30
)

// Memory checks before each derivation of an operation that this PC has the
// memory for it (KDF spec 4.4): Argon2 above what Windows can provide would
// end the process. Every derivation comes before the first write, so a
// cancelled question leaves nothing behind.
type Memory struct {
	u interact.UI
	// slow is set once the user accepted that it can take very long.
	slow bool
}

// NewMemory returns the memory check of an operation that asks u.
func NewMemory(u interact.UI) *Memory { return &Memory{u: u} }

// Ensure returns when a derivation with kib KiB can run, asking the user
// when the memory is short; it returns interact.ErrCancelled when they
// cancel. The memory is only checked, not reserved.
func (m *Memory) Ensure(kib uint32) error {
	need := uint64(kib) << 10
	for {
		mem, err := queryMemoryFn()
		if err != nil {
			return nil // nothing to compare with; the derivation decides
		}
		q := interact.MemoryQuestion{Need: need, Total: mem.Total, Commit: mem.Commit}
		switch {
		case !m.slow && need+slowMargin > mem.Total:
			// Asked before the probe, which would grow the page file by what
			// a damaged header asks for.
			q.CanContinue = true
		case need+processMemory > mem.Commit && !probeCommitFn(need+processMemory):
		default:
			if need > mem.Available {
				m.u.Progress(interact.Progress{Phase: interact.PhaseUnlocking, MakingRoom: true})
			}
			return nil
		}
		answer, err := m.u.MemoryShort(q)
		switch {
		case err != nil:
			return err
		case answer == interact.MemoryContinue && q.CanContinue:
			m.slow = true
		case answer != interact.MemoryRetry:
			return interact.ErrCancelled
		}
	}
}

// EnrollError returns why this PC can't create keys with memoryMB MiB, nil
// when it can: they may take half of the memory built in (KDF spec 4.4 step
// 2).
func EnrollError(memoryMB int) error {
	need := uint64(memoryMB) << 20
	mem, err := queryMemoryFn()
	if err != nil || need <= mem.Installed/2 {
		return nil
	}
	return problem.Errorf("These key settings need %s of memory; this PC has %s. Use at most %s.", fsx.FormatMemory(need), fsx.FormatMemory(mem.Installed), fsx.FormatMemory(mem.Installed/2)).
		WithRemedy("Set a smaller argon2.memory_mb in config.yaml.")
}
