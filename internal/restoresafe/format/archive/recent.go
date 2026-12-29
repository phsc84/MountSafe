package archive

import (
	"encoding/hex"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// The times of a file have a resolution: 2 seconds on FAT32, 10 milliseconds
// on exFAT, and a tick of the clock on NTFS, up to 16 milliseconds. When a
// program writes a file twice within it, both contents have the same times,
// so the times of a file that was written just before or while it was read
// don't tell whether what was read is its last content (core spec 6.8).

// clockMargin is how far the clock of a file server may be from that of this
// PC, and is far longer than any of these resolutions.
const clockMargin = 5 * time.Minute

// writtenLately reports whether a file with these times may have been
// written within the resolution of its times before at, or after it.
func writtenLately(modTime, changeTime int64, at time.Time) bool {
	return max(modTime, changeTime) > at.Add(-clockMargin).UnixNano()
}

// holds reports whether the file at path, whose size and times are those of
// base, still has the content the full backup stored. Only a file that was
// written shortly before that backup, or during it, is read for it. One that
// can't be read counts as changed: storing it then says why.
func (b *tarBuilder) holds(path string, base *manifest.Entry) bool {
	if !writtenLately(base.ModTime, base.ChangeTime, b.opts.BaseTime) {
		return true
	}
	sum, err := hex.DecodeString(base.Hash)
	if err != nil {
		return false
	}
	f, err := openSource(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return b.sameContent(f, base.Size, sum) == nil
}
