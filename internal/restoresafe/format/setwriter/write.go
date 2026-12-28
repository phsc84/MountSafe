// Package setwriter writes complete backup sets: it connects the TAR producer
// (package archive), the container writer (package container), and the split
// writer, and makes a set appear under its final file names only once it is
// complete.
package setwriter

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/archive"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// Base describes the full backup a differential is based on.
type Base struct {
	Header         *container.Header
	Manifest       *manifest.Manifest
	ManifestSHA256 string
}

// Params describes one backup set to write.
type Params struct {
	SourceDir   string
	ExcludeDirs []string
	// Exclude holds the configured exclude patterns; nil excludes nothing.
	Exclude *config.ExcludeMatcher
	// SkipUnreadable skips unreadable files instead of aborting.
	SkipUnreadable bool
	// OnSkip is called for every skipped file or directory; stale marks a
	// differential entry that keeps the full backup's older version.
	OnSkip func(rel, reason string, stale bool)
	// OnLeftOut is called for every link or other entry the walk leaves out
	// (archive.BuildOptions.OnLeftOut).
	OnLeftOut func(rel, what string)
	// OutputDir is the backup directory that receives the part files.
	OutputDir string
	// Entry names the set. For a differential, Entry.ChainID is the base's
	// chain ID and Entry.DiffNumber the new differential number.
	Entry naming.BackupEntry
	// Base makes the set a differential of that full backup; nil writes a
	// full backup.
	Base   *Base
	RunID  naming.BackupID
	KeySet container.KeySet
	Master []byte
	// SplitSizeBytes is the maximum part size.
	SplitSizeBytes int64
	// SyncParts flushes each part to disk before it is closed.
	SyncParts    bool
	OnPartOpened func(seq int, path string)
	Counters     fsx.StreamCounters
	// Progress receives the source bytes handled so far (see
	// archive.BuildOptions.Progress); may be nil.
	Progress *atomic.Int64
}

// Result describes a written set.
type Result struct {
	// Parts are the final part paths in order.
	Parts []string
	// Header is the header of the new set.
	Header   *container.Header
	Manifest manifest.Footer
	Stats    archive.BuildStats
}

// errWriteStopped ends the reading of the source once the backup can't be
// written any more.
var errWriteStopped = errors.New("the backup can't be written any more")

// Write writes a full backup of p.SourceDir, or a differential when p.Base
// is set. Parts are written with the temporary suffix and renamed to their
// final names only after the trailer is on disk, so an interrupted backup
// never looks like a complete set. On error, all parts written so far are
// removed; a cancelled ctx is such an error, matching the context's.
func Write(ctx context.Context, p Params) (*Result, error) {
	h, err := newHeader(p)
	if err != nil {
		return nil, err
	}
	sw := newPartWriter(p)
	bw := bufio.NewWriterSize(sw, container.SplitWriteBufferSize)
	mb := manifest.NewBuilder(manifest.Header{
		SetType:       h.SetType,
		ChainID:       string(p.Entry.ChainID),
		DiffNumber:    p.Entry.DiffNumber,
		DirectoryName: p.Entry.DirectoryName,
		SourcePath:    toSlash(p.SourceDir),
		Exclude:       p.Exclude.Patterns(),
	})

	var stats archive.BuildStats
	pr, pw := io.Pipe()
	tarErrCh := make(chan error, 1)
	go func() {
		err := archive.BuildTar(ctx, pw, buildOptions(p, &stats), mb)
		pw.CloseWithError(err) //nolint:errcheck
		tarErrCh <- err
	}()

	var dataIn io.Reader = pr
	if p.Counters.In != nil {
		dataIn = &fsx.CountingReader{R: pr, Total: p.Counters.In}
	}
	var out io.Writer = bw
	if p.Counters.Out != nil {
		out = &fsx.CountingWriter{W: bw, Total: p.Counters.Out, Calls: p.Counters.Calls}
	}

	tarDone := false
	var tarErr error
	trailer, writeErr := container.Write(out, h, p.Master, p.SplitSizeBytes, dataIn, func(w io.Writer) error {
		tarErr = <-tarErrCh
		tarDone = true
		if tarErr != nil {
			return tarErr
		}
		return mb.Encode(w)
	})
	pr.CloseWithError(errWriteStopped) //nolint:errcheck
	if !tarDone {
		tarErr = <-tarErrCh
	}

	flushErr := bw.Flush()
	closeErr := sw.Close()
	tempParts := sw.Paths()

	if errors.Is(tarErr, errWriteStopped) && writeErr != nil {
		tarErr = nil // it only followed from writeErr, the cause
	}
	if err := firstError(tarErr, writeErr, flushErr, closeErr); err != nil {
		removeAll(tempParts)
		return nil, err
	}
	if len(tempParts) != trailer.PartCount {
		removeAll(tempParts)
		return nil, fmt.Errorf("Internal error: wrote %d part(s), trailer expects %d.", len(tempParts), trailer.PartCount)
	}

	finalParts, err := FinalizeParts(tempParts)
	if err != nil {
		return nil, err
	}
	if p.SyncParts {
		// Before retention deletes an older backup (core spec 4.7).
		if err := flushNames(p.OutputDir, finalParts); err != nil {
			return nil, problem.Errorf("The names of the finished backup files can't be written to the drive of %s: %w.", problem.Path(p.OutputDir), err).WithRemedy("Check the drive and its connection, then start the backup again.")
		}
	}
	return &Result{Parts: finalParts, Header: h, Manifest: mb.Footer(), Stats: stats}, nil
}

// flushNames brings the names of the renamed parts to the drive of dir;
// tests replace it.
var flushNames = func(dir string, parts []string) error { return fsx.NewFlusher(dir).Renamed(parts) }

// newHeader returns the header of the backup p describes, and refuses a
// differential that doesn't belong to its base.
func newHeader(p Params) (*container.Header, error) {
	setType := manifest.SetTypeFull
	if p.Base != nil {
		setType = manifest.SetTypeDiff
		if p.Entry.DiffNumber < 1 || p.Base.Header.ChainID != string(p.Entry.ChainID) || p.Base.Header.DirectoryName != p.Entry.DirectoryName {
			return nil, fmt.Errorf("Internal error: differential %s does not match its base %s_%s.", p.Entry.String(), p.Base.Header.DirectoryName, p.Base.Header.ChainID)
		}
	} else if p.Entry.DiffNumber != 0 {
		return nil, fmt.Errorf("Internal error: differential %s has no base.", p.Entry.String())
	}
	h, err := container.NewHeader(setType, string(p.Entry.ChainID), string(p.RunID), p.Entry.DirectoryName, p.Entry.Date, p.KeySet)
	if err != nil {
		return nil, err
	}
	if p.Base != nil {
		h.DiffNumber = p.Entry.DiffNumber
		h.BaseDate = p.Base.Header.Date
		h.BaseManifestSHA256 = p.Base.ManifestSHA256
	}
	return h, nil
}

// newPartWriter returns the writer of the parts, under their temporary names.
func newPartWriter(p Params) *container.Writer {
	sw := container.NewWriter(func(seq int) string {
		return naming.PartFileName(p.OutputDir, p.Entry, seq) + naming.TempSuffix
	}, p.SplitSizeBytes)
	sw.SetSyncOnClose(p.SyncParts)
	if p.OnPartOpened != nil {
		sw.SetPartOpenedHook(func(seq int, path string) {
			p.OnPartOpened(seq, strings.TrimSuffix(path, naming.TempSuffix))
		})
	}
	return sw
}

func buildOptions(p Params, stats *archive.BuildStats) archive.BuildOptions {
	o := archive.BuildOptions{
		SourceDir:      p.SourceDir,
		ExcludeDirs:    p.ExcludeDirs,
		Exclude:        p.Exclude,
		SkipUnreadable: p.SkipUnreadable,
		OnSkip:         p.OnSkip,
		OnLeftOut:      p.OnLeftOut,
		Stats:          stats,
		Progress:       p.Progress,
	}
	if p.Base != nil {
		o.Base, o.BaseTime = p.Base.Manifest, p.Base.Header.Created()
	}
	return o
}

// FinalizeParts renames temporary parts to their final names in ascending
// order. On error, the parts not yet renamed keep their temporary names and
// the set is reported as incomplete by the catalog.
func FinalizeParts(tempParts []string) ([]string, error) {
	final := make([]string, len(tempParts))
	for i, tmp := range tempParts {
		dst := strings.TrimSuffix(tmp, naming.TempSuffix)
		if dst == tmp {
			return nil, problem.Errorf("Internal error: the part %s has no temporary name.", problem.Path(tmp))
		}
		if _, err := os.Stat(dst); err == nil {
			return nil, problem.Errorf("The backup file %s already exists.", problem.Path(dst)).WithRemedy("Delete or rename it, then start the backup again.")
		}
		if err := fsx.RenameWhenFree(tmp, dst); err != nil {
			return nil, problem.Errorf("The finished backup file can't get its name %s: %w.", problem.Path(dst), err).WithRemedy("Check that you may write to the backup directory.")
		}
		final[i] = dst
	}
	return final, nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func removeAll(paths []string) {
	for _, p := range paths {
		_ = os.Remove(p)
	}
}

func toSlash(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}
