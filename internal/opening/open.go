//go:build windows

package opening

import (
	"bytes"
	"context"
	"errors"

	"github.com/phsc84/mountsafe/internal/blocks"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/restorepoint"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/unlock"
	"github.com/phsc84/mountsafe/internal/view"
)

// cacheBlocks is how many decrypted blocks of 8 MiB stay in memory (spec 5).
const cacheBlocks = 16

// Backup is an opened backup. Its part files stay open until Close, so that
// nobody can delete them.
type Backup struct {
	Tree  *view.Tree
	parts []*blocks.Parts
	cache *blocks.Cache
}

// Close closes the part files and overwrites what was decrypted.
func (b *Backup) Close() {
	b.cache.Close()
	for _, p := range b.parts {
		p.Close()
	}
}

// Open opens sets of the backup directory dir: it opens their part files and
// those of the full backups they need, asks through u for the keys, and
// checks the file lists as a restore does. label names the drive. onError
// hears of every read that fails later. A cancelled question returns
// interact.ErrCancelled.
func Open(ctx context.Context, u interact.UI, dir string, sets []naming.BackupEntry, label string, onError func(path string, err error)) (*Backup, error) {
	infos, err := catalog.Inventory(dir)
	if err != nil {
		return nil, err
	}
	b := &Backup{cache: blocks.NewCache(cacheBlocks)}
	done := false
	defer func() {
		if !done {
			b.Close()
		}
	}()

	o := &opener{b: b, opened: map[naming.BackupEntry]*openSet{}}
	defer o.close()
	var chosen []catalog.SetInfo
	type pair struct{ set, base *openSet }
	var pairs []pair
	for _, e := range sets {
		info, err := find(infos, e)
		if err != nil {
			return nil, err
		}
		chosen = append(chosen, *info)
		p := pair{}
		if p.set, err = o.open(info); err != nil {
			return nil, err
		}
		if e.IsDiff() {
			base, err := catalog.BaseOf(infos, e)
			if err != nil {
				return nil, err
			}
			if p.base, err = o.open(base); err != nil {
				return nil, err
			}
		}
		pairs = append(pairs, p)
	}

	masters, err := unlock.KeySets(u, chosen, nil)
	if err != nil {
		return nil, err
	}
	defer masters.Zero()

	var sources []view.Source
	for _, p := range pairs {
		if err := ctx.Err(); err != nil {
			return nil, interact.ErrCancelled
		}
		s, err := p.set.source(ctx, p.base, masters[p.set.Header.KeySet.ID], b.cache)
		if err != nil {
			return nil, forMountSafe(err)
		}
		sources = append(sources, *s)
	}
	if b.Tree, err = view.New(label, sources, onError); err != nil {
		return nil, err
	}
	done = true
	return b, nil
}

func find(infos []catalog.SetInfo, e naming.BackupEntry) (*catalog.SetInfo, error) {
	for i := range infos {
		if infos[i].Entry == e {
			if !infos[i].Complete() {
				return nil, forMountSafe(infos[i].Err)
			}
			return &infos[i], nil
		}
	}
	return nil, problem.Errorf("The backup %s isn't there any more.", e.String()).WithRemedy("Choose another backup.")
}

// openSet is a set with its part files held open. RestoreSafe's own reader,
// in Set, is used only until the file lists are read.
type openSet struct {
	*container.Set
	parts *blocks.Parts
	list  *manifest.Manifest
	data  *blocks.Section
}

// opener opens each set once, also a full backup that several differentials
// or the user's choice need twice.
type opener struct {
	b      *Backup
	opened map[naming.BackupEntry]*openSet
}

// open holds the part files first and reads them only then, so that nothing
// can be deleted between a check and its use.
func (o *opener) open(info *catalog.SetInfo) (*openSet, error) {
	if s := o.opened[info.Entry]; s != nil {
		return s, nil
	}
	parts, err := blocks.OpenParts(info.Parts)
	if err != nil {
		return nil, err
	}
	o.b.parts = append(o.b.parts, parts)
	set, err := container.Open(info.Parts)
	if err != nil {
		return nil, forMountSafe(err)
	}
	s := &openSet{Set: set, parts: parts}
	o.opened[info.Entry] = s
	if !bytes.Equal(set.HeaderHash, hashOf(info.Header)) {
		return nil, problem.Errorf("The backup %s changed while it was opened.", info.Entry.String()).WithRemedy("Try again.")
	}
	return s, nil
}

// hashOf is the hash of a header that was read before; nil if there is none.
func hashOf(h *container.Header) []byte {
	encoded, err := h.Encode()
	if err != nil {
		return nil
	}
	return container.HashHeader(encoded)
}

func (o *opener) close() {
	for _, s := range o.opened {
		s.Set.Close() //nolint:errcheck // it was only read
	}
}

// errListsRead ends RestoreSafe's verification once it has checked the file
// lists, before it reads any content.
var errListsRead = errors.New("the file lists are read")

// source reads and checks the file lists, with the very checks of a restore
// (core spec 7.5), and prepares the reading of the content.
func (s *openSet) source(ctx context.Context, base *openSet, master []byte, cache *blocks.Cache) (*view.Source, error) {
	src := &view.Source{Name: s.Header.DirectoryName, Created: s.Header.Created().UnixNano()}
	var baseSet *container.Set
	if base != nil {
		baseSet = base.Set
	}
	_, err := restorepoint.Verify(ctx, s.Set, baseSet, master, restorepoint.Output{Check: func(m *manifest.Manifest) error {
		src.List = m
		return errListsRead
	}})
	if !errors.Is(err, errListsRead) {
		return nil, err
	}
	if src.Data, _, err = s.prepare(master, cache, false); err != nil {
		return nil, err
	}
	if base != nil {
		if src.BaseData, src.BaseList, err = base.prepare(master, cache, true); err != nil {
			return nil, err
		}
	}
	return src, nil
}

// prepare returns the data section of the set and, if asked, its file list.
func (s *openSet) prepare(master []byte, cache *blocks.Cache, withList bool) (*blocks.Section, *manifest.Manifest, error) {
	keys, err := s.SectionKeys(master)
	if err != nil {
		return nil, nil, err
	}
	defer keys.Zero()
	if withList && s.list == nil {
		if s.list, _, err = s.ReadManifest(keys); err != nil {
			return nil, nil, err
		}
	}
	if s.data == nil {
		if s.data, err = blocks.NewSection(s.parts, s.Trailer.DataOffset, s.Trailer.DataLength, keys.Data, s.HeaderHash, cache); err != nil {
			return nil, nil, err
		}
	}
	return s.data, s.list, nil
}
