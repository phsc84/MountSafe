package view

import (
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/gui/flow"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// KDF spec 4.4 steps 3 to 5.
func TestMemoryDialog(t *testing.T) {
	t.Parallel()
	const gib = 1 << 30
	d := MemoryDialogOf(interact.MemoryQuestion{Need: 4 * gib, Total: 16 * gib, Commit: 31 * gib / 10})
	if d.Content != "Opening these keys needs 4 GB of memory, but Windows can provide only 3.1 GB right now (memory and page file). Close other programs and try again." || d.Continue != "" || d.Retry == "" || d.Cancel == "" {
		t.Errorf("can't be opened: %+v", d)
	}
	checkWriting(t, d)
	d = MemoryDialogOf(interact.MemoryQuestion{Need: 4 * gib, Total: 59 * gib / 10, CanContinue: true})
	if d.Content != "Opening these keys needs 4 GB of memory; this PC has 5.9 GB in all. Close other programs and try again, or continue." || d.Continue == "" {
		t.Errorf("slow: %+v", d)
	}
	checkWriting(t, d)

	room := interact.Progress{Phase: interact.PhaseUnlocking, MakingRoom: true}
	if got := unlockingLine(&flow.Run{Progress: room}); got != progressMakingRoom {
		t.Errorf("unlocking: %q", got)
	}
	if got := unlockingLine(&flow.Run{Progress: room, Plan: &interact.BackupPlan{Keys: interact.KeyPlan{New: true}}}); got != progressCreatingRoom {
		t.Errorf("creating: %q", got)
	}
}
