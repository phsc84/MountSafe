package plan

import (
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
