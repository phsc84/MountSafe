package plan

import (
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// Deletion returns the backup sets that deleting the requested ones by hand
// deletes (core spec 9.1), in the order they are deleted: a full backup
// takes every set of its chain with it, complete or not, also the
// differentials of later runs; a differential takes nothing else. Chain by
// chain, in the order of requested, the differentials come first, the
// highest number first, and the full backup last, as retention deletes
// them. A requested set that isn't in infos is an error: the list the user
// confirmed is then out of date.
func Deletion(requested []naming.BackupEntry, infos []catalog.SetInfo) ([]catalog.SetInfo, error) {
	byEntry := make(map[naming.BackupEntry]catalog.SetInfo, len(infos))
	for _, info := range infos {
		byEntry[info.Entry] = info
	}
	var out []catalog.SetInfo
	listed := make(map[naming.BackupEntry]bool)
	for _, entry := range requested {
		info, ok := byEntry[entry]
		if !ok {
			return nil, problem.Errorf("The backup %s is no longer in the backup directory.", entry.String()).WithRemedy("Look at the list of backups again, then delete again.")
		}
		if listed[entry] {
			continue
		}
		sets := []catalog.SetInfo{info}
		if !entry.IsDiff() {
			sets = sets[:0]
			for _, other := range infos {
				if other.Entry.ChainKey() == entry.ChainKey() {
					sets = append(sets, other)
				}
			}
		}
		for _, s := range deletionOrder(sets) {
			if !listed[s.Entry] {
				listed[s.Entry] = true
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// SameDeletion reports whether a and b list the same sets in the same
// order, with the same parts: whether the list the user confirmed is still
// the one the workflow would delete.
func SameDeletion(a, b []catalog.SetInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Entry != b[i].Entry || len(a[i].Parts) != len(b[i].Parts) || a[i].SizeBytes != b[i].SizeBytes {
			return false
		}
		for j := range a[i].Parts {
			if a[i].Parts[j] != b[i].Parts[j] {
				return false
			}
		}
	}
	return true
}
