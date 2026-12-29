//go:build windows

package view

import (
	"sort"
	"strings"

	"github.com/phsc84/mountsafe/internal/blocks"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/winfsp"
)

// Source is one backup set to show.
type Source struct {
	// Name is the name of its folder on the drive.
	Name string
	// Created is when the backup was made, in Unix nanoseconds: the time of
	// its folder.
	Created int64
	List    *manifest.Manifest
	Data    *blocks.Section
	// For a differential, the same of its full backup.
	BaseList *manifest.Manifest
	BaseData *blocks.Section
}

// LeftOut is a file or folder that isn't on the drive, or that is older than
// the backup.
type LeftOut struct {
	Path   string // on the drive
	Reason string // "" for an older file
}

// Tree is everything the drive shows. It never changes.
type Tree struct {
	label  string
	size   int64
	nodes  []*node // by ID-1; the root first
	byPath map[string]*node

	// Skipped are files the backup couldn't read, Unnamed files and folders
	// whose names Windows can't open; neither is on the drive. Stale are
	// files that are on it in an older version.
	Skipped, Unnamed, Stale []LeftOut

	onError func(path string, err error)
}

type node struct {
	tree     *Tree
	id       uint64
	path     string
	info     winfsp.Info
	children []winfsp.Node
	file     *file // nil for a folder
}

var (
	_ winfsp.FS   = (*Tree)(nil)
	_ winfsp.Node = (*node)(nil)
)

// New builds the tree of sources, one folder for each. onError, if not nil,
// hears of every read that failed; it is called from many goroutines.
func New(label string, sources []Source, onError func(path string, err error)) (*Tree, error) {
	t := &Tree{label: label, byPath: map[string]*node{}, onError: onError}
	root := t.add(`\`, winfsp.Info{Dir: true})
	for _, s := range sources {
		root.info.Created = max(root.info.Created, s.Created)
		root.info.Written = root.info.Created
		if err := t.addSource(s); err != nil {
			return nil, err
		}
	}
	for _, n := range t.nodes {
		sort.Slice(n.children, func(i, j int) bool {
			return winfsp.Fold(winfsp.NameOf(n.children[i])) < winfsp.Fold(winfsp.NameOf(n.children[j]))
		})
	}
	return t, nil
}

func (t *Tree) addSource(s Source) error {
	top := `\` + s.Name
	if t.byPath[winfsp.Fold(top)] != nil {
		return problem.Errorf("The backup holds two folders named %s.", problem.Path(s.Name)).WithRemedy("Open them one at a time.")
	}
	t.attach(t.nodes[0], top, winfsp.Info{Dir: true, Created: s.Created, Written: s.Created})
	var base map[string]*manifest.Entry
	if s.BaseList != nil {
		base = make(map[string]*manifest.Entry, len(s.BaseList.Entries))
		for i := range s.BaseList.Entries {
			base[s.BaseList.Entries[i].Path] = &s.BaseList.Entries[i]
		}
	}
	for i := range s.List.Entries {
		e := &s.List.Entries[i]
		p := top + `\` + strings.ReplaceAll(e.Path, "/", `\`)
		folder := t.byPath[winfsp.Fold(p[:strings.LastIndexByte(p, '\\')])]
		if folder == nil {
			continue // it is left out, and its contents with it
		}
		if e.Type == manifest.TypeSkipped {
			t.Skipped = append(t.Skipped, LeftOut{p, e.Reason})
			continue
		}
		if err := manifest.CheckWindowsName(e.Path); err != nil {
			t.Unnamed = append(t.Unnamed, LeftOut{p, err.Error()})
			continue
		}
		info := winfsp.Info{Dir: e.Type == manifest.TypeDir, Size: e.Size, Attributes: e.Attributes, Created: e.CreationTime, Written: e.ModTime, Changed: e.ChangeTime}
		n := t.attach(folder, p, info)
		if info.Dir {
			continue
		}
		if e.Stale {
			t.Stale = append(t.Stale, LeftOut{Path: p})
		}
		f, err := fileOf(s, e, base)
		if err != nil {
			return err
		}
		n.file = f
		t.size += e.Size
	}
	return nil
}

// fileOf finds the content of e: in the set itself, or in the full backup of
// a differential.
func fileOf(s Source, e *manifest.Entry, base map[string]*manifest.Entry) (*file, error) {
	f := &file{name: e.Path, size: e.Size, hash: e.Hash}
	if e.HasContentInSet() {
		f.data, f.header = s.Data, *e.Offset
		return f, nil
	}
	b := base[e.Path]
	if b == nil || !b.HasContentInSet() || s.BaseData == nil {
		return nil, problem.Errorf("The backup data of %s is missing.", problem.Path(e.Path)).WithRemedy("The backup is damaged; use another backup.")
	}
	f.data, f.header = s.BaseData, *b.Offset
	return f, nil
}

// attach adds a node to its folder.
func (t *Tree) attach(folder *node, p string, info winfsp.Info) *node {
	n := t.add(p, info)
	folder.children = append(folder.children, n)
	return n
}

func (t *Tree) add(p string, info winfsp.Info) *node {
	n := &node{tree: t, id: uint64(len(t.nodes) + 1), path: p, info: info}
	t.nodes = append(t.nodes, n)
	t.byPath[winfsp.Fold(p)] = n
	return n
}

// Label names the drive.
func (t *Tree) Label() string { return t.label }

// Size is the sum of the file sizes.
func (t *Tree) Size() int64 { return t.size }

// Lookup finds a path without regard to case.
func (t *Tree) Lookup(p string) winfsp.Node {
	if n := t.byPath[winfsp.Fold(p)]; n != nil {
		return n
	}
	return nil
}

// ByID returns the node with that ID.
func (t *Tree) ByID(id uint64) winfsp.Node { return t.nodes[id-1] }

// Files counts the files on the drive.
func (t *Tree) Files() (n int) {
	for _, x := range t.nodes {
		if x.file != nil {
			n++
		}
	}
	return n
}

func (n *node) ID() uint64              { return n.id }
func (n *node) Path() string            { return n.path }
func (n *node) Info() winfsp.Info       { return n.info }
func (n *node) Children() []winfsp.Node { return n.children }

func (n *node) ReadAt(p []byte, off int64) (int, error) {
	c, err := n.file.ReadAt(p, off)
	if err != nil && !isEOF(err) && n.tree.onError != nil {
		n.tree.onError(n.path, err)
	}
	return c, err
}
