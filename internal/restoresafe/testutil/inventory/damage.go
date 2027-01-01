package inventory

import (
	"os"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
)

// DamageData changes a byte in the middle of the data of the set entry in
// dir. Its structure stays whole, so the set still counts as complete.
func DamageData(t testing.TB, dir string, entry naming.BackupEntry) {
	t.Helper()
	for _, info := range Read(t, dir) {
		if info.Entry != entry {
			continue
		}
		at := info.Trailer.DataOffset + info.Trailer.DataLength/2
		for _, part := range info.Parts {
			data, err := os.ReadFile(part)
			if err != nil {
				t.Fatal(err)
			}
			if size := int64(len(data)); at >= size {
				at -= size
				continue
			}
			data[at] ^= 0xFF
			if err := os.WriteFile(part, data, 0o600); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no data of %s in %s", entry, dir)
}
