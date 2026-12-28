package fsx

import "testing"

func TestQueryMemory(t *testing.T) {
	t.Parallel()
	m, err := QueryMemory()
	if err != nil {
		t.Fatal(err)
	}
	if m.Total < gib || m.Installed < m.Total || m.Available == 0 || m.Available > m.Total || m.Commit == 0 {
		t.Fatalf("memory of this PC: %+v", m)
	}
}

// KDF spec 4.4 step 1: without the installed memory, the total rounded up.
func TestMemoryWithoutTheInstalledMemory(t *testing.T) {
	t.Parallel()
	total := uint64(79) * gib / 10 // 7.9 GiB
	if m := memoryOf(0, total, 1, 2); m.Installed != 8*gib || m.Total != total {
		t.Fatalf("installed %d of total %d", m.Installed, m.Total)
	}
	if m := memoryOf(16*gib, 14*gib, 1, 2); m.Installed != 16*gib {
		t.Fatalf("installed %d", m.Installed)
	}
}

func TestProbeCommit(t *testing.T) {
	t.Parallel()
	if !ProbeCommit(1 << 20) {
		t.Error("1 MiB must be available")
	}
	if ProbeCommit(1 << 60) {
		t.Error("an exabyte can't be")
	}
}

func TestFormatMemory(t *testing.T) {
	t.Parallel()
	for bytes, want := range map[uint64]string{4 * gib: "4 GB", 59 * gib / 10: "5.9 GB", 512 << 20: "0.5 GB"} {
		if got := FormatMemory(bytes); got != want {
			t.Errorf("FormatMemory(%d) = %q, want %q", bytes, got, want)
		}
	}
}
