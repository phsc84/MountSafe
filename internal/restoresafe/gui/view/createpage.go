package view

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// FolderRow is one folder of the Folders card (GUI spec OV-3).
type FolderRow struct {
	Name, Path string
	// Date is the date of the newest backup.
	Date string
	// DateTip is the exact date and time.
	DateTip string
	// Next is the type of the next backup, NextReason why.
	Next, NextReason string
	// Problem replaces date and type for a folder that cannot be backed up.
	Problem string
	Tone    Tone
}

// FoldersCard lists the configured folders (GUI spec OV-3, OV-5).
type FoldersCard struct {
	Title string
	Rows  []FolderRow
	// Note tells of a newest backup that failed or was cancelled.
	Note     string
	NoteTone Tone
}

// SegmentKind is the kind of a storage bar segment.
type SegmentKind int

const (
	SegmentBackups SegmentKind = iota
	SegmentOther
	SegmentFree
)

// Segment is a part of the storage bar.
type Segment struct {
	Kind     SegmentKind
	Fraction float64
	Name     string // in the legend, with Size
	Size     string
	Tip      string // the exact size
}

// StorageCard is the backup directory and its space (GUI spec OV-4).
type StorageCard struct {
	Title    string
	Path     string
	Used     string
	Segments []Segment
	Estimate string
}

// KeysCard describes the keys (GUI spec OV-6).
type KeysCard struct {
	Title   string
	Methods string
	Details string
	Note    string
	Tone    Tone
	// YubiKey is whether the YubiKey is connected, "" when none is used.
	YubiKey     string
	YubiKeyTone Tone
	// Advice is to never reset the YubiKey, while one is used (YK-8):
	// information, since there is nothing to fix.
	Advice string
}

// CreatePage is everything the Create backup page shows.
type CreatePage struct {
	Title   string
	Hero    Hero
	Folders FoldersCard
	Storage StorageCard
	Keys    KeysCard
}

// CreatePageOf computes the Create backup page from the snapshot s (nil while the
// first check runs), the configuration and the time.
func CreatePageOf(s *health.Snapshot, cfg *config.Config, now time.Time) CreatePage {
	if s == nil {
		return CreatePage{Title: navCreate, Hero: Hero{Tone: ToneNeutral, Glyph: GlyphShield, Title: heroChecking, Primary: Button{Text: buttonBackUp, Action: ActionBackUp}}}
	}
	o := CreatePage{
		Title:   navCreate,
		Hero:    heroOf(s, cfg, now),
		Folders: foldersOf(s, now),
		Storage: storageOf(s),
		Keys:    keysOf(s, cfg),
	}
	return o
}

func folderCount(s *health.Snapshot) string {
	n := 0
	for _, f := range s.Folders {
		if !f.Skip {
			n++
		}
	}
	return plural(n, folderOne, folderMany)
}

func newestRun(s *health.Snapshot) *catalog.BackupRunSummary {
	if len(s.Runs) == 0 {
		return nil
	}
	return &s.Runs[0]
}

func foldersOf(s *health.Snapshot, now time.Time) FoldersCard {
	card := FoldersCard{Title: cardFolders}
	card.Note, card.NoteTone = lastRunNote(s, now)
	for _, f := range s.Folders {
		row := FolderRow{Name: f.BackupName, Path: Path(f.Resolved)}
		switch {
		case f.Err != nil:
			row.Problem, row.Tone = folderInvalid, ToneError
			if p := folderProblem(s, f.BackupName); p != nil && p.Code == interact.CodeSourceMissing {
				row.Problem = folderMissing
			}
		case f.Skip:
			row.Problem, row.Tone = folderDuplicate, ToneSecondary
		default:
			if f.Newest != nil {
				row.Date = When(f.Newest.Created(), now)
				row.DateTip = Exact(f.Newest.Created())
			} else {
				row.Date, row.Tone = folderNoBackup, ToneWarning
			}
			if f.Next != nil {
				row.Next = typeOf(f.Next.IsDiff())
				row.NextReason = f.Next.Reason
			}
		}
		card.Rows = append(card.Rows, row)
	}
	return card
}

func folderProblem(s *health.Snapshot, folder string) *health.Problem {
	for i := range s.Problems {
		if s.Problems[i].Folder == folder {
			return &s.Problems[i]
		}
	}
	return nil
}

func typeOf(diff bool) string {
	if diff {
		return typeDiff
	}
	return typeFull
}

func badgeOf(e naming.BackupEntry) Badge {
	if e.IsDiff() {
		return Badge{Kind: BadgeDiff, Text: fmt.Sprintf(badgeDiff, e.DiffNumber)}
	}
	return Badge{Kind: BadgeFull, Text: typeFull}
}

func storageOf(s *health.Snapshot) StorageCard {
	card := StorageCard{Title: cardStorage, Path: Path(s.BackupDir)}
	st := s.Storage
	if !st.Known || st.TotalBytes <= 0 {
		card.Used = storageUnknown
		return card
	}
	used := st.TotalBytes - st.FreeBytes
	other := max(used-st.BackupBytes, 0)
	total := float64(st.TotalBytes)
	card.Used = fmt.Sprintf(storageUsed, Size(used), Size(st.TotalBytes))
	card.Segments = []Segment{
		{Kind: SegmentBackups, Fraction: float64(st.BackupBytes) / total, Name: legendBackups, Size: Size(st.BackupBytes), Tip: ExactSize(st.BackupBytes)},
		{Kind: SegmentOther, Fraction: float64(other) / total, Name: legendOther, Size: Size(other), Tip: ExactSize(other)},
		{Kind: SegmentFree, Fraction: float64(st.FreeBytes) / total, Name: legendFree, Size: Size(st.FreeBytes), Tip: ExactSize(st.FreeBytes)},
	}
	if st.FullEstimate > 0 {
		card.Estimate = fmt.Sprintf(storageEstimate, Size(st.FullEstimate))
	}
	return card
}

// lastRunNote tells of the newest backup when it failed or was cancelled:
// the folders' dates don't show that.
func lastRunNote(s *health.Snapshot, now time.Time) (string, Tone) {
	run := newestRun(s)
	if run == nil {
		return laterRunNote(s, time.Time{}, now)
	}
	if facts, ok := s.Facts[run.RunID]; ok && facts.Backup != nil {
		switch facts.Backup.Result {
		case logging.ResultFailed:
			return fmt.Sprintf(laterFailed, When(run.Created, now)), ToneError
		case logging.ResultCancelled:
			return fmt.Sprintf(lastCancelled, When(run.Created, now)), ToneSecondary
		}
	}
	return laterRunNote(s, run.Created, now)
}

func keysOf(s *health.Snapshot, cfg *config.Config) KeysCard {
	k := s.Keys
	card := KeysCard{Title: cardKeys}
	if cfg.UseYubiKey() {
		card.Advice = keysNeverReset
	}
	switch {
	case k.YubiKeyConnected != nil && *k.YubiKeyConnected:
		card.YubiKey, card.YubiKeyTone = yubiKeyConnected, ToneSecondary
	case k.YubiKeyConnected != nil:
		card.YubiKey, card.YubiKeyTone = yubiKeyMissing, ToneInfo
	}
	if !k.Exists {
		// With a YubiKey, the note also tells how it gets set up: first,
		// as the keys it protects need it.
		card.Note, card.Tone = keysNone, ToneInfo
		if cfg.UseYubiKey() {
			card.Note = keysYubiKeySetup
		}
		return card
	}
	card.Methods = capitalize(k.Methods)
	details := []string{fmt.Sprintf(keysCreated, ShortDay(k.Created, s.Checked))}
	if k.RecoveryCode {
		details = append(details, keysRecovery)
	}
	card.Details = capitalize(strings.Join(details, " · "))
	if k.NewKeysReason != "" {
		card.Note, card.Tone = fmt.Sprintf(keysNewNeeded, k.NewKeysReason), ToneInfo
	} else if k.WeakMemory > 0 {
		card.Note, card.Tone = fmt.Sprintf(keysWeak, Size(int64(k.WeakMemory))), ToneInfo
	}
	return card
}

// capitalize makes the first letter upper case ("today, 09:12" at the start
// of a line).
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// laterRunNote tells of the newest backup when it is newer than the run
// with sets and failed or was cancelled before it wrote a set.
func laterRunNote(s *health.Snapshot, after time.Time, now time.Time) (string, Tone) {
	for _, l := range s.Logs {
		b := s.Facts[l.RunID].Backup
		if b == nil || !b.Time.After(after) {
			continue
		}
		switch b.Result {
		case logging.ResultFailed:
			return fmt.Sprintf(laterFailed, When(b.Time, now)), ToneError
		case logging.ResultCancelled:
			return fmt.Sprintf(laterCancelled, When(b.Time, now)), ToneSecondary
		}
	}
	return "", ToneNeutral
}

// cell is the folder's path, or its backup name when the path is unknown.
func (r FolderRow) cell() TableCell {
	if r.Path == "" {
		return TableCell{Text: r.Name}
	}
	return TableCell{Text: r.Path, Path: true}
}

// nameTip is the backup name when it differs from the folder's: the alias
// of a folder whose name another one has too.
func (r FolderRow) nameTip() string {
	if r.Path == "" || filepath.Base(r.Path) == r.Name {
		return ""
	}
	return fmt.Sprintf(tipBackupName, r.Name)
}

// Table is the Folders card as a table (GUI spec OV-3): each folder's newest
// backup and the type of the next. While a backup runs, states holds each
// folder's progress, and the table shows the type and state instead
// (BR-4).
func (c FoldersCard) Table(states map[string]FolderProgress) Table {
	if states != nil {
		t := Table{Name: c.Title, Columns: []Column{{Title: columnFolder, Fill: true}, {Title: PlanColumnType, Width: 80}, {Title: columnStatus, Width: 200}}}
		for _, r := range c.Rows {
			row := TableRow{Tip: joinTip(r.Path, r.nameTip()), Cells: []TableCell{r.cell()}}
			if s, ok := states[r.Name]; ok {
				b := s.Badge
				row.Cells = append(row.Cells, TableCell{Badge: &b}, TableCell{Text: s.Text, Tone: s.Tone})
			} else {
				// Not part of this backup.
				row.Cells = append(row.Cells, TableCell{}, TableCell{Text: r.Problem, Tone: r.Tone})
			}
			t.Rows = append(t.Rows, row)
		}
		return t
	}
	t := Table{Name: c.Title, Columns: []Column{{Title: columnFolder, Fill: true}, {Title: columnLastBackup, Width: 140}, {Title: columnNextBackup, Width: 100}}}
	for _, r := range c.Rows {
		last := r.Date
		if r.Problem != "" {
			last = r.Problem
		}
		reason := ""
		if r.NextReason != "" {
			reason = fmt.Sprintf(tipNextBackup, r.Next, r.NextReason)
		}
		t.Rows = append(t.Rows, TableRow{
			Tip:   joinTip(r.Path, r.nameTip(), r.DateTip, reason),
			Cells: []TableCell{r.cell(), {Text: last, Tone: r.Tone}, {Text: r.Next, Tone: ToneSecondary}},
		})
	}
	return t
}
