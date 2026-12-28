package health

import (
	"errors"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// SF-52: a folder that never gets a new backup is overdue although the
// others get theirs.
func TestOverdue(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	set := func(name string, daysAgo int) catalog.SetInfo {
		created := now.AddDate(0, 0, -daysAgo).Format(time.RFC3339)
		return catalog.SetInfo{Entry: naming.BackupEntry{DirectoryName: name, ChainID: "ABC123"}, Header: &container.Header{CreatedUTC: created}}
	}
	folder := func(name string, daysAgo int) FolderStatus {
		info := set(name, daysAgo)
		return FolderStatus{Source: plan.Source{BackupName: name}, Newest: &info}
	}
	broken := folder("Broken", 90)
	broken.Err = errors.New("missing")
	duplicate := folder("Twice", 90)
	duplicate.Skip = true
	never := FolderStatus{Source: plan.Source{BackupName: "Never"}}
	off := 0

	for _, tc := range []struct {
		name    string
		days    *int
		sets    []catalog.SetInfo
		folders []FolderStatus
		folder  string
		count   int
	}{
		{"no backup", nil, nil, []FolderStatus{never}, "", 0},
		{"all are recent", nil, []catalog.SetInfo{set("Docs", 6)}, []FolderStatus{folder("Docs", 6)}, "", 0},
		{"all are old", nil, []catalog.SetInfo{set("Docs", 7)}, []FolderStatus{folder("Docs", 7), folder("Pics", 30)}, "", 7},
		{"one is old", nil, []catalog.SetInfo{set("Docs", 0)}, []FolderStatus{folder("Docs", 0), folder("Pics", 7)}, "Pics", 7},
		{"the oldest of two", nil, []catalog.SetInfo{set("Docs", 0)}, []FolderStatus{folder("Mail", 9), folder("Pics", 30), folder("Docs", 0), folder("Music", 8)}, "Pics", 30},
		{"others have their own problem", nil, []catalog.SetInfo{set("Docs", 0)}, []FolderStatus{folder("Docs", 0), broken, duplicate, never}, "", 0},
		{"no reminder", &off, []catalog.SetInfo{set("Docs", 90)}, []FolderStatus{folder("Docs", 90)}, "", 0},
	} {
		got, ok := overdue(Params{Config: &config.Config{ReminderDays: tc.days}, Now: now}, &Snapshot{Sets: tc.sets, Folders: tc.folders})
		if ok != (tc.count > 0) || ok && (got.Code != interact.CodeOverdue || got.Status != interact.StatusWarn || got.Folder != tc.folder || got.Count != tc.count || got.Set.DirectoryName != tc.folder) {
			t.Errorf("%s: %+v, %v", tc.name, got, ok)
		}
	}
}
