package archive

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 1970-01-01 00:00 UTC is a real last-write time (archives made to be
// reproducible carry it); a restore must not leave the current time instead.
func TestSetTimesRestoresTheUnixEpoch(t *testing.T) {
	t.Parallel()

	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setTimes(p, time.Now().UnixNano(), 0); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.ModTime().Equal(time.Unix(0, 0)) {
		t.Fatalf("last-write time %v, want 1970-01-01", fi.ModTime())
	}
}
