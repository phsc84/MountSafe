package winfsp

import "strings"

// Info is what Windows shows of a file or folder. Times are UTC nanoseconds
// since the Unix epoch, 0 for an unknown one.
type Info struct {
	Dir        bool
	Size       int64
	Attributes uint32 // READONLY, HIDDEN and SYSTEM; the drive adds the others
	Created    int64
	Written    int64
	Changed    int64
}

// Node is a file or folder of a drive. Its answers never change.
type Node interface {
	// ID identifies the node, from 1 on.
	ID() uint64
	// Path is the full path in its original case, such as `\Documents\a.txt`;
	// `\` for the root.
	Path() string
	Info() Info
	// Children are the entries of a folder, ascending by Fold(name).
	Children() []Node
	// ReadAt reads the content of a file; it is called from many goroutines
	// at once. It follows io.ReaderAt.
	ReadAt(p []byte, off int64) (int, error)
}

// FS is what a drive shows. It never changes while it is mounted.
type FS interface {
	// Label names the drive in Explorer, at most 32 characters.
	Label() string
	// Size is the sum of the file sizes.
	Size() int64
	// Lookup finds a path without regard to case, nil if there is none.
	Lookup(path string) Node
	// ByID returns the node with that ID.
	ByID(id uint64) Node
}

// Fold is the form in which names are compared: the one RestoreSafe makes
// sure is unique in a backup (core spec 5.2).
func Fold(name string) string { return strings.ToLower(name) }

// nameOf is the last part of a node's path.
func nameOf(n Node) string {
	p := n.Path()
	return p[strings.LastIndexByte(p, '\\')+1:]
}
