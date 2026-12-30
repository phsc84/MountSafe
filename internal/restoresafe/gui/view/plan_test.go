package view

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/scenario"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/backup"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
)

var planNow = time.Date(2026, 9, 30, 9, 0, 0, 0, time.Local)

func samplePlan() interact.BackupPlan {
	return interact.BackupPlan{
		BackupDir: `\\NAS\Backup`,
		Folders: []interact.FolderPlan{
			{Name: "Documents", Path: `C:\Docs`, Differential: true, DiffNumber: 4, BaseCreated: time.Date(2026, 9, 1, 20, 0, 0, 0, time.Local), EstimatedBytes: 200 << 20, AllBytes: 9 << 30},
			{Name: "Pictures", Path: `D:\Pics`, Reason: "last differential was 57% of the full backup (limit 50%)", EstimatedBytes: 54 << 30, AllBytes: 54 << 30},
			{Name: "Old", Path: `E:\Old`, Problem: "Source directory does not exist.", Remedy: "Connect the drive."},
			{Name: "Docs2", Path: `C:\Docs`, Skipped: true},
		},
		NeededBytes: 55 << 30, AllBytes: 63 << 30, FreeBytes: 370 << 30,
		Keys:        interact.KeyPlan{Password: true, YubiKey: true},
		VerifyAfter: true,
	}
}

func TestBackupPlanRowsAndLines(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{RetentionKeep: 3}
	v := BackupPlanOf(samplePlan(), nil, cfg, planNow)

	if v.Heading != `Back up 2 folders to \\NAS\Backup` || v.KeysNote != "" {
		t.Fatalf("heading %q, keys note %q", v.Heading, v.KeysNote)
	}
	docs, pics, old, dup := v.Rows[0], v.Rows[1], v.Rows[2], v.Rows[3]
	if docs.Badge == nil || docs.Badge.Text != "DIFF 4" || docs.Why != "Based on the full backup of 1 Sep" || docs.About != "200 MB" {
		t.Fatalf("differential row %+v", docs)
	}
	if pics.Badge == nil || pics.Badge.Text != "FULL" || !strings.HasPrefix(pics.Why, "Last differential was 57%") || pics.About != "54 GB" {
		t.Fatalf("full row %+v", pics)
	}
	if old.Badge != nil || old.Tone != ToneError || old.Why != "Source directory does not exist. Connect the drive." {
		t.Fatalf("problem row %+v", old)
	}
	if dup.Badge != nil || dup.Tone != ToneSecondary {
		t.Fatalf("duplicate row %+v", dup)
	}
	if v.Space.Text != "About 55 GB needed, up to 63 GB · 370 GB free" || v.Space.Tone != ToneSuccess {
		t.Fatalf("space %+v", v.Space)
	}
	if v.Unlock.Text != "One YubiKey touch, then your password" {
		t.Fatalf("unlock %q", v.Unlock.Text)
	}
	if v.Afterwards.Text != "Verify each new backup. Nothing is removed (keeps 3 chains per folder)." || v.RemovesLink != "" {
		t.Fatalf("afterwards %q", v.Afterwards.Text)
	}
	if v.Note == "" {
		t.Fatal("a differential needs the estimate note")
	}
	if v.Start == nil || v.Start.Enabled || v.Full != nil || v.NewKeys != nil || !v.Cancel.Enabled {
		t.Fatalf("before the question, Start waits: %+v %+v %+v", v.Start, v.Full, v.NewKeys)
	}
	checkWriting(t, v)
}

// TestBackupPlanSaysWhatTheBackupLeavesOutAndDownloads: links aren't
// backed up, and online-only cloud files are downloaded; the plan says both
// before the backup starts (core spec 6.4.1, RF-118).
func TestBackupPlanSaysWhatTheBackupLeavesOutAndDownloads(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	p.Folders[1].LeftOut, p.Folders[1].Online, p.Folders[1].OnlineBytes = 2, 7, 1300<<20
	p.Folders[0].LeftOut, p.Folders[0].Online, p.Folders[0].OnlineBytes = 1, 1, 5<<20
	v := BackupPlanOf(p, nil, &config.Config{}, planNow)
	want := "Based on the full backup of 1 Sep. 1 file (5.0 MB) is only in the cloud and is downloaded for the backup. 1 link isn't backed up"
	if v.Rows[0].Why != want {
		t.Fatalf("row %q\nwant %q", v.Rows[0].Why, want)
	}
	if !strings.HasSuffix(v.Rows[1].Why, ". 7 files (1.3 GB) are only in the cloud and are downloaded for the backup. 2 links aren't backed up") || v.Rows[1].Tone != ToneNeutral {
		t.Fatalf("row %+v", v.Rows[1])
	}
	checkWriting(t, v)
}

// TestBackupPlanSaysWhichNamesWindowsCantRestore: the backup leaves them
// out, and the row turns amber, since renaming them backs them up (core spec
// 5.2.1, RF-121).
func TestBackupPlanSaysWhichNamesWindowsCantRestore(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	p.Folders[0].BadNames = 1
	p.Folders[1].BadNames = 3
	v := BackupPlanOf(p, nil, &config.Config{}, planNow)
	if !strings.HasSuffix(v.Rows[0].Why, ". 1 file or folder isn't backed up: Windows can't restore its name. Rename it to back it up") || v.Rows[0].Tone != ToneWarning {
		t.Fatalf("row %+v", v.Rows[0])
	}
	if !strings.HasSuffix(v.Rows[1].Why, ". 3 files or folders aren't backed up: Windows can't restore their names. Rename them to back them up") || v.Rows[1].Tone != ToneWarning {
		t.Fatalf("row %+v", v.Rows[1])
	}
	checkWriting(t, v)
}

// Sockets, pipes and devices are left out with a warning (core spec 6.4.1,
// SF-99).
func TestBackupPlanSaysThatSpecialFilesAreLeftOut(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	p.Folders[0].Other, p.Folders[1].Other = 1, 3
	v := BackupPlanOf(p, nil, &config.Config{}, planNow)
	if !strings.HasSuffix(v.Rows[0].Why, ". 1 special file isn't backed up: a socket, pipe or device holds no data") || v.Rows[0].Tone != ToneWarning {
		t.Fatalf("row %+v", v.Rows[0])
	}
	if !strings.HasSuffix(v.Rows[1].Why, ". 3 special files aren't backed up: sockets, pipes and devices hold no data") || v.Rows[1].Tone != ToneWarning {
		t.Fatalf("row %+v", v.Rows[1])
	}
	checkWriting(t, v)
}

func TestBackupPlanButtons(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	v := BackupPlanOf(p, &interact.BackupStartOptions{OfferFull: true, OfferNewKeys: true}, nil, planNow)
	if v.Start == nil || !v.Start.Enabled || v.Full == nil || v.Full.Action != ActionFullBackup || v.NewKeys == nil {
		t.Fatalf("automatic plan: %+v %+v %+v", v.Start, v.Full, v.NewKeys)
	}
	v = BackupPlanOf(p, &interact.BackupStartOptions{OfferNewKeys: true, OfferAutomatic: true}, nil, planNow)
	if v.Full == nil || v.Full.Action != ActionAutomaticPlan || v.Full.Text != "&Back to plan" {
		t.Fatalf("after Full backup instead: %+v", v.Full)
	}

	p.Issues = []interact.Issue{
		{Status: interact.StatusError, Code: interact.CodeSpaceInsufficient, Text: "Not enough free space.", Remedy: "Free up space."},
		{Status: interact.StatusWarn, Text: "A warning."},
	}
	v = BackupPlanOf(p, &interact.BackupStartOptions{Blocked: true, OfferFull: true}, nil, planNow)
	if v.Start != nil || v.Full != nil {
		t.Fatalf("a blocked plan has no Start: %+v %+v", v.Start, v.Full)
	}
	if len(v.Issues) != 2 || v.Issues[0].Tone != ToneError || v.Issues[0].Text != "Not enough free space. Free up space." || v.Issues[1].Tone != ToneWarning {
		t.Fatalf("issues %+v", v.Issues)
	}
	if v.Space.Tone != ToneError {
		t.Fatalf("space %+v", v.Space)
	}
}

func TestBackupPlanNewKeysAndRemovals(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	p.Keys = interact.KeyPlan{New: true, NewKeysReason: "Recovery_code enabled in config.yaml", Password: true, YubiKey: true, RecoveryCode: true}
	p.VerifyAfter = false
	set := func(dir, chain string, diff int, created time.Time, size int64) catalog.SetInfo {
		e := naming.BackupEntry{DirectoryName: dir, ChainID: naming.BackupID(chain), Date: created.Format("2006-01-02"), DiffNumber: diff}
		info := catalog.SetInfo{Entry: e, SizeBytes: size, Header: &container.Header{CreatedUTC: created.UTC().Format(time.RFC3339)}}
		return info
	}
	jul := time.Date(2026, 7, 6, 20, 0, 0, 0, time.Local)
	p.Removes = []catalog.SetInfo{
		set("Pictures", "AAA001", 0, jul, 30<<30), set("Pictures", "AAA001", 1, jul, 6<<30), set("Pictures", "AAA001", 2, jul, 5<<30),
		set("Documents", "BBB002", 3, jul, 1<<30),
	}
	v := BackupPlanOf(p, nil, nil, planNow)
	// Creating keys is where the user learns what the logs reveal (core spec 10, RF-120).
	if v.KeysNote != "New keys will be created: recovery_code enabled in config.yaml. Every folder gets a full backup. The backups are encrypted, but their logs aren't: they name your folders and every file or link that wasn't backed up." {
		t.Fatalf("keys note %q", v.KeysNote)
	}
	if v.Unlock.Text != "New password, register your YubiKey (2 prompts), store a recovery code" {
		t.Fatalf("unlock %q", v.Unlock.Text)
	}
	if v.Afterwards.Text != "Remove 4 old backups (42 GB)." || v.RemovesLink == "" {
		t.Fatalf("afterwards %q", v.Afterwards.Text)
	}
	want := []string{"Pictures: full backup of 6 Jul and 2 differentials, 41 GB", "Documents: 1 differential, 1.0 GB"}
	if strings.Join(v.Removes, "|") != strings.Join(want, "|") {
		t.Fatalf("removes %q, want %q", v.Removes, want)
	}
	checkWriting(t, v)
}

// Keys keep the settings they were created with: the plan says so when
// config.yaml has others, unless it already calls the keys weaker.
func TestBackupPlanSaysWhichKeySettingsApply(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	p.Keys.Kept = &config.Argon2{Time: 2, MemoryMB: 4096, Threads: 4}
	v := BackupPlanOf(p, nil, nil, planNow)
	if v.KeysNote != "Your keys keep their own settings: 4.0 GB of memory, 2 passes, 4 threads. The argon2 settings in config.yaml count only for new keys." {
		t.Fatalf("keys note %q", v.KeysNote)
	}
	checkWriting(t, v)
	p.Keys.WeakMemory = 512 << 20
	if v = BackupPlanOf(p, nil, nil, planNow); !strings.HasPrefix(v.KeysNote, "Your keys use 512 MB of memory") {
		t.Fatalf("weak keys: note %q", v.KeysNote)
	}
}

func TestNewKeysConfirmNamesTheConfiguredLocks(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{AuthenticationMode: config.AuthModePasswordYubiKey, RecoveryCode: true}
	c := NewKeysConfirm(cfg)
	if !strings.Contains(c.Content, "locked with a new password, a new YubiKey registration and a new recovery code.") || c.Yes != "Create keys" {
		t.Fatalf("confirm %+v", c)
	}
	c = NewKeysConfirm(&config.Config{AuthenticationMode: config.AuthModePassword})
	if !strings.Contains(c.Content, "locked with a new password.") {
		t.Fatalf("password only: %q", c.Content)
	}
}

// TestBackupPlanOfARealPlan words the plan the workflow builds for the
// scenarios, so the view reads what the workflow fills in.
func TestBackupPlanOfARealPlan(t *testing.T) {
	t.Parallel()
	for _, c := range []scenario.Condition{scenario.Protected, scenario.Empty, scenario.SourceMissing, scenario.NewKeysNeeded} {
		t.Run(string(c), func(t *testing.T) {
			t.Parallel()
			sc := scenario.Build(t, c)
			ui := &interacttest.Script{Starts: []interact.BackupStart{interact.BackupCancel}}
			backup.Run(context.Background(), ui, sc.Config, "") //nolint:errcheck
			if len(ui.BackupPlans) == 0 {
				t.Fatal("no plan shown")
			}
			v := BackupPlanOf(ui.BackupPlans[0], &interact.BackupStartOptions{}, sc.Config, sc.Now)
			if len(v.Rows) == 0 || v.Unlock.Text == "" || v.Space.Text == "" || v.Afterwards.Text == "" {
				t.Fatalf("incomplete plan view: %+v", v)
			}
			for _, row := range v.Rows {
				if row.Badge == nil && row.Why == "" {
					t.Fatalf("row without type or reason: %+v", row)
				}
			}
			if (c == scenario.Empty || c == scenario.NewKeysNeeded) != strings.HasPrefix(v.KeysNote, "New keys will be created") {
				t.Fatalf("keys note %q", v.KeysNote)
			}
			if c == scenario.SourceMissing && v.Start != nil {
				t.Fatal("a missing folder blocks the backup")
			}
			checkWriting(t, v)
		})
	}
}

func TestIssueTextEndsTheMessageBeforeTheRemedy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in           error
		issue, first string
	}{
		{problem.New("Not enough space.").WithRemedy("Free up space."), "Not enough space. Free up space.", "Not enough space."},
		{problem.New("yaml: line 3: bad escape").WithRemedy("Check YAML syntax."), "yaml: line 3: bad escape. Check YAML syntax.", "yaml: line 3: bad escape."},
		{errors.New("No remedy here"), "No remedy here", "No remedy here"},
	} {
		if got := errorText(tc.in); got != tc.issue {
			t.Errorf("errorText(%q) = %q, want %q", tc.in, got, tc.issue)
		}
		if got := firstSentences(problem.Split(tc.in)); got != tc.first {
			t.Errorf("firstSentences(%q) = %q, want %q", tc.in, got, tc.first)
		}
	}
}

func TestSetDayWithoutHeader(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local)
	// An incomplete set has no header: its name gives the day, not 1 Jan 0001.
	info := catalog.SetInfo{Entry: naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-10-06"}}
	if got := setDay(info, now); got != ShortDay(time.Date(2026, 10, 6, 0, 0, 0, 0, time.Local), now) {
		t.Fatalf("day %q", got)
	}
}

// Core spec 6.4.2 (SF-7): how a folder overlaps another is information in
// its row, not a warning.
func TestPlanRowNotesAnOverlap(t *testing.T) {
	t.Parallel()
	f := interact.FolderPlan{Name: "Photos", Path: `D:\Docs\Photos`, Reason: "no complete full backup found", Note: `it lies inside D:\Docs and is backed up there too`}
	row := planRow(f, time.Now())
	if !strings.Contains(row.Why, `It lies inside D:\Docs and is backed up there too`) || row.Tone == ToneWarning {
		t.Fatalf("row %+v", row)
	}
}
