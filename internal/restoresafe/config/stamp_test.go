package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStampChangesWithTheFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	write := func(text string, modified time.Time) Stamp {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
		return StampOf(path)
	}
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	missing := StampOf(path)
	if missing != (Stamp{}) {
		t.Fatalf("a missing file: %+v", missing)
	}
	first := write("split_size_mb: 1\n", now)
	if first == missing {
		t.Fatal("a file that appeared has the stamp of a missing one")
	}
	if again := StampOf(path); again != first {
		t.Fatalf("unchanged file: %+v, then %+v", first, again)
	}
	if later := write("split_size_mb: 2\n", now.Add(time.Second)); later == first {
		t.Fatal("same size, written later: same stamp")
	}
	if longer := write("split_size_mb: 12\n", now); longer == first {
		t.Fatal("other size at the same time: same stamp")
	}
}
