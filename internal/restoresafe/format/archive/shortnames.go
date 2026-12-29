package archive

import (
	"os"
	"path"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// Windows can give a file or folder with a long name a second, short one:
// "rechnung 2020.pdf" is RECHNU~1.PDF, too. A backup that holds both that
// file and another one really named rechnu~1.pdf could then not be restored,
// as the name is taken. So the names that look like short ones are created
// first in their folder; Windows then gives the long name another short one
// (core spec 7.2.1).

// looksShort reports whether Windows could give name as a short name: at
// most 8 characters, a dot and 3 characters, with a "~".
func looksShort(name string) bool {
	base, ext, _ := strings.Cut(name, ".")
	return strings.Contains(base, "~") && len(base) <= 8 && len(ext) <= 3
}

// shortNames returns the files and folders of m whose names look short, by
// the path of their folder ("." for the top).
func shortNames(m *manifest.Manifest) map[string][]*manifest.Entry {
	out := make(map[string][]*manifest.Entry)
	for i := range m.Entries {
		e := &m.Entries[i]
		if e.Type != manifest.TypeSkipped && looksShort(path.Base(e.Path)) && manifest.CheckWindowsName(e.Path) == nil {
			dir := path.Dir(e.Path)
			out[dir] = append(out[dir], e)
		}
	}
	return out
}

// reserve creates the entries with short names in a folder just created: a
// folder as it is, for a file an empty one that keeps its name free
// (release).
func (r *Restorer) reserve(entries []*manifest.Entry) error {
	for _, e := range entries {
		p, err := r.targetPath(e.Path)
		if err != nil {
			return err
		}
		if e.Type == manifest.TypeDir {
			err = r.createDirectory(p)
		} else {
			err = createEmpty(p)
		}
		if err != nil {
			return err
		}
		r.reserved[e.Path] = true
	}
	return nil
}

func createEmpty(p string) error {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err == nil {
		err = f.Close()
	}
	if err != nil {
		return cantCreate(p, err)
	}
	return nil
}

// release deletes the empty file that kept the name of the entry rel, which
// is restored to p next.
func (r *Restorer) release(rel, p string) error {
	if !r.reserved[rel] {
		return nil
	}
	if err := os.Remove(p); err != nil {
		return cantCreate(p, err)
	}
	return nil
}

func cantCreate(p string, err error) error {
	return problem.Errorf("%s can't be created: %w.", problem.Path(p), err).WithRemedy("Check that you may write to the restore destination.")
}
