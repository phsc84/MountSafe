//go:build windows

package opening

import (
	"bytes"
	"context"

	"github.com/phsc84/mountsafe/internal/blocks"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/archive"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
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
// hears of every read that fails later. progress hears of every step, on
// the goroutine of Open. A cancelled question returns interact.ErrCancelled.
func Open(ctx context.Context, u interact.UI, dir string, sets []naming.BackupEntry, label string, onError func(path string, err error), progress func(Step)) (*Backup, error) {
	progress(Step{Stage: Finding})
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

	progress(Step{Stage: Unlocking})
	masters, err := unlock.KeySets(u, chosen, nil)
	if err != nil {
		return nil, err
	}
	defer masters.Zero()

	lists := o.lists(progress)
	var sources []view.Source
	for _, p := range pairs {
		if err := ctx.Err(); err != nil {
			return nil, interact.ErrCancelled
		}
		s, err := p.set.source(p.base, masters[p.set.Header.KeySet.ID], b.cache, lists)
		if err != nil {
			return nil, forMountSafe(err)
		}
		sources = append(sources, *s)
	}
	progress(Step{Stage: Showing})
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
	// listSum is the checksum of the file list.
	listSum string
	data    *blocks.Section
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

// lists counts the file lists of the opened sets while they are read.
type lists struct {
	step   Step
	report func(Step)
}

func (o *opener) lists(report func(Step)) *lists {
	l := &lists{step: Step{Stage: Reading, Count: len(o.opened)}, report: report}
	for _, s := range o.opened {
		l.step.Total += s.Trailer.ManifestLength
	}
	return l
}

// next reports that the list of s is read now, after those before it.
func (l *lists) next(s *openSet) {
	l.step.Folder = s.Header.DirectoryName
	l.step.Index++
	l.report(l.step)
	l.step.Done += s.Trailer.ManifestLength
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

// source reads and checks the file lists as a restore does (core spec 7.5),
// and prepares the reading of the content.
func (s *openSet) source(base *openSet, master []byte, cache *blocks.Cache, l *lists) (*view.Source, error) {
	if err := s.read(master, cache, l); err != nil {
		return nil, err
	}
	src := &view.Source{Name: s.Header.DirectoryName, Created: s.Header.Created().UnixNano(), List: s.list, Data: s.data}
	if base == nil {
		return src, nil
	}
	if err := base.read(master, cache, l); err != nil {
		return nil, problem.Errorf("The full backup of %s can't be used: %w.", base.Header.Date, err)
	}
	if err := checkBaseLink(s.Header, base.Header, base.listSum); err != nil {
		return nil, err
	}
	if err := archive.CheckBaseReferences(s.list, base.list); err != nil {
		return nil, err
	}
	src.BaseList, src.BaseData = base.list, base.data
	return src, nil
}

// read reads the file list of the set and prepares the reading of its data
// section, once.
func (s *openSet) read(master []byte, cache *blocks.Cache, l *lists) error {
	if s.data != nil {
		return nil
	}
	l.next(s)
	keys, err := s.SectionKeys(master)
	if err != nil {
		return err
	}
	defer keys.Zero()
	if s.list, s.listSum, err = s.ReadManifest(keys); err != nil {
		return err
	}
	s.data, err = blocks.NewSection(s.parts, s.Trailer.DataOffset, s.Trailer.DataLength, keys.Data, s.HeaderHash, cache)
	return err
}
