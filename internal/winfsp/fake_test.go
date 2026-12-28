//go:build windows

package winfsp

import (
	"errors"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// fakeFS is an invented file system in memory.
type fakeFS struct {
	nodes  []*fakeNode
	byPath map[string]*fakeNode
}

type fakeNode struct {
	fs       *fakeFS
	id       uint64
	path     string
	info     Info
	content  []byte
	children []Node
	broken   bool
}

func (n *fakeNode) ID() uint64       { return n.id }
func (n *fakeNode) Path() string     { return n.path }
func (n *fakeNode) Info() Info       { return n.info }
func (n *fakeNode) Children() []Node { return n.children }
func (n *fakeNode) ReadAt(p []byte, off int64) (int, error) {
	if n.broken {
		return 0, errors.New("damaged")
	}
	c := copy(p, n.content[off:])
	if c < len(p) {
		return c, io.EOF
	}
	return c, nil
}

func newFakeFS() *fakeFS {
	fs := &fakeFS{byPath: map[string]*fakeNode{}}
	fs.add(`\`, nil, true)
	return fs
}

func (fs *fakeFS) Label() string { return "Trial" }
func (fs *fakeFS) Size() (total int64) {
	for _, n := range fs.nodes {
		total += n.info.Size
	}
	return total
}

func (fs *fakeFS) ByID(id uint64) Node { return fs.nodes[id-1] }

func (fs *fakeFS) Lookup(path string) Node {
	if n, ok := fs.byPath[Fold(path)]; ok {
		return n
	}
	return nil
}

func (fs *fakeFS) add(path string, content []byte, dir bool) *fakeNode {
	n := &fakeNode{fs: fs, id: uint64(len(fs.nodes) + 1), path: path, content: content}
	n.info = Info{Dir: dir, Size: int64(len(content)), Created: 1_600_000_000_000_000_000, Written: 1_700_000_000_123_456_700, Changed: 1_700_000_001_000_000_000}
	fs.nodes = append(fs.nodes, n)
	fs.byPath[Fold(path)] = n
	if path != `\` {
		up := path[:max(strings.LastIndexByte(path, '\\'), 1)]
		p := fs.Lookup(up).(*fakeNode)
		i := sort.Search(len(p.children), func(i int) bool { return Fold(nameOf(p.children[i])) > Fold(nameOf(n)) })
		p.children = slices.Insert(p.children, i, Node(n))
	}
	return n
}

// needWinFsp skips a test on a machine without the driver, except where CI
// says that it must be there.
func needWinFsp(t *testing.T) {
	t.Helper()
	if err := Check(); err != nil {
		if os.Getenv("MOUNTSAFE_NEEDS_WINFSP") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
}

// freeLetter returns an unused drive letter, from Y: down: a copied test
// relies on Z: not being there.
func freeLetter(t *testing.T) string {
	t.Helper()
	used, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	for c := 'Y'; c > 'D'; c-- {
		if used&(1<<(c-'A')) == 0 {
			return string(c) + ":"
		}
	}
	t.Skip("no free drive letter")
	return ""
}
