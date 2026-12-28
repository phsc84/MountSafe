package plan

import (
	"os"
	"slices"
	"sort"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// UnreadableSetError reports a backup set whose metadata cannot be read
// for another reason than being incomplete. Retention removes nothing then,
// so no backup is deleted based on incomplete information.
type UnreadableSetError struct {
	Set catalog.SetInfo
}

func (e *UnreadableSetError) Error() string {
	return problem.Format("the backup %s can't be read: %v", e.Set.Entry.String(), e.Set.Err)
}

// Retention returns, per backup name, the backup sets that retention
// removes: it keeps the newest keep chains (a full backup plus its
// differentials) of each source directory and removes older chains as a
// whole, so a full backup is never removed while a kept differential depends
// on it. Within each kept chain, only the newest keepDiffs differentials are
// kept (0 keeps all; the newest differential is always kept). Incomplete
// sets older than the newest complete set of their directory are removed
// too, except a full backup that complete differentials need. A chain that
// holds a set dated in the future (relative to now, core spec 6.1.1) is kept
// whole and doesn't take part in the ranking. Only the
// directories of sources without an error take part. With keep and keepDiffs
// both 0, nothing is removed. A set of these directories whose
// metadata cannot be read stops retention with an *UnreadableSetError.
//
// written are the sets the run has just written. Their chains count as the
// newest whatever their dates say: after a clock that was ahead was
// corrected, older backups are dated later.
func Retention(sources []Source, infos []catalog.SetInfo, keep, keepDiffs int, now time.Time, written ...naming.BackupEntry) (map[string][]catalog.SetInfo, error) {
	if keep <= 0 && keepDiffs <= 0 {
		return nil, nil
	}
	directories := make(map[string]bool)
	for _, src := range sources {
		if src.Err == nil {
			directories[src.BackupName] = true
		}
	}
	for _, info := range infos {
		if directories[info.Entry.DirectoryName] && info.Err != nil && !catalog.IsIncomplete(info.Err) {
			return nil, &UnreadableSetError{Set: info}
		}
	}
	removed := make(map[string][]catalog.SetInfo)
	for directory := range directories {
		if sets := retentionCandidates(setsOf(directory, infos, now, written), keep, keepDiffs); len(sets) > 0 {
			removed[directory] = sets
		}
	}
	return removed, nil
}

// RetentionPreview returns the backup sets that retention removes after the
// planned run, in the order of sources: it adds the planned sets (folders,
// created now) to the inventory and applies Retention to it. The preview
// assumes the run succeeds; retention is skipped when a new backup misses
// unreadable files or its verification fails, which only the run can tell.
func RetentionPreview(cfg *config.Config, infos []catalog.SetInfo, sources []Source, folders map[string]*Folder, now time.Time) []catalog.SetInfo {
	created := now.UTC().Format(time.RFC3339Nano)
	planned := make([]catalog.SetInfo, 0, len(folders)+len(infos))
	var written []naming.BackupEntry
	for _, src := range sources {
		folder, ok := folders[src.BackupName]
		if !ok || src.Skip {
			continue
		}
		entry := naming.BackupEntry{DirectoryName: src.BackupName}
		if folder.IsDiff() {
			entry.ChainID = folder.Base.Entry.ChainID
			entry.DiffNumber = folder.DiffNumber
		}
		planned = append(planned, catalog.SetInfo{Entry: entry, Header: &container.Header{CreatedUTC: created}})
		written = append(written, entry)
	}
	planned = append(planned, infos...)

	removed, err := Retention(sources, planned, cfg.RetentionKeep, cfg.Differential.RetentionKeepDifferentials, now, written...)
	if err != nil {
		return nil
	}
	var out []catalog.SetInfo
	seen := make(map[string]bool)
	for _, src := range sources {
		if src.Err != nil || seen[src.BackupName] {
			continue
		}
		seen[src.BackupName] = true
		out = append(out, removed[src.BackupName]...)
	}
	return out
}

// chain groups the backup sets of one directory that share a chain ID.
type chain struct {
	id          naming.BackupID
	fullCreated time.Time
	hasFull     bool
	written     bool // it holds a set of this run
	sets        []catalog.SetInfo
}

// folderSets are the sets of one folder, sorted for retention.
type folderSets struct {
	chains map[naming.BackupID]*chain
	// future holds the chains with a set dated in the future: kept whole,
	// outside the ranking.
	future     map[naming.BackupID]bool
	incomplete []catalog.SetInfo
	// newestComplete is when the newest complete set was created; sets dated
	// in the future don't count.
	newestComplete time.Time
}

func setsOf(directory string, infos []catalog.SetInfo, now time.Time, written []naming.BackupEntry) folderSets {
	s := folderSets{chains: make(map[naming.BackupID]*chain), future: make(map[naming.BackupID]bool)}
	for _, info := range infos {
		if info.Entry.DirectoryName != directory {
			continue
		}
		if !info.Complete() {
			s.incomplete = append(s.incomplete, info)
			continue
		}
		if info.InFuture(now) {
			s.future[info.Entry.ChainID] = true
		} else if c := info.Created(); c.After(s.newestComplete) {
			s.newestComplete = c
		}
		ch := s.chains[info.Entry.ChainID]
		if ch == nil {
			ch = &chain{id: info.Entry.ChainID}
			s.chains[info.Entry.ChainID] = ch
		}
		ch.sets = append(ch.sets, info)
		ch.written = ch.written || slices.Contains(written, info.Entry)
		if !info.Entry.IsDiff() {
			ch.hasFull = true
			ch.fullCreated = info.Created()
		}
	}
	return s
}

// ranked returns the chains that take part in retention, that of this run
// first, then the newest: only those with a complete full backup. A chain
// whose full backup is missing is reported by the health check instead, and a
// chain with a set dated in the future is kept in addition.
func (s folderSets) ranked() []*chain {
	ordered := make([]*chain, 0, len(s.chains))
	for _, ch := range s.chains {
		if ch.hasFull && !s.future[ch.id] {
			ordered = append(ordered, ch)
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].written != ordered[j].written {
			return ordered[i].written
		}
		if !ordered[i].fullCreated.Equal(ordered[j].fullCreated) {
			return ordered[i].fullCreated.After(ordered[j].fullCreated)
		}
		return ordered[i].id > ordered[j].id
	})
	return ordered
}

// retentionCandidates returns the sets of the folder s that retention removes.
func retentionCandidates(s folderSets, retentionKeep, keepDifferentials int) []catalog.SetInfo {
	var out []catalog.SetInfo
	kept := s.ranked()
	removedChains := make(map[naming.BackupID]bool)
	if retentionKeep > 0 && len(kept) > retentionKeep {
		for _, ch := range kept[retentionKeep:] {
			removedChains[ch.id] = true
			sets := slices.Clone(ch.sets)
			for _, info := range s.incomplete {
				if info.Entry.ChainID == ch.id {
					sets = append(sets, info)
				}
			}
			out = append(out, deletionOrder(sets)...)
		}
		kept = kept[:retentionKeep]
	}
	if keepDifferentials > 0 {
		for _, ch := range kept {
			out = append(out, surplusDifferentials(ch, keepDifferentials)...)
		}
	}
	for _, info := range s.incomplete {
		// The files left of a full backup are all its differentials have:
		// they work again once the missing file is back.
		if ch := s.chains[info.Entry.ChainID]; !info.Entry.IsDiff() && ch != nil {
			continue
		}
		if !removedChains[info.Entry.ChainID] && !s.newestComplete.IsZero() && writtenBefore(info.Parts, s.newestComplete) {
			out = append(out, info)
		}
	}
	return out
}

// deletionOrder sorts the sets of a chain in the order they are deleted
// (core spec 9): the differentials first, the highest number first, the full
// backup last. The numbers decide, not the dates: after a clock was set back,
// a differential can be dated before its full backup, and an interrupted
// cleanup must never leave differentials without it.
func deletionOrder(sets []catalog.SetInfo) []catalog.SetInfo {
	slices.SortStableFunc(sets, func(a, b catalog.SetInfo) int {
		return b.Entry.DiffNumber - a.Entry.DiffNumber
	})
	return sets
}

// surplusDifferentials returns the differentials of ch beyond the newest keep
// ones. Differentials are independent of each other (each needs only the
// full backup), so older ones can be removed without affecting newer ones.
func surplusDifferentials(ch *chain, keep int) []catalog.SetInfo {
	var diffs []catalog.SetInfo
	for _, s := range ch.sets {
		if s.Entry.IsDiff() {
			diffs = append(diffs, s)
		}
	}
	if len(diffs) <= keep {
		return nil
	}
	sort.Slice(diffs, func(i, j int) bool {
		if diffs[i].Entry.DiffNumber != diffs[j].Entry.DiffNumber {
			return diffs[i].Entry.DiffNumber > diffs[j].Entry.DiffNumber
		}
		return diffs[i].Created().After(diffs[j].Created())
	})
	return diffs[keep:]
}

// writtenBefore reports whether every part was last written before limit. A
// part whose time can't be read may be a new one, so the answer is no.
func writtenBefore(parts []string, limit time.Time) bool {
	for _, p := range parts {
		if fi, err := os.Stat(p); err != nil || !fi.ModTime().Before(limit) {
			return false
		}
	}
	return true
}
