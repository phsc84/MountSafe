package archive

import (
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// Action tells the extractor what to do with one TAR entry.
type Action int

const (
	// ActionExtract restores (or, in verify mode, checks) the entry.
	ActionExtract Action = iota
	// ActionSkip reads past the entry without restoring it (superseded
	// content or a void entry).
	ActionSkip
)

// Decide maps a TAR entry name to the manifest entry that describes the
// expected content and the action to take; an entry with an offset binds the
// TAR header to it, also when the action is ActionSkip. Returning an error
// aborts the section as corrupt.
type Decide func(name string) (*manifest.Entry, Action, error)

// CheckBaseReferences checks, before anything is written, that every file
// the differential's target takes from the full backup (origin "F", stale
// ones included) is there with the same size and checksum, with content in
// the full backup's data and not void (core spec 7.5 step 1). Otherwise
// Finish would find it missing only after the full backup's data was read.
func CheckBaseReferences(target, base *manifest.Manifest) error {
	byPath := make(map[string]*manifest.Entry, len(base.Entries))
	for i := range base.Entries {
		byPath[base.Entries[i].Path] = &base.Entries[i]
	}
	for _, e := range target.Entries {
		if e.Type != manifest.TypeFile || e.Origin != manifest.OriginFull {
			continue
		}
		b, ok := byPath[e.Path]
		if !ok || b.Type != manifest.TypeFile || b.Size != e.Size || b.Hash != e.Hash || !b.HasContentInSet() || b.Void {
			return malformed(problem.Errorf("The differential takes %s from its full backup, which doesn't hold it as it should.", problem.Path(e.Path)).WithRemedy("The backup is damaged; use another backup."))
		}
	}
	return nil
}

// DecideFromBase returns the Decide function for the full backup's data
// section when restoring a differential: only files the target takes from the
// full backup (origin "F", including stale files) are extracted and checked
// against the target's hash; superseded, deleted, and void entries are read
// past without being written. The TAR entries are bound to the base manifest
// as DecideOwn binds them, so each header must start at the base entry's
// offset.
func DecideFromBase(target, base *manifest.Manifest) Decide {
	own := DecideOwn(base)
	byPath := make(map[string]*manifest.Entry, len(target.Entries))
	for i := range target.Entries {
		byPath[target.Entries[i].Path] = &target.Entries[i]
	}
	return func(name string) (*manifest.Entry, Action, error) {
		b, action, err := own(name)
		if err != nil || action == ActionSkip {
			return nil, ActionSkip, err
		}
		if e, ok := byPath[name]; ok && e.Type == manifest.TypeFile && e.Origin == manifest.OriginFull {
			at := *e
			at.Offset = b.Offset
			return &at, ActionExtract, nil
		}
		return b, ActionSkip, nil
	}
}

// DecideOwn returns the Decide function for a set's own data section: every
// file whose content is in the set (all files of a full backup, the new and
// changed files of a differential) is extracted, void entries are skipped,
// and any other TAR entry is an error.
func DecideOwn(m *manifest.Manifest) Decide {
	byPath := make(map[string]*manifest.Entry, len(m.Entries))
	for i := range m.Entries {
		byPath[m.Entries[i].Path] = &m.Entries[i]
	}
	return func(name string) (*manifest.Entry, Action, error) {
		e, ok := byPath[name]
		switch {
		case ok && e.HasContentInSet():
			return e, ActionExtract, nil
		case ok && e.Void:
			return nil, ActionSkip, nil
		default:
			return nil, ActionSkip, malformed(problem.Errorf("The backup data holds %s, which isn't in the backup's file list.", problem.Path(name)).WithRemedy("Use an unmodified backup created by RestoreSafe."))
		}
	}
}
