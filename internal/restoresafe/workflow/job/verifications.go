package job

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
)

// Verifications are the newest verification results of the sets in a backup
// directory, from the facts of its logs (GUI spec 11.4). The facts aren't
// authenticated, so a good result leads to nothing but a display, and a
// failed one only to the careful choice: a full backup, and more backups kept
// (core spec 6.1, 9).
type Verifications struct {
	// Newest is the newest result by the name of its set.
	Newest map[string]logging.Fact
	// runs are the runs whose logs hold them.
	runs map[string]naming.BackupID
	// nonces maps the names of the sets to their FactNonce.
	nonces map[string]string
	// Unread are the names of the logs that couldn't be read, as when
	// another program has one open: they may name a damaged set.
	Unread []string
}

// NewVerifications returns the results about the sets infos, none yet.
func NewVerifications(infos []catalog.SetInfo) *Verifications {
	v := &Verifications{Newest: make(map[string]logging.Fact), runs: make(map[string]naming.BackupID), nonces: make(map[string]string)}
	for _, info := range infos {
		if info.Header != nil {
			v.nonces[info.Entry.String()] = info.Header.FactNonce()
		}
	}
	return v
}

// ReadVerifications reads the results from every log in backupDir. A log
// that can't be read is in Unread; it fails when the directory can't be read.
func ReadVerifications(backupDir string, infos []catalog.SetInfo) (*Verifications, error) {
	v := NewVerifications(infos)
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return nil, problem.Errorf("The logs in %s can't be read: %w.", problem.Path(backupDir), err).WithRemedy("Check that its drive is connected and that you may read it.")
	}
	for _, e := range entries {
		_, run, ok := naming.ParseLogFileName(e.Name())
		if !ok || e.IsDir() {
			continue
		}
		facts, err := logging.ReadFacts(filepath.Join(backupDir, e.Name()))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			v.Unread = append(v.Unread, e.Name())
		}
		v.Add(run, facts)
	}
	return v, nil
}

// Add adds the results in facts, from the log of run, without those of sets
// that couldn't be read.
func (v *Verifications) Add(run naming.BackupID, facts logging.RunFacts) {
	for set, fact := range facts.Verify {
		if fact.Unreadable || !v.Belongs(fact) {
			continue
		}
		if known, ok := v.Newest[set]; !ok || fact.Time.After(known.Time) {
			v.Newest[set], v.runs[set] = fact, run
		}
	}
}

// Belongs reports whether fact is about the set of its name that is in the
// backup directory now (GUI spec 11.4): a fact with a nonce only if the set
// has that nonce, so a differential deleted by hand doesn't lend its result
// to the next one, which gets its number; a fact without one (logs of 2.2
// and earlier) by its name.
func (v *Verifications) Belongs(fact logging.Fact) bool {
	if fact.Nonce == "" {
		return true
	}
	nonce, ok := v.nonces[fact.Set]
	return !ok || nonce == fact.Nonce
}

// Mark sets VerifyFailed of every set in infos whose newest result is a
// failure, and returns the runs whose logs say so.
func (v *Verifications) Mark(infos []catalog.SetInfo) []naming.BackupID {
	var runs []naming.BackupID
	for i := range infos {
		name := infos[i].Entry.String()
		infos[i].VerifyFailed = v.Newest[name].Result == logging.ResultFailed
		if infos[i].VerifyFailed {
			runs = append(runs, v.runs[name])
		}
	}
	return runs
}

// KeepResults writes the newest results that only the log of run holds into
// the logs of the runs that wrote their sets, before the log of run is
// deleted: that of a differential can be the only one that names its full
// backup as damaged (SF-113). infos are the sets in backupDir.
func (v *Verifications) KeepResults(backupDir string, infos []catalog.SetInfo, run naming.BackupID) error {
	for _, name := range v.Unread {
		if _, id, _ := naming.ParseLogFileName(name); id == run {
			return problem.Errorf("The log %s can't be read.", name)
		}
	}
	for _, info := range infos {
		name := info.Entry.String()
		if v.runs[name] != run {
			continue
		}
		if !info.Complete() {
			if v.Newest[name].Result == logging.ResultFailed {
				return problem.Errorf("It names %s as damaged, which is incomplete now.", name).WithRemedy("Put the missing files of that backup back or delete it, then delete the log again.")
			}
			continue
		}
		log, err := logging.NewLogger(naming.LogFileName(backupDir, info.Header.Date, naming.BackupID(info.Header.RunID)), "info")
		if err != nil {
			return err
		}
		fact := v.Newest[name]
		fact.At = fact.Time.UTC()
		log.Info("From the log of the run %s, which is deleted: the newest verification of %s", run, name)
		log.Fact(fact)
		if err := log.Close(); err != nil {
			return err
		}
	}
	return nil
}

// stamp returns the time of a new result: now, or after the results known of
// the sets entries. A clock that was ahead would otherwise let an old good
// result hide the damage found now.
func (v *Verifications) stamp(entries ...naming.BackupEntry) time.Time {
	at := time.Now().UTC()
	if v == nil {
		return at
	}
	for _, e := range entries {
		if known, ok := v.Newest[e.String()]; ok && !at.After(known.Time) {
			at = known.Time.UTC().Add(time.Second)
		}
	}
	return at
}

// RecordOK writes the result of a good verification of the set entry, whose
// header is h. base is the full backup of a differential that was read with
// it, nil for a full backup and when only the differential's own data was. v
// may be nil, for a set this run wrote.
func (v *Verifications) RecordOK(log *logging.Logger, entry naming.BackupEntry, h *container.Header, base *naming.BackupEntry) {
	fact := logging.Fact{Kind: logging.FactVerify, Result: logging.ResultOK, Set: entry.String(), Nonce: h.FactNonce(), At: v.stamp(entry)}
	if base != nil {
		fact.Whole, fact.At = true, v.stamp(entry, *base)
	}
	v.record(log, fact)
}

// record writes fact and remembers it for the next stamp.
func (v *Verifications) record(log *logging.Logger, fact logging.Fact) {
	log.Fact(fact)
	if v != nil && !fact.Unreadable {
		fact.Time = fact.At
		v.Newest[fact.Set] = fact
	}
}

// RecordDamage writes the result of a failed verification for the set entry,
// whose header is h, when err says that its data is damaged: the operation
// that came across it found what a verification finds. Any other err, such as
// a file in use or a destination that is full, says nothing about the backup.
func (v *Verifications) RecordDamage(log *logging.Logger, entry naming.BackupEntry, h *container.Header, err error) {
	if errors.Is(err, cryptox.ErrCorrupted) || errors.Is(err, cryptox.ErrMalformed) || errors.Is(err, container.ErrDrive) {
		v.RecordFailed(log, entry, h, err)
	}
}

// RecordFailed writes the result of a verification of the set entry, whose
// header is h (nil when it can't be read), that failed with err. v may be
// nil, as for RecordOK.
func (v *Verifications) RecordFailed(log *logging.Logger, entry naming.BackupEntry, h *container.Header, err error) {
	fact := logging.Fact{Kind: logging.FactVerify, Result: logging.ResultFailed, Set: entry.String(), Error: err.Error(), Unreadable: outOfReach(err), At: v.stamp(entry)}
	if h != nil {
		fact.Nonce = h.FactNonce()
	}
	v.record(log, fact)
}

// outOfReach reports whether err says that Windows couldn't read a set, as
// when a network drive is gone or another program has a file open. A drive
// that can't read its own data back is another matter: the set is damaged.
func outOfReach(err error) bool {
	return problem.SystemCode(err) != 0 && !errors.Is(err, container.ErrDrive)
}
