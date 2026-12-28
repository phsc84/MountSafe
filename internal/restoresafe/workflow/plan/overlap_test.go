package plan

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Core spec 6.4.2 (SF-7): folders that overlap, compared case-insensitively
// and through junctions.

func mkdirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
}

func junctionTo(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
}

func TestResolveSourcesNotesTheBackupDirectoryInsideASource(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	docs := filepath.Join(root, "Docs")
	backups := filepath.Join(docs, "Backups")
	mkdirs(t, backups)

	s := ResolveSources([]string{strings.ToUpper(docs)}, "", backups)
	if s[0].Err != nil || !strings.Contains(s[0].Note, "backup directory") || s[0].Nested {
		t.Fatalf("expected a note about the backup directory, got %+v", s[0])
	}
	// The backup directory doesn't have to exist yet.
	s = ResolveSources([]string{docs}, "", filepath.Join(docs, "New", "Backups"))
	if s[0].Err != nil || !strings.Contains(s[0].Note, "backup directory") {
		t.Fatalf("a backup directory to be created: %+v", s[0])
	}
}

func TestResolveSourcesRefusesASourceInsideTheBackupDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	backups := filepath.Join(root, "Backups")
	inside := filepath.Join(backups, "Docs")
	mkdirs(t, inside)
	link := filepath.Join(t.TempDir(), "Link")
	junctionTo(t, link, inside)

	for _, src := range []string{inside, strings.ToLower(inside), link, backups} {
		s := ResolveSources([]string{src}, "", backups)
		if s[0].Err == nil || !strings.Contains(s[0].Err.Error(), "inside the backup directory") {
			t.Errorf("%s: expected SOURCE_INVALID, got %+v", src, s[0])
		}
	}
}

func TestResolveSourcesNotesASourceInsideAnother(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	docs := filepath.Join(root, "Docs")
	photos := filepath.Join(docs, "Photos")
	mkdirs(t, photos)
	link := filepath.Join(t.TempDir(), "PhotoLink")
	junctionTo(t, link, photos)

	for _, inner := range []string{photos, strings.ToUpper(photos), link} {
		s := ResolveSources([]string{docs, inner}, "", filepath.Join(root, "Backups"))
		if s[0].Nested || s[0].Note != "" {
			t.Errorf("%s: the outer folder has nothing to note: %+v", inner, s[0])
		}
		if s[1].Err != nil || !s[1].Nested || !strings.Contains(s[1].Note, "inside") || s[1].Skip {
			t.Errorf("%s: expected a note that it is backed up twice, got %+v", inner, s[1])
		}
	}
	// The same folder through a junction is a duplicate, backed up once.
	same := filepath.Join(t.TempDir(), "DocsLink")
	junctionTo(t, same, docs)
	s := ResolveSources([]string{docs, same}, "", "")
	if !s[1].Skip || s[1].Nested {
		t.Fatalf("a junction to the same folder is a duplicate: %+v", s[1])
	}
}
