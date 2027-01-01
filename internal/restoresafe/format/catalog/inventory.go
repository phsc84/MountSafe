package catalog

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// CollectParts returns the part file paths of an entry, sorted by part number.
func CollectParts(backupDir string, entry naming.BackupEntry) ([]string, error) {
	all, err := listParts(backupDir)
	if err != nil {
		return nil, err
	}
	if all[entry] == nil {
		return []string{}, nil
	}
	return all[entry], nil
}

// listParts reads backupDir once and returns the part file paths of every
// set, sorted by part number.
func listParts(backupDir string) (map[naming.BackupEntry][]string, error) {
	des, err := os.ReadDir(backupDir)
	if err != nil {
		return nil, problem.Errorf("The backup directory %s can't be read: %w.", problem.Path(backupDir), err).WithRemedy("Check backup_directory in config.yaml, that its drive is connected, and that you may read it.")
	}

	type seqPath struct {
		seq  int
		path string
	}
	bySet := make(map[naming.BackupEntry][]seqPath)
	for _, de := range des {
		e, seq, ok := naming.ParsePartFileName(de.Name())
		if !ok {
			continue
		}
		bySet[e] = append(bySet[e], seqPath{seq, filepath.Join(backupDir, de.Name())})
	}

	all := make(map[naming.BackupEntry][]string, len(bySet))
	for e, parts := range bySet {
		sort.Slice(parts, func(i, j int) bool { return parts[i].seq < parts[j].seq })
		paths := make([]string, len(parts))
		for i, p := range parts {
			paths[i] = p.path
		}
		all[e] = paths
	}
	return all, nil
}

// SetInfo is the password-free inspection result of one backup set.
type SetInfo struct {
	Entry     naming.BackupEntry
	Parts     []string
	SizeBytes int64
	Header    *container.Header
	Trailer   container.Trailer
	// Err is set when the set is incomplete or invalid; Header is nil then.
	Err error
	// VerifyFailed is set when the newest verification of the set found an
	// error. Inventory doesn't know; job.Verifications reads it from the logs.
	VerifyFailed bool
}

// Complete reports whether the set passed every structural check.
func (s SetInfo) Complete() bool { return s.Err == nil && s.Header != nil }

// FutureMargin is how far a set may be dated after the current time before
// it counts as dated in the future (core spec 6.1.1): it absorbs time zones
// and small clock errors.
const FutureMargin = 24 * time.Hour

// InFuture reports whether the set is dated more than FutureMargin after now:
// the clock that wrote it was wrong. Such a set is neither the source of the
// keys nor a base, and retention neither ranks nor deletes it.
func (s SetInfo) InFuture(now time.Time) bool {
	return s.Header != nil && s.Created().After(now.Add(FutureMargin))
}

// Created returns the creation time from the header, or the zero time.
func (s SetInfo) Created() time.Time {
	if s.Header == nil {
		return time.Time{}
	}
	return s.Header.Created()
}

// OpenSet opens a backup set after checking part continuity and that the
// file names match the set header. The caller must Close the set.
func OpenSet(backupDir string, entry naming.BackupEntry) (*container.Set, error) {
	parts, err := CollectParts(backupDir, entry)
	if err != nil {
		return nil, err
	}
	return openParts(entry, parts)
}

// openParts is OpenSet for the part paths of entry.
func openParts(entry naming.BackupEntry, parts []string) (*container.Set, error) {
	if err := checkContinuity(parts); err != nil {
		return nil, err
	}
	set, err := container.Open(parts)
	if err != nil {
		return nil, err
	}
	if err := checkNameMatchesHeader(entry, set.Header); err != nil {
		set.Close() //nolint:errcheck
		return nil, err
	}
	return set, nil
}

// inspectParts opens and closes the set of the part paths of entry to report
// its status.
func inspectParts(entry naming.BackupEntry, parts []string) SetInfo {
	info := SetInfo{Entry: entry, Parts: parts}
	for _, p := range parts {
		if fi, err := os.Stat(p); err == nil {
			info.SizeBytes += fi.Size()
		}
	}
	set, err := openParts(entry, parts)
	if err != nil {
		info.Err = err
		return info
	}
	defer set.Close()
	info.Header = set.Header
	info.Trailer = set.Trailer
	return info
}

// Inventory inspects every backup set in backupDir, newest first. It reads
// the directory once, not once per set.
func Inventory(backupDir string) ([]SetInfo, error) {
	all, err := listParts(backupDir)
	if err != nil {
		return nil, err
	}
	infos := make([]SetInfo, 0, len(all))
	for e, parts := range all {
		infos = append(infos, inspectParts(e, parts))
	}
	sortNewestFirst(infos)
	return infos, nil
}

func sortNewestFirst(infos []SetInfo) {
	sort.SliceStable(infos, func(i, j int) bool {
		ti, tj := infos[i].Created(), infos[j].Created()
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		if infos[i].Entry.Date != infos[j].Entry.Date {
			return infos[i].Entry.Date > infos[j].Entry.Date
		}
		return infos[i].Entry.String() < infos[j].Entry.String()
	})
}

// BaseOf returns the full backup of a differential's chain, or an error that
// explains why it cannot be used. infos is the inventory.
func BaseOf(infos []SetInfo, diff naming.BackupEntry) (*SetInfo, error) {
	for i := range infos {
		info := &infos[i]
		if info.Entry.IsDiff() || info.Entry.DirectoryName != diff.DirectoryName || info.Entry.ChainID != diff.ChainID {
			continue
		}
		if !info.Complete() {
			return nil, problem.Errorf("The full backup %s, which %s needs, can't be used: %w.", info.Entry.String(), diff.String(), info.Err)
		}
		return info, nil
	}
	return nil, problem.Errorf("%s can't be restored: its full backup is missing.", diff.String()).WithRemedy(fmt.Sprintf("Put its files, [%s]_%s_*_FULL-*.enc, back into the backup directory.", diff.DirectoryName, diff.ChainID))
}

// KeySetMismatch returns why ks no longer matches the configuration (so the
// next backup must create new keys), or "" when it matches. recovery_code is
// compared only without a YubiKey: with one, new keys always get a recovery
// code.
func KeySetMismatch(cfg *config.Config, ks *container.KeySet) string {
	switch {
	case ks.AuthMode != cfg.AuthenticationMode:
		return "authentication_mode changed in config.yaml"
	case cfg.UseYubiKey():
	case cfg.RecoveryCode && !ks.HasSlotType(container.SlotRecovery):
		return "recovery_code enabled in config.yaml"
	case !cfg.RecoveryCode && ks.HasSlotType(container.SlotRecovery):
		return "recovery_code disabled in config.yaml"
	}
	return ""
}

// CurrentKeySet returns the key set of the newest complete set that isn't
// dated in the future, or nil when the backup directory holds no such
// RestoreSafe 2 backup. infos must be sorted newest first (as returned by
// Inventory).
func CurrentKeySet(infos []SetInfo, now time.Time) *container.KeySet {
	if src := KeySource(infos, now); src != nil {
		ks := src.Header.KeySet
		return &ks
	}
	return nil
}

// KeySource returns the set CurrentKeySet reads the key set from, or nil.
func KeySource(infos []SetInfo, now time.Time) *SetInfo {
	for i := range infos {
		if infos[i].Complete() && !infos[i].InFuture(now) {
			return &infos[i]
		}
	}
	return nil
}

func checkContinuity(parts []string) error {
	if len(parts) == 0 {
		return problem.New("The files of the backup are missing.").WithRemedy("Put its .enc files back into the backup directory.")
	}
	var missing []int
	next := 1
	for _, p := range parts {
		_, seq, _ := naming.ParsePartFileName(filepath.Base(p))
		for ; next < seq; next++ {
			missing = append(missing, next)
		}
		next = seq + 1
	}
	if len(missing) > 0 {
		return missingPartsErr(missing)
	}
	return nil
}

// ErrMissingParts marks a set with gaps in its part files: parts before the
// last one present are missing.
type ErrMissingParts struct {
	// Parts are the numbers of the missing parts, ascending.
	Parts []int
}

func (e *ErrMissingParts) Error() string {
	if len(e.Parts) == 1 {
		return fmt.Sprintf("Part file %03d is missing", e.Parts[0])
	}
	return fmt.Sprintf("%d part files are missing (%03d to %03d)", len(e.Parts), e.Parts[0], e.Parts[len(e.Parts)-1])
}

// missingPartsErr returns the error of a set with missing parts, with what
// the user does about it; errors.As finds the *ErrMissingParts in it.
func missingPartsErr(parts []int) error {
	remedy := "Put the missing .enc files back, or create a new backup."
	if len(parts) == 1 {
		remedy = "Put the missing .enc file back, or create a new backup."
	}
	return problem.Errorf("%w.", &ErrMissingParts{Parts: parts}).WithRemedy(remedy)
}

// ErrNameMismatch marks a set whose file names don't match its header: the
// files were renamed.
type ErrNameMismatch struct{ msg string }

func (e *ErrNameMismatch) Error() string { return e.msg }

// Fault says why a set can't be used.
type Fault int

const (
	// FaultNone: the set is complete.
	FaultNone Fault = iota
	// FaultIncomplete: an interrupted backup or a missing last part.
	FaultIncomplete
	// FaultMissingParts: parts before the last one present are missing.
	FaultMissingParts
	// FaultRenamed: the file names don't match the header.
	FaultRenamed
	// FaultUnreadable: a part file can't be opened or read.
	FaultUnreadable
	// FaultDamaged: the content is invalid (header, sections).
	FaultDamaged
)

// FaultOf classifies the error of a SetInfo.
func FaultOf(err error) Fault {
	var missing *ErrMissingParts
	var renamed *ErrNameMismatch
	var pathErr *fs.PathError
	switch {
	case err == nil:
		return FaultNone
	case IsIncomplete(err):
		return FaultIncomplete
	case errors.As(err, &missing):
		return FaultMissingParts
	case errors.As(err, &renamed):
		return FaultRenamed
	case errors.As(err, &pathErr):
		return FaultUnreadable
	}
	return FaultDamaged
}

// MissingParts returns the numbers of the missing parts that err reports,
// nil when it isn't about missing parts.
func MissingParts(err error) []int {
	var missing *ErrMissingParts
	if errors.As(err, &missing) {
		return missing.Parts
	}
	return nil
}

func checkNameMatchesHeader(entry naming.BackupEntry, h *container.Header) error {
	if h.DirectoryName != entry.DirectoryName || h.ChainID != string(entry.ChainID) || h.Date != entry.Date || h.DiffNumber != entry.DiffNumber || h.IsDiff() != entry.IsDiff() {
		return problem.Errorf("%w.", &ErrNameMismatch{msg: fmt.Sprintf("The files of the backup were renamed (it is %s_%s_%s, %s)", h.DirectoryName, h.ChainID, h.Date, h.SetType)}).WithRemedy("Give the files their original names again.")
	}
	return nil
}

// IsIncomplete reports whether err marks an incomplete set (interrupted
// backup or missing parts), as opposed to an unreadable or invalid one.
func IsIncomplete(err error) bool {
	var inc *container.ErrIncomplete
	return errors.As(err, &inc)
}

// ListTempParts returns the names of RestoreSafe part files still carrying
// the temporary suffix (left behind by an interrupted backup).
func ListTempParts(backupDir string) ([]string, error) {
	des, err := os.ReadDir(backupDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		if _, _, ok := naming.ParseTempPartFileName(de.Name()); ok {
			out = append(out, de.Name())
		}
	}
	return out, nil
}

// ListLegacyFiles returns the names of RestoreSafe 1.x backup files.
func ListLegacyFiles(backupDir string) ([]string, error) {
	des, err := os.ReadDir(backupDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, de := range des {
		if !de.IsDir() && naming.IsLegacyBackupFileName(de.Name()) {
			out = append(out, de.Name())
		}
	}
	return out, nil
}
