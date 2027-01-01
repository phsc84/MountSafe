package archive

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
)

// Restorer restores (or verifies) one restore point: the target manifest plus
// one or more data sections.
type Restorer struct {
	destDir    string
	verifyOnly bool
	ownOnly    bool
	target     *manifest.Manifest
	done       map[string]bool
	reserved   map[string]bool // the entries of reserve
	failures   []string
	// noMetadata are the files and folders whose times or attributes the
	// destination refused (core spec 7.2), with the reason.
	noMetadata []MetadataFailure
	buf        []byte
	// drive flushes the restored files (core spec 7.7).
	drive flusher
}

// flusher is a *fsx.Flusher; tests replace newFlusher to see a drive fail.
type flusher interface {
	File(f *os.File) error
	Finish() error
}

var newFlusher = func(dir string) flusher { return fsx.NewFlusher(dir) }

// MetadataFailure is a file or folder that was restored and checked, but
// whose times or attributes the destination didn't take, as some network
// shares refuse them.
type MetadataFailure struct {
	Path string // relative to the restore point, as in the manifest
	Err  error
}

// testHookSetMetadata, nil outside tests, runs before the times of a
// restored file or folder are set; an error it returns stands for the
// destination refusing them.
var testHookSetMetadata func(path string) error

// ExpectOwnContentOnly makes Finish require only the files whose content is
// in this set, e.g. to verify a differential's own data without its base.
func (r *Restorer) ExpectOwnContentOnly() { r.ownOnly = true }

// NewRestorer prepares a restore of target into destDir, which exists. In verify mode
// (verifyOnly) nothing is written; every file's content is hashed and checked.
func NewRestorer(target *manifest.Manifest, destDir string, verifyOnly bool) *Restorer {
	r := &Restorer{destDir: destDir, verifyOnly: verifyOnly, target: target, done: make(map[string]bool), reserved: make(map[string]bool), buf: make([]byte, copyBufferSize)}
	if !verifyOnly {
		r.drive = newFlusher(destDir)
	}
	return r
}

func (r *Restorer) targetPath(rel string) (string, error) {
	if err := manifest.ValidatePath(rel); err != nil {
		return "", err
	}
	p := filepath.Join(r.destDir, filepath.FromSlash(rel))
	root := filepath.Clean(r.destDir) + string(os.PathSeparator)
	if !strings.HasPrefix(filepath.Clean(p)+string(os.PathSeparator), root) {
		return "", problem.Errorf("The backup holds a path that leads out of the restore folder: %s.", problem.Path(rel)).WithRemedy("Don't use this backup; use only unmodified backups from a source you trust.")
	}
	return p, nil
}

// CreateDirectories creates every directory of the target manifest. It
// refuses a destination, or a directory just created, that is a reparse
// point.
func (r *Restorer) CreateDirectories() error {
	if r.verifyOnly {
		return nil
	}
	if err := checkNotReparsePoint(r.destDir); err != nil {
		return err
	}
	short := shortNames(r.target)
	if err := r.reserve(short["."]); err != nil {
		return err
	}

	for _, e := range r.target.Entries {
		if e.Type != manifest.TypeDir || manifest.CheckWindowsName(e.Path) != nil {
			continue
		}
		p, err := r.targetPath(e.Path)
		if err != nil {
			return err
		}
		if !r.reserved[e.Path] {
			if err := r.createDirectory(p); err != nil {
				return err
			}
		}
		if err := r.reserve(short[e.Path]); err != nil {
			return err
		}
	}
	return nil
}

// createDirectory creates the folder p, which must not exist.
func (r *Restorer) createDirectory(p string) error {
	if err := os.Mkdir(p, 0o750); err != nil {
		return problem.Errorf("The folder %s can't be created: %w.", problem.Path(p), err).WithRemedy("Check that you may write to the restore destination.")
	}
	return checkNotReparsePoint(p)
}

// ExtractSection consumes one TAR stream. Every entry is looked up with
// decide; extracted files are written (or hashed) and checked against the
// manifest hash and size. Each header must start at the offset the manifest
// gives it, and after the end-of-archive marker only zeros may follow (core
// 7.4).
func (r *Restorer) ExtractSection(tarStream io.Reader, decide Decide) error {
	// tar.Reader reads no further than it needs: once an entry's content is
	// read to its end, the next header starts at the next block.
	var pos atomic.Int64
	counted := &fsx.CountingReader{R: tarStream, Total: &pos}
	tr := tar.NewReader(counted)
	for {
		start := (pos.Load() + blockSize - 1) / blockSize * blockSize
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return r.checkZeroTail(counted)
		}
		if err != nil {
			return malformed(problem.Errorf("The backup data can't be read: %w.", err).WithRemedy("Use an unmodified backup created by RestoreSafe."))
		}
		name := listedName(hdr.Name)
		if hdr.Typeflag != tar.TypeReg {
			return malformed(problem.Errorf("The backup data holds %s as something other than a file (type %q).", problem.Path(name), hdr.Typeflag).WithRemedy("Use an unmodified backup created by RestoreSafe."))
		}
		entry, action, err := decide(name)
		if err != nil {
			return err
		}
		if action == ActionSkip {
			if err := checkOffset(entry, name, start); err != nil {
				return err
			}
			if _, err := io.Copy(io.Discard, tr); err != nil {
				return problem.Errorf("%s can't be read from the backup: %w.", problem.Path(name), err)
			}
			continue
		}
		if entry == nil || entry.Type != manifest.TypeFile || entry.Path != name {
			return problem.Errorf("Internal error: the file list has no entry for %s.", problem.Path(name))
		}
		if r.done[entry.Path] {
			return malformed(problem.Errorf("The backup holds %s twice.", problem.Path(entry.Path)).WithRemedy("Use an unmodified backup created by RestoreSafe."))
		}
		if err := checkOffset(entry, name, start); err != nil {
			return err
		}
		if hdr.Size != entry.Size {
			return malformed(problem.Errorf("%s has %d bytes in the backup, but %d in the backup's file list.", problem.Path(entry.Path), hdr.Size, entry.Size).WithRemedy("Use an unmodified backup created by RestoreSafe."))
		}
		if err := r.extractFile(tr, entry); err != nil {
			return err
		}
		r.done[entry.Path] = true
	}
}

// malformed returns e, about content that decrypted well but doesn't have the
// form RestoreSafe writes, as an error that means damage: a fault in the
// memory of the PC that made the backup is enough for it.
func malformed(e *problem.Error) error {
	return e.WithCause(errors.Join(cryptox.ErrMalformed, e.Err))
}

// listedName returns the name of a TAR entry as the manifest has it. They
// differ only for a name with half of a surrogate pair in a backup made
// before such names were left out: the TAR entry kept it, JSON replaced each
// invalid byte with U+FFFD, as the conversion to runes does.
func listedName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	return string([]rune(name))
}

// blockSize is the TAR block size: every header starts at a multiple of it.
const blockSize = 512

// checkOffset checks that the TAR header of name, found at start, is where
// the manifest entry places it; an entry without an offset (a void entry)
// places nothing.
func checkOffset(e *manifest.Entry, name string, start int64) error {
	if e == nil || e.Offset == nil || *e.Offset == start {
		return nil
	}
	return malformed(problem.Errorf("%s starts at byte %d of the backup data, but at byte %d by the backup's file list.", problem.Path(name), start, *e.Offset).WithRemedy("Use an unmodified backup created by RestoreSafe."))
}

// checkZeroTail reads the rest of a data section after the end-of-archive
// marker, which may only be zero padding.
func (r *Restorer) checkZeroTail(rest io.Reader) error {
	for {
		n, err := rest.Read(r.buf)
		for _, b := range r.buf[:n] {
			if b != 0 {
				return malformed(problem.New("The backup data goes on after its end.").WithRemedy("Use an unmodified backup created by RestoreSafe."))
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return problem.Errorf("The end of the backup data can't be read: %w.", err)
		}
	}
}

// testHookRestoreWriter, nil outside tests, wraps the file a restore writes,
// so a test can make the destination fail like a full disk.
var testHookRestoreWriter func(f io.Writer) io.Writer

func (r *Restorer) extractFile(content io.Reader, e *manifest.Entry) error {
	hasher := sha256.New()
	// A name Windows can't create (a backup made before 2.2) is not
	// written, but its content is checked like any other (core spec 5.2.1).
	if r.verifyOnly || manifest.CheckWindowsName(e.Path) != nil {
		if _, err := io.CopyBuffer(hasher, content, r.buf); err != nil {
			return problem.Errorf("%s can't be read from the backup: %w.", problem.Path(e.Path), err)
		}
		return r.checkHash(e, hasher.Sum(nil))
	}

	p, err := r.targetPath(e.Path)
	if err != nil {
		return err
	}
	if err := checkNotReparsePoint(filepath.Dir(p)); err != nil {
		return err
	}
	if err := r.release(e.Path, p); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return cantCreate(p, err)
	}
	var out io.Writer = f
	if testHookRestoreWriter != nil {
		out = testHookRestoreWriter(f)
	}
	_, copyErr := io.CopyBuffer(io.MultiWriter(out, hasher), content, r.buf)
	var hashErr, timesErr error
	if copyErr == nil {
		copyErr = r.drive.File(f)
	}
	if copyErr == nil {
		hashErr = r.checkHash(e, hasher.Sum(nil))
	}
	if copyErr == nil && hashErr == nil {
		// On the handle that wrote the file, not by path after the close: a
		// second open and close per file cost about 7 % of a restore of small
		// files (refactoring 2.2 RF-144). The NAS keeps the times so set.
		timesErr = timesWith(p, func() error { return setHandleTimes(windows.Handle(f.Fd()), p, e.CreationTime, e.ModTime) })
	}
	closeErr := f.Close()
	err = nil
	switch {
	case copyErr != nil:
		err = problem.Errorf("%s can't be written: %w.", problem.Path(p), copyErr)
	case closeErr != nil:
		err = problem.Errorf("%s can't be written: %w.", problem.Path(p), closeErr)
	default:
		err = hashErr
	}
	if err != nil {
		// No file with wrong or missing content stays under its real name
		// (core spec 7.7).
		if rmErr := os.Remove(p); rmErr != nil {
			return problem.Errorf("%w. The incomplete file can't be deleted either: %w.", err, rmErr)
		}
		return err
	}
	r.finishMetadata(p, e, timesErr)
	return nil
}

// timesWith sets the times of the restored file or folder p with set, unless
// testHookSetMetadata stands for a destination that refuses them.
func timesWith(p string, set func() error) error {
	if testHookSetMetadata != nil {
		if err := testHookSetMetadata(p); err != nil {
			return err
		}
	}
	return set()
}

// finishMetadata sets the attributes of the restored file or folder p, whose
// times were set with the result timesErr (core spec 7.6). A destination that
// refuses either doesn't fail the restore: the content was checked already,
// and the failure is recorded for a warning per file (core spec 7.2).
func (r *Restorer) finishMetadata(p string, e *manifest.Entry, timesErr error) {
	err := timesErr
	if attrErr := setAttributes(p, e.Attributes); err == nil {
		err = attrErr
	}
	if err != nil {
		r.noMetadata = append(r.noMetadata, MetadataFailure{Path: e.Path, Err: err})
	}
}

func (r *Restorer) checkHash(e *manifest.Entry, sum []byte) error {
	if hex.EncodeToString(sum) != e.Hash {
		return problem.Errorf("The content of %s doesn't match its checksum.", problem.Path(e.Path)).WithRemedy("The backup is damaged; use another backup.").WithCause(cryptox.ErrCorrupted)
	}
	return nil
}

// Finish checks that every file of the target manifest was restored exactly
// once, then applies directory timestamps and attributes (deepest first,
// because writing files changes the parent directory's times), and flushes
// what is still in memory, so that a power cut can't take content from a
// restore that was reported as complete. It returns an error listing the
// missing files if the restore is incomplete.
func (r *Restorer) Finish() error {
	var missing []string
	for _, e := range r.target.Entries {
		if e.Type != manifest.TypeFile || (r.ownOnly && !e.HasContentInSet()) {
			continue
		}
		if !r.done[e.Path] {
			missing = append(missing, e.Path)
		}
	}
	if len(missing) > 0 {
		r.failures = missing
		return problem.Errorf("%d file(s) of the backup's file list are missing in its data, the first is %s.", len(missing), problem.Path(missing[0])).WithRemedy("The backup is damaged or incomplete; use another backup.").WithCause(cryptox.ErrCorrupted)
	}
	if r.verifyOnly {
		return nil
	}

	dirs := make([]manifest.Entry, 0)
	for _, e := range r.target.Entries {
		if e.Type == manifest.TypeDir {
			dirs = append(dirs, e)
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool {
		return strings.Count(dirs[i].Path, "/") > strings.Count(dirs[j].Path, "/")
	})
	for _, d := range dirs {
		if manifest.CheckWindowsName(d.Path) != nil {
			continue // not created
		}
		p, err := r.targetPath(d.Path)
		if err != nil {
			return err
		}
		r.finishMetadata(p, &d, timesWith(p, func() error { return setTimes(p, d.CreationTime, d.ModTime) }))
	}
	if err := r.drive.Finish(); err != nil {
		return problem.Errorf("The restored files can't be written completely to the drive of %s: %w.", problem.Path(r.destDir), err).WithRemedy("Check the drive and its connection, then restore again.")
	}
	return nil
}

// MissingFiles returns the files Finish reported as missing.
func (r *Restorer) MissingFiles() []string { return r.failures }

// MetadataFailures returns the files and folders that were restored, but
// whose times or attributes the destination refused, in the order they were
// restored.
func (r *Restorer) MetadataFailures() []MetadataFailure { return r.noMetadata }

// UnrestorableNames returns the files and folders of the restore point that
// a restore doesn't create because Windows can't create them under their
// names (core spec 5.2.1), each with why; a folder stands for its contents.
// Only backups made before 2.2 hold such names.
func UnrestorableNames(m *manifest.Manifest) (paths, reasons []string) {
	var folder string
	for _, e := range m.Entries {
		if e.Type == manifest.TypeSkipped || (folder != "" && strings.HasPrefix(e.Path, folder+"/")) {
			continue
		}
		err := manifest.CheckWindowsName(e.Path)
		if err == nil {
			continue
		}
		paths, reasons = append(paths, e.Path), append(reasons, err.Error())
		if e.Type == manifest.TypeDir {
			folder = e.Path
		}
	}
	return paths, reasons
}

// SkippedFiles returns the paths of files that could not be read during the
// backup and are therefore not part of the restore point.
func SkippedFiles(m *manifest.Manifest) []string {
	var out []string
	for _, e := range m.Entries {
		if e.Type == manifest.TypeSkipped {
			out = append(out, e.Path)
		}
	}
	return out
}

// StaleFiles returns the paths of files a differential could not read; the
// restore point holds their older version from the full backup.
func StaleFiles(m *manifest.Manifest) []string {
	var out []string
	for _, e := range m.Entries {
		if e.Stale {
			out = append(out, e.Path)
		}
	}
	return out
}
