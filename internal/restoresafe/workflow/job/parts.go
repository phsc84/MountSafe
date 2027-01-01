package job

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
)

// DeleteParts removes the part files of a backup set, the last one first,
// and returns the base names of the files it deleted; one that is gone
// already is left out. The first part holds the header: as long as it is
// there, what a crash leaves of the set counts as an incomplete backup, which
// the user can delete by hand. Without it, the set would count as unreadable
// and stop every cleanup.
//
// DeleteParts fails before it deletes anything when a part is in use or may
// not be deleted, so the set stays whole: retention and a deletion by hand
// (core spec 9, 9.1) then attempt nothing more of its chain.
// A part whose directory can't be reached isn't gone: its drive was pulled
// out, and the set is still on it.
func DeleteParts(parts []string) ([]string, error) {
	for _, part := range parts {
		if err := fsx.CheckDeletable(part); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	var removed []string
	for _, part := range slices.Backward(parts) {
		if err := os.Remove(part); err != nil {
			if !os.IsNotExist(err) {
				return removed, err
			}
			if _, dirErr := os.Stat(filepath.Dir(part)); dirErr != nil {
				return removed, err
			}
			continue
		}
		removed = append(removed, filepath.Base(part))
	}
	return removed, nil
}
