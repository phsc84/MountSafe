package plan

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
)

// A drive has no folder name for the names of the backup files (SF-56).
func TestResolveSourcesRefusesAWholeDrive(t *testing.T) {
	drive := filepath.VolumeName(os.Getenv("SystemRoot")) + `\`
	for _, s := range ResolveSources([]string{drive, os.Getenv("SystemRoot")}, t.TempDir(), "") {
		refused := s.Err != nil && strings.Contains(s.Err.Error(), "whole drive")
		if want := s.Resolved == drive; refused != want {
			t.Errorf("%s: %v", s.Resolved, s.Err)
		}
	}
	for _, path := range []string{`\\server\share`, `\\server\share\`} {
		if checkSourceName(path) == nil {
			t.Errorf("%s was accepted", path)
		}
	}
}

// Paths that differ only in case are one folder, unless Windows says that
// they are two (SF-57).
func TestMarkIdenticalSourceDuplicatesAsksForTheFolder(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, d := range []string{a, b} {
		if err := os.Mkdir(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		final []string
		skip  bool
	}{{[]string{a, strings.ToUpper(a)}, true}, {[]string{a, b}, false}} {
		key := fsx.NormalizePathKey(a)
		sources := []Source{{Resolved: a, normalizedPath: key}, {Resolved: b, normalizedPath: key}}
		markIdenticalSourceDuplicates(sources, c.final)
		if sources[0].Skip || sources[1].Skip != c.skip {
			t.Errorf("%v: %+v", c.final, sources)
		}
	}
}

// A name that a backup can't have is refused before the password (SF-60).
func TestResolveSourcesRefusesNamesOfNoBackup(t *testing.T) {
	dir := t.TempDir()
	fits := strings.Repeat("ä", 215)
	names := map[string]string{"aux.old": "reserves the folder name", fits: "", fits + "x": "256 characters"}
	for name, want := range names {
		path := filepath.Join(dir, name)
		if err := os.Mkdir(path, 0o750); err != nil {
			t.Fatal(err)
		}
		s := ResolveSources([]string{path}, dir, "")[0]
		if want == "" && s.Err != nil || want != "" && (s.Err == nil || !strings.Contains(s.Err.Error(), want)) {
			t.Errorf("%s: %v", name, s.Err)
		}
	}
	// Two folders of one name get the folders they lie in into their names.
	var both []string
	for _, parent := range []string{strings.Repeat("a", 120), strings.Repeat("b", 120)} {
		path := filepath.Join(dir, parent, strings.Repeat("c", 100))
		if err := os.MkdirAll(path, 0o750); err != nil {
			t.Fatal(err)
		}
		both = append(both, path)
	}
	for _, s := range ResolveSources(both, dir, "") {
		if s.Err == nil || !strings.Contains(s.Err.Error(), "would have") {
			t.Errorf("%s: %v", s.Resolved, s.Err)
		}
	}
	if s := ResolveSources(both[:1], dir, "")[0]; s.Err != nil {
		t.Error(s.Err)
	}
}

// A folder keeps its backup name while another one of the same name is on a
// drive that isn't connected: it lost its alias until 2.4.0, so the pages
// showed it as never backed up (SF-106).
func TestResolveSourcesKeepsTheAliasWhileTheOtherFolderIsGone(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	here, there := filepath.Join(root, "here", "Data"), filepath.Join(root, "there", "data")
	for _, dir := range []string{here, there} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	with := ResolveSources([]string{here, there}, root, "")
	if err := os.Remove(there); err != nil {
		t.Fatal(err)
	}
	// The missing folder is configured twice: it is no collision with itself.
	without := ResolveSources([]string{here, there, there}, root, "")
	if without[0].Err != nil || without[1].Err == nil || strings.Contains(without[1].Err.Error(), "would both") {
		t.Fatalf("errors: %v, %v", without[0].Err, without[1].Err)
	}
	for i, want := range []string{with[0].BackupName, with[1].BackupName, with[1].BackupName} {
		if without[i].BackupName != want {
			t.Errorf("source %d is called %q while the folder is gone, %q with it", i, without[i].BackupName, want)
		}
	}
}

// Whole drives have no name to share, and a missing folder keeps saying that
// it is missing when its name also collides.
func TestResolveSourcesNamesSourcesWithErrors(t *testing.T) {
	t.Parallel()
	drives := ResolveSources([]string{`C:\`, `\\?\C:\`}, t.TempDir(), "")
	for _, s := range drives {
		if s.Err == nil || strings.Contains(s.BackupName, "__from__") {
			t.Errorf("%s is called %q, error %v", s.Resolved, s.BackupName, s.Err)
		}
	}

	missing := errors.New("the folder doesn't exist")
	sources := []Source{{Resolved: `C:\parent\Docs`}, {Resolved: `C:\parent\Docs`, Err: missing}}
	assignNamesByGroup(sources, map[string][]int{"docs": {0, 1}})
	if sources[0].Err == nil || sources[1].Err != missing {
		t.Errorf("errors: %v, %v", sources[0].Err, sources[1].Err)
	}
}
