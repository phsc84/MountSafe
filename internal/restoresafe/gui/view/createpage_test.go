package view

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/scenario"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/health"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

func createPageOf(t *testing.T, c scenario.Condition) (CreatePage, *health.Snapshot) {
	t.Helper()
	sc := scenario.Build(t, c)
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	return CreatePageOf(&s, sc.Config, sc.Now), &s
}

// TestCreatePageHeroOfEveryScenario covers GUI spec OV-1 and figure 5.3.
func TestCreatePageHeroOfEveryScenario(t *testing.T) {
	t.Parallel()
	cases := []struct {
		condition scenario.Condition
		tone      Tone
		title     string // a part of the title
		primary   Action
		secondary Action
	}{
		{scenario.Protected, ToneSuccess, "Your folders are protected", ActionBackUp, ActionNone},
		{scenario.Empty, ToneNeutral, "Create your first backup", ActionBackUp, ActionNone},
		{scenario.Overdue, ToneWarning, "days old", ActionBackUp, ActionNone},
		{scenario.SkippedFiles, ToneWarning, "2 files in Docs weren't backed up", ActionBackUp, ActionNone},
		// Restore backup lists the problems of existing backups; they don't
		// keep a new backup from running.
		{scenario.BaseMissing, ToneNeutral, "Ready to back up", ActionBackUp, ActionNone},
		{scenario.SourceMissing, ToneError, "can't be found", ActionCheckAgain, ActionEditConfig},
		{scenario.BackupDirUnreachable, ToneError, "isn't reachable", ActionCheckAgain, ActionNone},
		{scenario.IncompleteNewest, ToneNeutral, "Ready to back up", ActionBackUp, ActionNone},
		{scenario.VerifyFailed, ToneError, "A backup of Docs is damaged", ActionBackUp, ActionNone},
		{scenario.Argon2NotAdvised, ToneWarning, "should be changed", ActionBackUp, ActionEditConfig},
		{scenario.Argon2OutOfRange, ToneWarning, "outside its limits", ActionBackUp, ActionEditConfig},
		{scenario.ConfigAdjusted, ToneWarning, "changed for safety", ActionBackUp, ActionEditConfig},
		{scenario.NewKeysNeeded, ToneSuccess, "Your folders are protected", ActionBackUp, ActionNone},
		{scenario.Legacy1x, ToneSuccess, "Your folders are protected", ActionBackUp, ActionNone},
		{scenario.LeftoverTmp, ToneSuccess, "Your folders are protected", ActionBackUp, ActionNone},
		{scenario.FolderNotBackedUp, ToneWarning, "Music has no backup yet", ActionBackUp, ActionNone},
	}
	if len(cases) != len(scenario.All) {
		t.Fatalf("%d cases for %d scenarios", len(cases), len(scenario.All))
	}
	for _, tc := range cases {
		t.Run(string(tc.condition), func(t *testing.T) {
			t.Parallel()
			o, _ := createPageOf(t, tc.condition)
			h := o.Hero
			if h.Tone != tc.tone || !strings.Contains(h.Title, tc.title) || h.Primary.Action != tc.primary {
				t.Fatalf("hero %+v, want tone %d, title with %q, primary %d", h, tc.tone, tc.title, tc.primary)
			}
			if (h.Secondary == nil) != (tc.secondary == ActionNone) || (h.Secondary != nil && h.Secondary.Action != tc.secondary) {
				t.Fatalf("secondary %+v, want %d", h.Secondary, tc.secondary)
			}
			if h.Line == "" && tc.condition != scenario.Empty {
				t.Fatalf("the hero needs its facts: %+v", h)
			}
			if h.TitleIsPath != (tc.condition == scenario.SourceMissing) {
				t.Fatalf("TitleIsPath = %v for the title %q", h.TitleIsPath, h.Title)
			}
			checkWriting(t, o)
		})
	}
}

func TestCreatePageCardsWhenProtected(t *testing.T) {
	t.Parallel()
	o, s := createPageOf(t, scenario.Protected)

	if o.Title != "Create backup" || o.Folders.Title != "Folders to back up" || len(o.Folders.Rows) != 2 || o.Folders.Note != "" {
		t.Fatalf("folders: %+v", o.Folders)
	}
	for _, row := range o.Folders.Rows {
		if !strings.HasPrefix(row.Date, "today, ") || row.DateTip == "" || row.Next != "DIFF" || row.NextReason == "" || row.Problem != "" {
			t.Fatalf("folder row: %+v", row)
		}
	}

	st := o.Storage
	if st.Path != s.BackupDir || !strings.Contains(st.Used, " of ") || len(st.Segments) != 3 || !strings.HasPrefix(st.Estimate, "A full backup of all folders needs about ") {
		t.Fatalf("storage: %+v", st)
	}
	sum := 0.0
	for _, seg := range st.Segments {
		sum += seg.Fraction
		if seg.Name == "" || seg.Size == "" || seg.Tip == "" {
			t.Fatalf("legend: %+v", seg)
		}
	}
	if sum < 0.99 || sum > 1.01 {
		t.Fatalf("the segments must fill the bar: %.3f", sum)
	}

	k := o.Keys
	if k.Methods != "Password only" || !strings.HasPrefix(k.Details, "Created ") {
		t.Fatalf("keys: %+v", k)
	}
}

func TestCreatePageCardsShowProblems(t *testing.T) {
	t.Parallel()
	o, _ := createPageOf(t, scenario.SourceMissing)
	if row := o.Folders.Rows[1]; row.Name != "Pics" || row.Problem != "Can't be found" || row.Tone != ToneError || row.Date != "" {
		t.Fatalf("missing folder row: %+v", row)
	}

	o, s := createPageOf(t, scenario.BaseMissing)
	if h := problemHero(s.Problems[0], s, nil, s.Checked, Button{}); !strings.HasPrefix(h.Line, "Its full backup (chain ") {
		t.Fatalf("one backup takes Its: %q", h.Line)
	}
	diff := o.Folders.Rows[0]
	if diff.Date == "" || diff.Next != "FULL" {
		t.Fatalf("a folder whose newest backup is a differential: %+v", diff)
	}

	o, _ = createPageOf(t, scenario.Empty)
	if o.Folders.Rows[0].Date != "no backup yet" || o.Folders.Rows[0].Tone != ToneWarning || o.Folders.Note != "" || o.Keys.Note != "Your first backup creates your keys." {
		t.Fatalf("empty: %+v %+v", o.Folders, o.Keys)
	}
	if o.Hero.Line != "" {
		t.Fatalf("empty hero: %+v", o.Hero)
	}

	o, _ = createPageOf(t, scenario.NewKeysNeeded)
	if !strings.HasPrefix(o.Keys.Note, "Your next backup creates new keys: ") || o.Keys.Tone != ToneInfo {
		t.Fatalf("new keys: %+v", o.Keys)
	}

	o, _ = createPageOf(t, scenario.FolderNotBackedUp)
	if row := o.Folders.Rows[2]; row.Date != "no backup yet" || row.Tone != ToneWarning || row.Next != "FULL" {
		t.Fatalf("a new folder: %+v", row)
	}

	o, _ = createPageOf(t, scenario.BackupDirUnreachable)
	if o.Storage.Used != "Free space unknown" || o.Storage.Segments != nil {
		t.Fatalf("unreachable: %+v", o.Storage)
	}
	if o.Hero.Primary.Action != ActionCheckAgain {
		t.Fatalf("Check again fixes it: %+v", o.Hero)
	}
}

func TestCreatePageWhileChecking(t *testing.T) {
	t.Parallel()
	o := CreatePageOf(nil, nil, scenario.Build(t, scenario.Empty).Now)
	if o.Hero.Title != "Checking your backups…" || o.Hero.Primary.Enabled {
		t.Fatalf("before the first snapshot: %+v", o.Hero)
	}
}

// TestEveryProblemHasWords keeps raw codes out of the hero.
// KDF spec 5.1: the hero names the setting, and weak keys are offered
// stronger ones only when the configuration would give them.
func TestArgon2SettingsAndWeakKeys(t *testing.T) {
	t.Parallel()
	o, _ := createPageOf(t, scenario.Argon2NotAdvised)
	if want := "argon2.memory_mb is 512; new keys should use at least 4096. It matters only when new keys are created."; o.Hero.Line != want {
		t.Errorf("hero line %q", o.Hero.Line)
	}
	if o.Keys.Note != "" {
		t.Errorf("new keys would be as weak, so they aren't offered: %q", o.Keys.Note)
	}
	// The keys of the scenarios use 64 MB.
	o, _ = createPageOf(t, scenario.Protected)
	if !strings.Contains(o.Keys.Note, "64 MB") || !strings.Contains(o.Keys.Note, "New keys + full backup") || o.Keys.Tone != ToneInfo {
		t.Errorf("weak keys: %q", o.Keys.Note)
	}
	if o.Hero.Tone != ToneSuccess {
		t.Errorf("weak keys still protect: %+v", o.Hero)
	}
	checkWriting(t, o)
}

func TestEveryProblemHasWords(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	for _, code := range []interact.Code{
		interact.CodeConfigInvalid, interact.CodeBackupDirUnreachable, interact.CodeBackupDirNotWritable,
		interact.CodeSourceMissing, interact.CodeSourceInvalid, interact.CodeBaseMissing, interact.CodeSetIncomplete,
		interact.CodeVerifyFailed, interact.CodeOverdue, interact.CodeFolderNotBackedUp, interact.CodeSkippedFiles,
		interact.CodeIncompleteNewest, interact.CodeIncompleteOlder, interact.CodeSetFutureDate, interact.CodeSpaceLow, interact.CodeArgon2NotAdvised, interact.CodeArgon2OutOfRange, interact.CodeConfigAdjusted, interact.CodeYubiKeysConnected,
	} {
		cfg := *sc.Config
		cfg.Adjusted = []config.Adjustment{{Key: "retention_keep", Value: 1, Used: 2}}
		h := problemHero(health.Problem{Code: code, Folder: "Docs", Path: "C:/Docs", Count: 2}, &s, &cfg, sc.Now, Button{Action: ActionBackUp})
		if h.Title == string(code) || h.Title == "" || h.Line == "" || h.Primary.Action == ActionNone {
			t.Fatalf("%s has no words: %+v", code, h)
		}
	}
}

func TestOverdueHeroNamesTheFolder(t *testing.T) {
	t.Parallel()
	sc := scenario.Build(t, scenario.Protected)
	s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
	for folder, want := range map[string]string{"": "Your last backup is 9 days old", "Docs": "The last backup of Docs is 9 days old"} {
		h := problemHero(health.Problem{Code: interact.CodeOverdue, Folder: folder, Count: 9}, &s, sc.Config, sc.Now, Button{Action: ActionBackUp})
		if h.Title != want || h.Primary.Action != ActionBackUp {
			t.Errorf("%q: %+v", folder, h)
		}
	}
}

// checkWriting checks the writing rules of GUI spec 3.6 on every text of v.
func checkWriting(t *testing.T, v any) {
	t.Helper()
	var walk func(reflect.Value)
	walk = func(r reflect.Value) {
		switch r.Kind() {
		case reflect.String:
			s := r.String()
			lower := strings.ToLower(s)
			for _, bad := range []string{"!", "successfully", "please", "remedy:", "error:", "%!", `:\\`, "failed to", "cannot "} {
				if strings.Contains(lower, bad) {
					t.Errorf("text %q contains %q", s, bad)
				}
			}
		case reflect.Ptr, reflect.Interface:
			if !r.IsNil() {
				walk(r.Elem())
			}
		case reflect.Struct:
			for i := range r.NumField() {
				// Detail is the workflow's message for "Show details", as written.
				if f := r.Type().Field(i); f.IsExported() && f.Name != "Detail" {
					walk(r.Field(i))
				}
			}
		case reflect.Slice:
			for i := range r.Len() {
				walk(r.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(v))
}

func TestCreatePageKeysShowTheYubiKey(t *testing.T) {
	t.Parallel()
	for _, c := range []scenario.Condition{scenario.Protected, scenario.Empty} {
		sc := scenario.Build(t, c)
		s := health.TakeSnapshot(health.Params{Config: sc.Config, ConfigPath: sc.ConfigPath, Now: sc.Now})
		connected := false
		s.Keys.YubiKeyConnected = &connected
		if k := CreatePageOf(&s, sc.Config, sc.Now).Keys; k.YubiKey != "YubiKey not connected" || k.YubiKeyTone != ToneInfo {
			t.Fatalf("%s: keys %+v", c, k)
		}
		connected = true
		if k := CreatePageOf(&s, sc.Config, sc.Now).Keys; k.YubiKey != "YubiKey connected" {
			t.Fatalf("%s: keys %+v", c, k)
		}
		s.Keys.YubiKeyConnected = nil
		if k := CreatePageOf(&s, sc.Config, sc.Now).Keys; k.YubiKey != "" {
			t.Fatalf("%s: without a YubiKey, no line: %+v", c, k)
		}
	}
}

// TestSetProblemsSayWhy: the problem line says which set can't be used, why,
// and the remedy for that reason (GUI spec 11.8).
func TestSetProblemsSayWhy(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 7, 12, 0, 0, 0, time.Local)
	full := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-10-05"}
	diff := full
	diff.DiffNumber = 2
	cases := []struct {
		p           health.Problem
		title, line string
	}{
		{health.Problem{Code: interact.CodeBaseMissing, Folder: "Docs", ChainID: "ABC123", Count: 1},
			"A backup of Docs can't be restored",
			"Its full backup (chain ABC123) is missing. Restore its FULL files from your copy, or delete the DIFF files of ABC123."},
		{health.Problem{Code: interact.CodeBaseMissing, Folder: "Docs", ChainID: "ABC123", Count: 1, Set: full, Fault: catalog.FaultMissingParts, Parts: []int{1, 2, 3}},
			"A backup of Docs can't be restored",
			"Its full backup (chain ABC123) is missing 3 parts (001 to 003). Restore its FULL files from your copy, or delete the DIFF files of ABC123."},
		{health.Problem{Code: interact.CodeSetIncomplete, Folder: "Docs", Set: full, Fault: catalog.FaultMissingParts, Parts: []int{4}},
			"A backup of Docs can't be used",
			"The full backup of 5 Oct (chain ABC123) is missing part 004. Restore its files from your copy, or delete them."},
		{health.Problem{Code: interact.CodeSetIncomplete, Folder: "Docs", Set: diff, Fault: catalog.FaultRenamed},
			"A backup of Docs can't be used",
			"Differential 2 of 5 Oct (chain ABC123) has renamed files. Restore the original file names."},
		{health.Problem{Code: interact.CodeSetIncomplete, Folder: "Docs", Set: full, Fault: catalog.FaultUnreadable},
			"A backup of Docs can't be read",
			"The full backup of 5 Oct (chain ABC123) can't be read. Check the drive, then click Check again."},
		{health.Problem{Code: interact.CodeSetIncomplete, Folder: "Docs", Set: full, Fault: catalog.FaultDamaged},
			"A backup of Docs can't be used",
			"The full backup of 5 Oct (chain ABC123) is damaged. Restore its files from your copy, or delete them."},
	}
	for _, tc := range cases {
		h := problemHero(tc.p, &health.Snapshot{}, nil, now, Button{})
		if h.Title != tc.title || h.Line != tc.line {
			t.Errorf("%s %d:\n got %q / %q\nwant %q / %q", tc.p.Code, tc.p.Fault, h.Title, h.Line, tc.title, tc.line)
		}
	}
}

// TestHeroesOfWhatComesBackOfferCheckAgain: without Refresh and Reload, a
// drive that comes back and a config.yaml that was locked while the window
// is in front are read again with Check again on their hero (SF-18).
func TestHeroesOfWhatComesBackOfferCheckAgain(t *testing.T) {
	t.Parallel()
	full := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-10-05"}
	h := problemHero(health.Problem{Code: interact.CodeSetIncomplete, Folder: "Docs", Set: full, Fault: catalog.FaultUnreadable}, &health.Snapshot{}, nil, time.Now(), Button{})
	if h.Secondary == nil || h.Secondary.Action != ActionCheckAgain || !h.Secondary.Enabled {
		t.Fatalf("an unreadable set: %+v", h.Secondary)
	}
	h = problemHero(health.Problem{Code: interact.CodeSetIncomplete, Folder: "Docs", Set: full, Fault: catalog.FaultDamaged}, &health.Snapshot{}, nil, time.Now(), Button{})
	if h.Secondary != nil {
		t.Fatalf("a damaged set doesn't come back by checking again: %+v", h.Secondary)
	}
	h = ReloadErrorHero(errors.New("config.yaml is locked"))
	if h.Primary.Action != ActionEditConfig || h.Secondary == nil || h.Secondary.Action != ActionCheckAgain {
		t.Fatalf("config.yaml that can't be loaded: %+v", h)
	}
}
