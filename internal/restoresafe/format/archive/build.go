package archive

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// BuildOptions configures BuildTar.
type BuildOptions struct {
	// SourceDir is the directory to back up.
	SourceDir string
	// ExcludeDirs are absolute directories to skip (e.g. the backup directory
	// when it lies inside the source).
	ExcludeDirs []string
	// Exclude holds the configured exclude patterns; nil excludes nothing.
	Exclude *config.ExcludeMatcher
	// SkipUnreadable records files that cannot be read as skipped instead of
	// aborting (on_unreadable_file: skip).
	SkipUnreadable bool
	// OnSkip is called for every skipped file or directory. stale is true
	// when a differential keeps the older version from the full backup.
	OnSkip func(rel, reason string, stale bool)
	// OnLeftOut is called for every entry the walk doesn't record (core
	// spec 6.4.1): what names its kind ("link").
	OnLeftOut func(rel, what string)
	// Stats receives counts; may be nil.
	Stats *BuildStats
	// Base is the manifest of the chain's full backup. When set, BuildTar
	// writes a differential: files unchanged since the base (same size,
	// last-write time, and change time) are recorded without being read,
	// and only new and changed files go into the TAR.
	Base *manifest.Manifest
	// BaseTime is when the full backup of Base was started.
	BaseTime time.Time
	// Progress receives the bytes of source files read into the TAR so far;
	// files unchanged since the full backup add nothing. May be nil.
	Progress *atomic.Int64
}

// BuildStats counts entries by how they were handled.
type BuildStats struct {
	Excluded  int // matched an exclude pattern
	Skipped   int // unreadable (on_unreadable_file: skip)
	Stale     int // unreadable in a differential; older version kept
	Vanished  int // deleted while the backup was running
	Unchanged int // differential: unchanged since the full backup
	Stored    int // files whose content is in this set's TAR
	Links     int // symbolic links, junctions, mount points: not recorded
	Other     int // devices, pipes, other non-files: not recorded
	BadNames  int // names Windows can't restore (core spec 5.2.1): not recorded
}

// unreadableError marks a problem reading a source file or directory (as
// opposed to writing the backup). headerWritten tells whether a TAR entry for
// the file was already started.
type unreadableError struct {
	path          string
	err           error
	headerWritten bool
}

func (e *unreadableError) Error() string {
	return problem.Format("%s can't be read: %v", problem.Path(e.path), e.err)
}

func (e *unreadableError) Unwrap() error { return e.err }

// newUnreadable returns the error of a source file or directory that can't
// be read, with what the user does about it; errors.As finds the
// *unreadableError in it.
func newUnreadable(path string, err error, headerWritten bool) error {
	return problem.Errorf("%w.", &unreadableError{path: path, err: err, headerWritten: headerWritten}).
		WithRemedy("Close programs that lock or modify the file and start the backup again, or set 'on_unreadable_file: skip' in config.yaml to back up everything else and list such files as warnings.")
}

// sourceGone returns the error of a source directory that can't be read
// although it could when the backup was planned.
func sourceGone(dir string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return problem.Errorf("The folder %s doesn't exist any more.", problem.Path(dir)).WithCause(err).
			WithRemedy("If you moved or renamed it, change source_directories in config.yaml; otherwise check that its drive is connected.")
	}
	return problem.Errorf("The folder %s can't be read: %w.", problem.Path(dir), err).
		WithRemedy("Check that its drive is connected and that you may read it.")
}

// BuildTar walks opts.SourceDir, writes the content of every file as a TAR
// stream to w, and adds one manifest entry per directory and file to mb.
// The TAR contains only files; directories and all metadata live in the
// manifest. Links and other special entries are left out, counted and
// reported (core spec 6.4.1); a source directory that is itself a link is
// resolved once. It stops with the error of ctx when ctx is cancelled.
func BuildTar(ctx context.Context, w io.Writer, opts BuildOptions, mb *manifest.Builder) error {
	b := newTarBuilder(ctx, w, opts, mb)
	if err := walk(b.srcDir, b.visit); err != nil {
		return err
	}
	if err := b.tw.Close(); err != nil {
		return problem.Errorf("The backup can't be written: %w.", err)
	}
	return nil
}

// tarBuilder is the state of one BuildTar run.
type tarBuilder struct {
	ctx  context.Context
	opts BuildOptions
	mb   *manifest.Builder
	tw   *tar.Writer
	// written counts the bytes of the TAR stream so far.
	written atomic.Int64
	buf     []byte // the copy buffer
	stats   *BuildStats
	// srcDir is the cleaned source directory; excludes are the excluded
	// directories inside it.
	srcDir   string
	excludes []string
	// origin is the origin of the files this run stores; baseFiles are the
	// files of the full backup a differential is based on, by path.
	origin    string
	baseFiles map[string]*manifest.Entry
	// lateTimes is set on FAT and exFAT (timesComeLate).
	lateTimes bool
	// siblings are the lower-case names recorded so far in the folder the
	// walk is in, and in each folder above it, by depth.
	siblings []map[string]struct{}
}

func newTarBuilder(ctx context.Context, w io.Writer, opts BuildOptions, mb *manifest.Builder) *tarBuilder {
	b := &tarBuilder{
		ctx: ctx, opts: opts, mb: mb,
		buf:       make([]byte, copyBufferSize),
		stats:     opts.Stats,
		srcDir:    resolveRoot(filepath.Clean(opts.SourceDir)),
		origin:    manifest.OriginFull,
		baseFiles: make(map[string]*manifest.Entry),
	}
	b.tw = tar.NewWriter(&fsx.CountingWriter{W: &fsx.ContextWriter{Ctx: ctx, W: w}, Total: &b.written})
	if b.stats == nil {
		b.stats = &BuildStats{}
	}
	b.lateTimes = lateTimes(b.srcDir)
	b.excludes = normalizeExcludes(b.srcDir, opts.ExcludeDirs)
	if opts.Base != nil {
		b.origin = manifest.OriginDiff
		for i := range opts.Base.Entries {
			if e := &opts.Base.Entries[i]; e.Type == manifest.TypeFile {
				b.baseFiles[e.Path] = e
			}
		}
	}
	return b
}

// visit handles one entry of the walk (fs.WalkDirFunc).
func (b *tarBuilder) visit(path string, d fs.DirEntry, err error) error {
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if path == b.srcDir {
		if err == nil && !isWalkedDir(d) {
			err = windows.ERROR_DIRECTORY // there is something else now
		}
		if err != nil {
			return sourceGone(b.opts.SourceDir, err)
		}
		return nil
	}
	rel, relErr := filepath.Rel(b.srcDir, path)
	if relErr != nil {
		return problem.Errorf("Internal error: no relative path: %w.", relErr)
	}
	rel = filepath.ToSlash(rel)

	if err != nil {
		return b.unlisted(path, rel, d, err)
	}
	if isExcluded(path, b.excludes) {
		return skipDirOrNil(d)
	}
	if b.opts.Exclude.Match(rel, isWalkedDir(d)) {
		b.stats.Excluded++
		return skipDirOrNil(d)
	}
	// Before anything opens it: Windows would strip a trailing dot or open a
	// device. A restore couldn't create it under its name either, so it is
	// left out like a link, with its subtree (core spec 5.2.1).
	if manifest.CheckWindowsName(rel) != nil {
		b.leaveOut(rel, badNameWords, &b.stats.BadNames)
		return skipDirOrNil(d)
	}

	info, err := d.Info()
	if err != nil {
		return b.unstatable(path, rel, d, err)
	}
	kind, err := kindAt(path, d, info)
	if err != nil {
		return b.unstatable(path, rel, d, err)
	}
	// Neither is a walked directory: the walk doesn't follow them.
	switch kind {
	case kindLink:
		b.leaveOut(rel, linkWords, &b.stats.Links)
		return nil
	case kindOther:
		b.leaveOut(rel, otherWords, &b.stats.Other)
		return nil
	}
	if err := manifest.ValidatePath(rel); err != nil {
		return err
	}
	if b.sameButForCase(rel) {
		b.leaveOut(rel, sameNameWords, &b.stats.BadNames)
		return skipDirOrNil(d)
	}
	if kind == kindDir {
		return b.addDir(path, rel)
	}
	return b.addFile(path, rel)
}

// sameButForCase reports whether an entry was recorded whose name differs
// from rel only in case, by the rule of manifest.Validate, which refuses a
// manifest with both; otherwise it remembers rel. The walk goes depth
// first, so the names of a deeper folder are done with once it is back at
// rel's depth.
func (b *tarBuilder) sameButForCase(rel string) bool {
	depth := strings.Count(rel, "/")
	if len(b.siblings) > depth+1 {
		b.siblings = b.siblings[:depth+1]
	}
	for len(b.siblings) <= depth {
		b.siblings = append(b.siblings, make(map[string]struct{}))
	}
	name := strings.ToLower(rel[strings.LastIndexByte(rel, '/')+1:])
	if _, ok := b.siblings[depth][name]; ok {
		return true
	}
	b.siblings[depth][name] = struct{}{}
	return false
}

// leaveOut counts an entry the walk doesn't record and reports it; words
// name it for the log.
func (b *tarBuilder) leaveOut(rel, words string, count *int) {
	*count++
	if b.opts.OnLeftOut != nil {
		b.opts.OnLeftOut(rel, words)
	}
}

// deleted reports whether err, from opening or listing the entry at path,
// means that the entry was deleted since the walk listed its folder, and
// counts it. The files of a drive that was pulled out, or of a network share
// that is gone, "don't exist" either, and leaving them out would pass for a
// complete backup: then deleted returns the error that ends it. An entry that
// is there again was only out of reach for a moment; it counts as unreadable.
func (b *tarBuilder) deleted(path string, err error) (bool, error) {
	if !errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err := b.sourceThere(); err != nil {
		return false, err
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	// Again: a share that comes and goes may have been away just now.
	if err := b.sourceThere(); err != nil {
		return false, err
	}
	b.stats.Vanished++
	return true, nil
}

// sourceThere returns an error when the source directory can't be reached any
// more.
func (b *tarBuilder) sourceThere() error {
	if _, err := os.Stat(b.srcDir); err != nil {
		return sourceGone(b.opts.SourceDir, err)
	}
	return nil
}

// unlisted handles an entry the walk reports with err: one that vanished, or
// a directory it cannot list.
func (b *tarBuilder) unlisted(path, rel string, d fs.DirEntry, err error) error {
	if deleted, goneErr := b.deleted(path, err); goneErr != nil {
		return goneErr
	} else if deleted {
		return skipDirOrNil(d)
	}
	if !b.opts.SkipUnreadable {
		return newUnreadable(path, err, false)
	}
	// WalkDir reports a directory it cannot list after it was recorded;
	// turn that record into a skipped entry.
	if !b.mb.SkipLastDirectory(rel, problem.Reason(err)) {
		b.mb.Add(manifest.Entry{Path: rel, Type: manifest.TypeSkipped, Reason: problem.Reason(err)})
	}
	b.skip(rel, err)
	return skipDirOrNil(d)
}

// unstatable handles an entry whose information cannot be read.
func (b *tarBuilder) unstatable(path, rel string, d fs.DirEntry, err error) error {
	if deleted, goneErr := b.deleted(path, err); goneErr != nil {
		return goneErr
	} else if deleted {
		return skipDirOrNil(d)
	}
	if !b.opts.SkipUnreadable {
		return newUnreadable(path, err, false)
	}
	if d.IsDir() {
		b.mb.Add(manifest.Entry{Path: rel, Type: manifest.TypeSkipped, Reason: problem.Reason(err)})
		b.skip(rel, err)
		return filepath.SkipDir
	}
	b.skipFile(rel, err, false)
	return nil
}

// addDir records a directory with its times and attributes.
func (b *tarBuilder) addDir(path, rel string) error {
	meta, err := statBasic(path)
	if err != nil {
		if deleted, goneErr := b.deleted(path, err); goneErr != nil {
			return goneErr
		} else if deleted {
			return filepath.SkipDir
		}
		if !b.opts.SkipUnreadable {
			return newUnreadable(path, err, false)
		}
		b.mb.Add(manifest.Entry{Path: rel, Type: manifest.TypeSkipped, Reason: problem.Reason(err)})
		b.skip(rel, err)
		return filepath.SkipDir
	}
	b.mb.Add(manifest.Entry{Path: rel, Type: manifest.TypeDir, ModTime: meta.ModTime, CreationTime: meta.CreationTime, Attributes: meta.Attributes})
	return nil
}

// addFile records a file: unchanged since the full backup, or stored in the
// TAR, or skipped when it cannot be read. The size is read from the file:
// the listing of its folder has an old one while a program has it open.
// Where the times come late too, a file open for writing counts as changed.
// Times that say too little are backed by the content (holds).
func (b *tarBuilder) addFile(path, rel string) error {
	if base := b.baseFiles[rel]; base != nil {
		if size, meta, err := statFile(path); err == nil && unchanged(base, size, meta) && !(b.timesComeLate(meta) && openForWriting(path)) && b.holds(path, base) {
			b.mb.Add(fromBase(base, false, false))
			b.stats.Unchanged++
			return nil
		}
	}

	entry, err := b.writeFile(path, rel)
	var unreadable *unreadableError
	if errors.As(err, &unreadable) {
		if !unreadable.headerWritten {
			if deleted, goneErr := b.deleted(path, unreadable.err); goneErr != nil || deleted {
				return goneErr
			}
		}
		if err := b.sourceThere(); err != nil {
			return err
		}
		if !b.opts.SkipUnreadable {
			return err
		}
		b.skipFile(rel, unreadable.err, unreadable.headerWritten)
		return nil
	}
	if err != nil {
		return err
	}
	b.mb.Add(entry)
	b.stats.Stored++
	return nil
}

func (b *tarBuilder) skip(rel string, err error) {
	b.stats.Skipped++
	if b.opts.OnSkip != nil {
		b.opts.OnSkip(rel, problem.Reason(err), false)
	}
}

// skipFile records an unreadable file: in a differential, a file that exists
// in the full backup keeps that older version (stale).
func (b *tarBuilder) skipFile(rel string, err error, headerWritten bool) {
	if base := b.baseFiles[rel]; base != nil {
		b.mb.Add(fromBase(base, true, headerWritten))
		b.stats.Stale++
		if b.opts.OnSkip != nil {
			b.opts.OnSkip(rel, problem.Reason(err), true)
		}
		return
	}
	b.mb.Add(manifest.Entry{Path: rel, Type: manifest.TypeSkipped, Reason: problem.Reason(err), Void: headerWritten})
	b.skip(rel, err)
}

// unchanged reports whether a file still matches its base entry. Equality
// (not "newer than") makes the check immune to clock changes; the NTFS change
// time is updated on every WriteFile and attribute change and cannot be reset
// by ordinary programs, so a tool that restores the last-write time is caught;
// a write through a mapped view changes no time and is missed.
// FAT and exFAT have no change time (0): there, the creation time and the
// attributes catch what it would, such as a file that only became hidden or
// read-only (core spec D6).
func unchanged(base *manifest.Entry, size int64, meta basicInfo) bool {
	return base.Size == size && base.ModTime == meta.ModTime && base.ChangeTime == meta.ChangeTime &&
		base.CreationTime == meta.CreationTime && base.Attributes == meta.Attributes
}

// fromBase returns a differential entry that refers to the full backup's
// content of base. stale marks a file that could not be read in this run;
// void marks a started TAR entry in this set that restore must skip.
func fromBase(base *manifest.Entry, stale, void bool) manifest.Entry {
	e := *base
	e.Origin = manifest.OriginFull
	e.Offset = nil
	e.Stale = stale
	e.Void = void
	return e
}

// normalizeExcludes returns the paths below srcDir, as the walk names them,
// of the excludeDirs inside it. The final paths tell which those are: either
// side can be reached through a junction, a drive letter made with subst, or
// a mapped network drive (core spec 6.4.2).
func normalizeExcludes(srcDir string, excludeDirs []string) []string {
	out := make([]string, 0, len(excludeDirs))
	for _, e := range excludeDirs {
		if e == "" {
			continue
		}
		rel, err := filepath.Rel(fsx.FinalPath(srcDir), fsx.FinalPath(e))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		// Where names are case-sensitive, a folder of another one that has
		// the same name but for case can be there, too.
		if ex := filepath.Join(srcDir, rel); fsx.SameFolder(ex, e) {
			out = append(out, ex)
		}
	}
	return out
}

func isExcluded(path string, excludes []string) bool {
	for _, ex := range excludes {
		if strings.EqualFold(path, ex) && fsx.SameFolder(path, ex) {
			return true
		}
		if strings.HasPrefix(path, strings.TrimSuffix(ex, `\`)+`\`) {
			return true
		}
	}
	return false
}
